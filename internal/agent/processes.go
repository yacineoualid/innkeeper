// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"google.golang.org/protobuf/proto"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/agent/runtimes"
	"github.com/yacineoualid/innkeeper/internal/agent/sysfile"
	"github.com/yacineoualid/innkeeper/internal/agent/webstack"
	"github.com/yacineoualid/innkeeper/internal/cage"
	"github.com/yacineoualid/innkeeper/internal/hosting/account"
	"github.com/yacineoualid/innkeeper/internal/hosting/process"
)

const (
	// procUnitPrefix starts the names of the processes' units:
	// innkeeper-proc-<account>-<name>.service. Account names have no
	// hyphen, so two accounts' names never meet.
	procUnitPrefix = "innkeeper-proc-"
	// processDir holds each process's Service, in a folder per account,
	// which only root reads.
	processDir = "/etc/innkeeper/processes"
	// AppsFirewallUnit loads the rule on the apps' ports.
	AppsFirewallUnit = "innkeeper-apps-firewall.service"
	appsFirewallFile = "/etc/innkeeper/apps-firewall.nft"
	appsTable        = "innkeeper-apps"
	unitDir          = "/etc/systemd/system"
	wantsDir         = unitDir + "/multi-user.target.wants"
	nftProgram       = "/usr/sbin/nft"

	// restartDelay, startBurst and startWindow are systemd's restart
	// policy: a process that ends starts again after 5 seconds, and after
	// 5 starts within 5 minutes systemd stops trying.
	restartDelay = 5 * time.Second
	startBurst   = 5
	startWindow  = 5 * time.Minute
	// failedRetry is how long a process that systemd stopped trying stays
	// stopped before the agent starts it again, as it may have failed for a
	// while only, such as when its database was down.
	failedRetry = 5 * time.Minute
	// outputLines is how many of its last lines of output a process's
	// status shows when it does not run.
	outputLines = 10
)

// processes runs a project's web apps, workers and scheduled jobs as
// systemd services of the agent's, each as its account, in the account's
// slice and cage (ADR-0025, decision 2). Web apps' ports are guarded
// (decision 3), and their health is checked in the background (decision 7);
// scheduled jobs have a timer (decision 8, processjobs.go), and a process
// with a build command a service that runs it (decision 9, processbuilds.go).
type processes struct {
	// root is where the file system starts: "/" on a server, a temporary
	// directory in tests.
	root  string
	units unitManager
	users Users
	ports *portKeeper
	// runtimes installs the runtimes that processes ask for.
	runtimes runtimeManager
	isRoot   func() bool
	selinux  func() bool
	// probe checks a web app: its health path, asked for a host, or that its
	// port takes connections.
	probe func(ctx context.Context, port uint32, path, host string) error
	// guardCheck reports whether the rule on the ports is loaded; nil asks
	// nft.
	guardCheck func(ctx context.Context) bool
	now        func() time.Time
	log        *slog.Logger

	objects func(kind string) []*agentv1.DesiredObject
	requeue func(kind, id string)
	// pages is told that a project's programs answer differently now
	// (sites.emptyPages); nil in some tests.
	pages func(ctx context.Context, acct string)

	// guardMu is held while the rule on the ports is written and loaded, also
	// for container apps.
	guardMu sync.Mutex

	// buildMu is held while a build's files are written and while a build is
	// started (processbuilds.go).
	buildMu sync.Mutex

	mu sync.Mutex
	// health is what the background checks found, by object ID.
	health map[string]*health
	// started is when the agent last started a process that systemd had
	// stopped trying, by object ID.
	started map[string]time.Time
	// seen is each process's unit state at the last background check.
	seen map[string]string
	// checked is when each Node.js line was last checked for a new
	// release.
	checked map[string]time.Time
}

// runtimeManager installs runtimes; tests replace it.
type runtimeManager interface {
	Ensure(ctx context.Context, name string) error
	UpdateNode(ctx context.Context, line string) (bool, error)
}

// health is the state of a web app's checks.
type health struct {
	// failures counts the checks that failed in a row.
	failures int
	// reason and message are the problem shown until a check passes.
	reason, message string
}

// newProcesses returns the reconciler for a real server. php installs a PHP
// version's command-line program, for the PHP runtime.
func newProcesses(php func(ctx context.Context, version string) (string, error)) *processes {
	var o OSRelease
	if b, err := os.ReadFile("/etc/os-release"); err == nil {
		o = parseOSRelease(string(b))
	}
	return &processes{
		root:  "/",
		units: systemctlUnits{root: "/"},
		users: shadowUsers{root: "/"},
		ports: newPortKeeper(),
		runtimes: &runtimes.Manager{
			Root:     "/",
			Ubuntu:   o.ID == "ubuntu" || slices.Contains(o.IDLike, "ubuntu") || slices.Contains(o.IDLike, "debian"),
			Run:      webstack.ExecRunner{},
			HTTP:     &http.Client{Timeout: 10 * time.Minute},
			NodeDist: "https://nodejs.org/dist",
			Arch:     runtimes.NodeArch(),
			GPGV:     "/usr/bin/gpgv",
			PHP:      php,
		},
		isRoot:  func() bool { return os.Geteuid() == 0 },
		selinux: func() bool { return rhelSELinux("/") },
		probe:   probeApp,
		now:     time.Now,
		log:     slog.Default(),
	}
}

