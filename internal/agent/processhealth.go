// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/hosting/process"
	"github.com/yacineoualid/innkeeper/internal/hosting/site"
)

const (
	// healthInterval is how often the processes are checked (ADR-0025,
	// decision 7), and healthTimeout how long one web app's check may take.
	healthInterval = 30 * time.Second
	healthTimeout  = 5 * time.Second
	// healthFailures is how many checks fail in a row before a web app
	// shows Degraded and is restarted.
	healthFailures = 3
	// runtimeCheck is how often the agent looks at whether a Node.js line
	// is due for a check, and runtimeInterval how often each is checked
	// for a new release (ADR-0025, decision 5).
	runtimeCheck    = time.Hour
	runtimeInterval = 24 * time.Hour
)

// background checks the processes every healthInterval.
func (p *processes) background(ctx context.Context) {
	if !p.isRoot() || !p.units.Running() {
		return
	}
	t := time.NewTicker(healthInterval)
	defer t.Stop()
	updates := time.NewTicker(runtimeCheck)
	defer updates.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			p.checkAll(ctx)
		case <-updates.C:
			p.updateRuntimes(ctx)
		}
	}
}

// updateRuntimes moves each Node.js line that processes use to its newest
// release, once a day, and restarts the web apps and workers on a line that
// moved; a scheduled job's next run uses it. The release they ran stays
// until the line moves again.
func (p *processes) updateRuntimes(ctx context.Context) {
	byLine := map[string][]*agentv1.ProcessSpec{}
	for _, spec := range p.live() {
		if line, ok := strings.CutPrefix(spec.GetRuntime(), "node-"); ok && !spec.GetStopped() {
			byLine[line] = append(byLine[line], spec)
		}
	}
	for line, specs := range byLine {
		p.mu.Lock()
		due := p.now().Sub(p.checked[line]) >= runtimeInterval
		if due {
			if p.checked == nil {
				p.checked = map[string]time.Time{}
			}
			p.checked[line] = p.now()
		}
		p.mu.Unlock()
		if !due {
			continue
		}
		moved, err := p.runtimes.UpdateNode(ctx, line)
		if err != nil {
			p.log.Warn("cannot check Node.js for a new release", "line", line, "error", err)
			continue
		}
		if !moved {
			continue
		}
		p.log.Info("Node.js moved to its newest release; restarting its processes", "line", line, "processes", len(specs))
		for _, spec := range specs {
			if spec.GetKind() == process.KindScheduled {
				continue
			}
			if err := p.units.Systemctl(ctx, "restart", processUnit(spec)); err != nil {
				p.log.Error("cannot restart a process on the new Node.js", "process", processUnit(spec), "error", err)
			}
			p.emptyPages(ctx, spec.GetAccount())
		}
	}
}

// checkAll checks every process the agent runs. One whose unit changed
// state, or whose checks found something new, is applied again, so that its
// status shows it. A web app that does not listen on its port, whatever its
// state, may have lost it to another account's process, and gets it back;
// one that runs is asked for its health. The rule on the ports is loaded
// again if it went, as when nftables's own service empties the rule set.
func (p *processes) checkAll(ctx context.Context) {
	web := false
	noPort := map[string]*agentv1.ProcessSpec{}
	for id, spec := range p.live() {
		if spec.GetStopped() {
			continue
		}
		unit := processUnit(spec)
		if spec.GetKind() == process.KindScheduled {
			unit = processTimer(spec)
		}
		st, err := p.units.State(ctx, unit)
		if err != nil {
			p.log.Warn("cannot read a process's state", "process", unit, "error", err)
			continue
		}
		state := st.Active + "/" + st.Sub
		if spec.GetKind() == process.KindScheduled {
			state = st.Active // Sub changes with every run
		}
		changed := p.see(id, state)
		if spec.GetKind() == process.KindWeb {
			web = true
			own, others, problem := p.ports.look(webPort(spec))
			if !own || others {
				noPort[id] = spec
			}
			switch {
			case problem != "":
				changed = p.setHealth(id, health{reason: "PortTaken", message: problem}) || changed
			case st.Active == "active" && (own || !others): // another's process would answer for the app
				changed = p.checkWeb(ctx, id, spec) || changed
			}
		}
		if changed && p.requeue != nil {
			p.requeue(process.Kind, id)
		}
	}
	if len(noPort) > 0 {
		p.takePorts(ctx, noPort)
	}
	if (web || len(p.webApps()) > 0) && p.guardMade() && !p.guardLoaded(ctx) {
		p.log.Warn("the rule on the apps' ports was gone; loading it again")
		if err := p.units.Systemctl(ctx, "reload-or-restart", AppsFirewallUnit); err != nil {
			p.log.Error("cannot load the rule on the apps' ports", "error", err)
		}
	}
}

// see records a process's unit state and reports whether it changed since
// the last check; the first is not a change, as Apply reported it.
func (p *processes) see(id, state string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.seen == nil {
		p.seen = map[string]string{}
	}
	old, ok := p.seen[id]
	p.seen[id] = state
	return ok && old != state
}

