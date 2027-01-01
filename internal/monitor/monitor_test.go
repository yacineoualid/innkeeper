// SPDX-License-Identifier: AGPL-3.0-only

package monitor

import (
	"context"
	"log/slog"
	"math"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	monitorv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/monitor/v1"
	nodev1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/node/v1"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
	"github.com/yacineoualid/innkeeper/internal/store/storetest"
)

var bg = context.Background()

type harness struct {
	*testing.T
	st  *store.Store
	svc *Service
	now time.Time
}

func newHarness(t *testing.T) *harness {
	h := &harness{T: t, st: storetest.New(t), now: time.Date(2026, 12, 24, 10, 30, 20, 0, time.UTC)}
	h.svc = New(h.st, Config{Now: func() time.Time { return h.now }}, slog.New(slog.DiscardHandler))
	return h
}

func (h *harness) node(name string) uuid.UUID {
	h.Helper()
	id := uuid.New()
	if _, err := h.st.Queries().InsertNode(bg, db.InsertNodeParams{ID: id, Name: name, Roles: []string{}, Now: h.now, CertSerial: name, CertExpiresAt: h.now, Facts: []byte("{}")}); err != nil {
		h.Fatal(err)
	}
	return id
}

func (h *harness) project(name string, node uuid.UUID) uuid.UUID {
	h.Helper()
	a, err := h.st.Queries().InsertHostingAccount(bg, db.InsertHostingAccountParams{Name: name, NodeID: node, CpuPercent: 100, MemoryBytes: 1 << 30, Processes: 100, Now: h.now})
	if err != nil {
		h.Fatal(err)
	}
	return a.ID
}

func (h *harness) record(node uuid.UUID, samples ...*agentv1.MetricsSample) {
	h.Helper()
	if err := h.svc.Record(bg, node, &agentv1.MetricsReport{Samples: samples}); err != nil {
		h.Fatal(err)
	}
}

func (h *harness) server(node uuid.UUID, r monitorv1.TimeRange) *monitorv1.GetServerMetricsResponse {
	h.Helper()
	out, err := h.svc.GetServerMetrics(bg, &monitorv1.GetServerMetricsRequest{NodeId: node.String(), Range: r})
	if err != nil {
		h.Fatal(err)
	}
	return out
}

func (h *harness) projectPoints(id uuid.UUID, r monitorv1.TimeRange) []*monitorv1.ProjectPoint {
	h.Helper()
	out, err := h.svc.GetProjectMetrics(bg, &monitorv1.GetProjectMetricsRequest{AccountId: id.String(), Range: r})
	if err != nil {
		h.Fatal(err)
	}
	return out.GetPoints()
}

func sample(at time.Time, cpu float64, projects ...*agentv1.ProjectSample) *agentv1.MetricsSample {
	return &agentv1.MetricsSample{
		At: timestamppb.New(at), Measured: durationpb.New(time.Minute), Projects: projects,
		Server: &agentv1.ServerSample{
			Cpu: cpu, Load: 1.5, MemoryUsed: 1 << 30, MemoryTotal: 4 << 30, DiskReadBytes: 6000, NetworkSentBytes: 600, MemoryKills: 1,
			Disks:    []*agentv1.DiskSpace{{Path: "/", SizeBytes: 100, UsedBytes: 40, Files: 10, FilesUsed: 9}},
			Services: []*agentv1.ServiceSample{{Service: nodev1.ServerService_SERVER_SERVICE_EDGE, Running: true}},
		},
	}
}

func use(id uuid.UUID, cpu time.Duration, memory uint64) *agentv1.ProjectSample {
	return &agentv1.ProjectSample{AccountId: id.String(), Cpu: durationpb.New(cpu), MemoryBytes: memory, Processes: 3, DiskWrittenBytes: 1200}
}

func onDisk(p *agentv1.ProjectSample, used uint64) *agentv1.ProjectSample {
	p.Disk = &agentv1.DiskUse{UsedBytes: used}
	return p
}

const (
	hour    = monitorv1.TimeRange_TIME_RANGE_HOUR
	day     = monitorv1.TimeRange_TIME_RANGE_DAY
	week    = monitorv1.TimeRange_TIME_RANGE_WEEK
	quarter = monitorv1.TimeRange_TIME_RANGE_QUARTER
)

