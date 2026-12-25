// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
	"unicode/utf8"

	"google.golang.org/protobuf/types/known/timestamppb"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/cage"
	"github.com/yacineoualid/innkeeper/internal/hosting/process"
)

// fakeUnits records systemctl's calls and answers with set states.
type fakeUnits struct {
	running bool
	calls   []string
	states  map[string]unitState
	journal []string
	log     []logEntry
	// runs are what each read of a job's runs answers, in turn; the last
	// one stays.
	runs [][]jobRun
	// fail makes a systemctl verb fail.
	fail map[string]error
	// started is called after a unit started.
	started func(unit string)
}

func (f *fakeUnits) Running() bool { return f.running }

func (f *fakeUnits) Systemctl(_ context.Context, args ...string) error {
	f.calls = append(f.calls, strings.Join(args, " "))
	if err := f.fail[args[0]]; err != nil {
		return err
	}
	args = slices.DeleteFunc(slices.Clone(args), func(a string) bool { return a == "--no-block" })
	if args[0] == "stop" {
		for _, u := range args[1:] {
			f.states[u] = unitState{Active: "inactive", Sub: "dead"}
		}
	}
	if len(args) == 2 {
		switch args[0] {
		case "start", "restart", "reload-or-restart":
			f.states[args[1]] = unitState{Active: "active", Sub: "running"}
			if strings.HasSuffix(args[1], ".timer") {
				f.states[args[1]] = unitState{Active: "active", Sub: "waiting"}
			}
			if f.started != nil {
				f.started(args[1])
			}
		}
	}
	return nil
}

func (f *fakeUnits) State(_ context.Context, unit string) (unitState, error) {
	if st, ok := f.states[unit]; ok {
		return st, nil
	}
	return unitState{Active: "inactive", Sub: "dead"}, nil
}

func (f *fakeUnits) States(ctx context.Context, units []string) (map[string]unitState, error) {
	out := map[string]unitState{}
	for _, u := range units {
		out[u], _ = f.State(ctx, u)
	}
	return out, nil
}

func (f *fakeUnits) Journal(_ context.Context, _, run string, _ int) []string {
	if run != "last" {
		return nil
	}
	return f.journal
}

func (f *fakeUnits) ContainerJournal(ctx context.Context, unit, run, _ string, n int) []string {
	return f.Journal(ctx, unit, run, n)
}

func (f *fakeUnits) Runs(_ context.Context, unit string, n int) ([]jobRun, error) {
	f.calls = append(f.calls, "runs "+unit+" "+strconv.Itoa(n))
	if len(f.runs) == 0 {
		return nil, nil
	}
	out := slices.Clone(f.runs[0])
	if len(f.runs) > 1 {
		f.runs = f.runs[1:]
	}
	return out, nil
}

func (f *fakeUnits) Log(_ context.Context, unit, run string, n int) ([]logEntry, error) {
	f.calls = append(f.calls, strings.TrimSpace("log "+unit+" "+strconv.Itoa(n)+" "+run))
	out := f.log
	if len(out) > n {
		out = out[len(out)-n:]
	}
	return out, nil
}

func (f *fakeUnits) ContainerLog(ctx context.Context, unit, _ string, n int) ([]logEntry, error) {
	return f.Log(ctx, unit, "", n)
}

func (f *fakeUnits) take() []string {
	c := f.calls
	f.calls = nil
	return c
}

// fakeRuntimes records the runtimes asked for.
type fakeRuntimes struct {
	ensured []string
	err     error
	updated []string
	moves   map[string]bool
}

func (f *fakeRuntimes) Ensure(_ context.Context, name string) error {
	f.ensured = append(f.ensured, name)
	return f.err
}

func (f *fakeRuntimes) UpdateNode(_ context.Context, line string) (bool, error) {
	f.updated = append(f.updated, line)
	return f.moves[line], nil
}

// fakePorts answers who listens on ports and who holds them. An account
// with reserves takes a port again as often, once its process there is
// ended, unless the account is paused.
type fakePorts struct {
	listeners map[uint32][]uint32
	// bound are ports that an account holds without listening.
	bound    map[uint32]uint32
	hidden   bool // no process shows its sockets
	reserves map[uint32]int
	// lingers is in how many looks a socket is still there after its process
	// ended, which nobody shows then.
	lingers, ghosts int
	paused          map[uint32]bool
	calls           []string
}

func (f *fakePorts) Listeners(port uint32) ([]uint32, error) {
	if f.ghosts > 0 {
		f.ghosts--
		return append(slices.Clone(f.listeners[port]), 100001), nil
	}
	return f.listeners[port], nil
}

func (f *fakePorts) Holders(_ context.Context, ports map[uint32]bool) ([]holder, error) {
	var out []holder
	if f.hidden {
		return nil, nil
	}
	for port := range ports {
		for _, uid := range f.listeners[port] {
			out = append(out, holder{Port: port, UID: uid, PID: int(uid)})
		}
		if uid, ok := f.bound[port]; ok {
			out = append(out, holder{Port: port, UID: uid, PID: int(uid)})
		}
	}
	return out, nil
}

func (f *fakePorts) End(_ context.Context, h holder) error {
	f.calls = append(f.calls, fmt.Sprintf("end %d %d", h.UID, h.PID))
	f.ghosts = f.lingers
	delete(f.bound, h.Port)
	f.listeners[h.Port] = slices.DeleteFunc(slices.Clone(f.listeners[h.Port]), func(uid uint32) bool { return uid == h.UID })
	if f.reserves[h.UID] > 0 && !f.paused[h.UID] {
		f.reserves[h.UID]--
		f.listeners[h.Port] = append(f.listeners[h.Port], h.UID)
	}
	return nil
}

func (f *fakePorts) Pause(_ context.Context, uid uint32) error {
	f.calls = append(f.calls, fmt.Sprintf("pause %d", uid))
	if f.paused == nil {
		f.paused = map[uint32]bool{}
	}
	f.paused[uid] = true
	return nil
}

func (f *fakePorts) Resume(_ context.Context, uid uint32) error {
	f.calls = append(f.calls, fmt.Sprintf("resume %d", uid))
	delete(f.paused, uid)
	return nil
}

