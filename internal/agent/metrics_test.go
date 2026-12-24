// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	nodev1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/node/v1"
	"github.com/yacineoualid/innkeeper/internal/agent/measure"
	"github.com/yacineoualid/innkeeper/internal/hosting/account"
)

func TestMetrics(t *testing.T) {
	now, took := time.Date(2026, 12, 24, 10, 1, 0, 1e6, time.UTC), time.Minute
	m := newMetrics(func(kind string) []*agentv1.DesiredObject {
		if kind != account.Kind {
			t.Errorf("asked for %s", kind)
		}
		return []*agentv1.DesiredObject{
			{Id: "a", Spec: &agentv1.DesiredObject_Account{Account: &agentv1.AccountSpec{Uid: 100000}}},
			{Id: "b", Spec: &agentv1.DesiredObject_Account{Account: &agentv1.AccountSpec{Uid: 100001}}},
			{Id: "gone", Deleted: true, Spec: &agentv1.DesiredObject_Account{Account: &agentv1.AccountSpec{Uid: 100002}}},
		}
	})
	m.now = func() time.Time { return now }
	m.measure = func(at time.Time, uids []uint32) (measure.Sample, bool) {
		if slices.Sort(uids); !at.Equal(now) || !slices.Equal(uids, []uint32{100000, 100001}) {
			t.Errorf("measured %v at %v", uids, at)
		}
		return measure.Sample{Took: took, Server: measure.Server{CPU: 0.5, Disks: []measure.Disk{{Path: "/\xff", Size: 10, Used: 5}}}, Projects: map[uint32]measure.Project{
			100000: {CPU: time.Second, Memory: 5}, 100001: {},
		}}, true
	}
	m.services = func(context.Context) []*agentv1.ServiceSample { return nil }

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
	if len(s.GetProjects()) != 2 || s.GetProjects()[0].GetAccountId() != "a" || s.GetProjects()[0].GetCpu().AsDuration() != time.Second ||
		s.GetServer().GetCpu() != 0.5 || s.GetServer().GetDisks()[0].GetPath() != "/?" {
		t.Errorf("sample %v", s)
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
