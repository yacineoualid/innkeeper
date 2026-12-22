// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/agent/podman"
	"github.com/yacineoualid/innkeeper/internal/agent/webstack"
	"github.com/yacineoualid/innkeeper/internal/hosting/container"
)

const (
	// podmanCheck is how often an app's images, networks and files are
	// looked at again without a change; its services' states are looked at
	// in the background.
	podmanCheck = 9 * time.Minute
	// pullTime is how long the download of one image may take.
	pullTime = time.Hour
	// pullRetry is how soon a failed download is tried again, and pullLimited
	// how soon after a registry said that there were too many.
	pullRetry   = 5 * time.Minute
	pullLimited = time.Hour
)

// containerApps runs projects' container apps with rootless Podman
// (ADR-0026): each service in a systemd unit of its own, as the project's
// user, in its slice. Package podman writes the units and what they need;
// this reconciler decides what runs. Images are downloaded in the
// background, and so are the health checks run (containerhealth.go).
type containerApps struct {
	root   string
	host   *podman.Host
	podman podman.Runner
	units  unitManager
	users  Users
	isRoot func() bool
	// guard makes and loads the rule on the apps' ports, which web apps
	// share.
	guard func(ctx context.Context) error
	// ports gives the services their ports back, as it does web apps.
	ports *portKeeper
	// check runs a health check.
	check func(ctx context.Context, account string, uid uint32, cgroup, name string, h podman.Health) error
	now   func() time.Time
	log   *slog.Logger

	objects func(kind string) []*agentv1.DesiredObject
	requeue func(kind, id string)

	mu sync.Mutex
	// bg is the context of what goes on in the background.
	bg context.Context //nolint:containedctx // set once, by background
	// pulls are the downloads that go on or failed, by account and image,
	// and downloads what ends an app's own, by object ID.
	pulls     map[string]*pull
	downloads map[string]*download
	// applied is when an app was last looked at as a whole.
	applied map[string]applied
	// checks are the services' health checks, by unit.
	checks map[string]*serviceCheck
	// started is when the agent last started a unit that systemd had stopped
	// trying, and seen the states of each app's units that its status shows.
	started map[string]time.Time
	seen    map[string]string
	// portNotes say what is wrong with the services' ports, by unit.
	portNotes map[string]string
}

type applied struct {
	generation int64
	at         time.Time
}

// pull is the download of an image.
type pull struct {
	running bool
	// generation is the app's that asked: a changed app may have a new
	// login, so it is tried at once.
	generation int64
	at         time.Time
	err        error
}

// download is what an app downloads at a time.
type download struct {
	cancel context.CancelFunc
	done   chan struct{}
}

// newContainerApps returns the reconciler for a real server.
func newContainerApps(guard func(context.Context) error, ports *portKeeper) *containerApps {
	return &containerApps{
		root:   "/",
		host:   newPodmanHost(),
		podman: podman.Systemd{},
		units:  systemctlUnits{root: "/"},
		users:  shadowUsers{root: "/"},
		isRoot: func() bool { return os.Geteuid() == 0 },
		guard:  guard,
		ports:  ports,
		check:  podman.Check,
		now:    time.Now,
		log:    slog.Default(),
	}
}

// newPodmanHost returns the installation of Podman on this server.
func newPodmanHost() *podman.Host {
	var o OSRelease
	if b, err := os.ReadFile("/etc/os-release"); err == nil {
		o = parseOSRelease(string(b))
	}
	return &podman.Host{
		Root:    "/",
		Ubuntu:  o.ID == "ubuntu" || slices.Contains(o.IDLike, "ubuntu") || slices.Contains(o.IDLike, "debian"),
		Install: webstack.ExecRunner{},
		SELinux: rhelSELinux("/"),
	}
}

func (c *containerApps) useDesired(objects func(kind string) []*agentv1.DesiredObject) {
	c.objects = objects
}

func (c *containerApps) useRequeue(requeue func(kind, id string)) { c.requeue = requeue }

// liveContainerApps returns the node's container apps that are not being
// removed, with valid specs, by object ID.
func liveContainerApps(objects func(kind string) []*agentv1.DesiredObject) map[string]*agentv1.ContainerAppSpec {
	out := map[string]*agentv1.ContainerAppSpec{}
	if objects == nil {
		return out
	}
	for _, o := range objects(container.Kind) {
		if spec := o.GetContainerApp(); !o.GetDeleted() && podman.CheckApp(spec, false) == nil {
			out[o.GetId()] = spec
		}
	}
	return out
}

