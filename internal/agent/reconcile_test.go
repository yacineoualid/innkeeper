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
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/google/uuid"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/hosting/account"
)

func accountObj(id, name string, uid uint32, generation int64, deleted bool) *agentv1.DesiredObject {
	return &agentv1.DesiredObject{
		Kind:       account.Kind,
		Id:         id,
		Generation: generation,
		Deleted:    deleted,
		Spec: &agentv1.DesiredObject_Account{Account: &agentv1.AccountSpec{
			Name:   name,
			Uid:    uid,
			Limits: &agentv1.AccountLimits{CpuPercent: 150, MemoryMaxBytes: 1 << 30, TasksMax: 80},
		}},
	}
}

func names(d *desired) []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	var out []string
	for _, e := range d.objects {
		s := fmt.Sprintf("%s@%d", e.obj.GetAccount().GetName(), e.obj.GetGeneration())
		if e.obj.GetDeleted() {
			s += "-deleted"
		}
		if e.stale {
			s += "-stale"
		}
		out = append(out, s)
	}
	slices.Sort(out)
	return out
}

func TestDesiredApply(t *testing.T) {
	dir := t.TempDir()
	node := uuid.New()
	d, err := loadDesired(dir, node)
	if err != nil || d.Revision() != 0 || len(d.objects) != 0 {
		t.Fatalf("empty load: %v, revision %d", err, d.Revision())
	}

	keys, err := d.apply(&agentv1.DesiredState{Replace: true, Synced: true, Revision: 2, Objects: []*agentv1.DesiredObject{
		accountObj("a", "alpha", 100000, 1, false), accountObj("b", "bravo", 100001, 1, false),
	}})
	if err != nil || len(keys) != 2 || d.Revision() != 2 {
		t.Fatalf("apply: %v %v", keys, err)
	}
	if info, err := os.Stat(filepath.Join(dir, desiredFile)); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("saved file: %v %v", info, err)
	}

	// An older generation is ignored; a newer one replaces.
	keys, _ = d.apply(&agentv1.DesiredState{Revision: 3, Objects: []*agentv1.DesiredObject{
		accountObj("a", "alpha", 100000, 0, false), accountObj("b", "bravo", 100001, 2, false),
	}})
	if !slices.Equal(keys, []key{{account.Kind, "b"}}) || !slices.Equal(names(d), []string{"alpha@1", "bravo@2"}) {
		t.Errorf("after update: %v %v", keys, names(d))
	}

	// A replacement in two messages: what it does not name becomes a
	// deletion when it ends, even across a restart in the middle.
	if _, err := d.apply(&agentv1.DesiredState{Replace: true, Revision: 5, Objects: []*agentv1.DesiredObject{
		accountObj("c", "charlie", 100002, 1, false),
	}}); err != nil {
		t.Fatal(err)
	}
	if got := names(d); !slices.Equal(got, []string{"alpha@1-stale", "bravo@2-stale", "charlie@1"}) {
		t.Errorf("mid-replacement %v", got)
	}
	d, err = loadDesired(dir, node)
	if err != nil || !d.replacing || d.Revision() != 5 {
		t.Fatalf("reload mid-replacement: %v, replacing %v", err, d.replacing)
	}
	keys, _ = d.apply(&agentv1.DesiredState{Synced: true, Revision: 6, Objects: []*agentv1.DesiredObject{
		accountObj("b", "bravo", 100001, 2, false),
	}})
	if got := names(d); !slices.Equal(got, []string{"alpha@1-deleted", "bravo@2", "charlie@1"}) || d.replacing || len(keys) != 2 {
		t.Errorf("after the replacement: %v, keys %v", got, keys)
	}

	// A deleted object is forgotten once removed, unless it changed again.
	if err := d.forget(key{account.Kind, "a"}, 2); err != nil || len(d.objects) != 3 {
		t.Errorf("forget with another generation: %v", err)
	}
	if err := d.forget(key{account.Kind, "b"}, 2); err != nil || len(d.objects) != 3 {
		t.Errorf("forget of a live object: %v", err)
	}
	if err := d.forget(key{account.Kind, "a"}, 1); err != nil || !slices.Equal(names(d), []string{"bravo@2", "charlie@1"}) {
		t.Errorf("forget: %v %v", err, names(d))
	}
	d, err = loadDesired(dir, node)
	if err != nil || !slices.Equal(names(d), []string{"bravo@2", "charlie@1"}) || d.Revision() != 6 {
		t.Errorf("reload: %v %v", err, names(d))
	}

	// A control plane whose database was put back from a backup knows less than
	// the server has, such as a newer project. That stays, also if the agent is
	// restarted before it has heard all.
	if keys, err := d.apply(&agentv1.DesiredState{Replace: true, KeepOthers: true, Revision: 2, Objects: []*agentv1.DesiredObject{
		accountObj("b", "bravo", 100001, 1, false),
	}}); err != nil || len(keys) != 1 {
		t.Fatalf("an older database: %v, %v", keys, err)
	}
	if d, err = loadDesired(dir, node); err != nil || !d.keeping {
		t.Fatalf("reload: %v, keeping %v", err, d.keeping)
	}
	keys, _ = d.apply(&agentv1.DesiredState{Synced: true, Revision: 3})
	if got := names(d); !slices.Equal(got, []string{"bravo@1"}) || len(keys) != 0 || d.keeping || d.replacing {
		t.Errorf("after an older database: %v, keys %v", got, keys)
	}
	if left := d.takeLeft(); !slices.Equal(left, []key{{account.Kind, "c"}}) || len(d.takeLeft()) != 0 {
		t.Errorf("left on the server: %v", left)
	}
	// The next replacement is an ordinary one again.
	keys, _ = d.apply(&agentv1.DesiredState{Replace: true, Synced: true, Revision: 4})
	if got := names(d); !slices.Equal(got, []string{"bravo@1-deleted"}) || len(keys) != 1 {
		t.Errorf("replaced by nothing: %v, keys %v", got, keys)
	}

	// The state of another node is not used.
	other, err := loadDesired(dir, uuid.New())
	if !errors.Is(err, errOtherNode) || len(other.objects) != 0 || other.Revision() != 0 {
		t.Errorf("another node's state: %v, %d objects", err, len(other.objects))
	}
	// Nor is a damaged file.
	if err := os.WriteFile(filepath.Join(dir, desiredFile), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if d, err := loadDesired(dir, node); err == nil || len(d.objects) != 0 {
		t.Errorf("damaged file: %v", err)
	}
}

