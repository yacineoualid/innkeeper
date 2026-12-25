// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/hosting/account"
	"github.com/yacineoualid/innkeeper/internal/hosting/database"
)

// fakeShared is a database server, and the kernel that runs it.
type fakeShared struct {
	*testing.T
	d       *dbShare
	s       *sharedServer
	engine  *fakeEngine
	now     time.Time
	used    uint64
	objects []*agentv1.DesiredObject

	conns []database.Connection
	looks int
	fail  error
	ended []uint64
	// refused is what the server counts in all.
	refused uint64
	// where are the threads that were moved, by the name of their group.
	where map[int]string
	gone  map[int]bool
}

func (f *fakeShared) Look(context.Context) ([]database.Connection, error) {
	f.looks++
	return f.conns, f.fail
}

func (f *fakeShared) Refused(context.Context) (uint64, bool, error) { return f.refused, true, nil }

func (f *fakeShared) End(_ context.Context, ids []uint64) error {
	f.ended = append(f.ended, ids...)
	return nil
}

func (f *fakeShared) Close() {}

func newFakeShared(t *testing.T) *fakeShared {
	f := &fakeShared{T: t, now: time.Unix(1_800_000_000, 0), where: map[int]string{}, gone: map[int]bool{}}
	f.engine = &fakeEngine{installed: true, watcher: f}
	f.d = newDBShare(map[string]Engine{database.MariaDB: f.engine})
	f.d.groups, f.d.cores, f.d.log = t.TempDir(), 4, slog.New(slog.DiscardHandler)
	f.d.now = func() time.Time { return f.now }
	f.d.objects = func(kind string) []*agentv1.DesiredObject {
		if kind != account.Kind {
			t.Errorf("asked for %s", kind)
		}
		return f.objects
	}
	f.d.out = func(_ context.Context, name string, args ...string) (string, error) {
		if got := strings.Join(append([]string{name}, args...), " "); got != "systemctl show --property=ControlGroup --value db.service" {
			t.Errorf("ran %q", got)
		}
		return "/system.slice/db.service\n", nil
	}
	f.d.put = func(path, value string) error {
		dir, file := filepath.Split(path)
		switch file {
		case "cgroup.threads":
			task, _ := strconv.Atoi(value)
			if f.gone[task] {
				return &os.PathError{Op: "write", Path: path, Err: syscall.ESRCH}
			}
			f.where[task] = filepath.Base(dir)
			return nil
		case "cpu.max":
			// The kernel has the file only where the parent divides.
			if b, _ := os.ReadFile(filepath.Join(filepath.Dir(filepath.Clean(dir)), "cgroup.subtree_control")); string(b) != "+cpu" {
				return &os.PathError{Op: "open", Path: path, Err: syscall.ENOENT}
			}
		}
		return os.WriteFile(path, []byte(value), 0o600)
	}
	f.s = f.d.servers[0]
	f.start()
	return f
}

func (f *fakeShared) group(more ...string) string {
	return filepath.Join(append([]string{f.d.groups, "system.slice/db.service"}, more...)...)
}

func (f *fakeShared) start() {
	if err := os.MkdirAll(f.group(), 0o750); err != nil {
		f.Fatal(err)
	}
	f.work(0)
}

// work has the service use so much of a core until now.
func (f *fakeShared) work(cores float64) {
	f.used += uint64(cores * 250_000)
	if err := os.WriteFile(f.group("cpu.stat"), fmt.Appendf(nil, "usage_usec %d\nuser_usec 1\n", f.used), 0o600); err != nil {
		f.Fatal(err)
	}
}

// look goes on by a quarter of a second, and looks.
func (f *fakeShared) look(cores float64) error {
	f.Helper()
	f.now = f.now.Add(shareEvery)
	f.work(cores)
	return f.d.look(f.Context(), f.s, f.d.limits())
}

func (f *fakeShared) mustLook(cores float64) {
	f.Helper()
	if err := f.look(cores); err != nil {
		f.Fatal(err)
	}
}

func conn(id uint64, task int, user, db string, running time.Duration) database.Connection {
	return database.Connection{ID: id, Task: task, User: user, Database: db, Running: running}
}