// useDesired gives the reconciler the node's processes, for the rule on
// their ports and their health checks.
func (p *processes) useDesired(objects func(kind string) []*agentv1.DesiredObject) {
	p.objects = objects
}

// useRequeue lets the background checks ask for a process to be applied
// again, so that its status shows what they found.
func (p *processes) useRequeue(requeue func(kind, id string)) { p.requeue = requeue }

// processOf checks a process spec again before it is used in paths, unit
// files and commands.
func processOf(obj *agentv1.DesiredObject) (*agentv1.ProcessSpec, *Result) {
	spec := obj.GetProcess()
	bad := func(msg string) (*agentv1.ProcessSpec, *Result) {
		r := failed("BadSpec", msg)
		return nil, &r
	}
	if spec == nil {
		return bad("the object has no process spec")
	}
	a := cage.Account{Name: spec.GetAccount(), Home: account.Home(spec.GetAccount())}
	switch kind, port := spec.GetKind(), spec.GetPort(); {
	case account.CheckName(spec.GetAccount()) != nil:
		return bad(fmt.Sprintf("account name %q is not valid", spec.GetAccount()))
	case account.CheckUID(spec.GetUid()) != nil:
		return bad(fmt.Sprintf("UID %d is outside the range for accounts", spec.GetUid()))
	case process.CheckName(spec.GetName()) != nil:
		return bad(fmt.Sprintf("process name %q is not valid", spec.GetName()))
	case kind != process.KindWeb && kind != process.KindWorker && kind != process.KindScheduled:
		return bad(fmt.Sprintf("this agent does not run processes of kind %q; update it", kind))
	case process.CheckCommand("the command", spec.GetCommand()) != nil:
		return bad("the command is not one line of text")
	case spec.GetBuildCommand() != "" && process.CheckCommand("the build command", spec.GetBuildCommand()) != nil:
		return bad("the build command is not one line of text")
	case !cage.InHome(a, spec.GetFolder()):
		return bad(fmt.Sprintf("the folder %q is not in the account's home", spec.GetFolder()))
	case kind == process.KindWeb && (port < process.FirstPort || port > process.LastPort):
		return bad(fmt.Sprintf("port %d is outside the apps' range", port))
	case kind != process.KindWeb && port != 0:
		return bad("only a web app has a port")
	case spec.GetRuntime() != "" && runtimeErr(spec.GetRuntime()) != nil:
		return bad(runtimeErr(spec.GetRuntime()).Error())
	case process.CheckHealthPath(spec.GetHealthPath()) != nil:
		return bad(fmt.Sprintf("health-check path %q is not valid", spec.GetHealthPath()))
	case spec.GetMemoryMaxBytes() != 0 && spec.GetMemoryMaxBytes() < process.MinMemory:
		return bad("the memory cap is below 64 MiB")
	case kind == process.KindScheduled && checkJob(spec) != "":
		return bad(checkJob(spec))
	}
	// A process that is removed comes with its secrets sealed: nothing opens
	// them for it, and nothing here needs them.
	if obj.GetDeleted() {
		return spec, nil
	}
	for _, e := range spec.GetEnvironment() {
		if err := process.CheckVariable(e.GetName(), e.GetValue().GetValue()); err != nil {
			return bad(fmt.Sprintf("environment variable %q: %v", e.GetName(), err))
		}
		if len(e.GetValue().GetSealed()) > 0 {
			r := failed("SealedSecret", fmt.Sprintf("the secret %s came sealed: the control plane must open it as it sends it", e.GetName()))
			return nil, &r
		}
	}
	return spec, nil
}

// runtimeErr says why the agent does not know a runtime, or returns nil.
func runtimeErr(name string) error {
	_, _, err := runtimes.Parse(name)
	return err
}

// processUnit is the name of a process's service.
func processUnit(spec *agentv1.ProcessSpec) string {
	return procUnitPrefix + spec.GetAccount() + "-" + spec.GetName() + ".service"
}

// serviceFile is where a process's Service is kept.
func serviceFile(spec *agentv1.ProcessSpec) string {
	return processDir + "/" + spec.GetAccount() + "/" + spec.GetName() + ".json"
}

func (p *processes) path(name string) string { return filepath.Join(p.root, name) }