func podmanAccount(spec *agentv1.ContainerAppSpec) podman.Account {
	return podman.Account{Name: spec.GetAccount(), UID: spec.GetUid(), IDBase: spec.GetIdBase(), IDCount: spec.GetIdCount()}
}

func serviceUnit(spec *agentv1.ContainerAppSpec, service string) string {
	return podman.ServiceUnit(spec.GetAccount(), spec.GetName(), service)
}

func (c *containerApps) Apply(ctx context.Context, obj *agentv1.DesiredObject) Result {
	spec := obj.GetContainerApp()
	if err := podman.CheckApp(spec, false); err != nil {
		return failed("BadSpec", err.Error())
	}
	switch {
	case !c.isRoot():
		return failed("NotRoot", "the agent must run as root to run containers")
	case !c.units.Running():
		return failed("NoSystemd", "containers run as systemd services, and systemd is not running on this server")
	}
	if u, err := c.users.UserByName(spec.GetAccount()); err != nil {
		return failed("SystemError", err.Error())
	} else if u == nil || u.UID != spec.GetUid() {
		return failed("AccountNotReady", "the account's Linux user is not on this server yet")
	}

	if spec.GetStopped() {
		return c.stop(ctx, obj.GetId(), spec)
	}

	var changed []string
	if c.due(obj) {
		var bad *Result
		if changed, bad = c.install(ctx, obj, spec); bad != nil {
			// What ran before may go on meanwhile.
			bad.Containers = c.report(ctx, spec)
			return *bad
		}
		c.done(obj)
	}
	if err := c.start(ctx, spec, changed); err != nil {
		return failed("StartFailed", err.Error())
	}
	return c.result(ctx, obj.GetId(), spec)
}

// due reports whether an app is to be looked at as a whole: when it changed,
// and now and then. Otherwise only its services' states are.
func (c *containerApps) due(obj *agentv1.DesiredObject) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	a, ok := c.applied[obj.GetId()]
	return !ok || a.generation != obj.GetGeneration() || c.now().Sub(a.at) >= podmanCheck
}

func (c *containerApps) done(obj *agentv1.DesiredObject) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.applied == nil {
		c.applied = map[string]applied{}
	}
	c.applied[obj.GetId()] = applied{obj.GetGeneration(), c.now()}
}

