// SPDX-License-Identifier: AGPL-3.0-only

// Package monitor keeps what the servers and the projects do, and shows it
// (ADR-0029). The servers' agents measure once a minute. The numbers are rows of
// the database, by the minute for 2 days and by the hour for 90.
package monitor

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	monitorv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/monitor/v1"
	"github.com/yacineoualid/innkeeper/gen/go/innkeeper/monitor/v1/monitorv1connect"
	nodev1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/node/v1"
	"github.com/yacineoualid/innkeeper/internal/notices"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

const (
	// keepMinutes and keepHours are how long numbers are kept.
	keepMinutes = 48 * time.Hour
	keepHours   = 90 * 24 * time.Hour
	// keepDays is how many years page views are kept by the day.
	keepDays = 2
	// condenseEvery is how often the hours are made from the minutes.
	condenseEvery = 5 * time.Minute
	// late is how old a sample may be when it arrives: agents keep the last
	// hour. Hours are made again for that long.
	late = 2 * time.Hour
	// early is how far ahead a server's clock may be.
	early = 5 * time.Minute

	// Limits of what a server may say, as it might be somebody else who
	// speaks.
	maxSamples  = 60
	maxProjects = 10_000
	maxSites    = 20_000
	maxDisks    = 32
	maxServices = 16
	maxPath     = 4096
)

// Config configures the service.
type Config struct {
	// Now is the clock, and Location where its days are, for emails; nil means
	// the server's.
	Now      func() time.Time
	Location *time.Location
	// Zone is where the days of what is counted by the day are: the host's time zone; nil means Location.
	Zone func(ctx context.Context, q *db.Queries) (*time.Location, error)
	// Post writes to people; with nil, nobody is told anything.
	Post Post
	// PublicURL is the panel's address, for links in what it writes.
	PublicURL string
	// StatusURL is where the status page is, or empty if there is none; nil says
	// that, too.
	StatusURL func(ctx context.Context, q *db.Queries) (string, error)
	// SiteChanged brings a site's settings to its server once tx commits.
	SiteChanged func(ctx context.Context, tx pgx.Tx, site uuid.UUID) error
	// BackupsHere is what the backups of a server's projects take on the disk that they back up; 0 if they go
	// elsewhere.
	BackupsHere func(ctx context.Context, q *db.Queries, node uuid.UUID) (int64, error)
}

// Post writes to people, as notices.Service does.
type Post interface {
	// People returns those who can hear about something: of the staff, or of a
	// customer about its projects; nobody if there is no way to write to them.
	People(ctx context.Context, q *db.Queries, customer *uuid.UUID) ([]notices.Person, error)
	// Write has a notice sent to one of them once tx commits.
	Write(ctx context.Context, tx pgx.Tx, to notices.Person, n notices.Notice) error
}

// Service keeps the numbers, and serves innkeeper.monitor.v1.MonitorService.
type Service struct {
	store *store.Store
	cfg   Config
	log   *slog.Logger
	// started is when the control plane began to listen to its servers.
	started time.Time
	// judged is when the rules were last looked at, in Unix time.
	judged atomic.Int64
	// filling is what fills up, as of some minutes ago.
	filling forecasts
}

var _ monitorv1connect.MonitorServiceHandler = (*Service)(nil)

// New returns the service. Old numbers go only while Run runs.
func New(st *store.Store, cfg Config, log *slog.Logger) *Service {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Location == nil {
		cfg.Location = time.Local
	}
	if cfg.Zone == nil {
		cfg.Zone = func(context.Context, *db.Queries) (*time.Location, error) { return cfg.Location, nil }
	}
	return &Service{store: st, cfg: cfg, log: log, started: cfg.Now()}
}

// Register adds the service to the web API server.
func (s *Service) Register(server *connect.Server) {
	monitorv1connect.RegisterMonitorServiceHandler(server, s)
}