// Apply sets a process up and has it run; one of a held or suspended project does not
// run.
func (p *processes) Apply(ctx context.Context, obj *agentv1.DesiredObject) Result {
	if !restingAccounts(p.objects)[obj.GetProcess().GetAccount()] {
		return p.apply(ctx, obj)
	}
	obj = proto.CloneOf(obj)
	obj.GetProcess().Stopped = true
	return whileResting(p.apply(ctx, obj), p.objects, obj.GetProcess().GetAccount())
}

func (p *processes) apply(ctx context.Context, obj *agentv1.DesiredObject) Result {
	spec, bad := processOf(obj)
	if bad != nil {
		return *bad
	}
	switch {
	case !p.isRoot():
		return failed("NotRoot", "the agent must run as root to run processes")
	case !p.units.Running():
		return failed("NoSystemd", "processes run as systemd services, and systemd is not running on this server")
	}
	if u, err := p.users.UserByName(spec.GetAccount()); err != nil {
		return failed("SystemError", err.Error())
	} else if u == nil || u.UID != spec.GetUid() {
		return failed("AccountNotReady", "the account's Linux user is not on this server yet")
	}

	if rt := spec.GetRuntime(); rt != "" {
		if err := p.runtimes.Ensure(ctx, rt); err != nil {
			return failed("RuntimeNotInstalled", fmt.Sprintf("%s could not be installed: %s; the agent tries again in a few minutes",
				rt, strings.ReplaceAll(err.Error(), "\n", " ")))
		}
	}
	unit := processUnit(spec)
	todo, restart := p.todo(), "restart-"+unit
	serviceChanged, err := p.writeService(spec)
	if err == nil && serviceChanged {
		err = todo.Add(restart)
	}
	if err != nil {
		return failed("SystemError", err.Error())
	}
	if _, err := todo.Change(p.path(filepath.Join(unitDir, unit)), []byte(processUnitFile(spec, p.selinux())), 0o644, restart, reloadProcesses); err != nil {
		return failed("SystemError", err.Error())
	}
	// Its build is a unit apart: a change to it does not restart the process.
	buildChanged, err := p.applyBuild(ctx, spec)
	if err == nil && buildChanged {
		err = todo.Add(reloadProcesses)
	}
	if err != nil {
		return failed("SystemError", err.Error())
	}
	if spec.GetKind() == process.KindScheduled {
		// A change is for the next run: one that runs goes on.
		if err := todo.Done(restart); err != nil {
			return failed("SystemError", err.Error())
		}
		return p.applyJob(ctx, spec)
	}
	// A stopped process does not start with the server either.
	var linkChanged bool
	if spec.GetStopped() {
		linkChanged, err = removeDropIn(p.path(filepath.Join(wantsDir, unit)))
	} else {
		linkChanged, err = p.link(wantsDir, unit)
	}
	if err == nil && linkChanged {
		err = todo.Add(reloadProcesses)
	}
	if err != nil {
		return failed("SystemError", err.Error())
	}
	if reason, err := p.ensureGuard(ctx); err != nil {
		return failed(reason, err.Error())
	}

	st, err := p.units.State(ctx, unit)
	if err != nil {
		return failed("SystemError", err.Error())
	}
	id := obj.GetId()
	if spec.GetStopped() {
		// Stopped as asked: its settings stay up to date, ready to start.
		p.forgetHealth(id)
		if st.Active != "inactive" {
			if err := p.units.Systemctl(ctx, "stop", unit); err != nil {
				return failed("SystemdStop", err.Error())
			}
			p.emptyPages(ctx, spec.GetAccount())
		}
		if err := todo.Done(restart); err != nil {
			return failed("SystemError", err.Error())
		}
		_ = p.units.Systemctl(ctx, "reset-failed", unit) // a process that failed is stopped now
		return ready()
	}
	var start []string
	switch {
	case todo.Has(restart):
		// A new setting or environment: the process starts again with it.
		start = []string{"restart", unit}
		p.forgetHealth(id)
	case st.Active == "failed" && p.retryDue(id):
		start = []string{"start", unit}
	case st.Active == "inactive":
		start = []string{"start", unit}
	}
	if start != nil {
		_ = p.units.Systemctl(ctx, "reset-failed", unit) // only clears a count
		if err := p.units.Systemctl(ctx, start...); err != nil {
			return failed("StartFailed", strings.ReplaceAll(err.Error(), "\n", " ")+p.output(ctx, unit))
		}
		if err := todo.Done(restart); err != nil {
			return failed("SystemError", err.Error())
		}
		p.markStarted(id)
		p.emptyPages(ctx, spec.GetAccount())
		if st, err = p.units.State(ctx, unit); err != nil {
			return failed("SystemError", err.Error())
		}
	}
	return p.result(ctx, id, spec, unit, st)
}