// install makes everything that the app's services need, and returns the
// units that changed. While an image is missing, what runs already goes on
// as it is.
func (c *containerApps) install(ctx context.Context, obj *agentv1.DesiredObject, spec *agentv1.ContainerAppSpec) ([]string, *Result) {
	fail := func(reason string, err error) ([]string, *Result) {
		r := failed(reason, strings.ReplaceAll(err.Error(), "\n", " "))
		return nil, &r
	}
	a := podmanAccount(spec)
	if err := c.host.Ensure(ctx); err != nil {
		return fail("PodmanNotInstalled", fmt.Errorf("podman could not be installed: %w; the agent tries again in a minute", err))
	}
	holderChanged, err := c.host.EnsureAccount(ctx, a)
	if err != nil {
		return fail("SystemError", err)
	}
	images, bad := c.images(ctx, obj, a, spec)
	if bad != nil {
		return nil, bad
	}

	app, err := c.host.LoadApp(a.Name, spec.GetName())
	if err != nil {
		return fail("SystemError", err)
	}
	unused := app.Images
	gone, err := app.Update(spec.GetNetwork(), spec.GetServices())
	if err == nil {
		// First, so that a service taken out of the file is known until its
		// unit is gone.
		err = c.removeServices(ctx, spec, gone)
	}
	if err == nil {
		err = c.host.SaveApp(a.Name, spec.GetName(), app)
	}
	if err != nil {
		return fail("SystemError", err)
	}
	if err := c.guard(ctx); err != nil {
		return fail("PortGuard", err)
	}
	remade, err := podman.EnsureNetworks(ctx, c.podman, a, spec.GetName(), spec.GetNetwork())
	if err != nil {
		return fail("NetworkFailed", err)
	}

	dns, err := c.host.DNS(ctx)
	if err != nil {
		return fail("SystemError", err)
	}

	var changed []string
	hosts := app.HostsFile(spec.GetServices())
	reload := holderChanged || len(gone) > 0
	for _, s := range spec.GetServices() {
		svc := podman.Service{
			Account: a, App: spec.GetName(), Network: spec.GetNetwork(), Spec: s, Host: app.Hosts[s.GetName()],
			Image: images[s.GetImage()], Limits: c.limits(), SELinux: c.host.SELinux, DNS: dns, PortsUnit: AppsFirewallUnit,
		}
		health := podman.HealthOf(s.GetHealthCheck(), svc.Image.Health)
		c.setCheck(svc.Unit(), health)
		differs, err := c.host.WriteService(&svc, hosts, health)
		if err != nil {
			return fail("SystemError", err)
		}
		if differs || remade {
			changed = append(changed, svc.Unit())
			reload = true
			continue
		}
		if err := podman.UpdateHosts(c.root, a.Name, spec.GetName(), s.GetName(), hosts); err != nil {
			return fail("SystemError", err)
		}
	}
	if reload {
		if err := c.units.Systemctl(ctx, "daemon-reload"); err != nil {
			return fail("SystemdReload", err)
		}
	}
	if err := c.hold(ctx, a, holderChanged); err != nil {
		c.log.Warn("the network of a project's containers does not start", "account", a.Name, "error", err)
		r := failed("NetworkFailed", "the network that the project's containers share does not start; the agent tries again in a minute")
		if st, err := c.units.State(ctx, a.HolderUnit()); err == nil && st.Run != "" {
			if lines := c.units.Journal(ctx, a.HolderUnit(), st.Run, outputLines); len(lines) > 0 {
				r.Message += "\n" + strings.Join(lines, "\n")
			}
		}
		return nil, &r
	}
	c.removeImages(ctx, a, obj.GetId(), spec, unused)
	return changed, nil
}

// limits reports whether the server's control groups can limit a
// container, which every supported server's can.
func (c *containerApps) limits() bool {
	b, err := os.ReadFile(filepath.Join(c.root, "sys/fs/cgroup/cgroup.controllers"))
	have := strings.Fields(string(b))
	return err == nil && slices.Contains(have, "memory") && slices.Contains(have, "pids")
}

// hold has the container that holds the account's network run. When it
// starts again, systemd starts the services that need it again too.
func (c *containerApps) hold(ctx context.Context, a podman.Account, changed bool) error {
	st, err := c.units.State(ctx, a.HolderUnit())
	if err != nil {
		return err
	}
	switch {
	case st.Active == "active" && !changed:
		return nil
	case st.Active == "failed":
		_ = c.units.Systemctl(ctx, "reset-failed", a.HolderUnit()) // only clears a count
	}
	return c.units.Systemctl(ctx, "restart", a.HolderUnit())
}

// start starts the services that changed and those that should run and do
// not. It does not wait for them: one may wait for another for long.
func (c *containerApps) start(ctx context.Context, spec *agentv1.ContainerAppSpec, changed []string) error {
	names := make([]string, 0, len(spec.GetServices()))
	policy := map[string]string{}
	for _, s := range spec.GetServices() {
		u := serviceUnit(spec, s.GetName())
		names = append(names, u)
		policy[u] = s.GetRestart()
	}
	states, err := c.units.States(ctx, names)
	if err != nil {
		return err
	}
	var restart, start []string
	for _, u := range names {
		st := states[u]
		switch {
		case slices.Contains(changed, u):
			restart = append(restart, u)
		case st.Queued: // it is on its way
		case st.Active == "inactive" && !finished(st, policy[u]):
			start = append(start, u)
		case st.Active == "failed" && policy[u] != "no" && c.retryDue(u):
			start = append(start, u)
		}
	}
	for verb, units := range map[string][]string{"restart": restart, "start": start} {
		if len(units) == 0 {
			continue
		}
		_ = c.units.Systemctl(ctx, append([]string{"reset-failed"}, units...)...) // only clears counts
		if err := c.units.Systemctl(ctx, append([]string{verb, "--no-block"}, units...)...); err != nil {
			return errors.New(strings.ReplaceAll(err.Error(), "\n", " "))
		}
		c.markStarted(units)
	}
	return nil
}