func TestDBShare(t *testing.T) {
	f := newFakeShared(t)
	anna := limited("anna", 100000, &agentv1.AccountLimits{CpuPercent: 50})
	all := limited("bert", 100001, &agentv1.AccountLimits{CpuPercent: 400}) // the whole server
	f.objects = []*agentv1.DesiredObject{all}
	f.mustLook(4)
	if f.looks != 0 {
		t.Error("it looked although nobody has a limit")
	}

	f.objects = append(f.objects, anna)
	f.conns = []database.Connection{
		conn(1, 11, "anna_app", "", time.Second),
		conn(2, 12, "anna_app", "anna_shop", 100*time.Millisecond),
		conn(3, 13, "anna_app", "anna_shop", 0),
		conn(4, 14, "bert_app", "bert_shop", time.Hour),
		conn(5, 15, database.TemporaryName(f.now), "anna_shop", time.Minute), // phpMyAdmin
		conn(6, 16, database.TemporaryName(f.now), "", time.Minute),
		conn(7, 17, "stranger", "", time.Minute),
	}
	f.mustLook(3)
	want := map[int]string{11: "ik-anna", 15: "ik-anna"}
	if !maps.Equal(f.where, want) {
		t.Errorf("threads are in %v, want %v", f.where, want)
	}
	read := func(file string) string {
		b, _ := os.ReadFile(f.group("ik-anna", file))
		return string(b)
	}
	if read("cgroup.type") != "threaded" || read("cpu.max") != "50000 100000" {
		t.Errorf("the group is %q with %q", read("cgroup.type"), read("cpu.max"))
	}

	// While something is held, it looks also if the server has little to do.
	f.conns[1].Running, f.conns[0].Running = time.Second, 0
	f.mustLook(0)
	want = map[int]string{11: "db.service", 12: "ik-anna", 15: "ik-anna"}
	if !maps.Equal(f.where, want) {
		t.Errorf("threads are in %v, want %v", f.where, want)
	}

	// systemd read its units again: the division is gone, and with it the limit.
	for _, file := range []string{f.group("cgroup.subtree_control"), f.group("ik-anna", "cpu.max")} {
		if err := os.Remove(file); err != nil {
			t.Fatal(err)
		}
	}
	f.mustLook(1)
	if read("cpu.max") != "50000 100000" {
		t.Errorf("after systemd read its units again: %q", read("cpu.max"))
	}
	// Another plan holds at once.
	anna.GetAccount().Limits.CpuPercent = 200
	f.mustLook(1)
	if read("cpu.max") != "200000 100000" {
		t.Errorf("with another limit: %q", read("cpu.max"))
	}

	// All is answered, one by somebody who left.
	f.gone[15] = true
	f.conns = nil
	f.mustLook(1)
	if f.where[12] != "db.service" || len(f.s.held) != 0 {
		t.Errorf("threads are in %v, held are %v", f.where, f.s.held)
	}
	n := f.looks
	f.mustLook(0.01)
	f.mustLook(0.01)
	if f.looks != n {
		t.Error("it asked a server that has nothing to do")
	}
	f.mustLook(1)
	if f.looks != n+1 {
		t.Error("it did not ask a server that works")
	}
}