// result is what a process's unit state and health checks say.
func (p *processes) result(ctx context.Context, id string, spec *agentv1.ProcessSpec, unit string, st unitState) Result {
	switch st.Active {
	case "active":
		if h := p.healthOf(id); h.reason != "" {
			return degraded(h.reason, h.message)
		}
		return ready()
	case "activating", "reloading":
		if st.Sub == "auto-restart" {
			return degraded("Restarting", fmt.Sprintf("it stopped (%s) and starts again in %d seconds; systemd has started it again %d times.%s",
				st.Result, int(restartDelay.Seconds()), st.Restarts, p.output(ctx, unit)))
		}
		return degraded("Starting", "it is starting")
	case "failed":
		// After a crash loop systemd keeps the last crash's result, not
		// start-limit-hit: the count of restarts tells.
		why := fmt.Sprintf("it stopped (%s), and systemd did not start it again", st.Result)
		if st.Result == "start-limit-hit" || st.Restarts >= startBurst {
			why = fmt.Sprintf("it stopped %d times within %d minutes, so systemd stopped trying", startBurst, int(startWindow.Minutes()))
		}
		return failed("Stopped", fmt.Sprintf("%s; the agent starts it again %d minutes after it last did.%s",
			why, int(failedRetry.Minutes()), p.output(ctx, unit)))
	}
	return degraded("NotRunning", fmt.Sprintf("it is %s; the agent starts it again at its next check", st.Active))
}

// output returns the last lines of output of a unit's last run, for a
// status message: the message is a sentence, then these lines, one per
// line, which the panel shows apart.
func (p *processes) output(ctx context.Context, unit string) string {
	st, err := p.units.State(ctx, unit)
	if err != nil || st.Run == "" {
		return ""
	}
	lines := p.units.Journal(ctx, unit, st.Run, outputLines)
	if len(lines) == 0 {
		return ""
	}
	return "\n" + strings.Join(lines, "\n")
}

func (p *processes) Delete(ctx context.Context, obj *agentv1.DesiredObject) Result {
	spec, bad := processOf(obj)
	if bad != nil {
		return *bad
	}
	if !p.isRoot() {
		return failed("NotRoot", "the agent must run as root to run processes")
	}
	unit := processUnit(spec)
	units, files := []string{unit}, []string{filepath.Join(wantsDir, unit), filepath.Join(unitDir, unit), serviceFile(spec)}
	if spec.GetKind() == process.KindScheduled {
		timer := processTimer(spec)
		units = jobUnits(spec)
		files = append([]string{filepath.Join(timersWantsDir, timer), filepath.Join(unitDir, timer)}, files...)
	}
	// Its build first: one that succeeds would restart the process.
	buildUnits, buildFiles := p.buildLeft(spec)
	units, files = append(buildUnits, units...), append(buildFiles, files...)
	running := p.units.Running()
	if running {
		for _, u := range units {
			if err := p.stopUnit(ctx, u); err != nil {
				return failed("SystemdStop", err.Error())
			}
		}
	}
	removed := false
	for _, f := range files {
		gone, err := removeDropIn(p.path(f))
		if err != nil {
			return failed("SystemError", err.Error())
		}
		removed = removed || (gone && !strings.HasPrefix(f, processDir))
	}
	_ = os.Remove(p.path(filepath.Dir(serviceFile(spec)))) // only if nothing else is in it
	if running {
		if removed {
			if err := p.units.Systemctl(ctx, "daemon-reload"); err != nil {
				return failed("SystemdReload", err.Error())
			}
		}
		for _, u := range units {
			_ = p.units.Systemctl(ctx, "reset-failed", u) // a failed unit stays listed until then
		}
		// The rule on the ports, without this app's port. The rule is only
		// written where processes ran: a server never had it otherwise.
		if _, err := os.Stat(p.path(appsFirewallFile)); err == nil {
			if err := p.guardPorts(ctx); err != nil {
				return failed("PortGuard", err.Error())
			}
		}
	}
	p.forgetHealth(obj.GetId())
	return deleted()
}

// writeService writes the process's Service, which only root reads, and
// reports whether it changed.
func (p *processes) writeService(spec *agentv1.ProcessSpec) (bool, error) {
	s := cage.Service{Command: spec.GetCommand(), Folder: spec.GetFolder(), Env: serviceEnv(spec)}
	if spec.GetKind() == process.KindWeb {
		s.Env["PORT"] = strconv.FormatUint(uint64(spec.GetPort()), 10)
		s.Env["HOST"] = "127.0.0.1"
	}
	return p.writeServiceFile(serviceFile(spec), s)
}

// serviceEnv is the environment of a process and of its build: its
// runtime's programs come first in PATH, and the project's environment comes
// before the process's own, as a later entry wins.
func serviceEnv(spec *agentv1.ProcessSpec) map[string]string {
	env := map[string]string{}
	if rt := spec.GetRuntime(); rt != "" {
		env["PATH"] = runtimes.Bin(rt) + ":" + cage.DefaultPath
	}
	for _, e := range spec.GetEnvironment() {
		env[e.GetName()] = e.GetValue().GetValue()
	}
	return env
}