// Run makes the hours from the minutes, forgets old numbers, looks for what is
// wrong and tells people, and calls the watchdog, until ctx ends.
func (s *Service) Run(ctx context.Context) {
	var wg sync.WaitGroup
	defer wg.Wait()
	wg.Go(func() { s.every(ctx, condenseEvery, "condense the numbers", s.condense) })
	wg.Go(func() {
		s.every(ctx, judgeEvery, "look for what is wrong", func(ctx context.Context) error {
			err := s.judge(ctx)
			if err == nil {
				s.judged.Store(s.cfg.Now().Unix())
			}
			return errors.Join(err, s.tell(ctx))
		})
	})
	wg.Go(func() {
		s.every(ctx, callEvery, "call the watchdog", func(ctx context.Context) error {
			// Calls from a control plane that cannot see what is wrong would
			// say that all is well.
			if s.cfg.Now().Unix()-s.judged.Load() > int64(5*judgeEvery/time.Second) {
				return nil
			}
			return s.callWatchdog(ctx)
		})
	})
}

// every does something at once, and then again and again until ctx ends.
func (s *Service) every(ctx context.Context, interval time.Duration, what string, do func(context.Context) error) {
	tick := time.NewTicker(interval)
	defer tick.Stop()
	for {
		if err := do(ctx); err != nil && ctx.Err() == nil {
			s.log.ErrorContext(ctx, "could not "+what, "error", err)
		}
		select {
		case <-tick.C:
		case <-ctx.Done():
			return
		}
	}
}

func (s *Service) condense(ctx context.Context) error {
	now, q := s.cfg.Now(), s.store.Queries()
	since := now.Add(-late).Truncate(time.Hour)
	_, err := q.DeleteOldServerSamples(ctx, db.DeleteOldServerSamplesParams{MinutesBefore: now.Add(-keepMinutes), HoursBefore: now.Add(-keepHours)})
	_, err2 := q.DeleteOldProjectSamples(ctx, db.DeleteOldProjectSamplesParams{MinutesBefore: now.Add(-keepMinutes), HoursBefore: now.Add(-keepHours)})
	_, err3 := q.DeleteOldSiteSamples(ctx, db.DeleteOldSiteSamplesParams{MinutesBefore: now.Add(-keepMinutes), HoursBefore: now.Add(-keepHours)})
	err4 := q.DeleteOldAlerts(ctx, now.Add(-keepEnded))
	_, err5 := q.DeleteOldPageViews(ctx, now.AddDate(-keepDays, 0, 0))
	return errors.Join(q.RollUpServerSamples(ctx, since), q.RollUpProjectSamples(ctx, since), q.RollUpSiteSamples(ctx, since), err, err2, err3, err4, err5)
}

// disk and service are how the database keeps them.
type disk struct {
	Path      string `json:"path"`
	Size      uint64 `json:"size"`
	Used      uint64 `json:"used"`
	Files     uint64 `json:"files,omitempty"`
	FilesUsed uint64 `json:"files_used,omitempty"`
}

type service struct {
	Service nodev1.ServerService `json:"service"`
	Running bool                 `json:"running"`
}

// Record keeps what a server measured. It is a nodes.MetricsFunc.
func (s *Service) Record(ctx context.Context, node uuid.UUID, r *agentv1.MetricsReport) error {
	now := s.cfg.Now()
	zone, err := s.cfg.Zone(ctx, s.store.Queries())
	if err != nil {
		return fmt.Errorf("read the host's time zone: %w", err)
	}
	for _, m := range r.GetSamples()[:min(len(r.GetSamples()), maxSamples)] {
		at, seconds := m.GetAt().AsTime().Truncate(time.Minute), int32(m.GetMeasured().AsDuration().Seconds()+0.5)
		if at.Before(now.Add(-late)) || at.After(now.Add(early)) || seconds <= 0 || seconds > 3600 || m.GetServer() == nil {
			s.log.WarnContext(ctx, "left out numbers of a server: is its clock right?", "node", node, "at", at, "seconds", seconds)
			continue
		}
		if err := s.store.Tx(ctx, func(q *db.Queries) error { return insert(ctx, q, node, at, seconds, dayOf(at.In(zone)), m) }); err != nil {
			return err
		}
	}
	return s.recordChecks(ctx, node, r.GetSiteChecks())
}