// fakeReconciler records calls and answers with set results.
type fakeReconciler struct {
	mu      sync.Mutex
	calls   []string
	results map[string]Result // by object ID; ready otherwise
}

func (f *fakeReconciler) result(op string, obj *agentv1.DesiredObject) Result {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, fmt.Sprintf("%s %s@%d", op, obj.GetId(), obj.GetGeneration()))
	if r, ok := f.results[obj.GetId()]; ok {
		return r
	}
	if op == "delete" {
		return deleted()
	}
	return ready()
}

func (f *fakeReconciler) Apply(_ context.Context, obj *agentv1.DesiredObject) Result {
	return f.result("apply", obj)
}

func (f *fakeReconciler) Delete(_ context.Context, obj *agentv1.DesiredObject) Result {
	return f.result("delete", obj)
}

func (f *fakeReconciler) set(id string, r Result) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.results[id] = r
}

func (f *fakeReconciler) seen() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.calls)
}

// collect gathers statuses as the stream would send them.
func collect(t *testing.T, w *worker, n int) map[string]*agentv1.ObjectStatus {
	t.Helper()
	got := map[string]*agentv1.ObjectStatus{}
	deadline := time.After(5 * time.Second)
	for len(got) < n {
		select {
		case <-w.report:
			for _, st := range w.takeUnsent() {
				got[st.GetId()] = st
			}
		case <-deadline:
			t.Fatalf("got %d statuses, want %d: %v", len(got), n, got)
		}
	}
	return got
}

func TestWorker(t *testing.T) {
	d, _ := loadDesired(t.TempDir(), uuid.New())
	fake := &fakeReconciler{results: map[string]Result{"b": failed("NameTaken", "taken")}}
	w := newWorker(d, map[string]Reconciler{account.Kind: fake}, time.Hour, 50*time.Millisecond, slog.New(slog.DiscardHandler))
	ctx, cancel := context.WithCancel(bg)
	done := make(chan struct{})
	go func() { defer close(done); w.run(ctx) }()
	defer func() { cancel(); <-done }()

	keys, _ := d.apply(&agentv1.DesiredState{Replace: true, Synced: true, Revision: 3, Objects: []*agentv1.DesiredObject{
		accountObj("a", "alpha", 100000, 1, false),
		accountObj("b", "bravo", 100001, 1, false),
		{Kind: "mailbox", Id: "m", Generation: 1},
	}})
	w.enqueue(keys...)
	got := collect(t, w, 3)
	if st := got["a"]; st.GetState() != agentv1.ObjectState_OBJECT_STATE_READY || st.GetGeneration() != 1 || st.GetKind() != account.Kind {
		t.Errorf("a: %v", st)
	}
	if st := got["b"]; st.GetState() != agentv1.ObjectState_OBJECT_STATE_FAILED || st.GetReason() != "NameTaken" {
		t.Errorf("b: %v", st)
	}
	if st := got["m"]; st.GetState() != agentv1.ObjectState_OBJECT_STATE_FAILED || st.GetReason() != "UnknownKind" {
		t.Errorf("m: %v", st)
	}

	// A failed object is tried again soon; an unchanged status is not sent
	// again.
	fake.set("b", ready())
	if st := collect(t, w, 1)["b"]; st.GetState() != agentv1.ObjectState_OBJECT_STATE_READY {
		t.Errorf("b after the retry: %v", st)
	}
	before := len(fake.seen())
	w.enqueue(key{account.Kind, "a"})
	waitFor(t, "a to be reconciled again", func() bool { return len(fake.seen()) > before })
	select {
	case <-w.report:
		if sts := w.takeUnsent(); len(sts) != 0 {
			t.Errorf("unchanged statuses sent again: %v", sts)
		}
	case <-time.After(100 * time.Millisecond):
	}

	// A new stream gets every status again.
	w.resendAll()
	if got := collect(t, w, 3); len(got) != 3 {
		t.Errorf("resent %d statuses", len(got))
	}

	// A deleted object is removed, reported once, then forgotten.
	keys, _ = d.apply(&agentv1.DesiredState{Revision: 4, Objects: []*agentv1.DesiredObject{accountObj("a", "alpha", 100000, 2, true)}})
	w.enqueue(keys...)
	if st := collect(t, w, 1)["a"]; st.GetState() != agentv1.ObjectState_OBJECT_STATE_DELETED || st.GetGeneration() != 2 {
		t.Errorf("a after deletion: %v", st)
	}
	if d.get(key{account.Kind, "a"}) != nil {
		t.Error("a deleted object is still in the desired state")
	}
	w.resendAll()
	if got := collect(t, w, 2); got["a"] != nil {
		t.Errorf("the deleted object's status was sent again: %v", got["a"])
	}
	if !slices.Contains(fake.seen(), "delete a@2") {
		t.Errorf("calls %v", fake.seen())
	}
}

// slowLanes reconciles objects in lanes named by their account's name: those
// of kind "slow" beside the others, until they are let go.
type slowLanes struct {
	fakeReconciler
	beside bool
	let    chan struct{}
	begun  chan string
}

func (s *slowLanes) lane(obj *agentv1.DesiredObject) (string, bool) {
	return obj.GetAccount().GetName(), s.beside
}

func (s *slowLanes) Apply(ctx context.Context, obj *agentv1.DesiredObject) Result {
	if s.beside {
		s.begun <- obj.GetId()
		select {
		case <-s.let:
		case <-ctx.Done():
		}
	}
	return s.fakeReconciler.Apply(ctx, obj)
}