// writeServiceFile writes a Service to a file of processDir and reports
// whether it changed.
func (p *processes) writeServiceFile(name string, s cage.Service) (bool, error) {
	path := p.path(name)
	body := s.Marshal()
	if old, err := os.ReadFile(path); err == nil && string(old) == string(body) { //nolint:gosec // a path the agent builds
		return false, nil
	}
	for _, dir := range []string{processDir, filepath.Dir(name)} {
		if err := os.MkdirAll(p.path(dir), 0o700); err != nil {
			return false, fmt.Errorf("create %s: %w", dir, err)
		}
		if err := os.Chmod(p.path(dir), 0o700); err != nil { //nolint:gosec // a directory, root's alone
			return false, fmt.Errorf("set the mode of %s: %w", dir, err)
		}
	}
	return true, writeFileMode(path, body, 0o600)
}

// writeUnit writes a unit file and the link that starts it at boot, and
// reports whether either changed.
func (p *processes) writeUnit(unit, body string) (bool, error) {
	changed, err := writeIfChanged(p.path(filepath.Join(unitDir, unit)), []byte(body))
	if err != nil {
		return false, err
	}
	linked, err := p.link(wantsDir, unit)
	return changed || linked, err
}

// link enables a unit as systemctl enable does, in dir, the folder of the
// target that wants it, and reports whether it was not.
func (p *processes) link(dir, unit string) (bool, error) {
	link, target := p.path(filepath.Join(dir, unit)), filepath.Join(unitDir, unit)
	if t, err := os.Readlink(link); err == nil && t == target {
		return false, nil
	}
	if err := sysfile.MkdirAll(filepath.Dir(link)); err != nil {
		return false, err
	}
	_ = os.Remove(link)
	if err := os.Symlink(target, link); err != nil {
		return false, fmt.Errorf("enable %s: %w", unit, err)
	}
	return true, nil
}

// What is to be done once files were changed: see sysfile.Todo. A unit that is
// to be started again has a note of its own, "restart-" and its name.
const (
	reloadProcesses = "reload-process-units"
	reloadAppsGuard = "reload-apps-firewall"
)

func (p *processes) todo() sysfile.Todo {
	return sysfile.Todo(p.path(sysfile.TodoDir))
}

// reloadUnits has systemd read the units again, if any changed.
func (p *processes) reloadUnits(ctx context.Context) error {
	return p.todo().Do(reloadProcesses, func() error { return p.units.Systemctl(ctx, "daemon-reload") })
}

// writeGuard writes the rule on the apps' ports from every web app of the
// node, and the unit that loads it.
func (p *processes) writeGuard() error {
	if _, err := os.Stat(p.path(nftProgram)); err != nil {
		return errors.New("nftables is not installed: install the nftables package, which guards the apps' ports")
	}
	var edge *uint32
	if u, err := p.users.UserByName(webstack.EdgeUser); err == nil && u != nil {
		edge = &u.UID
	}
	if _, err := p.todo().Change(p.path(appsFirewallFile), []byte(appsFirewallRules(edge, p.webApps())), 0o644, reloadAppsGuard); err != nil {
		return err
	}
	changed, err := p.writeUnit(AppsFirewallUnit, appsFirewallUnit)
	if err != nil || !changed {
		return err
	}
	return p.todo().Add(reloadAppsGuard, reloadProcesses)
}

// loadGuard makes the rule apply: systemd loads it again, as one change,
// when it changed or when it is not loaded.
func (p *processes) loadGuard(ctx context.Context) error {
	st, err := p.units.State(ctx, AppsFirewallUnit)
	if err != nil {
		return err
	}
	if st.Active != "active" {
		if err := p.todo().Add(reloadAppsGuard); err != nil {
			return err
		}
	}
	return p.todo().Do(reloadAppsGuard, func() error {
		// Reloading, rather than restarting, never leaves the ports without
		// the rule, nor restarts the web apps, which require the unit.
		return p.units.Systemctl(ctx, "reload-or-restart", AppsFirewallUnit)
	})
}

// portOwner is a web app's port and the account that may connect to it.
type portOwner struct{ port, uid uint32 }

// guardPorts makes the rule on the ports as the node's web apps and
// container apps need it, and has it loaded.
func (p *processes) guardPorts(ctx context.Context) error {
	_, err := p.ensureGuard(ctx)
	return err
}

// ensureGuard is guardPorts with systemd reading its units again in
// between, if they changed. It says which of the two failed.
func (p *processes) ensureGuard(ctx context.Context) (reason string, err error) {
	p.guardMu.Lock()
	defer p.guardMu.Unlock()
	if err := p.writeGuard(); err != nil {
		return "PortGuard", err
	}
	if err := p.reloadUnits(ctx); err != nil {
		return "SystemdReload", err
	}
	return "PortGuard", p.loadGuard(ctx)
}