// finished reports whether a service ended well, and is not to run for ever.
func finished(st unitState, restart string) bool {
	return st.Active == "inactive" && !st.Queued && st.Ended && st.Result == "success" && restart != "always"
}

func (c *containerApps) retryDue(unit string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now().Sub(c.started[unit]) >= failedRetry
}

func (c *containerApps) markStarted(units []string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.started == nil {
		c.started = map[string]time.Time{}
	}
	for _, u := range units {
		c.started[u] = c.now()
	}
}

// stop has an app's services stopped until it is started again, also after a
// restart of the server. It does not wait for them, as one may take its time
// to stop; the background sees when they have.
func (c *containerApps) stop(ctx context.Context, id string, spec *agentv1.ContainerAppSpec) Result {
	c.stopDownload(id)
	app, err := c.host.LoadApp(spec.GetAccount(), spec.GetName())
	if err != nil {
		return failed("SystemError", err.Error())
	}
	// Those that a changed file no longer has run until now, too.
	services := map[string]bool{}
	for s := range app.Hosts {
		services[s] = true
	}
	var units, busy []string
	disabled := false
	for _, s := range slices.Sorted(maps.Keys(services)) {
		u := serviceUnit(spec, s)
		gone, err := c.host.Disable(u)
		if err != nil {
			return failed("SystemError", err.Error())
		}
		units, disabled = append(units, u), disabled || gone
	}
	if disabled {
		if err := c.units.Systemctl(ctx, "daemon-reload"); err != nil {
			return failed("SystemdReload", err.Error())
		}
	}
	// Starting it again looks at all of it.
	c.mu.Lock()
	delete(c.applied, id)
	c.mu.Unlock()
	states, err := c.units.States(ctx, units)
	if err != nil {
		return failed("SystemError", err.Error())
	}
	var stop, failures []string
	for _, u := range units {
		c.forget(u)
		switch states[u].Active {
		case "inactive":
		case "failed":
			failures = append(failures, u)
		default:
			busy = append(busy, u)
			if states[u].Active != "deactivating" {
				stop = append(stop, u)
			}
		}
	}
	if len(failures) > 0 {
		_ = c.units.Systemctl(ctx, append([]string{"reset-failed"}, failures...)...) // stopped as asked now
	}
	if len(stop) > 0 {
		if err := c.units.Systemctl(ctx, append([]string{"stop", "--no-block"}, stop...)...); err != nil {
			return failed("SystemdStop", strings.ReplaceAll(err.Error(), "\n", " "))
		}
	}
	// As look sees them, which asks for this again once they changed.
	names := serviceUnits(spec)
	if states, err = c.units.States(ctx, names); err != nil {
		return failed("SystemError", err.Error())
	}
	c.saw(id, statesOf(names, states))
	r := ready()
	if len(busy) > 0 {
		r = degraded("Stopping", "its services are stopping")
	}
	r.Containers = &agentv1.ContainerAppReport{}
	for i, s := range spec.GetServices() {
		st := &agentv1.ContainerServiceStatus{Name: s.GetName(), State: agentv1.ContainerServiceStatus_STATE_STOPPED}
		if slices.Contains(busy, names[i]) {
			st.State, st.Message = agentv1.ContainerServiceStatus_STATE_RUNNING, "it is stopping"
		}
		r.Containers.Services = append(r.Containers.Services, st)
	}
	return r
}

// problem is what is wrong with a service, for the app's status and its own.
type problem struct {
	reason string
	state  agentv1.ContainerServiceStatus_State
	// what the service does, such as "waits for db to start".
	what string
	// output is whether what it wrote says more.
	output bool
}

// problemRank has the worst first: the panel shows its reason and output.
var problemRank = []string{"PortTaken", "ServiceStopped", "Restarting", "Unhealthy", "Waiting", "Starting"}

func serviceUnits(spec *agentv1.ContainerAppSpec) []string {
	units := make([]string, 0, len(spec.GetServices()))
	for _, s := range spec.GetServices() {
		units = append(units, serviceUnit(spec, s.GetName()))
	}
	return units
}