// insert keeps a sample. day is the host's day in which it was measured.
func insert(ctx context.Context, q *db.Queries, node uuid.UUID, at time.Time, seconds int32, day time.Time, m *agentv1.MetricsSample) error {
	srv := m.GetServer()
	disks, services := []disk{}, []service{}
	for _, d := range srv.GetDisks()[:min(len(srv.GetDisks()), maxDisks)] {
		if len(d.GetPath()) <= maxPath {
			// PostgreSQL keeps no zero bytes in JSON.
			disks = append(disks, disk{strings.ReplaceAll(d.GetPath(), "\x00", "?"), d.GetSizeBytes(), d.GetUsedBytes(), d.GetFiles(), d.GetFilesUsed()})
		}
	}
	for _, v := range srv.GetServices()[:min(len(srv.GetServices()), maxServices)] {
		services = append(services, service{v.GetService(), v.GetRunning()})
	}
	disksJSON, err := json.Marshal(disks)
	if err != nil {
		return err
	}
	servicesJSON, err := json.Marshal(services)
	if err != nil {
		return err
	}
	if err := q.InsertServerSample(ctx, db.InsertServerSampleParams{
		NodeID: node, At: at, Seconds: seconds,
		Cpu: fraction(srv.GetCpu()), CpuWaiting: fraction(srv.GetCpuWaiting()), CpuStolen: fraction(srv.GetCpuStolen()), Load: positive(srv.GetLoad()),
		MemoryUsed: amount(srv.GetMemoryUsed()), MemoryTotal: amount(srv.GetMemoryTotal()),
		SwapUsed: amount(srv.GetSwapUsed()), SwapTotal: amount(srv.GetSwapTotal()),
		DiskRead: amount(srv.GetDiskReadBytes()), DiskWritten: amount(srv.GetDiskWrittenBytes()),
		NetworkReceived: amount(srv.GetNetworkReceivedBytes()), NetworkSent: amount(srv.GetNetworkSentBytes()),
		MemoryKills: count(srv.GetMemoryKills()), Disks: disksJSON, Services: servicesJSON,
	}); err != nil {
		return err
	}
	p := db.InsertProjectSamplesParams{NodeID: node, At: at, Seconds: seconds}
	for _, a := range m.GetProjects()[:min(len(m.GetProjects()), maxProjects)] {
		id, err := uuid.Parse(a.GetAccountId())
		if err != nil {
			continue
		}
		p.AccountIds = append(p.AccountIds, id)
		p.Cpu = append(p.Cpu, max(a.GetCpu().AsDuration().Milliseconds(), 0))
		p.Memory = append(p.Memory, amount(a.GetMemoryBytes()))
		p.Processes = append(p.Processes, count(a.GetProcesses()))
		p.DiskRead = append(p.DiskRead, amount(a.GetDiskReadBytes()))
		p.DiskWritten = append(p.DiskWritten, amount(a.GetDiskWrittenBytes()))
		p.Slowed = append(p.Slowed, max(a.GetSlowed().AsDuration().Milliseconds(), 0))
		p.ProgramsEnded = append(p.ProgramsEnded, count(a.GetProgramsEnded()))
		p.ProgramsRefused = append(p.ProgramsRefused, count(a.GetProgramsRefused()))
		p.VisitorsRefused = append(p.VisitorsRefused, requests(uint64(a.GetVisitorsRefused())))
		p.ConnectionsFull = append(p.ConnectionsFull, max(a.GetConnectionsFull().AsDuration().Milliseconds(), 0))
		p.ConnectionsRefused = append(p.ConnectionsRefused, requests(uint64(a.GetConnectionsRefused())))
		p.NetworkSent = append(p.NetworkSent, amount(a.GetNetworkSentBytes()))
		p.RecipientsRefused = append(p.RecipientsRefused, requests(uint64(a.GetRecipientsRefused())))
		used, d := int64(-1), a.GetDisk() // -1 is not measured
		if d != nil {
			used = amount(d.GetUsedBytes())
		}
		p.DiskUsed = append(p.DiskUsed, used)
		p.DiskLimit = append(p.DiskLimit, amount(d.GetLimitBytes()))
		p.Files = append(p.Files, amount(d.GetFiles()))
		p.FilesLimit = append(p.FilesLimit, amount(d.GetFilesLimit()))
	}
	if len(p.AccountIds) > 0 {
		if err := q.InsertProjectSamples(ctx, p); err != nil {
			return err
		}
	}
	return insertSites(ctx, q, node, at, seconds, day, m.GetSites())
}