func (f *fakePorts) take() []string {
	c := f.calls
	f.calls = nil
	return c
}

func processObject(name, kind string, port uint32, deleted bool, env ...string) *agentv1.DesiredObject {
	spec := &agentv1.ProcessSpec{
		Account: "shop", Uid: 100000, Name: name, Kind: kind, Command: `node server.js --name "a b" $HOME 100%`,
		Folder: "/home/shop/apps/api", Port: port,
	}
	for i := 0; i+1 < len(env); i += 2 {
		spec.Environment = append(spec.Environment, &agentv1.EnvironmentEntry{
			Name: env[i], Value: &agentv1.SealedValue{Value: env[i+1]},
		})
	}
	if kind == process.KindScheduled {
		spec.Calendar, spec.TimeLimitSeconds = []string{"*-*-13 02:30:00 Europe/Paris", "Fri *-*-* 02:30:00 Europe/Paris"}, 3600
	}
	return &agentv1.DesiredObject{
		Kind: process.Kind, Id: "p-" + name, Generation: 1, Deleted: deleted,
		Spec: &agentv1.DesiredObject_Process{Process: spec},
	}
}

type processTest struct {
	p        *processes
	units    *fakeUnits
	ports    *fakePorts
	runtimes *fakeRuntimes
	users    *fakeUsers
	objects  []*agentv1.DesiredObject
	now      time.Time
	probes   map[uint32]error
	asked    []string
}

func newProcessTest(t *testing.T) *processTest {
	t.Helper()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "usr/sbin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, nftProgram), nil, 0o755); err != nil { //nolint:gosec // a stand-in program
		t.Fatal(err)
	}
	pt := &processTest{
		units:    &fakeUnits{running: true, states: map[string]unitState{}},
		ports:    &fakePorts{listeners: map[uint32][]uint32{}},
		runtimes: &fakeRuntimes{moves: map[string]bool{}},
		users:    newFakeUsers(root),
		now:      time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC),
		probes:   map[uint32]error{},
	}
	pt.users.users["shop"] = User{Name: "shop", UID: 100000}
	pt.users.users["innkeeper-edge"] = User{Name: "innkeeper-edge", UID: 996}
	pt.p = &processes{
		root: root, units: pt.units, users: pt.users, runtimes: pt.runtimes,
		isRoot:     func() bool { return true },
		selinux:    func() bool { return false },
		probe:      func(_ context.Context, port uint32, _, _ string) error { return pt.probes[port] },
		guardCheck: func(context.Context) bool { return true },
		now:        func() time.Time { return pt.now },
		log:        slog.New(slog.DiscardHandler),
	}
	pt.p.ports = &portKeeper{table: pt.ports, units: pt.units, log: pt.p.log}
	pt.p.useDesired(func(string) []*agentv1.DesiredObject { return pt.objects })
	pt.p.useRequeue(func(kind, id string) { pt.asked = append(pt.asked, kind+"/"+id) })
	return pt
}