// TestWorkerLanes: what one account makes slow holds up its own objects
// only.
// What a new account has may come before the account itself: it is there as soon as the account
// is, not at the next try.
func TestWorkerAccountLater(t *testing.T) {
	d, _ := loadDesired(t.TempDir(), uuid.New())
	accounts := &fakeReconciler{results: map[string]Result{"a": failed("UID", "taken")}}
	sites := &fakeReconciler{results: map[string]Result{"s": failed("DocumentRoot", "no home"), "t": failed("DocumentRoot", "a file")}}
	w := newWorker(d, map[string]Reconciler{account.Kind: accounts, "site": sites}, time.Hour, time.Hour, slog.New(slog.DiscardHandler))
	apply := func(o ...*agentv1.DesiredObject) []key {
		keys, _ := d.apply(&agentv1.DesiredState{Synced: true, Objects: o})
		return keys
	}
	// These are there before the worker begins, which takes all that is there: so each is tried once.
	apply(&agentv1.DesiredObject{Kind: "site", Id: "s", Generation: 1}, &agentv1.DesiredObject{Kind: "site", Id: "t", Generation: 1})
	ctx, cancel := context.WithCancel(bg)
	done := make(chan struct{})
	go func() { defer close(done); w.run(ctx) }()
	defer func() { cancel(); <-done }()
	collect(t, w, 2)
	w.enqueue(apply(accountObj("a", "alpha", 100000, 1, false))...)
	collect(t, w, 1)
	if got := sites.seen(); len(got) != 2 {
		t.Errorf("after an account that failed: %v", got)
	}

	accounts.set("a", ready())
	sites.set("s", ready())
	w.enqueue(apply(accountObj("a", "alpha", 100000, 2, false))...)
	got := map[string]*agentv1.ObjectStatus{}
	for len(got) < 2 {
		maps.Copy(got, collect(t, w, 1))
	}
	if st := got["s"]; st.GetState() != agentv1.ObjectState_OBJECT_STATE_READY {
		t.Errorf("s, once its account is there: %v", st)
	}
	waitFor(t, "all that failed to be tried again", func() bool { return len(sites.seen()) == 4 })

	// One that stays ready has nothing tried again.
	w.enqueue(key{account.Kind, "a"})
	waitFor(t, "a to be reconciled again", func() bool { return len(accounts.seen()) == 3 })
	time.Sleep(50 * time.Millisecond)
	if got := sites.seen(); len(got) != 4 {
		t.Errorf("after an account that was ready already: %v", got)
	}
}

func TestWorkerLanes(t *testing.T) {
	d, _ := loadDesired(t.TempDir(), uuid.New())
	slow := &slowLanes{beside: true, let: make(chan struct{}), begun: make(chan string, 10)}
	quick := &slowLanes{}
	w := newWorker(d, map[string]Reconciler{"slow": slow, account.Kind: quick}, time.Hour, time.Hour, slog.New(slog.DiscardHandler))
	ctx, cancel := context.WithCancel(bg)
	done := make(chan struct{})
	go func() { defer close(done); w.run(ctx) }()
	defer func() { cancel(); <-done }()

	object := func(kind, id, name string) *agentv1.DesiredObject {
		o := accountObj(id, name, 100000, 1, false)
		o.Kind = kind
		return o
	}
	keys, _ := d.apply(&agentv1.DesiredState{Replace: true, Synced: true, Revision: 1, Objects: []*agentv1.DesiredObject{
		object("slow", "a1", "alpha"), object("slow", "a2", "alpha"), object("slow", "b1", "bravo"),
	}})
	w.enqueue(keys...)
	// One of each account's works, beside the other's.
	if got := []string{<-slow.begun, <-slow.begun}; !slices.Contains(got, "a1") || !slices.Contains(got, "b1") {
		t.Errorf("began %v", got)
	}
	// Another account's objects go on; alpha itself waits for its lane.
	keys, _ = d.apply(&agentv1.DesiredState{Revision: 2, Objects: []*agentv1.DesiredObject{
		object(account.Kind, "alpha", "alpha"), object(account.Kind, "charlie", "charlie"),
	}})
	w.enqueue(keys...)
	if got := collect(t, w, 1); got["charlie"] == nil {
		t.Errorf("reconciled %v", got)
	}
	select {
	case id := <-slow.begun:
		t.Errorf("%s began while its lane was busy", id)
	case <-time.After(50 * time.Millisecond):
	}
	if len(quick.seen()) != 1 {
		t.Errorf("reconciled %v", quick.seen())
	}
	close(slow.let)
	if got := collect(t, w, 4); got["a1"] == nil || got["a2"] == nil || got["b1"] == nil || got["alpha"] == nil {
		t.Errorf("in the end: %v", got)
	}
}

// TestWorkerNewsFirst: with hundreds of objects, looking at all of them again takes minutes. Whoever has just ordered a site
// does not wait for that, and the round ends although there is always something new.
func TestWorkerNewsFirst(t *testing.T) {
	d, _ := loadDesired(t.TempDir(), uuid.New())
	var said strings.Builder
	w := newWorker(d, map[string]Reconciler{account.Kind: &fakeReconciler{}}, time.Hour, time.Minute, slog.New(slog.NewTextHandler(&said, nil)))
	var all []*agentv1.DesiredObject
	for i := range 20 {
		all = append(all, accountObj(fmt.Sprintf("a%02d", i), fmt.Sprintf("acct%d", i), 100000, 1, false))
	}
	if _, err := d.apply(&agentv1.DesiredState{Replace: true, Synced: true, Objects: all}); err != nil {
		t.Fatal(err)
	}
	w.lookAgain()
	news := func(from, to int) {
		for i := from; i < to; i++ {
			w.enqueue(key{"site", fmt.Sprintf("s%02d", i)})
		}
	}
	take := func(n int) string {
		var out []string
		for range n {
			k, _, again, ok := w.next()
			if !ok {
				return strings.Join(append(out, "nothing"), " ")
			}
			if again {
				k.ID += "*"
			}
			out = append(out, k.ID)
		}
		return strings.Join(out, " ")
	}
	news(0, 9)
	w.enqueue(key{account.Kind, "a07"})
	if got, want := take(12), "a07 s00 s01 s02 s03 s04 s05 a00* s06 s07 s08 a01*"; got != want {
		t.Errorf("took %s, want %s", got, want)
	}
	// News that never end.
	for i := range 17 {
		if strings.Contains(said.String(), "looked at everything again") {
			t.Fatalf("over after %d", i)
		}
		news(100+i*8, 108+i*8)
		take(8)
	}
	if !strings.Contains(said.String(), "looked at everything again") || !strings.Contains(said.String(), "objects=20") {
		t.Errorf("it said %q", said.String())
	}
	for {
		if k, _, again, ok := w.next(); !ok {
			break
		} else if again {
			t.Errorf("%v comes once more", k)
		}
	}
}