func TestDBShareProblems(t *testing.T) {
	f := newFakeShared(t)
	f.objects = []*agentv1.DesiredObject{limited("anna", 100000, &agentv1.AccountLimits{CpuPercent: 50})}
	f.conns = []database.Connection{conn(1, 11, "anna_app", "", time.Second)}

	// A server that does not answer is asked again, over a new session.
	f.fail = errors.New("gone away")
	if err := f.look(1); err == nil {
		t.Error("no error")
	}
	f.fail = nil
	f.mustLook(1)
	if f.engine.watches != 2 || f.where[11] != "ik-anna" {
		t.Errorf("%d sessions, threads in %v", f.engine.watches, f.where)
	}

	// It was started again: another group, with other threads.
	f.d.removeGroups(f.s)
	if err := os.RemoveAll(f.group()); err != nil {
		t.Fatal(err)
	}
	f.now = f.now.Add(shareEvery)
	if err := f.d.look(t.Context(), f.s, f.d.limits()); err != nil || f.s.group != "" && f.engine.watches > 2 {
		t.Errorf("while it is stopped: %v, group %q", err, f.s.group)
	}
	f.used = 0
	f.start()
	f.conns[0].Task = 21
	f.now = f.now.Add(5 * time.Second)
	f.mustLook(1)
	if f.where[21] != "ik-anna" {
		t.Errorf("after a restart, threads are in %v", f.where)
	}

	// An agent that was killed left a thread behind; the next one brings it back.
	if err := os.WriteFile(f.group("ik-anna", "cgroup.threads"), []byte("21\n22\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	next := *f.s
	next.held, next.tidy, next.group = nil, false, ""
	next.asked = time.Time{}
	f.s = &next
	f.conns = nil
	f.mustLook(1)
	if f.where[21] != "db.service" || f.where[22] != "db.service" {
		t.Errorf("left behind are %v", f.where)
	}

	// Without limits it lets go, and so does an agent that stops.
	f.conns = []database.Connection{conn(1, 31, "anna_app", "", time.Second)}
	f.mustLook(1)
	f.objects = nil
	f.mustLook(1)
	if f.where[31] != "db.service" {
		t.Errorf("nobody has a limit, and threads are in %v", f.where)
	}
}

func TestDBConnections(t *testing.T) {
	f := newFakeShared(t)
	f.objects = []*agentv1.DesiredObject{
		limited("anna", 100000, &agentv1.AccountLimits{CpuPercent: 400, DatabaseConnections: 2}),
		limited("bert", 100001, &agentv1.AccountLimits{CpuPercent: 400}),
	}
	f.conns = []database.Connection{
		conn(9, 19, "anna_two", "", 0),
		conn(3, 13, "anna_app", "", 0),
		{ID: 4, Task: 14, User: "anna_app", Database: "anna_shop", Helper: true},
		conn(5, 15, database.TemporaryName(f.now), "anna_shop", 0),
		conn(8, 18, "anna_app", "", 0),
		conn(1, 11, "anna_app", "", 0),
		conn(2, 12, "bert_app", "", 0), conn(6, 16, "bert_app", "", 0), conn(7, 17, "bert_app", "", 0),
	}
	f.mustLook(0)
	if want := []uint64{8, 9}; !slices.Equal(f.ended, want) {
		t.Errorf("ended %v, want the newest of anna's, %v", f.ended, want)
	}
	for range 3 {
		f.mustLook(0)
	}
	if f.looks != 1 {
		t.Errorf("counted %d times within a second", f.looks)
	}
	f.refused = 7 // before anybody looked, there were some that nobody knows of
	f.mustLook(0)
	if f.looks != 2 {
		t.Errorf("counted %d times after a second", f.looks)
	}
	// Anna's are all in use; how many the server refused is known from then on.
	f.d.takeFull()
	f.conns = f.conns[:3]
	f.conns = append(f.conns, conn(1, 11, "anna_app", "", 0))
	f.conns = slices.DeleteFunc(f.conns, func(c database.Connection) bool { return c.ID == 9 })
	f.refused = 10
	for range 4 {
		f.mustLook(0)
	}
	if got, want := f.d.takeFull(), map[string]fullShare{"anna": {last: time.Second, refused: 3}}; !maps.Equal(got, want) {
		t.Errorf("full are %v, want %v", got, want)
	}
	f.conns = f.conns[:1]
	f.refused = 12
	for range 4 {
		f.mustLook(0)
	}
	if got := f.d.takeFull(); len(got) != 0 {
		t.Errorf("with room left, full are %v", got)
	}
}

func TestDatabaseUserConnections(t *testing.T) {
	e := &fakeEngine{installed: true}
	d := &databases{engines: map[string]Engine{database.MariaDB: e}, now: time.Now, log: slog.New(slog.DiscardHandler)}
	anna := limited("anna", 100000, &agentv1.AccountLimits{DatabaseConnections: 7})
	user := &agentv1.DesiredObject{Id: "u", Kind: database.UserKind, Spec: &agentv1.DesiredObject_DatabaseUser{DatabaseUser: &agentv1.DatabaseUserSpec{
		Account: "anna", Name: "anna_app", Engine: database.MariaDB, Verifier: "*" + strings.Repeat("A", 40), ConnectionLimit: 20,
	}}}
	d.useDesired(func(kind string) []*agentv1.DesiredObject {
		if kind == account.Kind {
			return []*agentv1.DesiredObject{anna}
		}
		return nil
	})
	for limit, want := range map[uint32]uint32{7: 7, 0: 20} {
		anna.GetAccount().Limits.DatabaseConnections = limit
		if r := d.Apply(bg, user); r.State != agentv1.ObjectState_OBJECT_STATE_READY || e.user.ConnectionLimit != want {
			t.Errorf("Apply = %+v with %d connections, want %d", r, e.user.ConnectionLimit, want)
		}
	}
}
