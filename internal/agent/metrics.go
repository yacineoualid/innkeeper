// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"cmp"
	"context"
	"maps"
	"math"
	"slices"
	"strings"
	"sync"
	"time"

	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	nodev1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/node/v1"
	"github.com/yacineoualid/innkeeper/internal/agent/mailserver"
	"github.com/yacineoualid/innkeeper/internal/agent/mariadb"
	"github.com/yacineoualid/innkeeper/internal/agent/measure"
	"github.com/yacineoualid/innkeeper/internal/agent/postgres"
	"github.com/yacineoualid/innkeeper/internal/agent/powerdns"
	"github.com/yacineoualid/innkeeper/internal/agent/quota"
	"github.com/yacineoualid/innkeeper/internal/agent/spamfilter"
	"github.com/yacineoualid/innkeeper/internal/agent/webstack"
	"github.com/yacineoualid/innkeeper/internal/edge/edgeapi"
	"github.com/yacineoualid/innkeeper/internal/hosting/account"
	"github.com/yacineoualid/innkeeper/internal/hosting/site"
)

const (
	// maxSamples is how many minutes are kept while the control plane is
	// away.
	maxSamples = 60
	// maxReport is how many of them go into one message.
	maxReport = 10
	// maxChecked is how many checks of sites are kept.
	maxChecked = 10_000
	// leastMeasured is the shortest time that is worth a sample: less, as
	// just after the agent started, says little about a minute.
	leastMeasured = 10 * time.Second
)

// metrics measures the node once a minute and keeps the samples until the
// stream takes them (ADR-0029, decision 2).
type metrics struct {
	now     func() time.Time
	measure func(now time.Time, uids []uint32) (measure.Sample, bool)
	// services says which of the node's services run.
	services func(ctx context.Context) []*agentv1.ServiceSample
	// traffic returns what the edge counted since it started, and counted is
	// what it said last.
	traffic func(ctx context.Context) (edgeapi.TrafficReport, error)
	counted *edgeapi.TrafficReport
	objects func(kind string) []*agentv1.DesiredObject
	// sites asks the sites whether they answer.
	sites *siteChecks
	// disk returns what the projects have on the disk, by their user IDs; nil
	// where that is not counted.
	disk func() map[uint32]quota.Use
	// sentBy returns what each project has sent to other machines, by its user
	// ID, and sentLast is what it said last. nil where that is not counted.
	sentBy   func(ctx context.Context) (map[uint32]uint64, error)
	sentLast map[uint32]uint64
	// full returns the projects whose connections to a database server were all in
	// use since the last call, by name; nil where that is not looked at.
	full func() map[string]fullShare
	// waited returns how many recipients of each project had to wait since the last
	// call, by name; nil where nobody sends mail.
	waited func() map[string]uint64

	mu      sync.Mutex
	unsent  []*agentv1.MetricsSample
	checked []*agentv1.SiteCheck
	// ready tells the stream that samples wait.
	ready chan struct{}
}

func newMetrics(objects func(kind string) []*agentv1.DesiredObject) *metrics {
	return &metrics{
		now: time.Now, measure: measure.New().Measure, objects: objects, ready: make(chan struct{}, 1),
		services: func(ctx context.Context) []*agentv1.ServiceSample { return runningServices(ctx, output) },
		traffic:  edgeapi.NewClient(edgeapi.DefaultSocket).Traffic, sites: newSiteChecks(objects),
	}
}

// run measures at the end of each minute of the clock.
func (m *metrics) run(ctx context.Context) {
	m.measure(m.now(), m.uids(nil))
	m.requests(ctx)
	m.sentSince(ctx)
	var wg sync.WaitGroup
	defer wg.Wait()
	for {
		now := m.now()
		if sleep(ctx, now.Truncate(time.Minute).Add(time.Minute).Sub(now)); ctx.Err() != nil {
			return
		}
		sites := m.take(ctx)
		// Slow sites must not hold up the next minute.
		wg.Go(func() { m.check(ctx, failing(sites)) })
	}
}

// check asks the sites whose turn it is, and keeps what came of it.
func (m *metrics) check(ctx context.Context, failing map[string]bool) {
	checked := m.sites.check(ctx, m.now(), failing)
	if len(checked) == 0 {
		return
	}
	m.mu.Lock()
	m.checked = append(m.checked, checked...)
	m.checked = m.checked[max(0, len(m.checked)-maxChecked):]
	m.mu.Unlock()
	m.wake()
}

// measured is a project that is measured.
type measured struct{ id, name string }

// uids returns the user IDs of the node's projects, and notes who they are.
func (m *metrics) uids(who map[uint32]measured) []uint32 {
	var out []uint32
	for _, o := range m.objects(account.Kind) {
		if uid := o.GetAccount().GetUid(); !o.GetDeleted() && uid != 0 {
			out = append(out, uid)
			if who != nil {
				who[uid] = measured{o.GetId(), o.GetAccount().GetName()}
			}
		}
	}
	return out
}