// TestWorkerManyLanes: only some lanes work at once, and the rest follow.
func TestWorkerManyLanes(t *testing.T) {
	d, _ := loadDesired(t.TempDir(), uuid.New())
	slow := &slowLanes{beside: true, let: make(chan struct{}), begun: make(chan string, 50)}
	w := newWorker(d, map[string]Reconciler{"slow": slow}, time.Hour, time.Hour, slog.New(slog.DiscardHandler))
	ctx, cancel := context.WithCancel(bg)
	done := make(chan struct{})
	go func() { defer close(done); w.run(ctx) }()
	defer func() { cancel(); <-done }()
	var objects []*agentv1.DesiredObject
	for i := range maxLanes + 3 {
		o := accountObj(fmt.Sprintf("o%d", i), fmt.Sprintf("acct%d", i), 100000, 1, false)
		o.Kind = "slow"
		objects = append(objects, o)
	}
	keys, _ := d.apply(&agentv1.DesiredState{Replace: true, Synced: true, Revision: 1, Objects: objects})
	w.enqueue(keys...)
	waitFor(t, "the lanes to be full", func() bool { return len(slow.begun) == maxLanes })
	time.Sleep(30 * time.Millisecond)
	if n := len(slow.begun); n != maxLanes {
		t.Errorf("%d work at once", n)
	}
	close(slow.let)
	if got := collect(t, w, maxLanes+3); len(got) != maxLanes+3 {
		t.Errorf("%d in the end", len(got))
	}
}

// fakeUsers is a user database in memory. Adding a user makes its home
// directory, as useradd --create-home does.
type fakeUsers struct {
	root   string
	users  map[string]User
	groups map[string]Group
	calls  []string
}

func newFakeUsers(root string) *fakeUsers {
	return &fakeUsers{root: root, users: map[string]User{}, groups: map[string]Group{}}
}

func (f *fakeUsers) UserByName(name string) (*User, error) {
	if u, ok := f.users[name]; ok {
		return &u, nil
	}
	return nil, nil
}

func (f *fakeUsers) UserByID(uid uint32) (*User, error) {
	for _, u := range f.users {
		if u.UID == uid {
			return &u, nil
		}
	}
	return nil, nil
}

func (f *fakeUsers) GroupByName(name string) (*Group, error) {
	if g, ok := f.groups[name]; ok {
		return &g, nil
	}
	return nil, nil
}

func (f *fakeUsers) GroupByID(gid uint32) (*Group, error) {
	for _, g := range f.groups {
		if g.GID == gid {
			return &g, nil
		}
	}
	return nil, nil
}

func (f *fakeUsers) AddGroup(_ context.Context, g Group) error {
	f.calls = append(f.calls, "groupadd "+g.Name)
	f.groups[g.Name] = g
	return nil
}

func (f *fakeUsers) AddSystemGroup(_ context.Context, name string) error {
	f.calls = append(f.calls, "groupadd --system "+name)
	f.groups[name] = Group{Name: name, GID: 990}
	return nil
}

func (f *fakeUsers) AddUser(_ context.Context, u User) error {
	f.calls = append(f.calls, "useradd "+u.Name)
	f.users[u.Name] = u
	return os.Mkdir(filepath.Join(f.root, u.Home), 0o700)
}

func (f *fakeUsers) ModifyUser(_ context.Context, u User) error {
	f.calls = append(f.calls, "usermod "+u.Name)
	f.users[u.Name] = u
	return nil
}

func (f *fakeUsers) DeleteUser(_ context.Context, name string, removeHome bool) error {
	f.calls = append(f.calls, fmt.Sprintf("userdel %s %v", name, removeHome))
	if removeHome {
		if err := os.RemoveAll(filepath.Join(f.root, f.users[name].Home)); err != nil {
			return err
		}
	}
	delete(f.users, name)
	return nil
}

func (f *fakeUsers) DeleteGroup(_ context.Context, name string) error {
	f.calls = append(f.calls, "groupdel "+name)
	delete(f.groups, name)
	return nil
}

func (f *fakeUsers) take() []string {
	out := f.calls
	f.calls = nil
	return out
}

type fakeSystemd struct {
	running  bool
	reloads  int
	fail     error // returned by the next Reload
	stopped  []string
	stopFail error // returned by the next Stop
}

func (f *fakeSystemd) Running() bool { return f.running }

func (f *fakeSystemd) Reload(context.Context) error {
	f.reloads++
	err := f.fail
	f.fail = nil
	return err
}

func (f *fakeSystemd) Stop(_ context.Context, unit string) error {
	err := f.stopFail
	f.stopFail = nil
	if err == nil {
		f.stopped = append(f.stopped, unit)
	}
	return err
}

// fakeProcesses records whose processes were killed.
type fakeProcesses struct {
	killed []uint32
	fail   error // returned by the next KillUser
}

func (f *fakeProcesses) KillUser(_ context.Context, uid uint32) error {
	err := f.fail
	f.fail = nil
	if err == nil {
		f.killed = append(f.killed, uid)
	}
	return err
}