// result is what the services' states and health checks say of the app.
func (c *containerApps) result(ctx context.Context, id string, spec *agentv1.ContainerAppSpec) Result {
	units := serviceUnits(spec)
	states, err := c.units.States(ctx, units)
	if err != nil {
		return failed("SystemError", err.Error())
	}
	c.saw(id, statesOf(units, states))
	report := &agentv1.ContainerAppReport{}
	type of struct {
		*problem
		service string
	}
	var problems []of
	for i, s := range spec.GetServices() {
		st, p := c.statusOf(s, units[i], states[units[i]])
		report.Services = append(report.Services, st)
		if p != nil {
			problems = append(problems, of{p, s.GetName()})
		}
	}
	if len(problems) == 0 {
		r := ready()
		r.Containers = report
		return r
	}
	slices.SortStableFunc(problems, func(a, b of) int {
		return slices.Index(problemRank, a.reason) - slices.Index(problemRank, b.reason)
	})
	texts := make([]string, len(problems))
	for i, p := range problems {
		texts[i] = "the service " + p.service + " " + p.what
	}
	worst := problems[0]
	r := degraded(worst.reason, strings.Join(texts, "; "))
	if worst.state == agentv1.ContainerServiceStatus_STATE_FAILED {
		r.State = agentv1.ObjectState_OBJECT_STATE_FAILED
	}
	if worst.output {
		r.Message += c.output(ctx, spec, worst.service)
	}
	r.Containers = report
	return r
}

// report is how the services do while something keeps the app from being
// put in place as it should be: those that do not run are not on their way.
// nil if systemd does not say.
func (c *containerApps) report(ctx context.Context, spec *agentv1.ContainerAppSpec) *agentv1.ContainerAppReport {
	units := serviceUnits(spec)
	states, err := c.units.States(ctx, units)
	if err != nil {
		return nil
	}
	r := &agentv1.ContainerAppReport{}
	for i, s := range spec.GetServices() {
		st, _ := c.statusOf(s, units[i], states[units[i]])
		if states[units[i]].Active == "inactive" && st.State != agentv1.ContainerServiceStatus_STATE_FINISHED {
			st = &agentv1.ContainerServiceStatus{Name: s.GetName(), State: agentv1.ContainerServiceStatus_STATE_STOPPED}
		}
		r.Services = append(r.Services, st)
	}
	return r
}

// statusOf is how a service does, and its problem if it has one.
func (c *containerApps) statusOf(s *agentv1.ContainerServiceSpec, unit string, st unitState) (*agentv1.ContainerServiceStatus, *problem) {
	if p := c.problemOf(s, unit, st); p != nil {
		return &agentv1.ContainerServiceStatus{Name: s.GetName(), State: p.state, Message: "it " + p.what}, p
	}
	state := agentv1.ContainerServiceStatus_STATE_RUNNING
	if st.Active != "active" {
		state = agentv1.ContainerServiceStatus_STATE_FINISHED
	}
	return &agentv1.ContainerServiceStatus{Name: s.GetName(), State: state}, nil
}

func (c *containerApps) problemOf(s *agentv1.ContainerServiceSpec, unit string, st unitState) *problem {
	p := c.unitProblem(s, unit, st)
	c.mu.Lock()
	note := c.portNotes[unit]
	c.mu.Unlock()
	if note == "" {
		return p
	}
	state := agentv1.ContainerServiceStatus_STATE_UNHEALTHY
	if p != nil {
		state = p.state
	}
	return &problem{reason: "PortTaken", state: state, what: "lost its port: " + note}
}