func insertSites(ctx context.Context, q *db.Queries, node uuid.UUID, at time.Time, seconds int32, day time.Time, sites []*agentv1.SiteSample) error {
	p := db.InsertSiteSamplesParams{NodeID: node, At: at, Seconds: seconds, Day: day}
	var led []uuid.UUID
	times := [...]*[]int64{&p.Time1, &p.Time2, &p.Time3, &p.Time4, &p.Time5, &p.Time6, &p.Time7, &p.Time8}
	for _, s := range sites[:min(len(sites), maxSites)] {
		id, err := uuid.Parse(s.GetSiteId())
		if err != nil || len(s.GetTimes()) != len(times) {
			continue
		}
		p.SiteIds = append(p.SiteIds, id)
		p.Answered = append(p.Answered, requests(s.GetAnswered()))
		p.Redirected = append(p.Redirected, requests(s.GetRedirected()))
		p.Refused = append(p.Refused, requests(s.GetRefused()))
		p.Failed = append(p.Failed, requests(s.GetFailed()))
		p.Sent = append(p.Sent, amount(s.GetSentBytes()))
		p.Kept = append(p.Kept, requests(s.GetKept()))
		p.Views = append(p.Views, requests(s.GetViews()))
		if s.GetLed() > 0 {
			led = append(led, id)
		}
		for i, t := range times {
			*t = append(*t, requests(s.GetTimes()[i]))
		}
	}
	if len(p.SiteIds) == 0 {
		return nil
	}
	if len(led) > 0 {
		if err := q.SetSitesLed(ctx, db.SetSitesLedParams{At: at, SiteIds: led, NodeID: node}); err != nil {
			return err
		}
	}
	return q.InsertSiteSamples(ctx, p)
}

// maxAmount is far more than any server does, and leaves room for sums.
const maxAmount = 1 << 53

func amount(n uint64) int64 { return int64(min(n, maxAmount)) } //nolint:gosec // capped

// requests is a number of them in a minute.
func requests(n uint64) int64 { return int64(min(n, 1<<36)) } //nolint:gosec // capped

func count(n uint32) int32 { return int32(min(n, 1<<24)) } //nolint:gosec // capped

func positive(f float64) float32 {
	if math.IsNaN(f) || f < 0 {
		return 0
	}
	return float32(min(f, 1e9))
}

func fraction(f float64) float32 { return min(positive(f), 1) }

// span is how a time range is shown.
type span struct {
	length, step time.Duration
	// minutes is which rows it is made of: those of a minute, or of an hour.
	minutes int16
}

var spans = map[monitorv1.TimeRange]span{
	monitorv1.TimeRange_TIME_RANGE_HOUR:    {time.Hour, time.Minute, 1},
	monitorv1.TimeRange_TIME_RANGE_DAY:     {24 * time.Hour, 5 * time.Minute, 1},
	monitorv1.TimeRange_TIME_RANGE_WEEK:    {7 * 24 * time.Hour, time.Hour, 60},
	monitorv1.TimeRange_TIME_RANGE_QUARTER: {keepHours, 6 * time.Hour, 60},
}

// window returns the time that a range covers now. Its last step may not be
// over yet.
func (s *Service) window(r monitorv1.TimeRange) (sp span, from, until time.Time, err error) {
	if r == monitorv1.TimeRange_TIME_RANGE_UNSPECIFIED {
		r = monitorv1.TimeRange_TIME_RANGE_HOUR
	}
	sp, ok := spans[r]
	if !ok {
		return sp, from, until, connect.NewError(connect.CodeInvalidArgument, "this range is not known")
	}
	// Steps are counted from 1970, as the queries do.
	until = s.cfg.Now().Truncate(sp.step).Add(sp.step)
	return sp, until.Add(-sp.length), until, nil
}

func windowMessage(sp span, from, until time.Time) *monitorv1.Window {
	return &monitorv1.Window{From: timestamppb.New(from), Until: timestamppb.New(until), Step: durationpb.New(sp.step)}
}