// testAccounts is the account reconciler on fakes, with its file system
// under a temporary directory.
func testAccounts(t *testing.T) (*accounts, *fakeUsers, *fakeSystemd, map[string]uint32) {
	t.Helper()
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "home"), 0o755); err != nil {
		t.Fatal(err)
	}
	users := newFakeUsers(root)
	sd := &fakeSystemd{running: true}
	owners := map[string]uint32{}
	a := &accounts{
		users:     users,
		systemd:   sd,
		processes: &fakeProcesses{},
		root:      root,
		isRoot:    func() bool { return true },
		chown: func(p string, uid, _ int) error {
			owners[p] = uint32(uid) //nolint:gosec // test IDs
			return nil
		},
		ownerOf: func(p string, _ os.FileInfo) (uint32, bool) {
			uid, ok := owners[p]
			return uid, ok
		},
		ssh: &sshAccess{root: root, sshd: newFakeSSHD()},
	}
	return a, users, sd, owners
}

// fakeSSHD stands for OpenSSH's server: installed, its settings passing,
// and the drop-in's settings in effect for every account.
type fakeSSHD struct {
	installed bool
	testErr   error
	eff       map[string][]string
	tests     int
	reloads   int
}

func newFakeSSHD() *fakeSSHD {
	eff := map[string][]string{}
	for k, v := range sshdSettings {
		eff[k] = strings.Fields(v)
	}
	return &fakeSSHD{installed: true, eff: eff}
}

func (f *fakeSSHD) Installed() bool { return f.installed }

func (f *fakeSSHD) Test(context.Context) error {
	f.tests++
	return f.testErr
}

func (f *fakeSSHD) Effective(context.Context, string) (map[string][]string, error) {
	return f.eff, nil
}

func (f *fakeSSHD) Reload(context.Context) error {
	f.reloads++
	return nil
}

func TestAccountsApply(t *testing.T) {
	// The agent's service runs with UMask=0077; modes must not depend on it.
	old := syscall.Umask(0o077)
	defer syscall.Umask(old)
	a, users, sd, owners := testAccounts(t)
	obj := accountObj("a", "shop", 100000, 1, false)
	if r := a.Apply(bg, obj); r.State != agentv1.ObjectState_OBJECT_STATE_READY {
		t.Fatalf("Apply = %+v", r)
	}
	if calls := users.take(); !slices.Equal(calls, []string{"groupadd --system innkeeper-accounts", "groupadd shop", "useradd shop"}) {
		t.Errorf("calls %v", calls)
	}
	// The cage is its login shell, and it is in the accounts' group that
	// the sshd drop-in matches (ADR-0024).
	want := User{Name: "shop", UID: 100000, GID: 100000, Home: "/home/shop", Shell: "/usr/libexec/innkeeper/ik-cage", Groups: "innkeeper-accounts"}
	if users.users["shop"] != want || users.groups["shop"] != (Group{Name: "shop", GID: 100000}) {
		t.Errorf("user %+v, group %+v", users.users["shop"], users.groups["shop"])
	}
	home := filepath.Join(a.root, "home/shop")
	if info, err := os.Stat(home); err != nil || info.Mode().Perm() != 0o750 || owners[home] != 100000 {
		t.Errorf("home %v %v, owner %d", info, err, owners[home])
	}
	// Where its home was elsewhere, for the cage, which runs as the account.
	oldHome := filepath.Join(a.root, "etc/innkeeper/homes/shop")
	moved := accountObj("a", "shop", 100000, 1, false)
	moved.GetAccount().OldHome = "/home2/anna"
	if r := a.Apply(bg, moved); r.State != agentv1.ObjectState_OBJECT_STATE_READY {
		t.Fatalf("Apply = %+v", r)
	}
	if b, err := os.ReadFile(oldHome); err != nil || string(b) != "/home2/anna\n" {
		t.Errorf("the old home is %q, %v", b, err)
	}
	if info, err := os.Stat(oldHome); err != nil || info.Mode().Perm() != 0o644 {
		t.Errorf("the old home's file: %v, %v", info, err)
	}
	if r := a.Apply(bg, obj); r.State != agentv1.ObjectState_OBJECT_STATE_READY {
		t.Fatalf("Apply = %+v", r)
	}
	if _, err := os.Stat(oldHome); err == nil {
		t.Error("the old home is still there")
	}
	moved.GetAccount().OldHome = "/etc"
	if r := a.Apply(bg, moved); r.Reason != "BadSpec" {
		t.Errorf("an old home in /etc: %+v", r)
	}
	dropIn := filepath.Join(a.root, "etc/systemd/system/user-100000.slice.d/50-innkeeper.conf")
	b, err := os.ReadFile(dropIn)
	if err != nil {
		t.Fatal(err)
	}
	wantDropIn := "# Managed by Innkeeper: changes here are overwritten.\n[Unit]\nStopWhenUnneeded=no\n[Slice]\nCPUQuota=150%\n" +
		"MemoryHigh=966367638\nMemoryMax=1073741824\nMemorySwapMax=0\nTasksMax=80\n"
	if string(b) != wantDropIn || sd.reloads != 1 {
		t.Errorf("drop-in %q, %d reloads", b, sd.reloads)
	}
	if info, _ := os.Stat(dropIn); info.Mode().Perm() != 0o644 {
		t.Errorf("drop-in mode %v", info.Mode().Perm())
	}
	if info, _ := os.Stat(filepath.Dir(dropIn)); info.Mode().Perm() != 0o755 {
		t.Errorf("drop-in directory mode %v", info.Mode().Perm())
	}

	// Again: nothing to do.
	if r := a.Apply(bg, obj); r.State != agentv1.ObjectState_OBJECT_STATE_READY || len(users.take()) != 0 || sd.reloads != 1 {
		t.Errorf("second Apply = %+v, reloads %d", r, sd.reloads)
	}

	// New limits rewrite the drop-in; drift in the user is repaired.
	obj.GetAccount().GetLimits().TasksMax = 200
	u := users.users["shop"]
	u.Shell = "/bin/bash"
	users.users["shop"] = u
	if err := os.Chmod(home, 0o777); err != nil {
		t.Fatal(err)
	}
	if r := a.Apply(bg, obj); r.State != agentv1.ObjectState_OBJECT_STATE_READY {
		t.Fatalf("Apply = %+v", r)
	}
	if calls := users.take(); !slices.Equal(calls, []string{"usermod shop"}) || users.users["shop"].Shell != account.Shell {
		t.Errorf("calls %v, user %+v", calls, users.users["shop"])
	}
	if b, _ := os.ReadFile(dropIn); string(b) != strings.Replace(wantDropIn, "TasksMax=80", "TasksMax=200", 1) || sd.reloads != 2 {
		t.Errorf("drop-in %q, %d reloads", b, sd.reloads)
	}
	if info, _ := os.Stat(home); info.Mode().Perm() != 0o750 {
		t.Errorf("home mode %v after repair", info.Mode().Perm())
	}

	// A failed reload is tried again, though the drop-in is written.
	obj.GetAccount().GetLimits().TasksMax = 300
	sd.fail = errors.New("connection refused")
	if r := a.Apply(bg, obj); r.State != agentv1.ObjectState_OBJECT_STATE_FAILED || r.Reason != "SystemdReload" {
		t.Errorf("Apply with a failing reload = %+v", r)
	}
	if r := a.Apply(bg, obj); r.State != agentv1.ObjectState_OBJECT_STATE_READY || sd.reloads != 4 {
		t.Errorf("Apply after a failed reload = %+v, %d reloads", r, sd.reloads)
	}
	if b, _ := os.ReadFile(dropIn); !strings.Contains(string(b), "TasksMax=300") {
		t.Errorf("drop-in %q", b)
	}

	// Without systemd, the user and the drop-in are made but the limits
	// wait for systemd.
	sd.running = false
	if r := a.Apply(bg, accountObj("b", "blog", 100001, 1, false)); r.State != agentv1.ObjectState_OBJECT_STATE_DEGRADED || r.Reason != "NoSystemd" {
		t.Errorf("without systemd: %+v", r)
	}
	if _, ok := users.users["blog"]; !ok {
		t.Error("without systemd, the user was not made")
	}
	if _, err := os.Stat(filepath.Join(a.root, "etc/systemd/system/user-100001.slice.d/50-innkeeper.conf")); err != nil {
		t.Errorf("without systemd, the drop-in was not written: %v", err)
	}
	if sd.reloads != 4 {
		t.Errorf("reloaded without systemd: %d", sd.reloads)
	}
}