func (pt *processTest) file(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(pt.p.root, name)) //nolint:gosec // a test path
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestProcessesApply(t *testing.T) {
	// The agent's service runs with UMask=0077; modes must not depend on it.
	old := syscall.Umask(0o077)
	defer syscall.Umask(old)
	pt := newProcessTest(t)
	api := processObject("api", process.KindWeb, 21000, false, "DB", "project", "KEY", "s3cret\nline", "DB", "own")
	worker := processObject("queue", process.KindWorker, 0, false)
	pt.objects = []*agentv1.DesiredObject{api, worker}
	unit := "innkeeper-proc-shop-api.service"

	if r := pt.p.Apply(bg, api); r.State != agentv1.ObjectState_OBJECT_STATE_READY {
		t.Fatalf("Apply = %+v", r)
	}
	if calls := pt.units.take(); !slices.Equal(calls, []string{
		"daemon-reload", "reload-or-restart " + AppsFirewallUnit, "reset-failed " + unit, "restart " + unit,
	}) {
		t.Errorf("calls %q", calls)
	}

	// The Service: only root reads it; the process's own value wins.
	svcPath := filepath.Join(pt.p.root, "etc/innkeeper/processes/shop/api.json")
	for _, p := range []string{filepath.Dir(filepath.Dir(svcPath)), filepath.Dir(svcPath)} {
		if fi, err := os.Stat(p); err != nil || fi.Mode().Perm() != 0o700 {
			t.Errorf("%s: %v %v", p, fi, err)
		}
	}
	if fi, err := os.Stat(svcPath); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("service file: %v %v", fi, err)
	}
	f, err := os.Open(svcPath) //nolint:gosec // a test path
	if err != nil {
		t.Fatal(err)
	}
	s, err := cage.ReadService(f)
	_ = f.Close()
	if err != nil {
		t.Fatal(err)
	}
	wantEnv := map[string]string{"PORT": "21000", "HOST": "127.0.0.1", "DB": "own", "KEY": "s3cret\nline"}
	if s.Command != api.GetProcess().GetCommand() || s.Folder != "/home/shop/apps/api" || !mapsEqual(s.Env, wantEnv) {
		t.Errorf("service %+v", s)
	}

	// The unit holds none of what people wrote, and starts at boot.
	u := pt.file(t, "etc/systemd/system/"+unit)
	for _, want := range []string{
		"User=shop\n", "Group=shop\n", "Slice=user-100000.slice\n", "ExecStart=/usr/libexec/innkeeper/ik-cage -service\n",
		"StandardInput=file:/etc/innkeeper/processes/shop/api.json\n", "Restart=always\n", "RestartSec=5\n",
		"StartLimitBurst=5\n", "StartLimitIntervalSec=300\n", "KillMode=mixed\n", "Requires=" + AppsFirewallUnit + "\n",
		"BindPaths=/home/shop\n", "ProtectHome=tmpfs\n", "NoNewPrivileges=yes\n", "WantedBy=multi-user.target\n",
	} {
		if !strings.Contains(u, want) {
			t.Errorf("the unit has no %q:\n%s", want, u)
		}
	}
	for _, never := range []string{"node", "s3cret", "apps/api", "ProtectKernelTunables", "ProtectKernelLogs", "ProtectHostname", "SELinuxContext", "MemoryMax", "RestrictSUIDSGID"} {
		if strings.Contains(u, never) {
			t.Errorf("the unit has %q:\n%s", never, u)
		}
	}
	if target, err := os.Readlink(filepath.Join(pt.p.root, wantsDir, unit)); err != nil || target != "/etc/systemd/system/"+unit {
		t.Errorf("enabled: %q %v", target, err)
	}

	// The rule on the ports names the web app and the edge, not the worker.
	rules := pt.file(t, appsFirewallFile)
	if !strings.Contains(rules, "elements = { 21000 . 100000 }") || !strings.Contains(rules, "meta skuid != { 0, 996 }") {
		t.Errorf("rules:\n%s", rules)
	}
	if !strings.Contains(pt.file(t, "etc/systemd/system/"+AppsFirewallUnit), "ExecReload=/usr/sbin/nft -f /etc/innkeeper/apps-firewall.nft\n") {
		t.Error("the rule's unit does not reload it")
	}

	// Nothing changed: nothing is done.
	if r := pt.p.Apply(bg, api); r.State != agentv1.ObjectState_OBJECT_STATE_READY {
		t.Fatalf("Apply again = %+v", r)
	}
	if calls := pt.units.take(); len(calls) != 0 {
		t.Errorf("calls %q", calls)
	}

	// A new value restarts it; stopped by someone, it is started.
	api = processObject("api", process.KindWeb, 21000, false, "DB", "changed")
	pt.objects[0] = api
	pt.p.Apply(bg, api)
	if calls := pt.units.take(); !slices.Equal(calls, []string{"reset-failed " + unit, "restart " + unit}) {
		t.Errorf("after a change: %q", calls)
	}
	pt.units.states[unit] = unitState{Active: "inactive", Sub: "dead"}
	pt.p.Apply(bg, api)
	if calls := pt.units.take(); !slices.Equal(calls, []string{"reset-failed " + unit, "start " + unit}) {
		t.Errorf("after a stop: %q", calls)
	}

	// Restarting after it ended: Degraded, with its last lines.
	pt.units.journal = []string{"Error: Cannot find module 'express'"}
	pt.units.states[unit] = unitState{Active: "activating", Sub: "auto-restart", Result: "exit-code", Restarts: 2, Run: "last"}
	if r := pt.p.Apply(bg, api); r.Reason != "Restarting" || !strings.Contains(r.Message, "Cannot find module") || !strings.Contains(r.Message, "2 times") {
		t.Errorf("restarting: %+v", r)
	}
	// systemd stopped trying: Failed, and the agent starts it again only
	// after failedRetry.
	pt.units.states[unit] = unitState{Active: "failed", Sub: "failed", Result: "exit-code", Restarts: startBurst, Run: "last"}
	pt.units.take()
	if r := pt.p.Apply(bg, api); r.State != agentv1.ObjectState_OBJECT_STATE_FAILED || r.Reason != "Stopped" || !strings.Contains(r.Message, "Cannot find module") ||
		!strings.Contains(r.Message, "it stopped 5 times within 5 minutes") {
		t.Errorf("failed: %+v", r)
	}
	if calls := pt.units.take(); len(calls) != 0 {
		t.Errorf("started again at once: %q", calls)
	}
	pt.now = pt.now.Add(failedRetry)
	pt.p.Apply(bg, api)
	if calls := pt.units.take(); !slices.Equal(calls, []string{"reset-failed " + unit, "start " + unit}) {
		t.Errorf("after %v: %q", failedRetry, calls)
	}

	// A worker has no port, and does not need the rule on the ports.
	if r := pt.p.Apply(bg, worker); r.State != agentv1.ObjectState_OBJECT_STATE_READY {
		t.Fatalf("worker: %+v", r)
	}
	if u := pt.file(t, "etc/systemd/system/innkeeper-proc-shop-queue.service"); strings.Contains(u, "Requires=") {
		t.Errorf("worker unit:\n%s", u)
	}
	if s := pt.file(t, "etc/innkeeper/processes/shop/queue.json"); strings.Contains(s, "PORT") {
		t.Errorf("worker service: %s", s)
	}
}

func mapsEqual(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if w, ok := b[k]; !ok || w != v {
			return false
		}
	}
	return true
}