// TestServerLoads: how busy and how full each server is now, and nothing of one that has been quiet for long.
func TestServerLoads(t *testing.T) {
	h := newHarness(t)
	busy, quiet := h.node("busy"), h.node("quiet")
	h.node("new")
	shop, gone := h.project("shop", busy), h.project("journal", busy)
	for _, site := range []struct {
		project uuid.UUID
		name    string
	}{{shop, "www"}, {shop, "blog"}, {shop, "old"}, {gone, "www"}} {
		if _, err := h.st.Pool().Exec(bg, "INSERT INTO sites (account_id, name, kind, created_at, updated_at, removed_at) VALUES ($1, $2, 'static', now(), now(), CASE WHEN $2 = 'old' THEN now() END)", site.project, site.name); err != nil {
			t.Fatal(err)
		}
	}
	at := h.now.Truncate(time.Minute)
	h.record(quiet, sample(at.Add(-49*time.Hour), 0.9))
	h.record(busy, sample(at.Add(-30*time.Minute), 1), sample(at.Add(-3*time.Minute), 0.2), sample(at.Add(-2*time.Minute), 0.4))
	out, err := h.svc.ListServerLoads(bg, &monitorv1.ListServerLoadsRequest{})
	if err != nil {
		t.Fatal(err)
	}
	all := out.GetServers()
	if len(all) != 3 || all[0].GetNodeId() != busy.String() || all[2].GetNodeId() != quiet.String() {
		t.Fatalf("the servers are %v", all)
	}
	if b := all[0]; b.GetProjects() != 2 || b.GetSites() != 3 || math.Abs(b.GetCpu()-0.3) > 0.001 || b.GetState().GetMemoryTotal() != 4<<30 || b.GetState().GetDisks()[0].GetUsedBytes() != 40 || !b.GetState().GetAt().AsTime().Equal(at.Add(-time.Minute)) {
		t.Errorf("the busy one: %v", b)
	}
	for _, s := range all[1:] {
		if s.GetState() != nil || s.GetCpu() != 0 || s.GetProjects() != 0 {
			t.Errorf("one of which nothing is known: %v", s)
		}
	}
}

func TestRecord(t *testing.T) {
	h := newHarness(t)
	n, other := h.node("one"), h.node("two")
	a, b := h.project("shop", n), h.project("theirs", other)

	out := h.server(n, hour)
	if len(out.GetPoints()) != 0 || out.GetLatest() != nil {
		t.Errorf("before anything was measured: %v", out)
	}
	w := out.GetWindow()
	if w.GetUntil().AsTime().Format("15:04") != "10:31" || w.GetFrom().AsTime().Format("15:04") != "09:31" || w.GetStep().AsDuration() != time.Minute {
		t.Errorf("window %v", w)
	}

	at := h.now.Truncate(time.Minute).Add(-2 * time.Minute)
	first := use(a, 30*time.Second, 100)
	first.Disk = &agentv1.DiskUse{UsedBytes: 4000, LimitBytes: 9000, Files: 7, FilesLimit: 70}
	h.record(n, sample(at, 0.25, first, use(b, time.Second, 5)), sample(at.Add(time.Minute), 0.75, use(a, 90*time.Second, 300)))
	// The same again, as after a connection that broke, changes nothing.
	h.record(n, sample(at, 1, use(a, time.Hour, 1)))

	out = h.server(n, hour)
	if len(out.GetPoints()) != 2 {
		t.Fatalf("points %v", out.GetPoints())
	}
	p := out.GetPoints()[0]
	if !p.GetAt().AsTime().Equal(at) || p.GetCpu() != 0.25 || p.GetLoad() != 1.5 || p.GetMemoryUsed() != 1<<30 ||
		p.GetDiskRead() != 100 || p.GetNetworkSent() != 10 || p.GetMemoryKills() != 1 || p.GetDisks()[0].GetUsed() != 0.9 {
		t.Errorf("point %v", p)
	}
	l := out.GetLatest()
	if !l.GetAt().AsTime().Equal(at.Add(2*time.Minute)) || l.GetMemoryTotal() != 4<<30 || l.GetDisks()[0].GetUsedBytes() != 40 ||
		l.GetServices()[0].GetService() != nodev1.ServerService_SERVER_SERVICE_EDGE || !l.GetServices()[0].GetRunning() {
		t.Errorf("latest %v", l)
	}
	pp := h.projectPoints(a, hour)
	if len(pp) != 2 || pp[0].GetCpus() != 0.5 || pp[1].GetCpus() != 1.5 || pp[1].GetMemoryBytes() != 300 || pp[1].GetProcesses() != 3 || pp[1].GetDiskWritten() != 20 {
		t.Errorf("project's points %v", pp)
	}
	// What it has on the disk is not there where it was not measured.
	if pp[0].GetDiskUsed() != 4000 || pp[1].DiskUsed != nil {
		t.Errorf("on the disk: %v", pp)
	}
	// A server speaks for its own projects only.
	if pp := h.projectPoints(b, hour); len(pp) != 0 {
		t.Errorf("another server's project got %v", pp)
	}
	// By the day, five minutes are one step.
	if out := h.server(n, day); len(out.GetPoints()) != 1 || out.GetPoints()[0].GetCpu() != 0.5 || out.GetPoints()[0].GetMemoryKills() != 2 ||
		out.GetPoints()[0].GetAt().AsTime().Format("15:04") != "10:25" {
		t.Errorf("by the day: %v", out)
	}
}

