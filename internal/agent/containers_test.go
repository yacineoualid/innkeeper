// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"crypto/sha256"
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
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/agent/podman"
	"github.com/yacineoualid/innkeeper/internal/hosting/container"
)

// fakePodman has images and networks, and records what else it is asked.
type fakePodman struct {
	mu     sync.Mutex
	images map[string]bool
	// ids are the images' IDs, idOf for others; newer what a download gives
	// a name; and nameless the IDs whose names went to newer images. Those
	// in use cannot be removed.
	ids, newer map[string]string
	nameless   map[string]bool
	inUse      map[string]bool
	networks   map[string]string
	volumes    []string
	calls      []string
	// pulled is called before a download ends; its error is the download's.
	pulled func(ctx context.Context, image string) error
}

func (f *fakePodman) id(name string) string {
	if id := f.ids[name]; id != "" {
		return id
	}
	return idOf(name)
}

// idOf makes up an image's ID.
func idOf(name string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(name))) }

// inspect finds an image by its name or its ID.
func (f *fakePodman) inspect(ref string) (id string, ok bool) {
	if f.images[ref] {
		return f.id(ref), true
	}
	for name := range f.images {
		if f.id(name) == ref {
			return ref, true
		}
	}
	return ref, f.nameless[ref]
}

func (f *fakePodman) Podman(ctx context.Context, _ podman.Account, args ...string) (string, error) {
	line := strings.Join(args, " ")
	refuse := func(text string) (string, error) { return "", &podman.Error{Args: args, Text: text} }
	last := args[len(args)-1]
	if args[0] == "pull" {
		if f.pulled != nil {
			if err := f.pulled(ctx, last); err != nil {
				return refuse(err.Error())
			}
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		f.calls = append(f.calls, line)
		if id := f.newer[last]; id != "" && id != f.id(last) {
			if f.nameless == nil {
				f.nameless, f.ids = map[string]bool{}, map[string]string{}
			}
			f.nameless[f.id(last)] = true
			f.ids[last] = id
		}
		f.images[last] = true
		return "", nil
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	switch strings.Join(args[:2], " ") {
	case "image inspect":
		id, ok := f.inspect(last)
		if !ok {
			return refuse(last + ": image not known")
		}
		return `[{"Id":"` + id + `","Digest":"sha256:` + id + `","Created":"2026-12-01T10:00:00Z","Config":{"Entrypoint":["/init"]}}]`, nil
	case "network inspect":
		if s, ok := f.networks[last]; ok {
			return s + "\n", nil
		}
		return refuse("network " + last + ": network not found")
	case "network create":
		f.networks[last] = args[len(args)-2]
	case "network rm":
		delete(f.networks, last)
	case "image rm":
		id, ok := f.inspect(last)
		if !ok {
			return refuse(last + ": image not known")
		}
		if f.inUse[id] {
			return refuse("image used by 1: image is in use by a container")
		}
		maps.DeleteFunc(f.images, func(name string, _ bool) bool { return name == last || f.id(name) == last })
		delete(f.nameless, last)
	case "volume ls":
		return strings.Join(f.volumes, "\n"), nil
	case "volume rm":
		f.volumes = slices.DeleteFunc(f.volumes, func(v string) bool { return slices.Contains(args[3:], v) })
	}
	f.calls = append(f.calls, line)
	return "", nil
}

func (f *fakePodman) take() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	c := f.calls
	f.calls = nil
	return c
}

type containerHarness struct {
	*containerApps
	t       *testing.T
	root    string
	units   *fakeUnits
	podman  *fakePodman
	clock   time.Time
	apps    map[string]*agentv1.DesiredObject
	guards  int
	again   chan string
	healthy error
	table   *fakePorts
	listens map[uint32][]uint32
}

// alphaUser has the account that the tests' apps belong to.
func alphaUser(root string) *fakeUsers {
	u := newFakeUsers(root)
	u.users["alpha"] = User{Name: "alpha", UID: 100000, GID: 100000}
	return u
}

func newContainerHarness(t *testing.T) *containerHarness {
	t.Helper()
	root := t.TempDir()
	h := &containerHarness{
		t: t, root: root, clock: time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC),
		units:  &fakeUnits{running: true, states: map[string]unitState{}},
		podman: &fakePodman{images: map[string]bool{"docker.io/library/nginx:1": true, "docker.io/library/postgres:16": true}, networks: map[string]string{}},
		apps:   map[string]*agentv1.DesiredObject{}, again: make(chan string, 20),
	}
	for _, f := range []string{podman.Program, "/usr/bin/catatonit", "/usr/share/containers/seccomp.json"} {
		p := filepath.Join(root, f)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil { //nolint:gosec // a test's
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(`{"syscalls":[{"names":["read"]}]}`), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	h.containerApps = &containerApps{
		root:   root,
		host:   &podman.Host{Root: root, Ubuntu: true, Version: func(context.Context) (string, error) { return "podman version 5.8.2", nil }},
		podman: h.podman, units: h.units, isRoot: func() bool { return true },
		users: alphaUser(root),
		guard: func(context.Context) error { h.guards++; return nil },
		check: func(context.Context, string, uint32, string, string, podman.Health) error { return h.healthy },
		now:   func() time.Time { return h.clock },
		log:   slog.New(slog.DiscardHandler),
	}
	h.listens = map[uint32][]uint32{}
	h.table = &fakePorts{listeners: h.listens}
	h.ports = &portKeeper{table: h.table, units: h.units, log: h.log}
	h.useDesired(func(string) []*agentv1.DesiredObject {
		var out []*agentv1.DesiredObject
		for _, o := range h.apps {
			out = append(out, o)
		}
		return out
	})
	h.useRequeue(func(_, id string) { h.again <- id })
	return h
}

func (h *containerHarness) apply(o *agentv1.DesiredObject) Result {
	h.t.Helper()
	h.apps[o.GetId()] = o
	return h.Apply(context.Background(), o)
}

// news waits for an app to be asked for again, and applies it.
func (h *containerHarness) news() Result {
	h.t.Helper()
	select {
	case id := <-h.again:
		return h.Apply(context.Background(), h.apps[id])
	case <-time.After(5 * time.Second):
		h.t.Fatal("the app was not asked for again")
		return Result{}
	}
}

func (h *containerHarness) set(service string, st unitState) {
	h.units.states[podman.ServiceUnit("alpha", "shop", service)] = st
}

func (h *containerHarness) exists(name string) bool {
	_, err := os.Lstat(filepath.Join(h.root, name))
	return err == nil
}

// shopApp is an app of a web service that waits for its database.
func shopApp(generation int64) *agentv1.DesiredObject {
	return &agentv1.DesiredObject{Kind: container.Kind, Id: "shop", Generation: generation, Spec: &agentv1.DesiredObject_ContainerApp{ContainerApp: &agentv1.ContainerAppSpec{
		Account: "alpha", Uid: 100000, Name: "shop", IdBase: 1_000_000_000, IdCount: 65536, Network: 3,
		Services: []*agentv1.ContainerServiceSpec{
			{
				Name: "db", Image: "docker.io/library/postgres:16", Restart: "always",
				Environment: []*agentv1.ContainerVariable{{Name: "POSTGRES_PASSWORD", Parts: []*agentv1.SealedValue{{Value: "s3cret"}}}},
				Mounts:      []*agentv1.ContainerMount{{Kind: "volume", Source: "data", Target: "/data"}},
				HealthCheck: &agentv1.ContainerHealthCheck{Test: []string{"pg_isready"}, IntervalSeconds: 30, TimeoutSeconds: 5, Retries: 2},
			},
			{
				Name: "web", Image: "docker.io/library/nginx:1", Restart: "on-failure", Ports: []*agentv1.ContainerPort{{ContainerPort: 80, Port: 20001}},
				DependsOn: []*agentv1.ContainerDependency{{Service: "db", Condition: "healthy"}},
			},
		},
	}}}
}

const (
	dbUnit     = "innkeeper-ctr-alpha-shop.db.service"
	webUnit    = "innkeeper-ctr-alpha-shop.web.service"
	holderUnit = "innkeeper-ctr-alpha.service"
)

func TestContainerApp(t *testing.T) {
	h := newContainerHarness(t)
	h.host.Install = nil // Podman is there already
	r := h.apply(shopApp(1))
	if r.State != agentv1.ObjectState_OBJECT_STATE_DEGRADED || r.Reason != "Waiting" || !strings.Contains(r.Message, "web waits for db to be healthy") {
		t.Errorf("applied: %+v", r)
	}
	if got, want := h.units.take(), []string{
		"daemon-reload", "restart " + holderUnit,
		"reset-failed " + dbUnit + " " + webUnit, "restart --no-block " + dbUnit + " " + webUnit,
	}; !slices.Equal(got, want) {
		t.Errorf("systemctl:\n got %q\nwant %q", got, want)
	}
	if h.guards != 1 || h.podman.networks["shop.net"] != "10.223.3.0/24" || h.podman.networks["0.net"] != "10.223.0.0/24" {
		t.Errorf("guards %d, networks %v", h.guards, h.podman.networks)
	}
	for _, u := range []string{dbUnit, webUnit, holderUnit} {
		if !h.exists("etc/systemd/system/"+u) || !h.exists("etc/systemd/system/multi-user.target.wants/"+u) {
			t.Errorf("%s is not there, or does not start with the server", u)
		}
	}

	// They run: ready once the check passed. Podman is not asked again.
	h.set("db", unitState{Active: "active", Run: "1"})
	h.set("web", unitState{Active: "active", Run: "1"})
	h.units.states[holderUnit] = unitState{Active: "active"}
	h.podman.take()
	h.look(context.Background())
	for r = h.news(); r.State != agentv1.ObjectState_OBJECT_STATE_READY; r = h.news() {
		if r.Reason != "Starting" || !strings.Contains(r.Message, "db is starting: its health check has not passed yet") {
			t.Fatalf("before the check: %+v", r)
		}
	}
	if calls := h.podman.take(); len(calls) != 0 {
		t.Errorf("podman was asked %q", calls)
	}
	if calls := h.units.take(); len(calls) != 0 {
		t.Errorf("systemctl %q", calls)
	}

	// A change of the web service's leaves the database alone; a new
	// service is known by name at once, without a new start.
	o := shopApp(2)
	spec := o.GetContainerApp()
	spec.Services[1].Command = &agentv1.StringList{Values: []string{"nginx", "-g", "daemon off;"}}
	h.apply(o)
	if got := h.units.take(); !slices.Equal(got, []string{"daemon-reload", "reset-failed " + webUnit, "restart --no-block " + webUnit}) {
		t.Errorf("after a change: %q", got)
	}
	o = proto.CloneOf(o)
	o.Generation, spec = 3, o.GetContainerApp()
	spec.Services = append(spec.Services, &agentv1.ContainerServiceSpec{Name: "worker", Image: "docker.io/library/nginx:1", Restart: "no"})
	h.apply(o)
	worker := "innkeeper-ctr-alpha-shop.worker.service"
	if got := h.units.take(); !slices.Equal(got, []string{"daemon-reload", "reset-failed " + worker, "restart --no-block " + worker}) {
		t.Errorf("after a new service: %q", got)
	}
	b, err := os.ReadFile(filepath.Join(h.root, "etc/innkeeper/container-apps/alpha/shop/db.start.json"))
	if err != nil || !strings.Contains(string(b), `10.223.3.12\tworker`) {
		t.Errorf("the database does not know the worker: %s, %v", b, err)
	}
	// It ends well: finished, and not started again.
	h.set("worker", unitState{Active: "inactive", Ended: true, Result: "success"})
	if r := h.apply(o); r.State != agentv1.ObjectState_OBJECT_STATE_READY || len(h.units.take()) != 0 {
		t.Errorf("a finished service: %+v", r)
	}

	// A service that is gone from the file is removed, with its image if
	// nothing else uses it.
	o = proto.CloneOf(o)
	o.Generation, spec = 4, o.GetContainerApp()
	spec.Services = spec.Services[1:]
	spec.Services[0].DependsOn = nil
	h.podman.take()
	h.apply(o)
	if got := h.units.take(); !slices.Contains(got, "stop "+dbUnit) || h.exists("etc/systemd/system/"+dbUnit) || h.exists("etc/innkeeper/container-apps/alpha/shop/db.env") {
		t.Errorf("the removed service: %q", got)
	}
	if got := h.podman.take(); !slices.Equal(got, []string{"image rm docker.io/library/postgres:16"}) {
		t.Errorf("podman: %q", got)
	}
}

func TestContainerAppStates(t *testing.T) {
	h := newContainerHarness(t)
	h.apply(shopApp(1))
	running := unitState{Active: "active", Run: "1"}
	h.units.states[holderUnit] = running
	h.units.journal = []string{"cannot open x"}
	h.checks = nil // without a health check, for the first part
	const (
		ok       = agentv1.ObjectState_OBJECT_STATE_READY
		degraded = agentv1.ObjectState_OBJECT_STATE_DEGRADED
		failed   = agentv1.ObjectState_OBJECT_STATE_FAILED
	)
	for name, tc := range map[string]struct {
		db, web unitState
		state   agentv1.ObjectState
		reason  string
		says    string
	}{
		"running":  {running, running, ok, "", ""},
		"finished": {running, unitState{Active: "inactive", Ended: true, Result: "success"}, ok, "", ""},
		"starting": {unitState{Active: "activating", Sub: "start"}, running, degraded, "Starting", "the service db is starting"},
		"waiting":  {running, unitState{Active: "activating", Sub: "start-pre"}, degraded, "Waiting", "the service web waits for db to be healthy"},
		"restarting": {
			running,
			unitState{Active: "activating", Sub: "auto-restart", Result: "exit-code", Restarts: 2, Run: "last"},
			degraded, "Restarting",
			"the service web stopped (exit-code) and starts again in 5 seconds; systemd has started it again 2 times\ncannot open x",
		},
		"being restarted": {
			unitState{Active: "failed", Result: "exit-code", Run: "last", Queued: true},
			unitState{Active: "inactive", Ended: true, Result: "success", Queued: true},
			degraded, "Waiting", "the service web waits for db to be healthy; the service db is starting",
		},
		"stopped": {
			unitState{Active: "failed", Result: "exit-code", Restarts: 5, Run: "last"},
			unitState{Active: "activating", Sub: "start-pre"},
			failed, "ServiceStopped",
			"the service db stopped 5 times within 5 minutes, so systemd stopped trying; the agent starts it again 5 minutes after it last did; the service web waits for db to be healthy\ncannot open x",
		},
	} {
		h.set("db", tc.db)
		h.set("web", tc.web)
		r := h.apply(shopApp(1))
		if r.State != tc.state || r.Reason != tc.reason || r.Message != tc.says {
			t.Errorf("%s: %+v", name, r)
		}
	}
	// Stopped for good: started again after a while, not at once.
	h.units.take()
	h.set("db", unitState{Active: "failed", Result: "start-limit-hit"})
	h.set("web", running)
	h.apply(shopApp(1))
	if got := h.units.take(); len(got) != 0 {
		t.Errorf("at once: %q", got)
	}
	h.clock = h.clock.Add(failedRetry)
	h.apply(shopApp(1))
	if got := h.units.take(); !slices.Contains(got, "start --no-block "+dbUnit) {
		t.Errorf("after a while: %q", got)
	}
	// One that systemd stopped with its network's holder is started.
	h.set("db", unitState{Active: "inactive"})
	h.apply(shopApp(1))
	if got := h.units.take(); !slices.Contains(got, "start --no-block "+dbUnit) {
		t.Errorf("one that should run: %q", got)
	}
}

func TestContainerHealth(t *testing.T) {
	h := newContainerHarness(t)
	h.apply(shopApp(1))
	h.set("db", unitState{Active: "active", Run: "1"})
	h.set("web", unitState{Active: "active", Run: "1"})
	h.apply(shopApp(1))
	// look looks once, and waits for the check it starts, if any.
	look := func() {
		h.look(context.Background())
		h.checksGoing.Wait()
	}
	reason := func() string {
		for len(h.again) > 0 {
			<-h.again
		}
		r := h.apply(shopApp(1))
		return r.Reason + ": " + r.Message
	}
	// Failures before the first interval is over do not count.
	h.healthy = errors.New("no response")
	for range 5 {
		look()
		h.clock = h.clock.Add(containerLook)
	}
	if r := reason(); !strings.HasPrefix(r, "Starting: the service db is starting") {
		t.Errorf("at the start: %s", r)
	}
	// Then each does, once per interval.
	h.clock = h.clock.Add(30 * time.Second)
	look()
	look() // not due
	if r := reason(); !strings.HasPrefix(r, "Starting") {
		t.Errorf("after one failure: %s", r)
	}
	h.clock = h.clock.Add(30 * time.Second)
	look()
	if r := reason(); r != "Unhealthy: the service db does not pass its health check: no response" {
		t.Errorf("after two: %s", r)
	}
	h.healthy = nil
	h.clock = h.clock.Add(30 * time.Second)
	look()
	if r := reason(); r != ": " {
		t.Errorf("once it passes: %s", r)
	}
	// One failure is none; a new start begins again.
	h.healthy = errors.New("no response")
	h.clock = h.clock.Add(30 * time.Second)
	look()
	if r := reason(); r != ": " {
		t.Errorf("one failure later: %s", r)
	}
	h.set("db", unitState{Active: "active", Run: "2"})
	look()
	if r := reason(); !strings.HasPrefix(r, "Starting") {
		t.Errorf("after a new start: %s", r)
	}
}

// TestContainerChecksPerAccount: one account's slow checks leave another's
// alone.
func TestContainerChecksPerAccount(t *testing.T) {
	h := newContainerHarness(t)
	let := make(chan struct{})
	begun := make(chan string, 20)
	h.check = func(_ context.Context, account string, _ uint32, _, name string, _ podman.Health) error {
		begun <- account + " " + name
		if account == "alpha" {
			<-let
		}
		return nil
	}
	add := func(id, account string, uid uint32, services int) {
		o := shopApp(1)
		o.Id = id
		spec := o.GetContainerApp()
		spec.Account, spec.Uid, spec.Name = account, uid, id
		db := spec.GetServices()[0]
		spec.Services = nil
		for i := range services {
			s := proto.CloneOf(db)
			s.Name = fmt.Sprintf("db%d", i)
			spec.Services = append(spec.Services, s)
			unit := podman.ServiceUnit(account, id, s.GetName())
			h.units.states[unit] = unitState{Active: "active", Run: "1"}
			h.setCheck(unit, &podman.Health{Test: []string{"x"}, Interval: 30, Timeout: 30, Retries: 3})
		}
		h.apps[id] = o
	}
	add("slow", "alpha", 100000, 6)
	add("shop", "bravo", 100001, 1)
	h.look(context.Background())
	got := map[string]int{}
	for range checksAtOnce + 1 {
		who, _, _ := strings.Cut(<-begun, " ")
		got[who]++
	}
	h.look(context.Background()) // no more of alpha's
	if got["alpha"] != checksAtOnce || got["bravo"] != 1 || len(begun) != 0 {
		t.Errorf("checks %v, and %d more", got, len(begun))
	}
	close(let)
	h.checksGoing.Wait()
	if len(h.checking) != 0 {
		t.Errorf("still counted: %v", h.checking)
	}
}

// lockedUnits are units that several goroutines use.
type lockedUnits struct {
	unitManager
	mu sync.Mutex
}

func (l *lockedUnits) Systemctl(ctx context.Context, args ...string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.unitManager.Systemctl(ctx, args...)
}

func (l *lockedUnits) State(ctx context.Context, unit string) (unitState, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.unitManager.State(ctx, unit)
}

func (l *lockedUnits) States(ctx context.Context, units []string) (map[string]unitState, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.unitManager.States(ctx, units)
}

// TestContainerLanes works on four accounts' apps at the same time, as the
// worker's lanes do; the race detector looks at what they share.
func TestContainerLanes(t *testing.T) {
	h := newContainerHarness(t)
	h.containerApps.units = &lockedUnits{unitManager: h.units}
	h.guard = func(context.Context) error { return nil }
	users := newFakeUsers(h.root)
	h.users = users
	var objects []*agentv1.DesiredObject
	for i := range uint32(4) {
		name := fmt.Sprintf("acct%d", i)
		users.users[name] = User{Name: name, UID: 100000 + i, GID: 100000 + i}
		o := shopApp(1)
		o.Id = name
		spec := o.GetContainerApp()
		spec.Account, spec.Uid, spec.IdBase = name, 100000+i, spec.GetIdBase()+i*65536
		h.apps[o.GetId()] = o
		objects = append(objects, o)
	}
	all := func(f func(o *agentv1.DesiredObject)) {
		var wg sync.WaitGroup
		for _, o := range objects {
			wg.Go(func() { f(o) })
		}
		wg.Go(func() { h.look(context.Background()) })
		wg.Wait()
		h.checksGoing.Wait()
	}
	all(func(o *agentv1.DesiredObject) {
		if r := h.Apply(context.Background(), o); r.State != agentv1.ObjectState_OBJECT_STATE_DEGRADED || r.Reason != "Waiting" {
			t.Errorf("%s: %+v", o.GetId(), r)
		}
	})
	for _, o := range objects {
		if !h.exists("etc/systemd/system/" + podman.ServiceUnit(o.GetId(), "shop", "web")) {
			t.Errorf("%s has no service", o.GetId())
		}
	}
	all(func(o *agentv1.DesiredObject) {
		if r := h.Delete(context.Background(), o); r.State != agentv1.ObjectState_OBJECT_STATE_DELETED {
			t.Errorf("%s: %+v", o.GetId(), r)
		}
	})
}

func TestContainerImages(t *testing.T) {
	h := newContainerHarness(t)
	h.podman.images = map[string]bool{"docker.io/library/postgres:16": true}
	release := make(chan error)
	h.podman.pulled = func(ctx context.Context, _ string) error {
		select {
		case err := <-release:
			return err
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	o := shopApp(1)
	o.GetContainerApp().RegistryLogins = []*agentv1.RegistryLoginSpec{{Server: "docker.io", Username: "me", Password: &agentv1.SealedValue{Value: "tok"}}}
	if r := h.apply(o); r.Reason != "Downloading" || r.Message != "it downloads nginx:1; its services start once it is done" {
		t.Errorf("a missing image: %+v", r)
	}
	if h.exists("etc/systemd/system/" + webUnit) {
		t.Error("a unit without its image")
	}
	// Asked again meanwhile, it does not start a second download.
	if r := h.apply(o); r.Reason != "Downloading" {
		t.Errorf("meanwhile: %+v", r)
	}
	release <- errors.New("toomanyrequests: slow down")
	if r := h.news(); r.State != agentv1.ObjectState_OBJECT_STATE_FAILED || r.Reason != "ImageNotDownloaded" || !strings.Contains(r.Message, "too many downloads") {
		t.Errorf("refused: %+v", r)
	}
	// Not again for an hour, unless the app changes, such as its login.
	h.clock = h.clock.Add(30 * time.Minute)
	if r := h.apply(o); r.Reason != "ImageNotDownloaded" {
		t.Errorf("half an hour later: %+v", r)
	}
	o = proto.CloneOf(o)
	o.Generation = 2
	if r := h.apply(o); r.Reason != "Downloading" {
		t.Errorf("a changed app: %+v", r)
	}
	release <- errors.New("unauthorized")
	if r := h.news(); !strings.Contains(r.Message, "the registry refused nginx:1") || !strings.Contains(r.Message, "registry login") {
		t.Errorf("unauthorized: %+v", r)
	}
	h.clock = h.clock.Add(pullRetry)
	if r := h.apply(o); r.Reason != "Downloading" {
		t.Errorf("five minutes later: %+v", r)
	}
	release <- nil
	if r := h.news(); r.Reason != "Waiting" {
		t.Errorf("downloaded: %+v", r)
	}
	if left, _ := filepath.Glob(filepath.Join(h.root, "run/innkeeper/mounts/alpha/*")); len(left) != 0 {
		t.Errorf("the login's copy stays: %v", left)
	}

	// Removing the app ends its download.
	other := shopApp(1)
	other.Id, other.GetContainerApp().Name = "blog", "blog"
	other.GetContainerApp().Services[1].Image = "docker.io/library/ghost:5"
	if r := h.apply(other); r.Reason != "Downloading" {
		t.Errorf("another app: %+v", r)
	}
	gone := proto.CloneOf(other)
	gone.Deleted = true
	h.apps["blog"] = gone
	if r := h.Delete(context.Background(), gone); r.State != agentv1.ObjectState_OBJECT_STATE_DELETED {
		t.Errorf("removed during its download: %+v", r)
	}
	if len(h.downloads) != 0 || len(h.pulls) != 0 {
		t.Errorf("downloads left: %v %v", h.downloads, h.pulls)
	}
}

func TestContainerAppDelete(t *testing.T) {
	for name, tc := range map[string]struct {
		volumes, another, gone bool // delete the volumes; another app stays; the account went first
		storage                bool // stays
	}{
		"keeping its data":       {storage: true},
		"with its data":          {volumes: true},
		"beside another":         {volumes: true, another: true, storage: true},
		"after its account":      {gone: true},
		"with its account later": {storage: true},
	} {
		h := newContainerHarness(t)
		h.apply(shopApp(1))
		h.podman.volumes = []string{"shop_data", "shop_old"}
		if tc.another {
			other := shopApp(1)
			other.Id, other.GetContainerApp().Name, other.GetContainerApp().Network = "blog", "blog", 4
			h.apply(other)
			h.podman.volumes = append(h.podman.volumes, "blog_data")
		}
		if tc.gone {
			h.users = newFakeUsers(h.root)
		}
		o := shopApp(2)
		o.Deleted, o.GetContainerApp().DeleteVolumes = true, tc.volumes
		// As a tombstone comes: its secrets are sealed.
		o.GetContainerApp().Services[0].Environment[0].Parts[0] = &agentv1.SealedValue{Sealed: []byte("x"), Aad: []byte("y")}
		h.apps["shop"] = o
		h.podman.take()
		for range 2 {
			if r := h.Delete(context.Background(), o); r.State != agentv1.ObjectState_OBJECT_STATE_DELETED {
				t.Fatalf("%s: %+v", name, r)
			}
		}
		for _, f := range []string{"etc/systemd/system/" + webUnit, "etc/systemd/system/" + dbUnit, "etc/innkeeper/container-apps/alpha/shop"} {
			if h.exists(f) {
				t.Errorf("%s: %s stays", name, f)
			}
		}
		if h.exists("etc/systemd/system/"+holderUnit) != tc.another {
			t.Errorf("%s: the network's holder is there: %v", name, !tc.another)
		}
		if h.exists("home/.innkeeper/containers/alpha") != tc.storage {
			t.Errorf("%s: the storage is there: %v", name, !tc.storage)
		}
		calls := h.podman.take()
		if removed := slices.ContainsFunc(calls, func(c string) bool { return c == "volume rm --force shop_data shop_old" }); removed != (tc.volumes && !tc.gone) {
			t.Errorf("%s: %q", name, calls)
		}
		if tc.gone && len(calls) != 0 {
			t.Errorf("%s: podman was run for an account that is gone: %q", name, calls)
		}
	}
}

func TestRemoveStorage(t *testing.T) {
	h := newContainerHarness(t)
	h.apply(shopApp(1))
	for range 2 {
		if err := removeStorage(context.Background(), h.host, "alpha", 100000); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []string{"home/.innkeeper/containers/alpha", "etc/systemd/system/" + holderUnit, "etc/innkeeper/container-apps/alpha"} {
		if _, err := os.Lstat(filepath.Join(h.root, f)); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s stays: %v", f, err)
		}
	}
}

func TestContainerAppRefusals(t *testing.T) {
	h := newContainerHarness(t)
	bad := shopApp(1)
	bad.GetContainerApp().Services[0].Image = "--privileged"
	for name, tc := range map[string]struct {
		do     func()
		o      *agentv1.DesiredObject
		reason string
	}{
		"a bad spec": {func() {}, bad, "BadSpec"},
		"no systemd": {func() { h.units.running = false }, shopApp(1), "NoSystemd"},
		"not root":   {func() { h.isRoot = func() bool { return false } }, shopApp(1), "NotRoot"},
		"no account": {func() { h.users = newFakeUsers(h.root) }, shopApp(1), "AccountNotReady"},
		"no guard":   {func() { h.guard = func(context.Context) error { return errors.New("no nftables") } }, shopApp(1), "PortGuard"},
	} {
		h.units.running, h.isRoot, h.users = true, func() bool { return true }, alphaUser(h.root)
		tc.do()
		if r := h.apply(tc.o); r.State != agentv1.ObjectState_OBJECT_STATE_FAILED || r.Reason != tc.reason {
			t.Errorf("%s: %+v", name, r)
		}
	}
}

func TestParseUnitStates(t *testing.T) {
	st := parseUnitState("Id=x.service\nActiveState=inactive\nSubState=dead\nResult=success\nNRestarts=3\nInvocationID=ab\nExecMainExitTimestampMonotonic=5\nControlGroup=/a/b\nJob=\n")
	if st != (unitState{Active: "inactive", Sub: "dead", Result: "success", Restarts: 3, Run: "ab", Ended: true, Cgroup: "/a/b"}) {
		t.Errorf("%+v", st)
	}
	if st := parseUnitState("ActiveState=failed\nJob=3361\n"); !st.Queued {
		t.Errorf("being restarted: %+v", st)
	}
}

func TestWithoutEmpty(t *testing.T) {
	if got := withoutEmpty("a\n\n  b\n\r\nc\n"); got != "a\n  b\nc" {
		t.Errorf("%q", got)
	}
	if outputTail(withoutEmpty("\n\n"), 5) != nil {
		t.Error("nothing has lines")
	}
}

// TestContainerAppAfterAFailure: a service whose new settings were written by a
// try that then failed is started again with them by the next one.
func TestContainerAppAfterAFailure(t *testing.T) {
	for _, failing := range []string{"daemon-reload", "restart"} {
		h := newContainerHarness(t)
		h.host.Install = nil
		h.apply(shopApp(1))
		h.set("db", unitState{Active: "active", Run: "1"})
		h.set("web", unitState{Active: "active", Run: "1"})
		h.units.states[holderUnit] = unitState{Active: "active"}
		h.units.take()

		o := shopApp(2)
		o.GetContainerApp().Services[1].Command = &agentv1.StringList{Values: []string{"nginx", "-g", "daemon off;"}}
		h.units.fail = map[string]error{failing: errors.New("it is busy")}
		if r := h.apply(o); r.State != agentv1.ObjectState_OBJECT_STATE_FAILED {
			t.Fatalf("%s: the failure is lost: %+v", failing, r)
		}
		h.units.fail = nil
		h.units.take()
		h.apply(o)
		if got := h.units.take(); !slices.Contains(got, "restart --no-block "+webUnit) || failing == "daemon-reload" && !slices.Contains(got, "daemon-reload") {
			t.Errorf("%s failed: the service runs with its old command: %q", failing, got)
		}
		h.apply(o)
		if got := h.units.take(); len(got) != 0 {
			t.Errorf("%s, once more: %q", failing, got)
		}
	}
}