func (c *containerApps) unitProblem(s *agentv1.ContainerServiceSpec, unit string, st unitState) *problem {
	switch {
	case st.Active == "active":
		switch passed, why := c.health(unit, st.Run); {
		case why != "":
			return &problem{reason: "Unhealthy", state: agentv1.ContainerServiceStatus_STATE_UNHEALTHY, what: "does not pass its health check: " + why}
		case !passed:
			return &problem{reason: "Starting", state: agentv1.ContainerServiceStatus_STATE_STARTING, what: "is starting: its health check has not passed yet"}
		}
		return nil
	case finished(st, s.GetRestart()):
		return nil
	case st.Active == "failed" && !st.Queued: // else it is being restarted
		what := fmt.Sprintf("stopped (%s)", st.Result)
		if st.Result == "start-limit-hit" || st.Restarts >= startBurst {
			what = fmt.Sprintf("stopped %d times within %d minutes, so systemd stopped trying; the agent starts it again %d minutes after it last did",
				startBurst, int(startWindow.Minutes()), int(failedRetry.Minutes()))
		}
		return &problem{reason: "ServiceStopped", state: agentv1.ContainerServiceStatus_STATE_FAILED, what: what, output: true}
	case st.Sub == "auto-restart":
		return &problem{reason: "Restarting", state: agentv1.ContainerServiceStatus_STATE_RESTARTING, what: fmt.Sprintf(
			"stopped (%s) and starts again in %d seconds; systemd has started it again %d times", st.Result, int(restartDelay.Seconds()), st.Restarts), output: true}
	case len(s.GetDependsOn()) == 0:
		return &problem{reason: "Starting", state: agentv1.ContainerServiceStatus_STATE_STARTING, what: "is starting"}
	}
	// Its unit waits in its first step for the services it depends on.
	var on []string
	for _, d := range s.GetDependsOn() {
		on = append(on, d.GetService()+map[string]string{"healthy": " to be healthy", "completed": " to complete", "started": " to start"}[d.GetCondition()])
	}
	return &problem{reason: "Waiting", state: agentv1.ContainerServiceStatus_STATE_WAITING, what: "waits for " + strings.Join(on, " and for ")}
}

// output is the last lines of a service's last run, as processes.output.
func (c *containerApps) output(ctx context.Context, spec *agentv1.ContainerAppSpec, service string) string {
	unit := serviceUnit(spec, service)
	st, err := c.units.State(ctx, unit)
	if err != nil || st.Run == "" {
		return ""
	}
	lines := c.units.ContainerJournal(ctx, unit, st.Run, podman.ContainerName(spec.GetName(), service), outputLines)
	if len(lines) == 0 {
		return ""
	}
	return "\n" + strings.Join(lines, "\n")
}