func TestStrangeNumbers(t *testing.T) {
	h := newHarness(t)
	n := h.node("one")
	at := h.now.Truncate(time.Minute)
	bad := sample(at, math.NaN())
	bad.Server.CpuWaiting, bad.Server.CpuStolen, bad.Server.Load = 7, -1, math.Inf(1)
	bad.Server.MemoryUsed, bad.Server.MemoryKills = math.MaxUint64, math.MaxUint32
	bad.Server.Disks[0].Path = "/\x00"
	bad.Projects = []*agentv1.ProjectSample{{AccountId: "no such thing"}, {AccountId: uuid.NewString()}}
	noLength := sample(at.Add(-time.Minute), 1)
	noLength.Measured = nil
	noServer := sample(at.Add(-2*time.Minute), 1)
	noServer.Server = nil
	h.record(n, bad, noLength, noServer, sample(h.now.Add(-3*time.Hour), 1), sample(h.now.Add(time.Hour), 1))
	out := h.server(n, day)
	if len(out.GetPoints()) != 1 {
		t.Fatalf("points %v", out.GetPoints())
	}
	if p := out.GetPoints()[0]; p.GetCpu() != 0 || p.GetCpuWaiting() != 1 || p.GetCpuStolen() != 0 || p.GetLoad() != 1e9 || p.GetMemoryUsed() != maxAmount || p.GetDisks()[0].GetPath() != "/?" {
		t.Errorf("point %v", p)
	}
}

func TestCondense(t *testing.T) {
	h := newHarness(t)
	n := h.node("one")
	a := h.project("shop", n)
	first := h.now.Truncate(time.Hour).Add(-time.Hour) // 09:00
	for i := range 90 {
		cpu := 0.2
		if i >= 60 {
			cpu = 0.6
		}
		h.record(n, sample(first.Add(time.Duration(i)*time.Minute), cpu, onDisk(use(a, 6*time.Second, 1000), uint64(i)))) //nolint:gosec // not negative
	}
	condense := func() {
		t.Helper()
		if err := h.svc.condense(bg); err != nil {
			t.Fatal(err)
		}
	}
	condense()
	condense() // again: the hours are made anew
	out := h.server(n, week)
	if len(out.GetPoints()) != 2 {
		t.Fatalf("hours %v", out.GetPoints())
	}
	for i, want := range []float64{0.2, 0.6} {
		if p := out.GetPoints()[i]; math.Abs(p.GetCpu()-want) > 1e-6 || p.GetDiskRead() != 100 || p.GetMemoryKills() != []uint32{60, 30}[i] || len(p.GetDisks()) != 1 {
			t.Errorf("hour %d: %v", i, p)
		}
	}
	if pp := h.projectPoints(a, week); len(pp) != 2 || math.Abs(pp[1].GetCpus()-0.1) > 1e-9 || pp[1].GetMemoryBytes() != 1000 || pp[1].GetDiskWritten() != 20 ||
		pp[0].GetDiskUsed() != 30 || pp[1].GetDiskUsed() != 75 {
		t.Errorf("project's hours %v", pp)
	}
	if out := h.server(n, quarter); len(out.GetPoints()) != 1 || math.Abs(out.GetPoints()[0].GetCpu()-(0.2*60+0.6*30)/90) > 1e-6 {
		t.Errorf("by six hours: %v", out.GetPoints())
	}

	// Three days on, the minutes are gone, and the hours stay until 90 days on.
	h.now = h.now.Add(72 * time.Hour)
	condense()
	if out := h.server(n, week); len(out.GetPoints()) != 2 || out.GetLatest().GetAt().AsTime().Format("15:04") != "11:00" {
		t.Errorf("after three days: %v", out)
	}
	rows := func() (n int) {
		t.Helper()
		if err := h.st.Pool().QueryRow(bg, "SELECT (SELECT count(*) FROM server_samples) + (SELECT count(*) FROM project_samples)").Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if got := rows(); got != 4 {
		t.Errorf("%d rows after three days, want 4", got)
	}
	h.now = h.now.Add(90 * 24 * time.Hour)
	condense()
	if got := rows(); got != 0 {
		t.Errorf("%d rows after 90 days", got)
	}
}

func TestRequests(t *testing.T) {
	h := newHarness(t)
	n := h.node("one")
	a := h.project("shop", n)
	server := func(id string, r monitorv1.TimeRange) error {
		_, err := h.svc.GetServerMetrics(bg, &monitorv1.GetServerMetricsRequest{NodeId: id, Range: r})
		return err
	}
	project := func(id string, r monitorv1.TimeRange) error {
		_, err := h.svc.GetProjectMetrics(bg, &monitorv1.GetProjectMetricsRequest{AccountId: id, Range: r})
		return err
	}
	for name, c := range map[string]struct {
		err  error
		want connect.Code
	}{
		"not an ID":             {server("x", hour), connect.CodeInvalidArgument},
		"no such server":        {server(uuid.NewString(), hour), connect.CodeNotFound},
		"no such range":         {server(n.String(), 9), connect.CodeInvalidArgument},
		"not a project's ID":    {project("x", hour), connect.CodeInvalidArgument},
		"no such project":       {project(uuid.NewString(), hour), connect.CodeNotFound},
		"no range of a project": {project(a.String(), 9), connect.CodeInvalidArgument},
	} {
		if connect.CodeOf(c.err) != c.want {
			t.Errorf("%s: %v", name, c.err)
		}
	}
	if err := server(n.String(), 0); err != nil {
		t.Errorf("without a range: %v", err)
	}
}
