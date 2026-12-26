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

	"google.golang.org/protobuf/proto"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/agent/podman"
	"github.com/yacineoualid/innkeeper/internal/agent/sysfile"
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
	// pullRetry is how soon a failed download is tried again, pullLimited how
	// soon after a registry said that there were too many, and hubLimited how
	// soon after Docker Hub did, which counts the hours.
	pullRetry   = 5 * time.Minute
	pullLimited = 10 * time.Minute
	hubLimited  = time.Hour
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
	// pages is told that a project's programs answer differently now
	// (sites.emptyPages); nil in some tests.
	pages func(ctx context.Context, acct string)
	// held reports whether an app's data is being put back from a backup: it
	// is kept stopped until then. nil if that never happens.
	held func(acct, app string) bool

	checksGoing sync.WaitGroup

	mu sync.Mutex
	// bg is the context of what goes on in the background.
	bg context.Context //nolint:containedctx // set once, by background
	// pulls are the downloads that go on or failed, by account and image,
	// and downloads what ends an app's own, by object ID.
	pulls     map[string]*pull
	downloads map[string]*download
	// applied is when an app was last looked at as a whole.
	applied map[string]applied
	// checks are the services' health checks, by unit, and checking how many
	// of each account's go on.
	checks   map[string]*serviceCheck
	checking map[string]int
	// started is when the agent last started a unit that systemd had stopped
	// trying, and seen the states of each app's units that its status shows.
	started map[string]time.Time
	seen    map[string]string
	// portNotes say what is wrong with the services' ports, by unit.
	portNotes map[string]string
	// running are the images that each app's services run, by object ID and
	// service, and updates the last update of each app's.
	running map[string]map[string]podman.ImageConfig
	updates map[string]*imageUpdate
	// unused is which apps have images left to remove, by object ID.
	unused map[string]bool
	// starting counts, by object ID, what may be starting an app's services.
	starting map[string]int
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

// lane has an account's apps reconciled one after the other, beside
// everything else: Podman runs within the account's limits, and may take as
// long as the account likes.
func (c *containerApps) lane(obj *agentv1.DesiredObject) (string, bool) {
	return obj.GetContainerApp().GetAccount(), true
}

func (c *containerApps) useRequeue(requeue func(kind, id string)) { c.requeue = requeue }

