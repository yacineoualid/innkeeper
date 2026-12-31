// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	nodev1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/node/v1"
	"github.com/yacineoualid/innkeeper/internal/agent/measure"
	"github.com/yacineoualid/innkeeper/internal/agent/quota"
	"github.com/yacineoualid/innkeeper/internal/edge/edgeapi"
	"github.com/yacineoualid/innkeeper/internal/hosting/account"
	"github.com/yacineoualid/innkeeper/internal/hosting/site"
)

func TestMetrics(t *testing.T) {
	now, took := time.Date(2026, 12, 24, 10, 1, 0, 1e6, time.UTC), time.Minute
	m := newMetrics(func(kind string) []*agentv1.DesiredObject {
		if kind != account.Kind {
			return nil
		}
		return []*agentv1.DesiredObject{
			{Id: "a", Spec: &agentv1.DesiredObject_Account{Account: &agentv1.AccountSpec{Name: "anna", Uid: 100000}}},
			{Id: "b", Spec: &agentv1.DesiredObject_Account{Account: &agentv1.AccountSpec{Uid: 100001}}},
			{Id: "idle", Spec: &agentv1.DesiredObject_Account{Account: &agentv1.AccountSpec{Uid: 100003}}},
			{Id: "new", Spec: &agentv1.DesiredObject_Account{Account: &agentv1.AccountSpec{Uid: 100004}}},
			{Id: "gone", Deleted: true, Spec: &agentv1.DesiredObject_Account{Account: &agentv1.AccountSpec{Uid: 100002}}},
		}
	})
	m.now = func() time.Time { return now }
	m.measure = func(at time.Time, uids []uint32) (measure.Sample, bool) {
		if slices.Sort(uids); !at.Equal(now) || !slices.Equal(uids, []uint32{100000, 100001, 100003, 100004}) {
			t.Errorf("measured %v at %v", uids, at)
		}
		return measure.Sample{Took: took, Server: measure.Server{CPU: 0.5, Disks: []measure.Disk{{Path: "/\xff", Size: 10, Used: 5}}}, Projects: map[uint32]measure.Project{
			100000: {CPU: time.Second, Memory: 5, Slowed: 3 * time.Second, Ended: 1, Refused: 2}, 100001: {},
		}}, true
	}
	m.services = func(context.Context) []*agentv1.ServiceSample { return nil }
	m.traffic = func(context.Context) (edgeapi.TrafficReport, error) {
		return edgeapi.TrafficReport{}, edgeapi.ErrNotRunning
	}

	m.disk = func() map[uint32]quota.Use {
		return map[uint32]quota.Use{100000: {Bytes: 70, BytesLimit: 90, Files: 7, FilesLimit: 9}, 100003: {}}
	}

	sent := map[uint32]uint64{100000: 1000}
	m.sentBy = func(context.Context) (map[uint32]uint64, error) { return maps.Clone(sent), nil }
	m.sentSince(t.Context())
	sent[100000], sent[100001] = 1500, 40
	m.full = func() map[string]fullShare { return map[string]fullShare{"anna": {last: time.Hour, refused: 6}} }

	if m.report() != nil {
		t.Error("a report without samples")
	}
	m.take(t.Context())
	select {
	case <-m.ready:
	default:
		t.Error("the stream was not told")
	}
	r := m.report()
	s := r.GetSamples()[0]
	if at := s.GetAt().AsTime(); at.Format("15:04:05.000") != "10:00:00.000" || s.GetMeasured().AsDuration() != time.Minute {
		t.Errorf("the sample is of %v, %v", at, s.GetMeasured().AsDuration())
	}
	// Files take space also where nothing runs.
	if len(s.GetProjects()) != 3 || s.GetProjects()[0].GetAccountId() != "a" || s.GetProjects()[0].GetCpu().AsDuration() != time.Second ||
		s.GetServer().GetCpu() != 0.5 || s.GetServer().GetDisks()[0].GetPath() != "/?" {
		t.Errorf("sample %v", s)
	}
	if d := s.GetProjects()[0].GetDisk(); d.GetUsedBytes() != 70 || d.GetLimitBytes() != 90 || d.GetFiles() != 7 || d.GetFilesLimit() != 9 {
		t.Errorf("on the disk: %v", d)
	}
	if p := s.GetProjects()[0]; p.GetSlowed().AsDuration() != 3*time.Second || p.GetProgramsEnded() != 1 || p.GetProgramsRefused() != 2 ||
		p.GetConnectionsFull().AsDuration() != time.Minute || p.GetConnectionsRefused() != 6 || p.GetNetworkSentBytes() != 500 || s.GetProjects()[1].GetNetworkSentBytes() != 40 {
		t.Errorf("what it reached: %v", p)
	}
	sent = map[uint32]uint64{100000: 30} // the rules were loaded again
	if got := m.sentSince(t.Context()); got[100000] != 30 {
		t.Errorf("after the rules were loaded again: %v", got)
	}
	if s.GetProjects()[1].GetDisk() != nil || s.GetProjects()[2].GetAccountId() != "idle" || s.GetProjects()[2].GetDisk() == nil {
		t.Errorf("projects %v", s.GetProjects())
	}

	// While the control plane is away, the last hour is kept, and sent in
	// parts. What was not sent stays.
	for range 70 {
		now = now.Add(time.Minute)
		m.take(t.Context())
	}
	m.sent(r)
	r = m.report()
	if first := r.GetSamples()[0].GetAt().AsTime(); len(r.GetSamples()) != maxReport || first.Format("15:04") != "10:11" {
		t.Errorf("%d samples from %v on", len(r.GetSamples()), first)
	}
	n := 0
	for ; r != nil; r = m.report() {
		n += len(r.GetSamples())
		m.sent(r)
	}
	if n != maxSamples {
		t.Errorf("sent %d samples", n)
	}

	// Two seconds say nothing about a minute.
	took = 2 * time.Second
	m.take(t.Context())
	if m.report() != nil {
		t.Error("a sample of two seconds")
	}
}