func TestProcessesApplyRefusals(t *testing.T) {
	pt := newProcessTest(t)
	web := processObject("api", process.KindWeb, 21000, false)
	pt.objects = []*agentv1.DesiredObject{web}

	for name, mutate := range map[string]func(*agentv1.ProcessSpec){
		"no schedule":           func(s *agentv1.ProcessSpec) { s.Calendar = nil },
		"another setting in it": func(s *agentv1.ProcessSpec) { s.Calendar = []string{"daily\nUnit=ssh.service"} },
		"a specifier in it":     func(s *agentv1.ProcessSpec) { s.Calendar = []string{"%H"} },
		"no time limit":         func(s *agentv1.ProcessSpec) { s.TimeLimitSeconds = 0 },
		"a time limit of days":  func(s *agentv1.ProcessSpec) { s.TimeLimitSeconds = 86401 },
	} {
		job := processObject("nightly", process.KindScheduled, 0, false)
		mutate(job.GetProcess())
		if r := pt.p.Apply(bg, job); r.Reason != "BadSpec" {
			t.Errorf("%s: %+v", name, r)
		}
	}
	old := processObject("api", process.KindWeb, 21000, false)
	old.GetProcess().Runtime = "node-18"
	if r := pt.p.Apply(bg, old); r.Reason != "BadSpec" || !strings.Contains(r.Message, "node-18") {
		t.Errorf("an unknown runtime: %+v", r)
	}
	sealed := processObject("api", process.KindWeb, 21000, false, "KEY", "")
	sealed.GetProcess().Environment[0].Value.Sealed = []byte("sealed")
	if r := pt.p.Apply(bg, sealed); r.Reason != "SealedSecret" {
		t.Errorf("sealed: %+v", r)
	}
	for name, mutate := range map[string]func(*agentv1.ProcessSpec){
		"folder outside the home": func(s *agentv1.ProcessSpec) { s.Folder = "/home/other" },
		"folder with dots":        func(s *agentv1.ProcessSpec) { s.Folder = "/home/shop/../other" },
		"two lines":               func(s *agentv1.ProcessSpec) { s.Command = "true\nExecStartPre=+/bin/sh" },
		"port outside the range":  func(s *agentv1.ProcessSpec) { s.Port = 8008 },
		"a worker with a port":    func(s *agentv1.ProcessSpec) { s.Kind = process.KindWorker },
		"a reserved variable": func(s *agentv1.ProcessSpec) {
			s.Environment = []*agentv1.EnvironmentEntry{{Name: "PATH", Value: &agentv1.SealedValue{Value: "/tmp"}}}
		},
		"a bad name":     func(s *agentv1.ProcessSpec) { s.Name = "../x" },
		"a small memory": func(s *agentv1.ProcessSpec) { s.MemoryMaxBytes = 1 << 20 },
	} {
		obj := processObject("api", process.KindWeb, 21000, false)
		mutate(obj.GetProcess())
		if r := pt.p.Apply(bg, obj); r.Reason != "BadSpec" {
			t.Errorf("%s: %+v", name, r)
		}
	}
	if calls := pt.units.take(); len(calls) != 0 {
		t.Errorf("refused specs ran %q", calls)
	}

	delete(pt.users.users, "shop")
	if r := pt.p.Apply(bg, web); r.Reason != "AccountNotReady" {
		t.Errorf("no account: %+v", r)
	}
	pt.users.users["shop"] = User{Name: "shop", UID: 100000}
	if err := os.Remove(filepath.Join(pt.p.root, nftProgram)); err != nil {
		t.Fatal(err)
	}
	if r := pt.p.Apply(bg, web); r.Reason != "PortGuard" || !strings.Contains(r.Message, "nftables") {
		t.Errorf("no nft: %+v", r)
	}
	pt.units.running = false
	if r := pt.p.Apply(bg, web); r.Reason != "NoSystemd" {
		t.Errorf("no systemd: %+v", r)
	}
	pt.p.isRoot = func() bool { return false }
	if r := pt.p.Apply(bg, web); r.Reason != "NotRoot" {
		t.Errorf("not root: %+v", r)
	}
}

func TestProcessUnitFileOptions(t *testing.T) {
	obj := processObject("api", process.KindWeb, 21000, false)
	obj.GetProcess().MemoryMaxBytes = 256 << 20
	u := processUnitFile(obj.GetProcess(), true)
	if !strings.Contains(u, "MemoryMax=268435456\n") || !strings.Contains(u, "SELinuxContext=system_u:system_r:unconfined_service_t:s0\n") {
		t.Errorf("unit:\n%s", u)
	}
}

func TestProcessesDelete(t *testing.T) {
	pt := newProcessTest(t)
	api := processObject("api", process.KindWeb, 21000, false)
	web := processObject("web", process.KindWeb, 21001, false)
	pt.objects = []*agentv1.DesiredObject{api, web}
	for _, o := range pt.objects {
		if r := pt.p.Apply(bg, o); r.State != agentv1.ObjectState_OBJECT_STATE_READY {
			t.Fatalf("Apply = %+v", r)
		}
	}
	pt.units.take()

	// Its secrets come sealed, as the control plane opens none for it.
	gone := processObject("api", process.KindWeb, 21000, true, "KEY", "")
	gone.GetProcess().GetEnvironment()[0].Value = &agentv1.SealedValue{Sealed: []byte("sealed"), Aad: []byte("aad")}
	pt.objects[0] = gone
	if r := pt.p.Delete(bg, gone); r.State != agentv1.ObjectState_OBJECT_STATE_DELETED {
		t.Fatalf("Delete = %+v", r)
	}
	unit := "innkeeper-proc-shop-api.service"
	if calls := pt.units.take(); !slices.Equal(calls, []string{
		"stop " + unit, "daemon-reload", "reset-failed " + unit, "reload-or-restart " + AppsFirewallUnit,
	}) {
		t.Errorf("calls %q", calls)
	}
	for _, f := range []string{"etc/systemd/system/" + unit, wantsDir + "/" + unit, "etc/innkeeper/processes/shop/api.json"} {
		if _, err := os.Lstat(filepath.Join(pt.p.root, f)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s is left: %v", f, err)
		}
	}
	if rules := pt.file(t, appsFirewallFile); strings.Contains(rules, "21000") || !strings.Contains(rules, "21001 . 100000") {
		t.Errorf("rules:\n%s", rules)
	}
	// Again: nothing is left to do.
	if r := pt.p.Delete(bg, gone); r.State != agentv1.ObjectState_OBJECT_STATE_DELETED {
		t.Fatalf("Delete again = %+v", r)
	}
	// Any other process needs them opened.
	gone.Deleted = false
	if r := pt.p.Apply(bg, gone); r.Reason != "SealedSecret" {
		t.Errorf("Apply with a sealed secret = %+v", r)
	}
}

func TestAppsFirewallRules(t *testing.T) {
	edge := uint32(996)
	rules := appsFirewallRules(&edge, []portOwner{{21000, 100000}, {21001, 100001}})
	for _, want := range []string{
		"elements = { 21000 . 100000, 21001 . 100001 }",
		"tcp dport 20000-29999 fib daddr type local meta skuid != { 0, 996 } tcp dport . meta skuid != @owners reject with tcp reset",
		`iifname != "lo" tcp dport 20000-29999 drop`,
	} {
		if !strings.Contains(rules, want) {
			t.Errorf("no %q in\n%s", want, rules)
		}
	}
	empty := appsFirewallRules(nil, nil)
	if strings.Contains(empty, "elements") || !strings.Contains(empty, "meta skuid != { 0 }") {
		t.Errorf("without apps or edge:\n%s", empty)
	}
	// nft checks them where it can.
	if os.Geteuid() != 0 {
		return
	}
	if _, err := exec.LookPath("nft"); err != nil {
		return
	}
	for _, r := range []string{rules, empty} {
		f := filepath.Join(t.TempDir(), "rules.nft")
		if err := os.WriteFile(f, []byte(r), 0o600); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.CommandContext(bg, "nft", "-c", "-f", f).CombinedOutput(); err != nil { //nolint:gosec // a test file
			if strings.Contains(string(out), "Operation not permitted") {
				t.Skip("nft may not check rules here")
			}
			t.Errorf("nft -c: %v: %s\n%s", err, out, r)
		}
	}
}