// TestAccountMade: a project has a home before it has its limits, and nothing of it may run in between.
func TestAccountMade(t *testing.T) {
	a, _, sd, _ := testAccounts(t)
	shop := accountObj("a", "shop", 100000, 1, false)
	sd.fail = errors.New("connection refused")
	if r := a.Apply(t.Context(), shop); r.Reason != "SystemdReload" || a.isMade("shop") {
		t.Errorf("systemd does not hear of it: %+v, and it is made: %v", r, a.isMade("shop"))
	}
	if _, err := os.Stat(filepath.Join(a.root, "home/shop")); err != nil {
		t.Errorf("it has no home: %v", err)
	}
	if r := a.Apply(t.Context(), shop); r.State != agentv1.ObjectState_OBJECT_STATE_READY || !a.isMade("shop") || a.isMade("blog") {
		t.Errorf("then: %+v, and it is made: %v", r, a.isMade("shop"))
	}
	if r := a.Delete(t.Context(), shop); r.State != agentv1.ObjectState_OBJECT_STATE_DELETED || a.isMade("shop") {
		t.Errorf("removed: %+v, and it is made: %v", r, a.isMade("shop"))
	}
	sd.running = false
	if a.Apply(t.Context(), shop); !a.isMade("shop") {
		t.Error("where no systemd runs, there is nothing to wait for")
	}
}

func TestAccountsRefuse(t *testing.T) {
	a, users, _, _ := testAccounts(t)
	users.users["taken"] = User{Name: "taken", UID: 1001, GID: 1001, Home: "/home/taken", Shell: "/bin/bash"}
	users.groups["grp"] = Group{Name: "grp", GID: 1002}
	users.users["other"] = User{Name: "other", UID: 100005, GID: 100005}
	users.groups["othergrp"] = Group{Name: "othergrp", GID: 100006}

	tests := []struct {
		name   string
		obj    *agentv1.DesiredObject
		reason string
	}{
		{"user name taken", accountObj("1", "taken", 100001, 1, false), "NameTaken"},
		{"group name taken", accountObj("2", "grp", 100002, 1, false), "NameTaken"},
		{"UID taken", accountObj("3", "newuser", 100005, 1, false), "IdTaken"},
		{"GID taken", accountObj("4", "newgrp", 100006, 1, false), "IdTaken"},
		{"bad name", accountObj("5", "../etc", 100007, 1, false), "BadSpec"},
		{"system UID", accountObj("6", "sysuser", 0, 1, false), "BadSpec"},
		{"no spec", &agentv1.DesiredObject{Kind: account.Kind, Id: "7", Generation: 1}, "BadSpec"},
	}
	for _, tt := range tests {
		if r := a.Apply(bg, tt.obj); r.State != agentv1.ObjectState_OBJECT_STATE_FAILED || r.Reason != tt.reason || r.Message == "" {
			t.Errorf("%s: %+v, want failed %s", tt.name, r, tt.reason)
		}
	}
	if users.users["taken"].UID != 1001 {
		t.Error("an existing user was changed")
	}
	// Deleting refuses a bad spec too, and leaves a user it does not own.
	if r := a.Delete(bg, accountObj("5", "../etc", 100007, 1, true)); r.Reason != "BadSpec" {
		t.Errorf("Delete with a bad name: %+v", r)
	}
	if r := a.Delete(bg, accountObj("1", "taken", 100001, 1, true)); r.State != agentv1.ObjectState_OBJECT_STATE_DELETED {
		t.Errorf("Delete of another's user = %+v", r)
	}
	if _, ok := users.users["taken"]; !ok {
		t.Error("Delete removed a user the account does not own")
	}

	a.isRoot = func() bool { return false }
	if r := a.Apply(bg, accountObj("8", "shop", 100008, 1, false)); r.Reason != "NotRoot" {
		t.Errorf("not root: %+v", r)
	}
}