// GetServerMetrics returns what a server did over some time.
func (s *Service) GetServerMetrics(ctx context.Context, req *monitorv1.GetServerMetricsRequest) (*monitorv1.GetServerMetricsResponse, error) {
	id, err := uuid.Parse(req.GetNodeId())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, "a server ID is required")
	}
	sp, from, until, err := s.window(req.GetRange())
	if err != nil {
		return nil, err
	}
	q := s.store.Queries()
	if _, err := q.GetNode(ctx, id); store.IsNotFound(err) {
		return nil, connect.NewError(connect.CodeNotFound, "no server has this ID")
	} else if err != nil {
		return nil, s.fail(ctx, "read the server", err)
	}
	rows, err := q.ServerPoints(ctx, db.ServerPointsParams{Step: sp.step.Seconds(), NodeID: id, Minutes: sp.minutes, Since: from, Until: until})
	if err != nil {
		return nil, s.fail(ctx, "read a server's numbers", err)
	}
	asked, err := q.ServerRequests(ctx, db.ServerRequestsParams{Step: sp.step.Seconds(), NodeID: id, Minutes: sp.minutes, Since: from, Until: until})
	if err != nil {
		return nil, s.fail(ctx, "read the requests to a server's sites", err)
	}
	visits := make(map[time.Time]db.ServerRequestsRow, len(asked))
	for _, r := range asked {
		visits[r.StepAt.UTC()] = r
	}
	out := &monitorv1.GetServerMetricsResponse{Window: windowMessage(sp, from, until)}
	for _, r := range rows {
		v := visits[r.StepAt.UTC()]
		p := &monitorv1.ServerPoint{
			At: timestamppb.New(r.StepAt), Cpu: r.Cpu, CpuWaiting: r.CpuWaiting, CpuStolen: r.CpuStolen, Load: r.Load,
			MemoryUsed: size(r.MemoryUsed), SwapUsed: size(r.SwapUsed), DiskRead: size(r.DiskRead), DiskWritten: size(r.DiskWritten),
			NetworkReceived: size(r.NetworkReceived), NetworkSent: size(r.NetworkSent), MemoryKills: uint32(max(r.MemoryKills, 0)), //nolint:gosec // not negative
			Requests: aMinute(v.Requests, r.Seconds), FailedRequests: aMinute(v.Failed, r.Seconds),
		}
		disks, err := decode[disk](r.Disks)
		if err != nil {
			return nil, s.fail(ctx, "read a server's disks", err)
		}
		for _, d := range disks {
			p.Disks = append(p.Disks, &monitorv1.DiskUse{Path: d.Path, Used: d.fullest()})
		}
		out.Points = append(out.Points, p)
	}
	last, err := q.LatestServerSample(ctx, db.LatestServerSampleParams{NodeID: id, Minutes: 1})
	if store.IsNotFound(err) {
		// Off for more than two days: the hours know longer.
		last, err = q.LatestServerSample(ctx, db.LatestServerSampleParams{NodeID: id, Minutes: 60})
	}
	switch {
	case store.IsNotFound(err):
		return out, nil
	case err != nil:
		return nil, s.fail(ctx, "read a server's last numbers", err)
	}
	if out.Latest, err = latest(last); err != nil {
		return nil, s.fail(ctx, "read a server's last numbers", err)
	}
	return out, nil
}

func latest(r db.ServerSample) (*monitorv1.ServerState, error) {
	out := &monitorv1.ServerState{
		At:         timestamppb.New(r.At.Add(time.Duration(r.Minutes) * time.Minute)),
		MemoryUsed: size(r.MemoryUsed), MemoryTotal: size(r.MemoryTotal), SwapUsed: size(r.SwapUsed), SwapTotal: size(r.SwapTotal),
	}
	disks, err := decode[disk](r.Disks)
	if err != nil {
		return nil, err
	}
	for _, d := range disks {
		out.Disks = append(out.Disks, &monitorv1.Disk{Path: d.Path, SizeBytes: d.Size, UsedBytes: d.Used, Files: d.Files, FilesUsed: d.FilesUsed})
	}
	services, err := decode[service](r.Services)
	if err != nil {
		return nil, err
	}
	for _, v := range services {
		out.Services = append(out.Services, &monitorv1.ServiceState{Service: v.Service, Running: v.Running})
	}
	return out, nil
}