// sentSince returns what each project sent since the last call.
func (m *metrics) sentSince(ctx context.Context) map[uint32]uint64 {
	if m.sentBy == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	now, err := m.sentBy(ctx)
	if err != nil {
		return nil // the next call has it
	}
	last := m.sentLast
	if m.sentLast = now; m.sentLast == nil {
		m.sentLast = map[uint32]uint64{}
	}
	if last == nil {
		return nil // it may have counted for long
	}
	out := map[uint32]uint64{}
	for uid, n := range now {
		if n < last[uid] {
			last[uid] = 0 // the rules were loaded again
		}
		out[uid] = n - last[uid]
	}
	return out
}

// take measures the minute that just ended, and returns its requests to sites.
func (m *metrics) take(ctx context.Context) []*agentv1.SiteSample {
	now := m.now()
	who := map[uint32]measured{}
	s, ok := m.measure(now, m.uids(who))
	sites, busy := m.requests(ctx)
	sent := m.sentSince(ctx)
	var full map[string]fullShare
	if m.full != nil {
		full = m.full()
	}
	var waited map[string]uint64
	if m.waited != nil {
		waited = m.waited()
	}
	if !ok || s.Took < leastMeasured {
		return sites
	}
	out := &agentv1.MetricsSample{
		At: timestamppb.New(now.Add(-time.Second).Truncate(time.Minute)), Measured: durationpb.New(s.Took),
		Server: serverSample(s.Server), Sites: sites,
	}
	out.Server.Services = m.services(ctx)
	disk := map[uint32]quota.Use{}
	if m.disk != nil {
		disk = m.disk()
	}
	for _, uid := range slices.Sorted(maps.Keys(who)) {
		// Files take space also when nothing of the project runs.
		p, runs := s.Projects[uid]
		use, counted := disk[uid]
		name := who[uid].name
		if !runs && !counted && waited[name] == 0 {
			continue
		}
		ps := &agentv1.ProjectSample{
			AccountId: who[uid].id, Slowed: durationpb.New(p.Slowed), ProgramsEnded: upTo32(p.Ended), ProgramsRefused: upTo32(p.Refused),
			VisitorsRefused: upTo32(busy[name]), ConnectionsFull: durationpb.New(min(full[name].last, s.Took)), ConnectionsRefused: upTo32(full[name].refused), NetworkSentBytes: sent[uid], RecipientsRefused: upTo32(waited[name]),
			Cpu: durationpb.New(p.CPU), MemoryBytes: p.Memory, Processes: upTo32(p.Processes),
			DiskReadBytes: p.DiskRead, DiskWrittenBytes: p.DiskWritten,
		}
		if counted {
			ps.Disk = &agentv1.DiskUse{UsedBytes: use.Bytes, LimitBytes: use.BytesLimit, Files: use.Files, FilesLimit: use.FilesLimit}
		}
		out.Projects = append(out.Projects, ps)
	}
	m.mu.Lock()
	m.unsent = append(m.unsent, out)
	m.unsent = m.unsent[max(0, len(m.unsent)-maxSamples):]
	m.mu.Unlock()
	m.wake()
	return sites
}

// requests returns what the edge answered to the visitors of each site since the
// last call, and how many of each project's found it busy. If the edge does not
// say, the next call has it.
func (m *metrics) requests(ctx context.Context) ([]*agentv1.SiteSample, map[string]uint64) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	now, err := m.traffic(ctx)
	if err != nil {
		return nil, nil
	}
	last := m.counted
	m.counted = &now
	if last == nil {
		return nil, nil // it may have counted for long
	}
	if last.Started != now.Started {
		last = &edgeapi.TrafficReport{}
	}
	sum := map[string]edgeapi.Traffic{}
	for _, o := range m.objects(site.Kind) {
		if o.GetDeleted() {
			continue
		}
		for _, d := range o.GetSite().GetDomains() {
			if t, ok := now.Hosts[d.GetName()]; ok {
				sum[o.GetId()] = sum[o.GetId()].Add(t.Since(last.Hosts[d.GetName()]))
			}
		}
	}
	var out []*agentv1.SiteSample
	for _, id := range slices.Sorted(maps.Keys(sum)) {
		if t := sum[id]; t.Requests() > 0 {
			out = append(out, &agentv1.SiteSample{
				SiteId: id, Answered: t.Answers[edgeapi.AnswerOK], Redirected: t.Answers[edgeapi.AnswerElsewhere],
				Refused: t.Answers[edgeapi.AnswerRefused], Failed: t.Answers[edgeapi.AnswerFailed], SentBytes: t.Bytes, Times: t.Times[:], Kept: t.Kept, Led: t.Led, Views: t.Views,
			})
		}
	}
	busy := map[string]uint64{}
	for name, n := range now.Busy {
		if n < last.Busy[name] {
			busy[name] = n // its project had left the edge, and came back
		} else {
			busy[name] = n - last.Busy[name]
		}
	}
	return out, busy
}