// liveContainerApps returns the node's container apps that are not being
// removed, with valid specs, by object ID. Those of a held project count as
// stopped.
func liveContainerApps(objects func(kind string) []*agentv1.DesiredObject) map[string]*agentv1.ContainerAppSpec {
	out := map[string]*agentv1.ContainerAppSpec{}
	if objects == nil {
		return out
	}
	held := restingAccounts(objects)
	for _, o := range objects(container.Kind) {
		if spec := o.GetContainerApp(); !o.GetDeleted() && podman.CheckApp(spec, false) == nil {
			if held[spec.GetAccount()] {
				spec = proto.CloneOf(spec)
				spec.Stopped = true
			}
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

// mayStart notes that an app's services may be started from here on, until the
// function that it returns is called. held is asked after it, so that halt
// knows of every start that did not know of halt.
func (c *containerApps) mayStart(id string) (over func()) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.starting == nil {
		c.starting = map[string]int{}
	}
	c.starting[id]++
	return func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.starting[id]--; c.starting[id] == 0 {
			delete(c.starting, id)
		}
	}
}

func (c *containerApps) isHeld(spec *agentv1.ContainerAppSpec) bool {
	return c.held != nil && c.held(spec.GetAccount(), spec.GetName())
}

// haltExtra is how long halt waits longer than an app's services may take to
// stop.
const haltExtra = 10 * time.Minute

// halt stops an app that is held, and returns once nothing of it runs.
func (c *containerApps) halt(ctx context.Context, acct, name string) error {
	spec, id, bad := c.find(acct, name, "")
	if bad != nil {
		return errors.New(bad.GetError().GetMessage())
	}
	limit := haltExtra
	for _, s := range spec.GetServices() {
		limit += time.Duration(s.GetStopGraceSeconds()) * time.Second
	}
	ctx, cancel := context.WithTimeoutCause(ctx, limit, errors.New("its services do not stop"))
	defer cancel()
	for {
		c.mu.Lock()
		starting := c.starting[id] > 0
		c.mu.Unlock()
		r := c.stop(ctx, id, spec)
		if r.State == agentv1.ObjectState_OBJECT_STATE_READY && !starting {
			return nil
		}
		if r.State == agentv1.ObjectState_OBJECT_STATE_FAILED && ctx.Err() == nil {
			return errors.New(r.Message)
		}
		select {
		case <-ctx.Done():
			return context.Cause(ctx)
		case <-time.After(haltPoll):
		}
	}
}

// haltPoll is how often halt looks. Tests shorten it.
var haltPoll = 300 * time.Millisecond

// release has an app that was held run again, as it should.
func (c *containerApps) release(acct, name string) {
	if _, id, bad := c.find(acct, name, ""); bad == nil && c.requeue != nil {
		c.requeue(container.Kind, id)
	}
}

func (c *containerApps) Apply(ctx context.Context, obj *agentv1.DesiredObject) Result {
	defer c.mayStart(obj.GetId())()
	r := c.apply(ctx, obj)
	c.addImages(obj.GetId(), r.Containers)
	if r.State == agentv1.ObjectState_OBJECT_STATE_READY {
		// The containers that ran the app's old images are gone.
		c.cleanImages(ctx, obj.GetId(), obj.GetContainerApp())
	}
	return r
}

func (c *containerApps) apply(ctx context.Context, obj *agentv1.DesiredObject) Result {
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

	if held := c.isHeld(spec); held || spec.GetStopped() {
		r := c.stop(ctx, obj.GetId(), spec)
		if held && r.State != agentv1.ObjectState_OBJECT_STATE_FAILED {
			r.State, r.Reason, r.Message = agentv1.ObjectState_OBJECT_STATE_DEGRADED, reasonHeld, "its data is being put back from a backup: it is stopped until that is done"
			if suspendedAccounts(c.objects)[spec.GetAccount()] {
				r.Reason, r.Message = reasonSuspended, messageSuspended
			}
		}
		return r
	}

	if c.due(obj) {
		if bad := c.install(ctx, obj, spec); bad != nil {
			// What ran before may go on meanwhile.
			bad.Containers = c.report(ctx, spec)
			return *bad
		}
		c.done(obj)
	}
	if err := c.start(ctx, spec); err != nil {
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

// install makes everything that the app's services need, and notes which
// units are to be started again. While an image is missing, what runs already goes on
// as it is.
func (c *containerApps) install(ctx context.Context, obj *agentv1.DesiredObject, spec *agentv1.ContainerAppSpec) *Result {
	fail := func(reason string, err error) *Result {
		r := failed(reason, strings.ReplaceAll(err.Error(), "\n", " "))
		return &r
	}
	a := podmanAccount(spec)
	if err := c.host.Ensure(ctx); err != nil {
		return fail("PodmanNotInstalled", fmt.Errorf("podman could not be installed: %w; the agent tries again in a minute", err))
	}
	todo := c.todo()
	holderChanged, err := c.host.EnsureAccount(ctx, a)
	if err == nil && holderChanged {
		err = todo.Add("restart-"+a.HolderUnit(), reloadContainers)
	}
	if err != nil {
		return fail("SystemError", err)
	}
	app, err := c.host.LoadApp(a.Name, spec.GetName())
	if err != nil {
		return fail("SystemError", err)
	}
	images, bad := c.images(ctx, obj, a, spec, app.Images)
	if bad != nil {
		return bad
	}
	c.useImages(obj.GetId(), spec, &app, images)
	gone, err := app.Update(spec.GetNetwork(), spec.GetServices())
	if err == nil && len(gone) > 0 {
		err = todo.Add(reloadContainers)
	}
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
	if remade {
		for _, s := range spec.GetServices() {
			if err := todo.Add("restart-" + serviceUnit(spec, s.GetName())); err != nil {
				return fail("SystemError", err)
			}
		}
	}

	dns, err := c.host.DNS(ctx)
	if err != nil {
		return fail("SystemError", err)
	}

	server, err := c.host.Server(ctx, ownAddresses())
	if err != nil {
		return fail("SystemError", err)
	}
	hosts := app.HostsFile(spec.GetServices(), server)
	for _, s := range spec.GetServices() {
		svc := podman.Service{
			Account: a, App: spec.GetName(), Network: spec.GetNetwork(), Spec: s, Host: app.Hosts[s.GetName()],
			Image: images[s.GetImage()], Limits: c.limits(), SELinux: c.host.SELinux, DNS: dns, PortsUnit: AppsFirewallUnit,
		}
		health := podman.HealthOf(s.GetHealthCheck(), svc.Image.Health)
		c.setCheck(svc.Unit(), health)
		differs, err := c.host.WriteService(&svc, hosts, health)
		if err == nil && differs {
			err = todo.Add("restart-"+svc.Unit(), reloadContainers)
		}
		if err != nil {
			return fail("SystemError", err)
		}
		if todo.Has("restart-" + svc.Unit()) {
			continue
		}
		if err := podman.UpdateHosts(c.root, a.Name, spec.GetName(), s.GetName(), hosts); err != nil {
			return fail("SystemError", err)
		}
	}
	if err := todo.Do(reloadContainers, func() error { return c.units.Systemctl(ctx, "daemon-reload") }); err != nil {
		return fail("SystemdReload", err)
	}
	if err := c.hold(ctx, a); err != nil {
		c.log.Warn("the network of a project's containers does not start", "account", a.Name, "error", err)
		r := failed("NetworkFailed", "the network that the project's containers share does not start; the agent tries again in a minute")
		if st, err := c.units.State(ctx, a.HolderUnit()); err == nil && st.Run != "" {
			if lines := c.units.Journal(ctx, a.HolderUnit(), st.Run, outputLines); len(lines) > 0 {
				r.Message += "\n" + strings.Join(lines, "\n")
			}
		}
		return &r
	}
	c.updated(obj.GetId())
	return nil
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
func (c *containerApps) hold(ctx context.Context, a podman.Account) error {
	todo, restart := c.todo(), "restart-"+a.HolderUnit()
	st, err := c.units.State(ctx, a.HolderUnit())
	if err != nil {
		return err
	}
	switch {
	case st.Active == "active" && !todo.Has(restart):
		return nil
	case st.Active == "failed":
		_ = c.units.Systemctl(ctx, "reset-failed", a.HolderUnit()) // only clears a count
	}
	if err := c.units.Systemctl(ctx, "restart", a.HolderUnit()); err != nil {
		return err
	}
	return todo.Done(restart)
}

// reloadContainers is to be done once containers' units were changed: see
// sysfile.Todo. A unit that is to be started again has a note of its own,
// "restart-" and its name.
const reloadContainers = "reload-container-units"

func (c *containerApps) todo() sysfile.Todo {
	return sysfile.Todo(filepath.Join(c.root, sysfile.TodoDir))
}

// start starts the services that changed and those that should run and do
// not. It does not wait for them: one may wait for another for long.
func (c *containerApps) start(ctx context.Context, spec *agentv1.ContainerAppSpec) error {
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
		case c.todo().Has("restart-" + u):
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
		for _, u := range units {
			if err := c.todo().Done("restart-" + u); err != nil {
				return err
			}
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
	case st.Active == "active" && !st.Queued: // else it is about to start again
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
		app.UseImages(nil)
		c.removeImages(ctx, a, obj.GetId(), app.Unused)
	}
	if err := c.host.RemoveApp(a.Name, spec.GetName()); err != nil {
		return failed("SystemError", err.Error())
	}
	c.mu.Lock()
	delete(c.applied, obj.GetId())
	delete(c.seen, obj.GetId())
	delete(c.running, obj.GetId())
	delete(c.updates, obj.GetId())
	delete(c.unused, obj.GetId())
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