// webApps returns the ports of the node's web apps and container apps, and
// their accounts.
func (p *processes) webApps() []portOwner {
	var out []portOwner
	for _, spec := range p.live() {
		if spec.GetKind() == process.KindWeb {
			out = append(out, portOwner{port: spec.GetPort(), uid: spec.GetUid()})
		}
	}
	for _, spec := range liveContainerApps(p.objects) {
		for _, s := range spec.GetServices() {
			for _, port := range s.GetPorts() {
				out = append(out, portOwner{port: port.GetPort(), uid: spec.GetUid()})
			}
		}
	}
	slices.SortFunc(out, func(a, b portOwner) int { return int(a.port) - int(b.port) })
	return out
}

// live returns the node's processes that are not being removed, with valid
// specs, by object ID.
func (p *processes) live() map[string]*agentv1.ProcessSpec {
	out := map[string]*agentv1.ProcessSpec{}
	if p.objects == nil {
		return out
	}
	held := restingAccounts(p.objects)
	for _, o := range p.objects(process.Kind) {
		if spec, bad := processOf(o); bad == nil && !o.GetDeleted() {
			if held[spec.GetAccount()] {
				spec = proto.CloneOf(spec)
				spec.Stopped = true
			}
			out[o.GetId()] = spec
		}
	}
	return out
}

func (p *processes) retryDue(id string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.now().Sub(p.started[id]) >= failedRetry
}

func (p *processes) markStarted(id string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.started == nil {
		p.started = map[string]time.Time{}
	}
	p.started[id] = p.now()
}

// emptyPages has visitors see what the project's programs answer now.
func (p *processes) emptyPages(ctx context.Context, acct string) {
	if p.pages != nil {
		p.pages(ctx, acct)
	}
}

func (p *processes) healthOf(id string) health {
	p.mu.Lock()
	defer p.mu.Unlock()
	if h := p.health[id]; h != nil {
		return *h
	}
	return health{}
}

func (p *processes) forgetHealth(id string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.health, id)
	delete(p.seen, id)
}

// rhelSELinux reports whether the server is of the RHEL family with SELinux
// on, where the processes' units run in unconfined_service_t, as PHP-FPM's
// do (ADR-0021).
func rhelSELinux(root string) bool {
	if _, err := os.Stat(filepath.Join(root, "sys/fs/selinux/enforce")); err != nil {
		return false
	}
	b, err := os.ReadFile(filepath.Join(root, "etc/os-release")) //nolint:gosec // a fixed path
	if err != nil {
		return false
	}
	o := parseOSRelease(string(b))
	return slices.ContainsFunc(append([]string{o.ID}, o.IDLike...), func(id string) bool {
		return id == "rhel" || id == "fedora" || id == "centos"
	})
}

// processUnitFile is a process's service (ADR-0025, decision 2). It holds
// no text that people wrote: the command, the folder and the environment
// come from the Service file on standard input, which systemd opens as
// root, before it drops privileges. Names are checked by processOf.
//
// The hardening is PHP-FPM's (ADR-0021), without RestrictSUIDSGID= as there,
// but for four options.
// ProtectKernelTunables=, ProtectKernelLogs= and ProtectHostname= each
// cover files under /proc, after which the kernel refuses the cage a /proc
// of its own and bubblewrap stops; the cage has a host name of its own.
// The system call filter is the cage's.
func processUnitFile(spec *agentv1.ProcessSpec, selinux bool) string {
	var b strings.Builder
	job := spec.GetKind() == process.KindScheduled
	what := "worker"
	switch {
	case spec.GetKind() == process.KindWeb:
		what = "web app"
	case job:
		what = "scheduled job"
	}
	b.WriteString("# Written by innkeeper-agent (ADR-0025). Changes here are overwritten.\n[Unit]\n")
	fmt.Fprintf(&b, "Description=Innkeeper: the %s %s of %s\n", what, spec.GetName(), spec.GetAccount())
	if spec.GetKind() == process.KindWeb {
		// Not without the rule on the ports.
		fmt.Fprintf(&b, "Requires=%s\nAfter=network.target %s\n", AppsFirewallUnit, AppsFirewallUnit)
	} else {
		b.WriteString("After=network.target\n")
	}
	if job {
		// Its timer may start it every minute.
		b.WriteString("StartLimitIntervalSec=0\n\n")
	} else {
		fmt.Fprintf(&b, "StartLimitIntervalSec=%d\nStartLimitBurst=%d\n\n", int(startWindow.Seconds()), startBurst)
	}
	b.WriteString("[Service]\nType=exec\n")
	b.WriteString(serviceOptions(spec, serviceFile(spec)))
	if job {
		fmt.Fprintf(&b, "RuntimeMaxSec=%d\n", spec.GetTimeLimitSeconds())
	} else {
		// 143 is a command ended by systemd's signal.
		fmt.Fprintf(&b, "Restart=always\nRestartSec=%d\nSuccessExitStatus=143\n", int(restartDelay.Seconds()))
	}
	if m := spec.GetMemoryMaxBytes(); m > 0 {
		fmt.Fprintf(&b, "MemoryMax=%d\n", m)
	}
	b.WriteString(sandboxOptions(spec, selinux))
	if !job { // a job's timer starts it
		b.WriteString("\n[Install]\nWantedBy=multi-user.target\n")
	}
	return b.String()
}