// images returns the services' images. One that is not in the account's
// storage is downloaded in the background, and the app is looked at again
// afterwards; until then a Result says so.
func (c *containerApps) images(ctx context.Context, obj *agentv1.DesiredObject, a podman.Account, spec *agentv1.ContainerAppSpec) (map[string]podman.ImageConfig, *Result) {
	fail := func(reason, msg string) (map[string]podman.ImageConfig, *Result) {
		r := failed(reason, msg)
		return nil, &r
	}
	auth, err := c.host.WriteLogins(a.Name, spec.GetName(), spec.GetRegistryLogins())
	if err != nil {
		return fail("SystemError", err.Error())
	}
	names := map[string]bool{}
	for _, s := range spec.GetServices() {
		names[s.GetImage()] = true
	}
	images, err := podman.Images(ctx, c.podman, a, slices.Sorted(maps.Keys(names)))
	if err != nil {
		return fail("ImageError", err.Error())
	}
	var missing []string
	for _, n := range slices.Sorted(maps.Keys(names)) {
		if _, ok := images[n]; !ok {
			missing = append(missing, n)
		}
	}
	if len(missing) == 0 {
		return images, nil
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if c.pulls == nil {
		c.pulls = map[string]*pull{}
	}
	var todo, going []string
	var broken *pull
	var brokenName string
	for _, n := range missing {
		p := c.pulls[a.Name+" "+n]
		switch {
		case p != nil && p.running:
			going = append(going, shortImage(n))
		case p != nil && p.err != nil && p.generation == obj.GetGeneration() && c.now().Sub(p.at) < pullAgain(p.err):
			broken, brokenName = p, n
		default:
			todo, going = append(todo, n), append(going, shortImage(n))
			c.pulls[a.Name+" "+n] = &pull{running: true, generation: obj.GetGeneration()}
		}
	}
	if len(todo) > 0 {
		c.startDownload(a, obj.GetId(), todo, auth) //nolint:contextcheck // it outlives this call
	}
	if broken != nil {
		return fail("ImageNotDownloaded", pullProblem(brokenName, broken.err))
	}
	r := degraded("Downloading", "it downloads "+strings.Join(going, " and ")+"; its services start once it is done")
	return nil, &r
}

// startDownload downloads images one after the other in the background, once
// an earlier download of the app's is done. The caller holds the lock.
func (c *containerApps) startDownload(a podman.Account, id string, names []string, auth string) {
	bg := c.bg
	if bg == nil {
		bg = context.Background()
	}
	ctx, cancel := context.WithCancel(bg)
	before := c.downloads[id]
	d := &download{cancel: cancel, done: make(chan struct{})}
	if c.downloads == nil {
		c.downloads = map[string]*download{}
	}
	c.downloads[id] = d
	go func() {
		defer close(d.done)
		defer cancel()
		if before != nil {
			<-before.done
		}
		for _, n := range names {
			c.pull(ctx, a, n, auth)
		}
		c.mu.Lock()
		if c.downloads[id] == d {
			delete(c.downloads, id)
		}
		c.mu.Unlock()
		if c.requeue != nil && ctx.Err() == nil {
			c.requeue(container.Kind, id)
		}
	}()
}

// pull downloads one image and records how it went.
func (c *containerApps) pull(ctx context.Context, a podman.Account, name, auth string) {
	ctx, cancel := context.WithTimeout(ctx, pullTime)
	defer cancel()
	c.log.Info("downloading an image", "account", a.Name, "image", name)
	err := c.host.Pull(ctx, c.podman, a, name, auth)
	c.mu.Lock()
	defer c.mu.Unlock()
	if err == nil || errors.Is(ctx.Err(), context.Canceled) {
		delete(c.pulls, a.Name+" "+name)
		return
	}
	c.log.Warn("cannot download an image", "account", a.Name, "image", name, "error", err)
	p := c.pulls[a.Name+" "+name]
	p.running, p.err, p.at = false, err, c.now()
}

// stopDownload ends an app's downloads, before the app is removed.
func (c *containerApps) stopDownload(id string) {
	for {
		c.mu.Lock()
		d := c.downloads[id]
		c.mu.Unlock()
		if d == nil {
			return
		}
		d.cancel()
		<-d.done
	}
}

func pullAgain(err error) time.Duration {
	if podman.Limited(err) {
		return pullLimited
	}
	return pullRetry
}

// pullProblem says why an image could not be downloaded, and what to do.
func pullProblem(name string, err error) string {
	short := shortImage(name)
	switch {
	case podman.Limited(err):
		return fmt.Sprintf("the registry refused %s: too many downloads from this server; a registry login raises Docker Hub's limit, and the agent tries again in an hour", short)
	case podman.Refused(err):
		return fmt.Sprintf("the registry refused %s: check its name, and set a registry login if it is private (%v)", short, err)
	}
	return fmt.Sprintf("%s could not be downloaded: %v; the agent tries again in %d minutes", short, err, int(pullRetry.Minutes()))
}

// shortImage is an image's name as people write it.
func shortImage(name string) string {
	if n, ok := strings.CutPrefix(name, "docker.io/library/"); ok {
		return n
	}
	return strings.TrimPrefix(name, "docker.io/")
}

// removeImages removes images that an app no longer uses, unless another of
// the account's does. One that stays only takes room.
func (c *containerApps) removeImages(ctx context.Context, a podman.Account, id string, spec *agentv1.ContainerAppSpec, was map[string]string) {
	used := map[string]bool{}
	for _, s := range spec.GetServices() {
		used[s.GetImage()] = true
	}
	for other, o := range liveContainerApps(c.objects) {
		if other != id && o.GetAccount() == a.Name {
			for _, s := range o.GetServices() {
				used[s.GetImage()] = true
			}
		}
	}
	seen := map[string]bool{}
	for _, image := range was {
		if used[image] || seen[image] {
			continue
		}
		seen[image] = true
		if err := podman.RemoveImage(ctx, c.podman, a, image); err != nil {
			c.log.Debug("an image stays", "account", a.Name, "image", image, "error", err)
		}
	}
}

// removeServices stops services and removes their units and files.
func (c *containerApps) removeServices(ctx context.Context, spec *agentv1.ContainerAppSpec, services []string) error {
	if len(services) == 0 {
		return nil
	}
	units := make([]string, len(services))
	for i, s := range services {
		units[i] = serviceUnit(spec, s)
	}
	if c.units.Running() {
		if err := c.units.Systemctl(ctx, append([]string{"stop"}, units...)...); err != nil && !notLoaded(err) {
			return err
		}
	}
	if c.units.Running() {
		_ = c.units.Systemctl(ctx, append([]string{"reset-failed"}, units...)...) // a failed unit stays listed until then
	}
	for i, s := range services {
		c.forget(units[i])
		if err := c.host.RemoveService(spec.GetAccount(), spec.GetName(), s); err != nil {
			return err
		}
	}
	return nil
}

// notLoaded reports whether systemd does not know a unit that was to be
// stopped.
func notLoaded(err error) bool { return strings.Contains(err.Error(), "not loaded") }

func (c *containerApps) Delete(ctx context.Context, obj *agentv1.DesiredObject) Result {
	spec := obj.GetContainerApp()
	if err := podman.CheckApp(spec, true); err != nil {
		return failed("BadSpec", err.Error())
	}
	if !c.isRoot() {
		return failed("NotRoot", "the agent must run as root to run containers")
	}
	a := podmanAccount(spec)
	c.stopDownload(obj.GetId())
	app, err := c.host.LoadApp(a.Name, spec.GetName())
	if err != nil {
		return failed("SystemError", err.Error())
	}
	services := map[string]bool{}
	for _, s := range spec.GetServices() {
		services[s.GetName()] = true
	}
	for s := range app.Hosts {
		services[s] = true
	}
	if err := c.removeServices(ctx, spec, slices.Sorted(maps.Keys(services))); err != nil {
		return failed("SystemdStop", err.Error())
	}
	running := c.units.Running()
	if running {
		if err := c.units.Systemctl(ctx, "daemon-reload"); err != nil {
			return failed("SystemdReload", err.Error())
		}
		// The rule on the ports, without this app's.
		if _, err := os.Stat(filepath.Join(c.root, appsFirewallFile)); err == nil {
			if err := c.guard(ctx); err != nil {
				return failed("PortGuard", err.Error())
			}
		}
	}

	// What Podman has of it, unless the account went first, with its
	// storage.
	u, err := c.users.UserByName(a.Name)
	if err != nil {
		return failed("SystemError", err.Error())
	}
	own := u != nil && u.UID == a.UID
	left := false // of the account's volumes
	if own && running && c.host.Installed(a) {
		if left, err = podman.RemoveApp(ctx, c.podman, a, spec.GetName(), spec.GetDeleteVolumes()); err != nil {
			return failed("PodmanError", err.Error())
		}
		c.removeImages(ctx, a, obj.GetId(), &agentv1.ContainerAppSpec{}, app.Images)
	}
	if err := c.host.RemoveApp(a.Name, spec.GetName()); err != nil {
		return failed("SystemError", err.Error())
	}
	c.mu.Lock()
	delete(c.applied, obj.GetId())
	delete(c.seen, obj.GetId())
	c.mu.Unlock()
	if !c.lastOf(a, obj.GetId()) {
		return deleted()
	}
	// The account has no other app: nothing of it runs. Volumes that are to
	// be kept stay in its storage.
	if err := c.removeAccount(ctx, a, !own || !left); err != nil {
		return failed("SystemError", err.Error())
	}
	return deleted()
}

// lastOf reports whether an account has no container app but one.
func (c *containerApps) lastOf(a podman.Account, id string) bool {
	if c.objects == nil {
		return true
	}
	return !slices.ContainsFunc(c.objects(container.Kind), func(o *agentv1.DesiredObject) bool {
		return o.GetId() != id && o.GetContainerApp().GetAccount() == a.Name
	})
}

// removeAccount stops what holds an account's network, and removes its
// storage too if asked.
func (c *containerApps) removeAccount(ctx context.Context, a podman.Account, storage bool) error {
	running := c.units.Running()
	if running {
		if err := c.units.Systemctl(ctx, "stop", a.HolderUnit()); err != nil && !notLoaded(err) {
			return err
		}
	}
	gone, err := c.host.RemoveUnit(a.HolderUnit())
	if err != nil {
		return err
	}
	if gone && running {
		if err := c.units.Systemctl(ctx, "daemon-reload"); err != nil {
			return err
		}
	}
	if !storage {
		return nil
	}
	return c.host.RemoveAccount(ctx, a)
}

// removeStorage removes what is left of an account's containers when the
// account itself is removed: volumes that were kept, and its storage. Its
// processes are gone.
func removeStorage(ctx context.Context, h *podman.Host, name string, uid uint32) error {
	a := podman.Account{Name: name, UID: uid}
	if _, err := h.RemoveUnit(a.HolderUnit()); err != nil {
		return err
	}
	err := h.RemoveAccount(ctx, a)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}