func TestCheckAll(t *testing.T) {
	pt := newProcessTest(t)
	api := processObject("api", process.KindWeb, 21000, false)
	worker := processObject("queue", process.KindWorker, 0, false)
	pt.objects = []*agentv1.DesiredObject{api, worker}
	for _, o := range pt.objects {
		pt.p.Apply(bg, o)
	}
	pt.units.take()
	unit := "innkeeper-proc-shop-api.service"
	pt.ports.listeners[21000] = []uint32{100000}

	// Healthy: nothing to report.
	pt.p.checkAll(bg)
	if len(pt.asked) != 0 || len(pt.units.take()) != 0 {
		t.Errorf("healthy: asked %q", pt.asked)
	}

	// Two failures are not enough; the third restarts it and shows it.
	pt.probes[21000] = errors.New("GET /healthz answered 500")
	pt.p.checkAll(bg)
	pt.p.checkAll(bg)
	if len(pt.asked) != 0 || len(pt.units.take()) != 0 {
		t.Errorf("after two failures: asked %q", pt.asked)
	}
	pt.p.checkAll(bg)
	if calls := pt.units.take(); !slices.Equal(calls, []string{"restart " + unit}) || !slices.Equal(pt.asked, []string{"process/p-api"}) {
		t.Errorf("third failure: calls %q, asked %q", calls, pt.asked)
	}
	if r := pt.p.Apply(bg, api); r.Reason != "HealthCheckFailing" || !strings.Contains(r.Message, "answered 500") {
		t.Errorf("status: %+v", r)
	}
	// Healthy again.
	pt.asked, pt.probes[21000] = nil, nil
	pt.p.checkAll(bg)
	if r := pt.p.Apply(bg, api); r.State != agentv1.ObjectState_OBJECT_STATE_READY || len(pt.asked) != 1 {
		t.Errorf("healthy again: %+v, asked %q", r, pt.asked)
	}

	// A unit that changed state is applied again.
	pt.asked = nil
	pt.units.states["innkeeper-proc-shop-queue.service"] = unitState{Active: "activating", Sub: "auto-restart"}
	pt.p.checkAll(bg)
	if !slices.Contains(pt.asked, "process/p-queue") {
		t.Errorf("asked %q", pt.asked)
	}

	// The rule gone: loaded again.
	pt.units.take()
	pt.p.guardCheck = func(context.Context) bool { return false }
	pt.p.checkAll(bg)
	if !slices.Contains(pt.units.take(), "reload-or-restart "+AppsFirewallUnit) {
		t.Error("the rule was not loaded again")
	}
	// On a new server, it may not be made yet: that is no reason to complain.
	if err := os.Remove(pt.p.path(filepath.Join(unitDir, AppsFirewallUnit))); err != nil {
		t.Fatal(err)
	}
	pt.p.checkAll(bg)
	if slices.Contains(pt.units.take(), "reload-or-restart "+AppsFirewallUnit) {
		t.Error("a rule was loaded that is not made yet")
	}
}

func TestParseListeners(t *testing.T) {
	table := `  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode
   0: 0100007F:5208 00000000:0000 0A 00000000:00000000 00:00000000 00000000 100000        0 41 1 0000000000000000 100 0 0 10 0
   1: 00000000:5208 00000000:0000 0A 00000000:00000000 00:00000000 00000000 100001        0 42 1 0000000000000000 100 0 0 10 0
   2: 0100007F:5208 0100007F:D431 01 00000000:00000000 00:00000000 00000000 100000        0 43 1 0000000000000000 20 4 30 10 -1
   3: 0100007F:1F48 00000000:0000 0A 00000000:00000000 00:00000000 00000000     0        0 44 1 0000000000000000 100 0 0 10 0
`
	got := parseListeners(table, 21000)
	if want := []uint32{100000, 100001}; !slices.Equal(got, want) {
		t.Errorf("listeners %v, want %v", got, want)
	}
}

// TestHealthHost: a web app's health is asked for a domain that it serves.
func TestHealthHost(t *testing.T) {
	pt := newProcessTest(t)
	api := processObject("api", process.KindWeb, 21000, false)
	mk := func(name string, s *agentv1.SiteSpec, domains ...string) *agentv1.DesiredObject {
		s.Name = name
		if s.Account == "" {
			s.Account = "shop"
		}
		for _, d := range domains {
			d, to, _ := strings.Cut(d, ">")
			s.Domains = append(s.Domains, &agentv1.SiteDomain{Name: d, RedirectTo: to})
		}
		return &agentv1.DesiredObject{Kind: "site", Id: "s-" + name, Spec: &agentv1.DesiredObject_Site{Site: s}}
	}
	routed := mk("blog", &agentv1.SiteSpec{Kind: "php", PathRoutes: []*agentv1.SitePathRoute{{Prefix: "/api", Port: 21000}}}, "blog.example.com")
	app := mk("shop", &agentv1.SiteSpec{Kind: "app", AppPort: 21000}, "www.shop.example.com>shop.example.com", "shop.example.com", "preview.example.net")
	others := []*agentv1.DesiredObject{
		mk("a", &agentv1.SiteSpec{Kind: "app", AppPort: 21001}, "a.example.com"),
		mk("b", &agentv1.SiteSpec{Kind: "app", AppPort: 21000, Account: "other"}, "b.example.com"),
		mk("c", &agentv1.SiteSpec{Kind: "static"}, "c.example.com"),
	}
	gone := mk("aa", &agentv1.SiteSpec{Kind: "app", AppPort: 21000}, "gone.example.com")
	gone.Deleted = true
	for want, sites := range map[string][]*agentv1.DesiredObject{
		"":                 {gone},
		"blog.example.com": {gone, routed},
		"shop.example.com": {routed, gone, app},
	} {
		pt.objects = append(append([]*agentv1.DesiredObject{api}, others...), sites...)
		if got := pt.p.healthHost(api.GetProcess()); got != want {
			t.Errorf("host %q, want %q", got, want)
		}
	}
}