// serviceOptions run a Service file, as its account in the account's slice
// and cage, its output in the journal.
func serviceOptions(spec *agentv1.ProcessSpec, file string) string {
	// systemd signals only ik-cage, which passes the signal on to the
	// command in the cage and waits for it.
	return fmt.Sprintf(`User=%[1]s
Group=%[1]s
Slice=user-%[2]d.slice
StandardInput=file:%[3]s
StandardOutput=journal
StandardError=journal
SyslogIdentifier=%[4]s
ExecStart=%[5]s -service
KillMode=mixed
TimeoutStopSec=30
`, spec.GetAccount(), spec.GetUid(), file, spec.GetName(), cage.Path)
}

// sandboxOptions are the hardening around the cage; see processUnitFile.
func sandboxOptions(spec *agentv1.ProcessSpec, selinux bool) string {
	s := fmt.Sprintf(`UMask=0022
ProtectSystem=strict
ProtectHome=tmpfs
BindPaths=%s
PrivateTmp=yes
ProtectProc=invisible
NoNewPrivileges=yes
CapabilityBoundingSet=
RestrictRealtime=yes
LockPersonality=yes
ProtectKernelModules=yes
ProtectControlGroups=yes
ProtectClock=yes
SystemCallArchitectures=native
`, account.Home(spec.GetAccount()))
	if selinux {
		s += "SELinuxContext=system_u:system_r:unconfined_service_t:s0\n"
	}
	return s
}

// appsFirewallRules guards the apps' ports (ADR-0025, decision 3): on any
// of the server's own addresses, only root, the edge and the port's own
// account may connect to a port of the range, and the range is closed to
// the outside, as an app may listen on every address.
func appsFirewallRules(edgeUID *uint32, owners []portOwner) string {
	allowed := "0"
	if edgeUID != nil {
		allowed = "0, " + strconv.FormatUint(uint64(*edgeUID), 10)
	}
	elements := ""
	if len(owners) > 0 {
		pairs := make([]string, len(owners))
		for i, o := range owners {
			pairs[i] = fmt.Sprintf("%d . %d", o.port, o.uid)
		}
		elements = "\n\t\telements = { " + strings.Join(pairs, ", ") + " }"
	}
	return fmt.Sprintf(`#!/usr/sbin/nft -f
# Written by innkeeper-agent (ADR-0025): who may connect to the apps' ports.
table inet %[1]s
delete table inet %[1]s
table inet %[1]s {
	set owners {
		type inet_service . uid%[2]s
	}
	chain output {
		type filter hook output priority filter; policy accept;
		tcp dport %[3]d-%[4]d fib daddr type local meta skuid != { %[5]s } tcp dport . meta skuid != @owners reject with tcp reset
	}
	chain input {
		type filter hook input priority filter; policy accept;
		iifname != "lo" tcp dport %[3]d-%[4]d drop
	}
}
`, appsTable, elements, process.FirstPort, process.LastPort, allowed)
}

// appsFirewallUnit loads the rule at boot, before the web apps, which
// require it. Reloading replaces the whole table as one change.
const appsFirewallUnit = `# Written by innkeeper-agent (ADR-0025).
[Unit]
Description=Innkeeper: who may connect to the apps' ports
After=nftables.service firewalld.service

[Service]
Type=oneshot
RemainAfterExit=yes
ExecStart=` + nftProgram + ` -f ` + appsFirewallFile + `
ExecReload=` + nftProgram + ` -f ` + appsFirewallFile + `
ExecStop=` + nftProgram + ` delete table inet ` + appsTable + `

[Install]
WantedBy=multi-user.target
`

// unitState is what systemd says of a unit.
type unitState struct {
	// Active is ActiveState: active, activating, deactivating, inactive,
	// failed or reloading.
	Active string
	// Sub is SubState, such as running or auto-restart.
	Sub string
	// Result is how it last ended, such as exit-code or start-limit-hit.
	Result string
	// Restarts is NRestarts, the automatic restarts since it was started.
	Restarts int
	// Run is InvocationID, the ID of its last start; "" if it has none.
	Run string
	// Ended is whether its main process ended since the server started.
	Ended bool
	// Cgroup is its control group, from the root of the tree; "" if it has
	// none.
	Cgroup string
	// Queued is whether systemd is about to start or stop it, such as
	// between the two halves of a restart.
	Queued bool
}

