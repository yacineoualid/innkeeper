// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"time"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/agent/podman"
	"github.com/yacineoualid/innkeeper/internal/hosting/container"
)

const (
	// containerLook is how often the services' states are looked at, and how
	// often one that has not passed its health check yet is checked.
	containerLook = 3 * time.Second
	// checksAtOnce bounds an account's health checks that run at the same
	// time: each starts Podman, in the service's own control group. Another
	// account's do not count, as slow ones would hold up everybody's.
	checksAtOnce = 2
)

// serviceCheck is a service's health check and how it goes. As in Compose, a
// service that fails it is shown as such, and is not restarted.
type serviceCheck struct {
	health podman.Health
	// run is the start of the service that the rest is about.
	run   string
	since time.Time
	next  time.Time
	busy  bool
	// passed is whether it passed once since the service started, failures
	// how often it failed in a row, and why the problem shown.
	passed   bool
	failures uint32
	why      string
}

// setCheck gives a service its health check, or none.
func (c *containerApps) setCheck(unit string, h *podman.Health) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if h == nil {
		delete(c.checks, unit)
		return
	}
	if c.checks == nil {
		c.checks = map[string]*serviceCheck{}
	}
	if old := c.checks[unit]; old != nil {
		old.health = *h
		return
	}
	c.checks[unit] = &serviceCheck{health: *h}
}

// forget drops what is known of a unit that is removed.
func (c *containerApps) forget(unit string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.checks, unit)
	delete(c.started, unit)
	delete(c.portNotes, unit)
}

// health says how the checks of a service's present run go: whether one
// passed, and the problem to show. A service without a check always passes.
func (c *containerApps) health(unit, run string) (passed bool, why string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	k := c.checks[unit]
	if k == nil {
		return true, ""
	}
	if k.run != run {
		return false, ""
	}
	return k.passed, k.why
}

// background looks at the services' states, and checks their health.
func (c *containerApps) background(ctx context.Context) {
	c.mu.Lock()
	c.bg = ctx
	c.mu.Unlock()
	if !c.isRoot() || !c.units.Running() {
		return
	}
	// Apart, as giving a port back takes a while.
	go func() {
		t := time.NewTicker(healthInterval)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				c.checkPorts(ctx)
			}
		}
	}()
	t := time.NewTicker(containerLook)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			c.look(ctx)
		}
	}
}

// look has every app whose services' states changed applied again, so that
// its status shows it, and starts the health checks that are due.
func (c *containerApps) look(ctx context.Context) {
	live := liveContainerApps(c.objects)
	var units []string
	for _, spec := range live {
		units = append(units, serviceUnits(spec)...)
	}
	if len(units) == 0 {
		return
	}
	states, err := c.units.States(ctx, units)
	if err != nil {
		c.log.Warn("cannot read the states of containers' services", "error", err)
		return
	}
	for id, spec := range live {
		var names []string
		for _, s := range spec.GetServices() {
			unit := serviceUnit(spec, s.GetName())
			names = append(names, unit)
			if st := states[unit]; st.Active == "active" && !spec.GetStopped() {
				c.checkDue(ctx, id, spec, s.GetName(), st)
			}
		}
		if c.saw(id, statesOf(names, states)) {
			c.news(ctx, id, spec)
		}
	}
}

// news has an app whose services changed applied again, and visitors see what
// it answers now.
func (c *containerApps) news(ctx context.Context, id string, spec *agentv1.ContainerAppSpec) {
	if c.requeue != nil {
		c.requeue(container.Kind, id)
	}
	if c.pages != nil {
		c.pages(ctx, spec.GetAccount())
	}
}

// statesOf writes units' states as one text, to compare.
func statesOf(units []string, states map[string]unitState) string {
	var b strings.Builder
	for _, u := range units {
		st := states[u]
		b.WriteString(st.Active + "/" + st.Sub + "/" + st.Run + " ")
	}
	return b.String()
}

// saw records the states of an app's services, and reports whether they
// differ from those that its status shows. An app without a status yet has
// one soon.
func (c *containerApps) saw(id, states string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.seen == nil {
		c.seen = map[string]string{}
	}
	old, ok := c.seen[id]
	c.seen[id] = states
	return ok && old != states
}