// lastWord is how long what a server told of itself is worth showing: as long as its minutes are kept.
const lastWord = 48 * time.Hour

// ListServerLoads returns how busy and how full each server is now.
func (s *Service) ListServerLoads(ctx context.Context, _ *monitorv1.ListServerLoadsRequest) (*monitorv1.ListServerLoadsResponse, error) {
	q := s.store.Queries()
	nodes, err := q.ProjectsOfServers(ctx)
	if err != nil {
		return nil, s.fail(ctx, "list the servers", err)
	}
	samples, err := q.LatestServerSamples(ctx, s.cfg.Now().Add(-lastWord))
	if err != nil {
		return nil, s.fail(ctx, "read the servers' last numbers", err)
	}
	by := map[uuid.UUID]db.LatestServerSamplesRow{}
	for _, r := range samples {
		by[r.ServerSample.NodeID] = r
	}
	out := &monitorv1.ListServerLoadsResponse{}
	for _, n := range nodes {
		l := &monitorv1.ServerLoad{NodeId: n.ID.String(), Projects: uint32(max(n.Projects, 0)), Sites: uint32(max(n.Sites, 0))} //nolint:gosec // not negative
		if r, ok := by[n.ID]; ok {
			l.Cpu = r.Lately
			if l.State, err = latest(r.ServerSample); err != nil {
				return nil, s.fail(ctx, "read a server's last numbers", err)
			}
		}
		out.Servers = append(out.Servers, l)
	}
	return out, nil
}

// GetProjectMetrics returns what a project's programs used over some time.
func (s *Service) GetProjectMetrics(ctx context.Context, req *monitorv1.GetProjectMetricsRequest) (*monitorv1.GetProjectMetricsResponse, error) {
	id, err := uuid.Parse(req.GetAccountId())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, "the project ID is not valid")
	}
	sp, from, until, err := s.window(req.GetRange())
	if err != nil {
		return nil, err
	}
	q := s.store.Queries()
	if err := project(ctx, q, id); err != nil {
		return nil, s.fail(ctx, "read the project", err)
	}
	rows, err := q.ProjectPoints(ctx, db.ProjectPointsParams{Step: sp.step.Seconds(), AccountID: id, Minutes: sp.minutes, Since: from, Until: until})
	if err != nil {
		return nil, s.fail(ctx, "read a project's numbers", err)
	}
	out := &monitorv1.GetProjectMetricsResponse{Window: windowMessage(sp, from, until)}
	for _, r := range rows {
		p := &monitorv1.ProjectPoint{
			At: timestamppb.New(r.StepAt), Cpus: r.Cpus, MemoryBytes: size(r.Memory), Processes: uint32(max(r.Processes, 0)), //nolint:gosec // not negative
			DiskRead: size(r.DiskRead), DiskWritten: size(r.DiskWritten),
		}
		if r.DiskUsed >= 0 {
			p.DiskUsed = new(size(r.DiskUsed))
		}
		out.Points = append(out.Points, p)
	}
	return out, nil
}

// project returns an error if there is no such project.
func project(ctx context.Context, q *db.Queries, id uuid.UUID) error {
	a, err := q.GetHostingAccount(ctx, id)
	if store.IsNotFound(err) || err == nil && a.RemovedAt != nil {
		return connect.NewError(connect.CodeNotFound, "no project has this ID, or it is being removed")
	}
	return err
}

func decode[T any](b []byte) ([]T, error) {
	var out []T
	err := json.Unmarshal(b, &out)
	return out, err
}

// fullest is the larger share of a disk's space and of its files that is used.
func (d disk) fullest() float64 {
	share := func(n, of uint64) float64 {
		if of == 0 {
			return 0
		}
		return min(float64(n)/float64(of), 1)
	}
	return max(share(d.Used, d.Size), share(d.FilesUsed, d.Files))
}

func size(n int64) uint64 { return uint64(max(n, 0)) } //nolint:gosec // not negative

// fail logs an unexpected error and returns a plain one.
func (s *Service) fail(ctx context.Context, what string, err error) error {
	var ce *connect.Error
	if errors.As(err, &ce) {
		return ce
	}
	s.log.ErrorContext(ctx, what, "error", err)
	return connect.NewError(connect.CodeInternal, "internal error")
}