func (m *metrics) wake() {
	select {
	case m.ready <- struct{}{}:
	default:
	}
}

// report returns the oldest samples that were not sent, or nil. sent forgets
// them.
func (m *metrics) report() *agentv1.MetricsReport {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.unsent) == 0 && len(m.checked) == 0 {
		return nil
	}
	return &agentv1.MetricsReport{
		Samples: slices.Clone(m.unsent[:min(len(m.unsent), maxReport)]), SiteChecks: slices.Clone(m.checked),
	}
}

func (m *metrics) sent(r *agentv1.MetricsReport) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.unsent = slices.DeleteFunc(m.unsent, func(s *agentv1.MetricsSample) bool { return slices.Contains(r.GetSamples(), s) })
	// They are in the order in which they came.
	n := 0
	for n < len(m.checked) && n < len(r.GetSiteChecks()) && m.checked[n] == r.GetSiteChecks()[n] {
		n++
	}
	m.checked = slices.Delete(m.checked, 0, n)
}

func serverSample(s measure.Server) *agentv1.ServerSample {
	out := &agentv1.ServerSample{
		Cpu: s.CPU, CpuWaiting: s.Waiting, CpuStolen: s.Stolen, Load: s.Load,
		MemoryUsed: s.MemoryUsed, MemoryTotal: s.MemoryAll, SwapUsed: s.SwapUsed, SwapTotal: s.SwapAll,
		DiskReadBytes: s.DiskRead, DiskWrittenBytes: s.DiskWritten,
		NetworkReceivedBytes: s.Received, NetworkSentBytes: s.Sent, MemoryKills: upTo32(s.MemoryKills),
	}
	for _, d := range s.Disks {
		out.Disks = append(out.Disks, &agentv1.DiskSpace{
			Path: strings.ToValidUTF8(d.Path, "?"), SizeBytes: d.Size, UsedBytes: d.Used, Files: d.Files, FilesUsed: d.FilesUsed,
		})
	}
	return out
}

func upTo32(n uint64) uint32 { return uint32(min(n, math.MaxUint32)) } //nolint:gosec // capped

// neededServices are the services that the projects need, by the names of their
// units on the systems that Innkeeper runs on.
func neededServices() map[string]nodev1.ServerService {
	units := map[string]nodev1.ServerService{
		"innkeeper-edge.service": nodev1.ServerService_SERVER_SERVICE_EDGE,
		filterSocket:             nodev1.ServerService_SERVER_SERVICE_ATTACK_FILTER,
		mariadb.Service:          nodev1.ServerService_SERVER_SERVICE_MARIADB,
		powerdns.Service:         nodev1.ServerService_SERVER_SERVICE_NAME_SERVER,

		mailserver.DovecotService: nodev1.ServerService_SERVER_SERVICE_MAILBOXES,
	}
	for _, u := range mailserver.PostfixServices() {
		units[u] = nodev1.ServerService_SERVER_SERVICE_MAIL_SERVER
	}
	for _, u := range spamfilter.Services() {
		units[u] = nodev1.ServerService_SERVER_SERVICE_SPAM_FILTER
	}
	for _, u := range webstack.Services() {
		units[u] = nodev1.ServerService_SERVER_SERVICE_WEB_SERVER
	}
	for _, u := range postgres.Services() {
		units[u] = nodev1.ServerService_SERVER_SERVICE_POSTGRESQL
	}
	return units
}

// runningServices says which of the services that the node has run. One that
// was turned off by hand, or is not there, is left out.
func runningServices(ctx context.Context, output func(ctx context.Context, name string, args ...string) (string, error)) []*agentv1.ServiceSample {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	units := neededServices()
	args := append([]string{"show", "--property=Id,LoadState,UnitFileState,ActiveState,SubState", "--"}, slices.Sorted(maps.Keys(units))...)
	out, err := output(ctx, "systemctl", args...)
	if err != nil {
		return nil
	}
	var list []*agentv1.ServiceSample
	for block := range strings.SplitSeq(strings.TrimSpace(out), "\n\n") {
		p := map[string]string{}
		for l := range strings.Lines(block) {
			k, v, _ := strings.Cut(strings.TrimSpace(l), "=")
			p[k] = v
		}
		kind, ok := units[p["Id"]]
		if !ok || p["LoadState"] != "loaded" || p["ActiveState"] != "active" && (p["UnitFileState"] == "disabled" || p["UnitFileState"] == "masked") {
			continue
		}
		// One that starts, as after its settings changed, is as good as
		// running, but not one that systemd starts again and again.
		running := slices.Contains([]string{"active", "reloading", "activating"}, p["ActiveState"]) && p["SubState"] != "auto-restart"
		list = append(list, &agentv1.ServiceSample{Service: kind, Running: running})
	}
	slices.SortFunc(list, func(a, b *agentv1.ServiceSample) int { return cmp.Compare(a.GetService(), b.GetService()) })
	return list
}