func TestProbeApp(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/healthz":
			_, _ = io.WriteString(w, "ok")
		case "/moved":
			http.Redirect(w, r, "/elsewhere", http.StatusFound)
		case "/host": // as Django with ALLOWED_HOSTS
			if r.Host != "shop.example.com" {
				http.Error(w, "Invalid HTTP_HOST header", http.StatusBadRequest)
			}
		default:
			http.Error(w, "no", http.StatusServiceUnavailable)
		}
	}))
	defer srv.Close()
	_, portText, _ := net.SplitHostPort(srv.Listener.Addr().String())
	n, _ := strconv.ParseUint(portText, 10, 16)
	port := uint32(n)
	// A proxy in the agent's environment is not used.
	t.Setenv("HTTP_PROXY", "http://127.0.0.1:1")
	for path, ok := range map[string]bool{"": true, "/healthz": true, "/moved": true, "/broken": false} {
		if err := probeApp(bg, port, path, ""); (err == nil) != ok {
			t.Errorf("probe %q = %v", path, err)
		}
	}
	if err := probeApp(bg, port, "/host", ""); err == nil {
		t.Error("the address passed for the site's domain")
	}
	if err := probeApp(bg, port, "/host", "shop.example.com"); err != nil {
		t.Errorf("the site's domain: %v", err)
	}
	srv.Close()
	if err := probeApp(bg, port, "", ""); err == nil || !strings.Contains(err.Error(), "$PORT") {
		t.Errorf("closed port: %v", err)
	}
}

func TestParseUnitState(t *testing.T) {
	st := parseUnitState("ActiveState=activating\nSubState=auto-restart\nResult=exit-code\nNRestarts=3\nInvocationID=0a0b\n")
	if st != (unitState{Active: "activating", Sub: "auto-restart", Result: "exit-code", Restarts: 3, Run: "0a0b"}) {
		t.Errorf("state %+v", st)
	}
	lines := outputTail("a\nb\n"+strings.Repeat("x", 300)+"\n", 2)
	if len(lines) != 2 || lines[0] != "b" || !strings.HasSuffix(lines[1], "…") || len(lines[1]) > 210 {
		t.Errorf("tail %q", lines)
	}
	if outputTail("", 5) != nil {
		t.Error("empty output gave lines")
	}
}

func TestProcessesRuntimes(t *testing.T) {
	pt := newProcessTest(t)
	api := processObject("api", process.KindWeb, 21000, false, "PATH_EXTRA", "x")
	api.GetProcess().Runtime = "node-22"
	queue := processObject("queue", process.KindWorker, 0, false)
	queue.GetProcess().Runtime = "php-8.4"
	job := processObject("nightly", process.KindScheduled, 0, false)
	job.GetProcess().Runtime = "node-24"
	pt.objects = []*agentv1.DesiredObject{api, queue, job}

	// Not installable: Failed, with the reason, and nothing written.
	pt.runtimes.err = errors.New("the SHASUMS256.txt of Node.js 22.24.0 is not signed by a pinned releaser's key")
	if r := pt.p.Apply(bg, api); r.Reason != "RuntimeNotInstalled" || !strings.Contains(r.Message, "not signed") {
		t.Errorf("not installed: %+v", r)
	}
	if _, err := os.Stat(filepath.Join(pt.p.root, "etc/innkeeper/processes/shop/api.json")); err == nil {
		t.Error("the service was written without its runtime")
	}

	// Installed: its programs come first in PATH.
	pt.runtimes.err = nil
	for _, o := range pt.objects {
		if r := pt.p.Apply(bg, o); r.State != agentv1.ObjectState_OBJECT_STATE_READY {
			t.Fatalf("Apply = %+v", r)
		}
	}
	if !slices.Equal(pt.runtimes.ensured, []string{"node-22", "node-22", "php-8.4", "node-24"}) {
		t.Errorf("ensured %q", pt.runtimes.ensured)
	}
	f, err := os.Open(filepath.Join(pt.p.root, "etc/innkeeper/processes/shop/api.json"))
	if err != nil {
		t.Fatal(err)
	}
	s, err := cage.ReadService(f)
	_ = f.Close()
	if err != nil || s.Env["PATH"] != "/opt/innkeeper/runtimes/node-22/bin:/usr/local/bin:/usr/bin:/bin" {
		t.Errorf("service %+v, %v", s, err)
	}

	// A new Node.js release, checked once a day, restarts the line's
	// processes only; a job's next run uses it.
	pt.units.take()
	pt.runtimes.moves["22"], pt.runtimes.moves["24"] = true, true
	pt.p.updateRuntimes(bg)
	slices.Sort(pt.runtimes.updated)
	if calls := pt.units.take(); !slices.Equal(pt.runtimes.updated, []string{"22", "24"}) || !slices.Equal(calls, []string{"restart innkeeper-proc-shop-api.service"}) {
		t.Errorf("updated %q, calls %q", pt.runtimes.updated, calls)
	}
	pt.p.updateRuntimes(bg)
	if len(pt.runtimes.updated) != 2 {
		t.Errorf("checked again within a day: %q", pt.runtimes.updated)
	}
	pt.now = pt.now.Add(runtimeInterval)
	pt.runtimes.moves["22"] = false
	pt.p.updateRuntimes(bg)
	if len(pt.runtimes.updated) != 4 || len(pt.units.take()) != 0 {
		t.Errorf("a day later: updated %q", pt.runtimes.updated)
	}
}