func TestAccountsDiskSpace(t *testing.T) {
	a := &accounts{root: t.TempDir()}
	ask := &agentv1.AgentRequest{Body: &agentv1.AgentRequest_ReadDiskSpace{ReadDiskSpace: &agentv1.ReadDiskSpaceRequest{}}}
	if resp, ok := a.answer(bg, ask); !ok || resp.GetError().GetCode() != agentv1.AgentError_CODE_FAILED {
		t.Errorf("without homes: %v", resp)
	}
	if err := os.Mkdir(filepath.Join(a.root, "home"), 0o755); err != nil { //nolint:gosec // a test's
		t.Fatal(err)
	}
	resp, ok := a.answer(bg, ask)
	if got := resp.GetReadDiskSpace(); !ok || got.GetSizeBytes() == 0 || got.GetFreeBytes() > got.GetSizeBytes() {
		t.Errorf("%v", resp)
	}
	if _, ok := a.answer(bg, &agentv1.AgentRequest{}); ok {
		t.Error("answered another request")
	}
}

func TestAccountsDelete(t *testing.T) {
	a, users, sd, _ := testAccounts(t)
	obj := accountObj("a", "shop", 100000, 1, false)
	if r := a.Apply(bg, obj); r.State != agentv1.ObjectState_OBJECT_STATE_READY {
		t.Fatalf("Apply = %+v", r)
	}
	if err := os.WriteFile(filepath.Join(a.root, "home/shop/index.html"), []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	users.take()
	obj.Deleted = true
	// Its containers' storage goes once nothing of the account runs.
	storage := errors.New("busy")
	a.removeContainers = func(_ context.Context, name string, uid uint32) error {
		if name != "shop" || uid != 100000 || len(sd.stopped) == 0 {
			t.Errorf("containers of %s (%d) removed after stopping %v", name, uid, sd.stopped)
		}
		return storage
	}
	if r := a.Delete(bg, obj); r.State != agentv1.ObjectState_OBJECT_STATE_FAILED || len(users.take()) != 0 {
		t.Errorf("with storage that stays: %+v", r)
	}
	storage, sd.stopped, a.processes = nil, nil, &fakeProcesses{}
	if r := a.Delete(bg, obj); r.State != agentv1.ObjectState_OBJECT_STATE_DELETED {
		t.Fatalf("Delete = %+v", r)
	}
	a.removeContainers = nil
	if calls := users.take(); !slices.Equal(calls, []string{"userdel shop true", "groupdel shop"}) {
		t.Errorf("calls %v", calls)
	}
	procs := a.processes.(*fakeProcesses) //nolint:forcetypeassert // set by testAccounts
	if !slices.Equal(sd.stopped, []string{"user-100000.slice"}) || !slices.Equal(procs.killed, []uint32{100000}) {
		t.Errorf("stopped %v, killed %v; want the account's slice and processes", sd.stopped, procs.killed)
	}
	for _, p := range []string{"home/shop", "etc/systemd/system/user-100000.slice.d"} {
		if _, err := os.Stat(filepath.Join(a.root, p)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s is still there: %v", p, err)
		}
	}
	if sd.reloads != 2 {
		t.Errorf("%d reloads, want 2", sd.reloads)
	}
	// Again: nothing left to do.
	if r := a.Delete(bg, obj); r.State != agentv1.ObjectState_OBJECT_STATE_DELETED || len(users.take()) != 0 || sd.reloads != 2 ||
		len(sd.stopped) != 1 || len(procs.killed) != 1 {
		t.Errorf("second Delete = %+v", r)
	}

	// A home left behind is removed only while the account still owns it.
	a.chown(filepath.Join(a.root, "home/left"), 100003, 100003) //nolint:errcheck // the fake does not fail
	for name, uid := range map[string]uint32{"left": 100003, "kept": 100004} {
		if err := os.Mkdir(filepath.Join(a.root, "home", name), 0o750); err != nil {
			t.Fatal(err)
		}
		if r := a.Delete(bg, accountObj(name, name, uid, 1, true)); r.State != agentv1.ObjectState_OBJECT_STATE_DELETED {
			t.Errorf("Delete %s = %+v", name, r)
		}
	}
	if _, err := os.Stat(filepath.Join(a.root, "home/left")); !errors.Is(err, os.ErrNotExist) {
		t.Error("a home the account owns was left")
	}
	if _, err := os.Stat(filepath.Join(a.root, "home/kept")); err != nil {
		t.Error("a home the account does not own was removed")
	}
}

// TestAccountsDeleteEndsProcesses checks that the account's processes end
// before its user is deleted, and only the account's own.
func TestAccountsDeleteEndsProcesses(t *testing.T) {
	setup := func(t *testing.T) (*accounts, *fakeUsers, *fakeSystemd, *fakeProcesses, *agentv1.DesiredObject) {
		t.Helper()
		a, users, sd, _ := testAccounts(t)
		obj := accountObj("a", "shop", 100000, 1, false)
		if r := a.Apply(bg, obj); r.State != agentv1.ObjectState_OBJECT_STATE_READY {
			t.Fatalf("Apply = %+v", r)
		}
		users.take()
		obj.Deleted = true
		return a, users, sd, a.processes.(*fakeProcesses), obj //nolint:forcetypeassert // set by testAccounts
	}

	t.Run("systemd cannot stop the slice", func(t *testing.T) {
		a, users, sd, procs, obj := setup(t)
		sd.stopFail = errors.New("systemctl: Job for user-100000.slice canceled")
		if r := a.Delete(bg, obj); r.State != agentv1.ObjectState_OBJECT_STATE_FAILED || r.Reason != "SystemdStop" {
			t.Errorf("Delete = %+v, want Failed SystemdStop", r)
		}
		if calls := users.take(); len(calls) != 0 || len(procs.killed) != 0 {
			t.Errorf("went on after the failure: calls %v, killed %v", calls, procs.killed)
		}
		// The retry finishes the job.
		if r := a.Delete(bg, obj); r.State != agentv1.ObjectState_OBJECT_STATE_DELETED {
			t.Errorf("retry = %+v", r)
		}
	})

	t.Run("processes are left", func(t *testing.T) {
		a, users, _, procs, obj := setup(t)
		procs.fail = errors.New("processes of UID 100000 still run after SIGKILL: [42]")
		if r := a.Delete(bg, obj); r.State != agentv1.ObjectState_OBJECT_STATE_FAILED || r.Reason != "ProcessesLeft" {
			t.Errorf("Delete = %+v, want Failed ProcessesLeft", r)
		}
		if calls := users.take(); len(calls) != 0 {
			t.Errorf("deleted the user anyway: %v", calls)
		}
	})

	t.Run("without systemd", func(t *testing.T) {
		a, _, sd, procs, obj := setup(t)
		sd.running = false
		if r := a.Delete(bg, obj); r.State != agentv1.ObjectState_OBJECT_STATE_DELETED {
			t.Errorf("Delete = %+v", r)
		}
		if len(sd.stopped) != 0 || !slices.Equal(procs.killed, []uint32{100000}) {
			t.Errorf("stopped %v, killed %v; want no slice stopped, the processes killed", sd.stopped, procs.killed)
		}
	})

	t.Run("the name belongs to another UID", func(t *testing.T) {
		a, users, sd, procs, obj := setup(t)
		users.users["shop"] = User{Name: "shop", UID: 1001, GID: 1001, Home: "/home/shop", Shell: "/bin/bash"}
		if r := a.Delete(bg, obj); r.State != agentv1.ObjectState_OBJECT_STATE_DELETED {
			t.Errorf("Delete = %+v", r)
		}
		if len(sd.stopped) != 0 || len(procs.killed) != 0 {
			t.Errorf("stopped %v, killed %v of a user that is not the account's", sd.stopped, procs.killed)
		}
		if _, ok := users.users["shop"]; !ok {
			t.Error("deleted a user that is not the account's")
		}
	})
}

// TestAccountsDoNotFollowLinks checks that a home directory replaced by a
// symbolic link is neither taken over nor followed.
func TestAccountsDoNotFollowLinks(t *testing.T) {
	a, users, _, owners := testAccounts(t)
	secret := filepath.Join(a.root, "etc/secret")
	if err := os.MkdirAll(secret, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secret, filepath.Join(a.root, "home/link")); err != nil {
		t.Fatal(err)
	}
	users.groups["link"] = Group{Name: "link", GID: 100005}
	users.users["link"] = User{Name: "link", UID: 100005, GID: 100005, Home: "/home/link", Shell: account.Shell}

	r := a.Apply(bg, accountObj("l", "link", 100005, 1, false))
	if r.State != agentv1.ObjectState_OBJECT_STATE_FAILED || !strings.Contains(r.Message, "not a directory") {
		t.Errorf("Apply with a linked home = %+v", r)
	}
	if _, ok := owners[secret]; ok {
		t.Error("the link's target was given away")
	}
	if info, err := os.Stat(secret); err != nil || info.Mode().Perm() != 0o700 {
		t.Errorf("the link's target changed: %v %v", info, err)
	}

	delete(users.users, "link")
	if r := a.Delete(bg, accountObj("l", "link", 100005, 1, true)); r.State != agentv1.ObjectState_OBJECT_STATE_DELETED {
		t.Errorf("Delete = %+v", r)
	}
	if _, err := os.Stat(secret); err != nil {
		t.Errorf("the link's target was removed: %v", err)
	}
}

func TestDropInContent(t *testing.T) {
	got := string(dropInContent(&agentv1.AccountLimits{CpuPercent: 6400, MemoryMaxBytes: 128 << 20, TasksMax: 10}))
	want := "# Managed by Innkeeper: changes here are overwritten.\n[Unit]\nStopWhenUnneeded=no\n[Slice]\nCPUQuota=6400%\n" +
		"MemoryHigh=120795948\nMemoryMax=134217728\nMemorySwapMax=0\nTasksMax=10\n"
	if got != want {
		t.Errorf("drop-in\n%s\nwant\n%s", got, want)
	}
	// Reading and writing have the same limits, each its own.
	got = string(dropInContent(&agentv1.AccountLimits{CpuPercent: 6400, MemoryMaxBytes: 128 << 20, TasksMax: 10, DiskBytesPerSecond: 50e6, DiskOperationsPerSecond: 1000}))
	want += "IOReadBandwidthMax=/home 50000000\nIOWriteBandwidthMax=/home 50000000\nIOReadIOPSMax=/home 1000\nIOWriteIOPSMax=/home 1000\n"
	if got != want {
		t.Errorf("drop-in with limits on the disk\n%s\nwant\n%s", got, want)
	}
}

// requeueReconciler asks for objects again, as the processes' health
// checks do.
type requeueReconciler struct {
	fakeReconciler
	objects func(string) []*agentv1.DesiredObject
	requeue func(kind, id string)
}

func (r *requeueReconciler) useDesired(o func(string) []*agentv1.DesiredObject) { r.objects = o }
func (r *requeueReconciler) useRequeue(q func(kind, id string))                 { r.requeue = q }

func TestWorkerConnect(t *testing.T) {
	d, _ := loadDesired(t.TempDir(), uuid.New())
	r := &requeueReconciler{}
	w := newWorker(d, map[string]Reconciler{"process": r}, time.Hour, time.Minute, slog.New(slog.DiscardHandler))
	w.connect()
	if r.objects == nil || r.requeue == nil {
		t.Fatal("the reconciler was not connected")
	}
	r.requeue("process", "p1")
	if k, _, _, ok := w.next(); !ok || k != (key{Kind: "process", ID: "p1"}) {
		t.Errorf("next = %v, %v", k, ok)
	}
}