// checkWeb checks a running web app's health and reports whether what its
// status should show changed.
func (p *processes) checkWeb(ctx context.Context, id string, spec *agentv1.ProcessSpec) bool {
	cctx, cancel := context.WithTimeout(ctx, healthTimeout)
	err := p.probe(cctx, spec.GetPort(), spec.GetHealthPath(), p.healthHost(spec))
	cancel()
	if err == nil {
		return p.setHealth(id, health{})
	}
	return p.failCheck(ctx, id, spec, err)
}

// healthHost is the host that a web app is asked for: a domain it answers
// for, as many frameworks refuse other hosts. It is the first domain of its
// App site, or of a site with a path route to it; without a site, "", its
// address.
func (p *processes) healthHost(spec *agentv1.ProcessSpec) string {
	var sites, routed []*agentv1.SiteSpec
	for _, o := range p.objects(site.Kind) {
		s := o.GetSite()
		switch {
		case s == nil || o.GetDeleted() || s.GetAccount() != spec.GetAccount():
		case s.GetAppPort() == spec.GetPort():
			sites = append(sites, s)
		case slices.ContainsFunc(s.GetPathRoutes(), func(r *agentv1.SitePathRoute) bool { return r.GetPort() == spec.GetPort() }):
			routed = append(routed, s)
		}
	}
	byName := func(a, b *agentv1.SiteSpec) int { return strings.Compare(a.GetName(), b.GetName()) }
	slices.SortFunc(sites, byName)
	slices.SortFunc(routed, byName)
	for _, s := range append(sites, routed...) {
		for _, d := range s.GetDomains() {
			if _, below := site.AllBelow(d.GetName()); !below && d.GetRedirectTo() == "" {
				return d.GetName()
			}
		}
	}
	return ""
}

// setHealth records a check's result; a passing check clears the count of
// failures. It reports whether the problem shown changed.
func (p *processes) setHealth(id string, h health) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.health == nil {
		p.health = map[string]*health{}
	}
	old := p.health[id]
	if old == nil {
		old = &health{}
	}
	changed := old.reason != h.reason || old.message != h.message
	p.health[id] = &h
	return changed
}

// failCheck counts a failed check; at healthFailures in a row, the app
// shows Degraded and is restarted. It reports whether the problem shown
// changed.
func (p *processes) failCheck(ctx context.Context, id string, spec *agentv1.ProcessSpec, cause error) bool {
	p.mu.Lock()
	if p.health == nil {
		p.health = map[string]*health{}
	}
	h := p.health[id]
	if h == nil {
		h = &health{}
		p.health[id] = h
	}
	h.failures++
	restart := h.failures >= healthFailures
	changed := false
	if restart {
		msg := fmt.Sprintf("its health check failed %d times in a row, so the agent restarted it: %v", healthFailures, cause)
		changed = h.reason != "HealthCheckFailing" || h.message != msg
		h.failures, h.reason, h.message = 0, "HealthCheckFailing", msg
	}
	p.mu.Unlock()
	if restart {
		p.log.Warn("restarting a web app that fails its health check", "app", processUnit(spec), "error", cause)
		if err := p.units.Systemctl(ctx, "restart", processUnit(spec)); err != nil {
			p.log.Error("cannot restart a web app", "app", processUnit(spec), "error", err)
		}
	}
	return changed
}

// guardMade reports whether there is a rule on the apps' ports: on a new server
// with many projects, the first web app may still wait for its turn.
func (p *processes) guardMade() bool {
	_, err := os.Stat(p.path(filepath.Join(unitDir, AppsFirewallUnit)))
	return err == nil
}

// guardLoaded reports whether the rule on the apps' ports is loaded.
func (p *processes) guardLoaded(ctx context.Context) bool {
	if p.guardCheck != nil {
		return p.guardCheck(ctx)
	}
	return run(ctx, nftProgram, "list", "table", "inet", appsTable) == nil
}

// healthClient asks web apps for their health path: straight to the app,
// whatever proxy the agent's environment names, and without following
// redirects, which count as an answer.
var healthClient = &http.Client{
	Transport: &http.Transport{Proxy: nil, DisableKeepAlives: true},
	CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

// probeApp checks a web app over loopback: its health path must answer
// with a status below 400, asked for host if it is not ""; without a path,
// its port must take connections.
func probeApp(ctx context.Context, port uint32, path, host string) error {
	addr := net.JoinHostPort("127.0.0.1", strconv.FormatUint(uint64(port), 10))
	if path == "" {
		var d net.Dialer
		c, err := d.DialContext(ctx, "tcp", addr)
		if err != nil {
			return fmt.Errorf("nothing answers on %s: the app must listen on the port in $PORT, at the address in $HOST", addr)
		}
		return c.Close()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+addr+path, nil)
	if err != nil {
		return err
	}
	req.Host = host // "" leaves the address
	req.Header.Set("User-Agent", "innkeeper-agent health check")
	resp, err := healthClient.Do(req)
	if err != nil {
		return fmt.Errorf("GET %s did not answer: %w", path, errors.Unwrap(err))
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode >= http.StatusBadRequest {
		return fmt.Errorf("GET %s answered %s", path, resp.Status)
	}
	return nil
}