// TestStoppedProcess: a process stopped as asked is stopped, does not start
// with the server, and is left alone; started again, it runs.
func TestStoppedProcess(t *testing.T) {
	pt := newProcessTest(t)
	api := processObject("api", process.KindWeb, 21000, false)
	pt.objects = []*agentv1.DesiredObject{api}
	unit := "innkeeper-proc-shop-api.service"
	link := filepath.Join(pt.p.root, wantsDir, unit)
	pt.p.Apply(bg, api)
	pt.units.take()

	stopped := processObject("api", process.KindWeb, 21000, false)
	stopped.GetProcess().Stopped = true
	pt.objects[0] = stopped
	if r := pt.p.Apply(bg, stopped); r.State != agentv1.ObjectState_OBJECT_STATE_READY {
		t.Fatalf("Apply = %+v", r)
	}
	if calls := pt.units.take(); !slices.Equal(calls, []string{"daemon-reload", "stop " + unit, "reset-failed " + unit}) {
		t.Errorf("calls %q", calls)
	}
	if _, err := os.Lstat(link); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("still starts at boot: %v", err)
	}
	// Left alone: no restart, no health check, no Node.js update.
	pt.p.Apply(bg, stopped)
	pt.probes[21000] = errors.New("down")
	for range healthFailures {
		pt.p.checkAll(bg)
	}
	stopped.GetProcess().Runtime = "node-22"
	pt.runtimes.moves["22"] = true
	pt.p.updateRuntimes(bg)
	if calls := pt.units.take(); slices.ContainsFunc(calls, func(c string) bool { return strings.HasPrefix(c, "start") || strings.HasPrefix(c, "restart") }) {
		t.Errorf("a stopped process was started: %q", calls)
	}

	// Started again.
	pt.objects[0] = api
	if r := pt.p.Apply(bg, api); r.State != agentv1.ObjectState_OBJECT_STATE_READY {
		t.Fatalf("Apply = %+v", r)
	}
	if calls := pt.units.take(); !slices.Equal(calls, []string{"daemon-reload", "reset-failed " + unit, "start " + unit}) {
		t.Errorf("calls %q", calls)
	}
	if target, err := os.Readlink(link); err != nil || target != filepath.Join(unitDir, unit) {
		t.Errorf("not linked again: %q %v", target, err)
	}
}

func TestProcessRequests(t *testing.T) {
	pt := newProcessTest(t)
	api := processObject("api", process.KindWeb, 21000, false)
	job := processObject("nightly", process.KindScheduled, 0, false)
	pt.objects = []*agentv1.DesiredObject{api, job}
	pt.p.Apply(bg, api)
	pt.units.take()
	t0 := time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC)
	for i := range 5 {
		pt.units.log = append(pt.units.log, logEntry{time: t0.Add(time.Duration(i) * time.Second), text: "line " + strconv.Itoa(i)})
	}
	ask := func(body any) *agentv1.AgentResponse {
		t.Helper()
		req := &agentv1.AgentRequest{}
		switch b := body.(type) {
		case *agentv1.ReadProcessLogRequest:
			req.Body = &agentv1.AgentRequest_ReadProcessLog{ReadProcessLog: b}
		case *agentv1.RestartProcessRequest:
			req.Body = &agentv1.AgentRequest_RestartProcess{RestartProcess: b}
		}
		resp, ok := pt.p.answer(bg, req)
		if !ok {
			t.Fatal("not answered")
		}
		return resp
	}

	// The end of the output; one line more is asked, to tell whether older
	// ones exist.
	got := ask(&agentv1.ReadProcessLogRequest{Account: "shop", Name: "api", Lines: 3}).GetReadProcessLog()
	if len(got.GetLines()) != 3 || got.GetLines()[0].GetText() != "line 2" || !got.GetTruncated() ||
		!got.GetLines()[2].GetTime().AsTime().Equal(t0.Add(4*time.Second)) {
		t.Errorf("log %v", got)
	}
	if calls := pt.units.take(); !slices.Equal(calls, []string{"log innkeeper-proc-shop-api.service 4"}) {
		t.Errorf("calls %q", calls)
	}
	if got := ask(&agentv1.ReadProcessLogRequest{Account: "shop", Name: "api", Lines: 10}).GetReadProcessLog(); len(got.GetLines()) != 5 || got.GetTruncated() {
		t.Errorf("whole log %v", got)
	}
	// Not an earlier process's of the same name.
	if got := ask(&agentv1.ReadProcessLogRequest{Account: "shop", Name: "api", Lines: 10, Since: timestamppb.New(t0.Add(3 * time.Second))}).GetReadProcessLog(); len(got.GetLines()) != 2 || got.GetLines()[0].GetText() != "line 3" || got.GetTruncated() {
		t.Errorf("since the process was made: %v", got)
	}
	for name, tc := range map[string]struct {
		req  any
		code agentv1.AgentError_Code
	}{
		"no lines":          {&agentv1.ReadProcessLogRequest{Account: "shop", Name: "api"}, agentv1.AgentError_CODE_INVALID},
		"too many lines":    {&agentv1.ReadProcessLogRequest{Account: "shop", Name: "api", Lines: 1001}, agentv1.AgentError_CODE_INVALID},
		"a bad name":        {&agentv1.ReadProcessLogRequest{Account: "shop", Name: "../x", Lines: 1}, agentv1.AgentError_CODE_INVALID},
		"a bad run":         {&agentv1.ReadProcessLogRequest{Account: "shop", Name: "api", Lines: 1, Run: "+"}, agentv1.AgentError_CODE_INVALID},
		"another account's": {&agentv1.ReadProcessLogRequest{Account: "other", Name: "api", Lines: 1}, agentv1.AgentError_CODE_NOT_FOUND},
		"no such process":   {&agentv1.RestartProcessRequest{Account: "shop", Name: "web"}, agentv1.AgentError_CODE_NOT_FOUND},
		"a scheduled job":   {&agentv1.RestartProcessRequest{Account: "shop", Name: "nightly"}, agentv1.AgentError_CODE_INVALID},
	} {
		if e := ask(tc.req).GetError(); e.GetCode() != tc.code {
			t.Errorf("%s: %v, want %v", name, e, tc.code)
		}
	}

	// A restart, which the status then shows.
	pt.asked = nil
	pt.units.take()
	var changed []string
	pt.p.pages = func(_ context.Context, acct string) { changed = append(changed, acct) }
	if resp := ask(&agentv1.RestartProcessRequest{Account: "shop", Name: "api"}); resp.GetRestartProcess() == nil {
		t.Fatalf("restart: %v", resp)
	}
	if calls := pt.units.take(); !slices.Equal(calls, []string{"reset-failed innkeeper-proc-shop-api.service", "restart innkeeper-proc-shop-api.service"}) {
		t.Errorf("calls %q", calls)
	}
	if !slices.Equal(pt.asked, []string{"process/p-api"}) {
		t.Errorf("asked %q", pt.asked)
	}
	if !slices.Equal(changed, []string{"shop"}) {
		t.Errorf("visitors see what it answers now: %q", changed)
	}
	// Not a stopped one.
	api.GetProcess().Stopped = true
	if e := ask(&agentv1.RestartProcessRequest{Account: "shop", Name: "api"}).GetError(); e.GetCode() != agentv1.AgentError_CODE_INVALID {
		t.Errorf("stopped: %v", e)
	}
	// Other requests are not the processes'.
	if _, ok := pt.p.answer(bg, &agentv1.AgentRequest{Body: &agentv1.AgentRequest_ReadSiteLog{}}); ok {
		t.Error("answered a site's request")
	}
}