func TestRequests(t *testing.T) {
	siteObject := func(id string, deleted bool, hosts ...string) *agentv1.DesiredObject {
		s := &agentv1.SiteSpec{}
		for _, h := range hosts {
			s.Domains = append(s.Domains, &agentv1.SiteDomain{Name: h})
		}
		return &agentv1.DesiredObject{Id: id, Deleted: deleted, Spec: &agentv1.DesiredObject_Site{Site: s}}
	}
	m := newMetrics(func(kind string) []*agentv1.DesiredObject {
		if kind != site.Kind {
			t.Errorf("asked for %s", kind)
		}
		return []*agentv1.DesiredObject{
			siteObject("shop", false, "shop.test", "www.shop.test"), siteObject("quiet", false, "quiet.test"), siteObject("gone", true, "gone.test"),
		}
	})
	var report edgeapi.TrafficReport
	var broken error
	m.traffic = func(context.Context) (edgeapi.TrafficReport, error) { return report, broken }
	hosts := func(n uint64) map[string]edgeapi.Traffic {
		return map[string]edgeapi.Traffic{
			"shop.test":     {Answers: [4]uint64{n, 0, 2 * n, n}, Times: [8]uint64{4 * n}, Bytes: 100 * n, Views: 5 * n},
			"www.shop.test": {Answers: [4]uint64{0, n, 0, 0}, Times: [8]uint64{0, n}},
			"quiet.test":    {Answers: [4]uint64{7, 0, 0, 0}},
			"gone.test":     {Answers: [4]uint64{n, 0, 0, 0}},
			"db.test":       {Answers: [4]uint64{n, 0, 0, 0}}, // the database tools
		}
	}
	want := func(what string, n uint64) {
		t.Helper()
		got, busy := m.requests(t.Context())
		if busy["shop"] != n {
			t.Errorf("%s: %v visitors found it busy, want %d", what, busy, n)
		}
		if n == 0 {
			if len(got) != 0 {
				t.Errorf("%s: %v", what, got)
			}
			return
		}
		if len(got) != 1 || got[0].GetSiteId() != "shop" || got[0].GetAnswered() != n || got[0].GetRedirected() != n || got[0].GetRefused() != 2*n ||
			got[0].GetFailed() != n || got[0].GetSentBytes() != 100*n || got[0].GetViews() != 5*n || !slices.Equal(got[0].GetTimes(), []uint64{4 * n, n, 0, 0, 0, 0, 0, 0}) {
			t.Errorf("%s: %v", what, got)
		}
	}
	busy := func(n uint64) map[string]uint64 { return map[string]uint64{"shop": n} }
	report = edgeapi.TrafficReport{Started: 1, Hosts: hosts(10), Busy: busy(10)}
	want("before the agent started", 0)
	want("no visitors", 0)
	report.Hosts, report.Busy = hosts(13), busy(13)
	want("three more", 3)
	broken = edgeapi.ErrNotRunning
	want("the edge is away", 0)
	broken, report.Hosts, report.Busy = nil, hosts(15), busy(15)
	want("after it was away", 2)
	report = edgeapi.TrafficReport{Started: 2, Hosts: hosts(20), Busy: busy(20)}
	delete(report.Hosts, "quiet.test")
	want("it started again", 20)
}

func TestRunningServices(t *testing.T) {
	block := func(id, load, file, active, sub string) string {
		return "Id=" + id + "\nLoadState=" + load + "\nActiveState=" + active + "\nSubState=" + sub + "\nUnitFileState=" + file + "\n"
	}
	out := strings.Join([]string{
		block("apache2.service", "loaded", "enabled", "activating", "auto-restart"),
		block("httpd.service", "not-found", "", "inactive", "dead"),
		block("innkeeper-edge.service", "loaded", "enabled", "active", "running"),
		block("mariadb.service", "loaded", "disabled", "inactive", "dead"),
		block("postgresql@16-sites.service", "loaded", "enabled-runtime", "failed", "failed"),
		block("other.service", "loaded", "enabled", "active", "running"),
	}, "\n")
	var asked []string
	got := runningServices(t.Context(), func(_ context.Context, name string, args ...string) (string, error) {
		asked = append([]string{name}, args...)
		return out, nil
	})
	want := map[nodev1.ServerService]bool{
		nodev1.ServerService_SERVER_SERVICE_EDGE: true, nodev1.ServerService_SERVER_SERVICE_WEB_SERVER: false,
		nodev1.ServerService_SERVER_SERVICE_POSTGRESQL: false,
	}
	if len(got) != len(want) {
		t.Errorf("services %v", got)
	}
	for _, s := range got {
		if running, ok := want[s.GetService()]; !ok || running != s.GetRunning() {
			t.Errorf("%v runs: %v", s.GetService(), s.GetRunning())
		}
	}
	if !slices.Contains(asked, "postgresql-sites.service") || asked[0] != "systemctl" {
		t.Errorf("asked %q", asked)
	}
	if got := runningServices(t.Context(), func(context.Context, string, ...string) (string, error) { return "", errors.New("no systemd") }); got != nil {
		t.Errorf("without systemd: %v", got)
	}
}