// unitManager runs systemctl and journalctl; tests replace it.
type unitManager interface {
	Running() bool
	Systemctl(ctx context.Context, args ...string) error
	State(ctx context.Context, unit string) (unitState, error)
	// States returns those of several units at once.
	States(ctx context.Context, units []string) (map[string]unitState, error)
	// Journal returns the last lines of output of a run of a unit, or none.
	Journal(ctx context.Context, unit, run string, lines int) []string
	// ContainerJournal returns those of the container that a unit runs, or
	// without any, those of the programs that start it.
	ContainerJournal(ctx context.Context, unit, run, name string, lines int) []string
	// Log returns a unit's last lines of output with their times, oldest
	// first; with a run's invocation ID, that run's only.
	Log(ctx context.Context, unit, run string, lines int) ([]logEntry, error)
	// ContainerLog is Log for a unit that runs a container of that name.
	ContainerLog(ctx context.Context, unit, name string, lines int) ([]logEntry, error)
	// Runs returns the last runs of a job's service, newest first.
	Runs(ctx context.Context, unit string, n int) ([]jobRun, error)
}

// systemctlUnits is the real unitManager.
type systemctlUnits struct{ root string }

func (u systemctlUnits) Running() bool { return systemdManager(u).Running() }

func (systemctlUnits) Systemctl(ctx context.Context, args ...string) error {
	return run(ctx, "systemctl", args...)
}

// unitProperties are what parseUnitState reads.
const unitProperties = "--property=Id,ActiveState,SubState,Result,NRestarts,InvocationID,ExecMainExitTimestampMonotonic,ControlGroup,Job"

func (systemctlUnits) State(ctx context.Context, unit string) (unitState, error) {
	out, err := output(ctx, "systemctl", "show", unitProperties, "--", unit)
	if err != nil {
		return unitState{}, err
	}
	return parseUnitState(out), nil
}

func (systemctlUnits) States(ctx context.Context, units []string) (map[string]unitState, error) {
	states := make(map[string]unitState, len(units))
	if len(units) == 0 {
		return states, nil
	}
	out, err := output(ctx, "systemctl", append([]string{"show", unitProperties, "--"}, units...)...)
	if err != nil {
		return nil, err
	}
	// One block of lines per unit, in the order asked for.
	for i, block := range strings.Split(strings.TrimSpace(out), "\n\n") {
		if i < len(units) && strings.Contains("\n"+block+"\n", "\nId="+units[i]+"\n") {
			states[units[i]] = parseUnitState(block)
		}
	}
	if len(states) != len(units) {
		return nil, fmt.Errorf("systemd answered for %d of %d units", len(states), len(units))
	}
	return states, nil
}

func (systemctlUnits) Journal(ctx context.Context, unit, run string, n int) []string {
	// The process's own lines: with --unit, systemd's lines about it would
	// push them out.
	out, err := output(ctx, "journalctl", "_SYSTEMD_UNIT="+unit, "_SYSTEMD_INVOCATION_ID="+run, "--lines="+strconv.Itoa(n), "--output=cat", "--no-pager", "--quiet")
	if err != nil {
		return nil
	}
	return outputTail(out, n)
}

func (u systemctlUnits) ContainerJournal(ctx context.Context, unit, run, name string, n int) []string {
	// conmon writes the container's lines with its name. Empty ones say
	// nothing in a status.
	out, err := output(ctx, "journalctl", "CONTAINER_NAME="+name, "_SYSTEMD_INVOCATION_ID="+run, "--lines="+strconv.Itoa(3*n), "--output=cat", "--no-pager", "--quiet")
	if lines := outputTail(withoutEmpty(out), n); err == nil && len(lines) > 0 {
		return lines
	}
	return u.Journal(ctx, unit, run, n)
}

// withoutEmpty leaves out empty lines.
func withoutEmpty(s string) string {
	lines := slices.DeleteFunc(strings.Split(s, "\n"), func(l string) bool { return strings.TrimSpace(l) == "" })
	return strings.Join(lines, "\n")
}

// parseUnitState reads systemctl show's KEY=VALUE lines.
func parseUnitState(out string) unitState {
	var st unitState
	for l := range strings.SplitSeq(out, "\n") {
		k, v, _ := strings.Cut(l, "=")
		switch k {
		case "ActiveState":
			st.Active = v
		case "SubState":
			st.Sub = v
		case "Result":
			st.Result = v
		case "NRestarts":
			st.Restarts, _ = strconv.Atoi(v)
		case "InvocationID":
			st.Run = v
		case "ExecMainExitTimestampMonotonic":
			st.Ended = v != "" && v != "0"
		case "ControlGroup":
			st.Cgroup = v
		case "Job":
			st.Queued = v != "" && v != "0"
		}
	}
	return st
}

// outputTail returns the last n lines of out, each cut to 200 bytes of
// text, for a status message.
func outputTail(out string, n int) []string {
	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	if len(lines) == 1 && lines[0] == "" {
		return nil
	}
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	for i, l := range lines {
		l = strings.ToValidUTF8(l, "?")
		if len(l) > 200 {
			l = strings.ToValidUTF8(l[:200], "") + "…"
		}
		lines[i] = l
	}
	return lines
}