func TestParseJournal(t *testing.T) {
	long := strings.Repeat("é", maxLogLine)
	in := `{"__REALTIME_TIMESTAMP":"1797843600000000","MESSAGE":"Started innkeeper-proc-shop-api.service"}
{"__REALTIME_TIMESTAMP":"1797843601000000","MESSAGE":[104,105,255,10]}
{"__REALTIME_TIMESTAMP":"1797843602000000","MESSAGE":null}
not JSON
{"__REALTIME_TIMESTAMP":"1797843603000000","MESSAGE":"` + long + `"}
{"__REALTIME_TIMESTAMP":"1797843604000000","MESSAGE":"one too many"}
`
	got, err := parseJournal(strings.NewReader(in), 4)
	if err != nil || len(got) != 4 {
		t.Fatalf("parseJournal = %v, %v", got, err)
	}
	if got[0].text != "Started innkeeper-proc-shop-api.service" || !got[0].time.Equal(time.UnixMicro(1797843600000000).UTC()) {
		t.Errorf("first %+v", got[0])
	}
	if got[1].text != "hi\uFFFD" || got[2].text != "" {
		t.Errorf("bytes %q, null %q", got[1].text, got[2].text)
	}
	if !strings.HasSuffix(got[3].text, "…") || len(got[3].text) > maxLogLine+len("…") || !utf8.ValidString(got[3].text) {
		t.Errorf("long line of %d bytes", len(got[3].text))
	}
}

// The rule on the ports covers container apps' too, whose web apps' it is.
func TestPortOwnersOfContainerApps(t *testing.T) {
	p := &processes{}
	removed := shopApp(1)
	removed.Id, removed.Deleted = "old", true
	p.useDesired(func(kind string) []*agentv1.DesiredObject {
		if kind == process.Kind {
			return []*agentv1.DesiredObject{processObject("api", process.KindWeb, 21000, false)}
		}
		return []*agentv1.DesiredObject{shopApp(1), removed}
	})
	if got := p.webApps(); !slices.Equal(got, []portOwner{{20001, 100000}, {21000, 100000}}) {
		t.Errorf("ports %v", got)
	}
}

// TestProcessAfterAFailure: a process whose new settings were written by a try
// that then failed is started again with them by the next one, and so is a
// job's timer, and the rule on the ports is loaded.
func TestProcessAfterAFailure(t *testing.T) {
	pt := newProcessTest(t)
	api, job := processObject("api", process.KindWeb, 21000, false, "DB", "one"), processObject("clean", process.KindScheduled, 0, false)
	pt.objects = []*agentv1.DesiredObject{api, job}
	apply := func(o *agentv1.DesiredObject, want agentv1.ObjectState) []string {
		t.Helper()
		if r := pt.p.Apply(bg, o); r.State != want {
			t.Fatalf("%s = %+v, want %v", o.GetId(), r, want)
		}
		return pt.units.take()
	}
	const isReady, hasFailed = agentv1.ObjectState_OBJECT_STATE_READY, agentv1.ObjectState_OBJECT_STATE_FAILED
	apply(api, isReady)
	apply(job, isReady)

	// The rule changes with a new app, and cannot be loaded at first.
	unit, timer := "innkeeper-proc-shop-api.service", processTimer(job.GetProcess())
	api = processObject("api", process.KindWeb, 21000, false, "DB", "two")
	pt.objects = []*agentv1.DesiredObject{api, job, processObject("more", process.KindWeb, 21001, false)}
	pt.units.fail = map[string]error{"reload-or-restart": errors.New("it is busy")}
	apply(api, hasFailed)
	pt.units.fail = nil
	if calls := apply(api, isReady); !slices.Contains(calls, "reload-or-restart "+AppsFirewallUnit) || !slices.Contains(calls, "restart "+unit) {
		t.Errorf("the app runs with its old environment, or without the rule: %q", calls)
	}
	// Its unit changes, and systemd cannot read it at first.
	job.GetProcess().Calendar = []string{"*-*-* 03:00:00"}
	pt.units.fail = map[string]error{"daemon-reload": errors.New("it is busy")}
	apply(job, hasFailed)
	pt.units.fail = nil
	if calls := apply(job, isReady); !slices.Contains(calls, "daemon-reload") || !slices.Contains(calls, "restart "+timer) {
		t.Errorf("the job keeps its old schedule: %q", calls)
	}
	for _, o := range []*agentv1.DesiredObject{api, job} {
		if calls := apply(o, isReady); len(calls) != 0 {
			t.Errorf("%s, once more: %q", o.GetId(), calls)
		}
	}
	// One that is stopped meanwhile is not started for it later.
	api = processObject("api", process.KindWeb, 21000, false, "DB", "three")
	api.GetProcess().Stopped = true
	apply(api, isReady)
	api = processObject("api", process.KindWeb, 21000, false, "DB", "three")
	if calls := apply(api, isReady); !slices.Contains(calls, "start "+unit) || slices.Contains(calls, "restart "+unit) {
		t.Errorf("started after a stop: %q", calls)
	}
}