// checkDue starts a service's health check if it is time for one.
func (c *containerApps) checkDue(ctx context.Context, id string, spec *agentv1.ContainerAppSpec, service string, st unitState) {
	unit, now := serviceUnit(spec, service), c.now()
	c.mu.Lock()
	k := c.checks[unit]
	if k == nil {
		c.mu.Unlock()
		return
	}
	if k.run != st.Run {
		busy := k.busy // a check of the last run ends by itself
		*k = serviceCheck{health: k.health, run: st.Run, since: now, busy: busy}
	}
	acct := spec.GetAccount()
	if k.busy || now.Before(k.next) || c.checking[acct] >= checksAtOnce {
		c.mu.Unlock()
		return
	}
	k.busy = true
	if c.checking == nil {
		c.checking = map[string]int{}
	}
	c.checking[acct]++
	health, run := k.health, k.run
	c.mu.Unlock()
	c.checksGoing.Go(func() {
		defer func() {
			c.mu.Lock()
			defer c.mu.Unlock()
			if c.checking[acct]--; c.checking[acct] == 0 {
				delete(c.checking, acct)
			}
		}()
		err := c.check(ctx, spec.GetAccount(), spec.GetUid(), st.Cgroup, podman.ContainerName(spec.GetName(), service), health)
		if ctx.Err() != nil {
			return
		}
		if c.checked(unit, run, err) {
			c.news(ctx, id, spec)
		}
	})
}

// checked records how a check went, and reports whether what the app's
// status shows changed.
func (c *containerApps) checked(unit, run string, err error) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	k := c.checks[unit]
	if k == nil {
		return false
	}
	k.busy = false
	if k.run != run {
		return false // it started again meanwhile
	}
	now := c.now()
	passed, why := k.passed, k.why
	interval := time.Duration(k.health.Interval) * time.Second
	switch {
	case err == nil:
		k.passed, k.failures, k.why = true, 0, ""
	case !k.passed && now.Sub(k.since) < max(interval, time.Duration(k.health.StartPeriod)*time.Second):
		// It may still be starting: Compose would not look before the first
		// interval is over. The panel shows sooner when it is ready.
		interval = min(interval, containerLook)
	default:
		k.failures++
		if k.failures >= k.health.Retries {
			k.why = err.Error()
		}
	}
	k.next = now.Add(interval)
	return passed != k.passed || why != k.why
}

// checkPorts looks at who listens on the services' ports. One that does not
// listen on its own may have lost it to another account's process, and gets
// it back, as a web app does.
func (c *containerApps) checkPorts(ctx context.Context) {
	type owner struct{ id, unit string }
	live := liveContainerApps(c.objects)
	owners, all := map[string]owner{}, map[string]portApp{}
	var units []string
	for id, spec := range live {
		if spec.GetStopped() {
			continue
		}
		for _, s := range spec.GetServices() {
			unit := serviceUnit(spec, s.GetName())
			for _, p := range s.GetPorts() {
				key := id + " " + strconv.FormatUint(uint64(p.GetPort()), 10)
				owners[key] = owner{id, unit}
				all[key] = portApp{port: p.GetPort(), uid: spec.GetUid(), unit: unit, noBlock: true}
				units = append(units, unit)
			}
		}
	}
	states, err := c.units.States(ctx, slices.Compact(slices.Sorted(slices.Values(units))))
	if err != nil {
		c.log.Warn("cannot read the states of containers' services", "error", err)
		return
	}
	notes, lost := map[string]string{}, map[string]portApp{}
	for key, app := range all {
		own, others, problem := c.ports.look(app)
		st := states[app.unit]
		switch {
		case problem != "":
			notes[app.unit] = problem
		// Without it while it runs, or as it cannot start; one that still
		// waits for another service has not asked for it yet.
		case others, !own && (st.Active == "active" || st.Active == "failed" || st.Sub == "auto-restart"):
			lost[key] = app
		}
	}
	if len(lost) > 0 {
		freed := c.ports.take(ctx, lost, func(key string) bool {
			spec := liveContainerApps(c.objects)[owners[key].id]
			return spec != nil && !spec.GetStopped()
		}, func(key string) { c.markStarted([]string{owners[key].unit}) })
		for key, msg := range freed {
			notes[owners[key].unit] = msg
		}
	}
	c.mu.Lock()
	changed := map[string]bool{}
	for _, o := range owners {
		if c.portNotes[o.unit] != notes[o.unit] {
			changed[o.id] = true
		}
	}
	c.portNotes = notes
	c.mu.Unlock()
	for id := range changed {
		if c.requeue != nil {
			c.requeue(container.Kind, id)
		}
	}
}
