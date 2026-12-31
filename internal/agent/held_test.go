// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/agent/podman"
	"github.com/yacineoualid/innkeeper/internal/hosting/account"
	"github.com/yacineoualid/innkeeper/internal/hosting/container"
	"github.com/yacineoualid/innkeeper/internal/hosting/database"
	"github.com/yacineoualid/innkeeper/internal/hosting/process"
	"github.com/yacineoualid/innkeeper/internal/hosting/site"
)

func heldAlice(uid uint32, held bool) *agentv1.DesiredObject {
	return &agentv1.DesiredObject{Id: "a", Kind: account.Kind, Generation: 1, Spec: &agentv1.DesiredObject_Account{Account: &agentv1.AccountSpec{
		Name: "alice", Uid: uid, Held: held, Limits: &agentv1.AccountLimits{CpuPercent: 100, MemoryMaxBytes: 1 << 30, TasksMax: 100},
	}}}
}

// TestReleasedMeanwhile: to set a site up takes seconds. If its project's data comes in just these, the site is not there
// yet, and nobody has suspended it.
func TestReleasedMeanwhile(t *testing.T) {
	for want, rest := range map[string]func(a *agentv1.AccountSpec, is bool){
		"Restoring": func(a *agentv1.AccountSpec, is bool) { a.Held = is },
		"Suspended": func(a *agentv1.AccountSpec, is bool) { a.Suspended = is },
	} {
		root := t.TempDir()
		if err := os.MkdirAll(filepath.Join(root, "home/alice"), 0o750); err != nil {
			t.Fatal(err)
		}
		users := newFakeUsers(root)
		users.groups[account.WebGroup] = Group{Name: account.WebGroup, GID: 990}
		alice := heldAlice(100000, false)
		rest(alice.GetAccount(), true)
		web := &fakeWeb{during: func() { rest(alice.GetAccount(), false) }}
		s := &sites{edge: &fakeSiteEdge{}, web: web, users: users, root: root, fchown: func(int, int, int) error { return nil }}
		blog := siteObject("alice", "blog", 100000, false, &agentv1.SiteDomain{Name: "example.com"})
		blog.GetSite().Kind, blog.GetSite().Php = site.KindPHP, &agentv1.PhpSpec{Version: "8.4", MemoryLimitMib: 128, UploadMaxMib: 8, MaxExecutionSeconds: 30}
		s.useDesired(func(kind string) []*agentv1.DesiredObject {
			return map[string][]*agentv1.DesiredObject{account.Kind: {alice}, site.Kind: {blog}}[kind]
		})
		if r := s.Apply(t.Context(), blog); r.State != agentv1.ObjectState_OBJECT_STATE_DEGRADED || r.Reason != want || strings.Contains(r.Message, "suspended") != (want == "Suspended") {
			t.Errorf("%s: %+v", want, r)
		}
		web.during = nil
		if r := s.Apply(t.Context(), blog); r.State != agentv1.ObjectState_OBJECT_STATE_READY {
			t.Errorf("%s, looked at again: %+v", want, r)
		}
	}
}

// TestHeldSites: a held project's sites are closed, its PHP is not set up, and
// no page is put where its files will come.
func TestHeldSites(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "home/alice"), 0o750); err != nil {
		t.Fatal(err)
	}
	users := newFakeUsers(root)
	users.groups[account.WebGroup] = Group{Name: account.WebGroup, GID: 990}
	edge, web := &fakeSiteEdge{}, &fakeWeb{}
	s := &sites{edge: edge, web: web, users: users, root: root, fchown: func(int, int, int) error { return nil }}
	blog := siteObject("alice", "blog", 100000, false, &agentv1.SiteDomain{Name: "example.com"}, &agentv1.SiteDomain{Name: "www.example.com", RedirectTo: "example.com"})
	blog.GetSite().Kind, blog.GetSite().Php = site.KindPHP, &agentv1.PhpSpec{Version: "8.4", MemoryLimitMib: 128, UploadMaxMib: 8, MaxExecutionSeconds: 30}
	other := siteObject("bob", "shop", 100001, false, &agentv1.SiteDomain{Name: "example.org"})
	alice := heldAlice(100000, true)
	s.useDesired(func(kind string) []*agentv1.DesiredObject {
		return map[string][]*agentv1.DesiredObject{account.Kind: {alice}, site.Kind: {blog, other}}[kind]
	})
	if r := s.Apply(t.Context(), blog); r.State != agentv1.ObjectState_OBJECT_STATE_DEGRADED || r.Reason != "Restoring" {
		t.Errorf("Apply = %+v", r)
	}
	if left, _ := os.ReadDir(filepath.Join(root, "home/alice")); len(left) != 0 {
		t.Errorf("the home has %v", left)
	}
	if len(web.synced[0]) != 0 {
		t.Errorf("Apache serves %v", web.synced[0])
	}
	locks := map[string]string{}
	for _, r := range edge.routes {
		locks[r.Host] = r.Lock
	}
	if locks["example.com"] != strings.Repeat("0", 64) || locks["www.example.com"] != "" || locks["example.org"] != "" {
		t.Errorf("the locks are %v", locks)
	}
	alice.GetAccount().Held = false
	// Nobody comes in before Apache has the sites, whoever brings the edge its table.
	if r := s.publish(t.Context()); r != nil || edge.routes[0].Host != "example.com" || edge.routes[0].Lock == "" {
		t.Errorf("before Apache has them: %+v, %+v", r, edge.routes)
	}
	web.err = errors.New("Apache does not start")
	if r := s.serveMail(t.Context()); r == nil || edge.routes[0].Lock == "" {
		t.Errorf("without Apache: %+v, %+v", r, edge.routes)
	}
	web.err = nil
	if r := s.serveMail(t.Context()); r != nil || edge.routes[0].Lock != "" {
		t.Errorf("once Apache has them: %+v, %+v", r, edge.routes)
	}
	if r := s.Apply(t.Context(), blog); r.State != agentv1.ObjectState_OBJECT_STATE_READY || len(web.synced[1]) != 1 || edge.routes[0].Lock != "" {
		t.Errorf("once it is back: %+v, %v", r, edge.routes)
	}
}

// TestHeldProcesses: a held project's process is set up and stopped, and runs
// once it is not held any longer.
func TestHeldProcesses(t *testing.T) {
	p := newProcessTest(t)
	obj := processObject("api", process.KindWeb, 20000, false)
	spec := obj.GetProcess()
	started := func() bool {
		return slices.ContainsFunc(p.units.calls, func(c string) bool { return strings.HasPrefix(c, "start") || strings.HasPrefix(c, "restart") })
	}
	alice := heldAlice(spec.GetUid(), true)
	alice.GetAccount().Name = spec.GetAccount()
	p.p.useDesired(func(kind string) []*agentv1.DesiredObject {
		return map[string][]*agentv1.DesiredObject{account.Kind: {alice}, process.Kind: {obj}}[kind]
	})
	if r := p.p.Apply(t.Context(), obj); r.State != agentv1.ObjectState_OBJECT_STATE_DEGRADED || r.Reason != "Restoring" {
		t.Errorf("Apply = %+v", r)
	}
	if spec.GetStopped() {
		t.Error("the desired state was changed")
	}
	if live := p.p.live(); !live[obj.GetId()].GetStopped() {
		t.Error("its checks take it for one that runs")
	}
	if started() {
		t.Error("it was started")
	}
	alice.GetAccount().Held = false
	if r := p.p.Apply(t.Context(), obj); r.State == agentv1.ObjectState_OBJECT_STATE_FAILED || !started() {
		t.Errorf("once it is back: %+v", r)
	}
}

// TestHeldAccount: nobody signs in as a held account, and all that waited is
// looked at once it is not held any longer.
func TestHeldAccount(t *testing.T) {
	a, _, _, _ := testAccounts(t)
	alice := heldAlice(100000, true)
	alice.GetAccount().SshKeys = []*agentv1.SshKey{testKey(t, "laptop")}
	objects := map[string][]*agentv1.DesiredObject{
		account.Kind: {alice},
		site.Kind:    {siteObject("alice", "blog", 100000, false), siteObject("bob", "shop", 100001, false)},
		process.Kind: {{Id: "p", Spec: &agentv1.DesiredObject_Process{Process: &agentv1.ProcessSpec{Account: "alice"}}}},
		container.Kind: {
			{Id: "c", Spec: &agentv1.DesiredObject_ContainerApp{ContainerApp: &agentv1.ContainerAppSpec{Account: "alice"}}},
		},
	}
	a.useDesired(func(kind string) []*agentv1.DesiredObject { return objects[kind] })
	var again []string
	a.useRequeue(func(kind, id string) { again = append(again, kind+" "+id) })
	keys := func() int {
		body, _ := os.ReadFile(a.ssh.keysFile("alice"))
		return strings.Count(string(body), "ssh-ed25519")
	}
	for range 2 {
		if r := a.Apply(t.Context(), alice); r.State == agentv1.ObjectState_OBJECT_STATE_FAILED {
			t.Fatalf("Apply = %+v", r)
		}
	}
	if keys() != 0 || len(again) != 0 {
		t.Errorf("%d keys, looked at %v", keys(), again)
	}
	alice.GetAccount().Held = false
	for range 2 {
		if r := a.Apply(t.Context(), alice); r.State == agentv1.ObjectState_OBJECT_STATE_FAILED {
			t.Fatalf("Apply = %+v", r)
		}
	}
	slices.Sort(again)
	if got := strings.Join(again, ", "); keys() != 1 || got != "container_app c, process p, site blog" {
		t.Errorf("%d keys, looked at %s", keys(), got)
	}
}

func TestHeldRequests(t *testing.T) {
	alice := heldAlice(100000, true)
	r := newRequests(nil)
	r.objects = func(kind string) []*agentv1.DesiredObject {
		return map[string][]*agentv1.DesiredObject{account.Kind: {alice}}[kind]
	}
	refused := func(req *agentv1.AgentRequest) bool {
		return r.run(context.Background(), req).GetError().GetCode() == agentv1.AgentError_CODE_INVALID
	}
	terminal := func(acct string) *agentv1.AgentRequest {
		return &agentv1.AgentRequest{Body: &agentv1.AgentRequest_OpenTerminal{OpenTerminal: &agentv1.OpenTerminalRequest{Account: acct}}}
	}
	if !refused(terminal("alice")) || refused(terminal("bob")) {
		t.Error("a terminal in a held project, or none in another")
	}
	for _, req := range []*agentv1.AgentRequest{
		{Body: &agentv1.AgentRequest_RunProcess{RunProcess: &agentv1.RunProcessRequest{Account: "alice"}}},
		{Body: &agentv1.AgentRequest_RestartProcess{RestartProcess: &agentv1.RestartProcessRequest{Account: "alice"}}},
		{Body: &agentv1.AgentRequest_BuildProcess{BuildProcess: &agentv1.BuildProcessRequest{Account: "alice"}}},
		{Body: &agentv1.AgentRequest_RestartContainerApp{RestartContainerApp: &agentv1.RestartContainerAppRequest{Account: "alice"}}},
		{Body: &agentv1.AgentRequest_UpdateContainerImages{UpdateContainerImages: &agentv1.UpdateContainerImagesRequest{Account: "alice"}}},
		{Body: &agentv1.AgentRequest_ReadWordpress{ReadWordpress: &agentv1.ReadWordPressRequest{Account: "alice"}}},
		{Body: &agentv1.AgentRequest_SignInWordpress{SignInWordpress: &agentv1.SignInWordPressRequest{Account: "alice"}}},
		{Body: &agentv1.AgentRequest_StartWordpressJob{StartWordpressJob: &agentv1.StartWordPressJobRequest{Account: "alice"}}},
		{Body: &agentv1.AgentRequest_StartUnpack{StartUnpack: &agentv1.StartUnpackRequest{Account: "alice"}}},
	} {
		if !refused(req) {
			t.Errorf("taken: %v", req)
		}
	}
	// What did not come back can be looked at.
	for _, ended := range []bool{false, true} {
		r.restored = func(acct string) bool { return ended && acct == "alice" }
		for _, req := range []*agentv1.AgentRequest{
			terminal("alice"),
			{Body: &agentv1.AgentRequest_File{File: &agentv1.FileRequest{Account: "alice"}}},
			{Body: &agentv1.AgentRequest_OpenDatabaseTool{OpenDatabaseTool: &agentv1.OpenDatabaseToolRequest{Account: "alice"}}},
		} {
			if refused(req) == ended {
				t.Errorf("ended %v: %v", ended, req)
			}
		}
	}
	if !refused(&agentv1.AgentRequest{Body: &agentv1.AgentRequest_RunProcess{RunProcess: &agentv1.RunProcessRequest{Account: "alice"}}}) {
		t.Error("its programs run by hand")
	}
	if refused(&agentv1.AgentRequest{Body: &agentv1.AgentRequest_StartRestore{StartRestore: &agentv1.StartRestoreRequest{Source: &agentv1.BackupSource{Account: "alice"}}}}) {
		t.Error("its data cannot come back")
	}
	// A backup is only asked for once the project may run: it is to wait.
	backup := &agentv1.AgentRequest{Body: &agentv1.AgentRequest_StartBackup{StartBackup: &agentv1.StartBackupRequest{Account: "alice"}}}
	if got := r.run(context.Background(), backup).GetError().GetCode(); got != agentv1.AgentError_CODE_BUSY {
		t.Errorf("a backup gets %v", got)
	}
	alice.GetAccount().Held = false
	if refused(terminal("alice")) {
		t.Error("refused still")
	}
}

// wholeBed is a server that a removed project comes back to: its account is
// held, its site was set up, and its database is empty.
func wholeBed(t *testing.T) *restoreBed {
	t.Helper()
	b := newRestoreBed(t)
	b.withApp()
	b.objects[account.Kind] = []*agentv1.DesiredObject{heldAlice(uint32(b.uid), true)} //nolint:gosec // an ID
	b.objects[database.Kind] = append(b.objects[database.Kind], dbObject("alice", database.MariaDB, "alice_late"))
	b.m.data["alice_press"], b.m.data["alice_late"] = "", ""
	if err := os.RemoveAll(b.root + "/home/alice/sites/press/public/newer.php"); err != nil {
		t.Fatal(err)
	}
	b.file("home/alice/sites/press/public/index.html", "This site is ready", 0o644)
	b.file("home/alice/fresh", "made meanwhile", 0o600)
	b.file("snap/files/.innkeeper/x", "Innkeeper's own", 0o600)
	b.file("snap/files/.env", "secret", 0o600)
	b.ready()
	return b
}

func (b *restoreBed) ready() {
	b.r.preparePodman = func(context.Context, podman.Account) error { return b.tick() }
}

func whole(items ...*agentv1.RestoreItem) *agentv1.StartRestoreRequest {
	q := restoreRequest("", items...)
	q.Whole = true
	return q
}

func (b *restoreBed) wantWhole() {
	b.t.Helper()
	b.wantBefore()
	b.wantVolume()
	b.tidy()
	for name, want := range map[string]string{
		"sites/press/public/index.html": "none", "notes": "before", ".innkeeper/x": "Innkeeper's own", ".env": "secret", "fresh": "made meanwhile",
	} {
		if got := b.read("home/alice/" + name); got != want {
			b.t.Errorf("%s is %q", name, got)
		}
	}
}

func TestRestoreWhole(t *testing.T) {
	b := wholeBed(t)
	q := whole(databaseItem("alice_press", "alice_press"), databaseItem("alice_late", "alice_late"), appItem("shop"))
	got := b.restore(q)
	if got == nil || got.GetProblem() != "The backup does not have the MariaDB database alice_late, which is empty." || got.GetFolder() != "" {
		t.Fatalf("result %v", got)
	}
	want := []string{
		"The container app shop no longer has the volume old, which was left out.",
		"The backup does not have the volume cache of shop, which stays as it is.",
	}
	for _, w := range want {
		if !strings.Contains(got.GetMissing(), w) {
			t.Errorf("missing is %q, without %q", got.GetMissing(), w)
		}
	}
	b.wantWhole()
	if len(q.GetItems()) != 3 {
		t.Error("the request was changed")
	}
	if !b.apps.live()["shop"].GetStopped() || b.objects[container.Kind][0].GetContainerApp().GetStopped() {
		t.Error("its checks take the container app for one that runs")
	}
	if !b.r.ended("alice") || b.r.ended("bob") {
		t.Error("nobody can tell that it ended")
	}
	// Nothing of it runs: it is held still.
	if b.units.states[appUnit("db")].Active == "active" || slices.ContainsFunc(b.units.calls, func(c string) bool { return strings.HasPrefix(c, "restart") }) {
		t.Errorf("it runs: %v", b.units.calls)
	}
}

func TestRestoreWholeRefuses(t *testing.T) {
	b := wholeBed(t)
	refused := func(q *agentv1.StartRestoreRequest, want string) {
		t.Helper()
		if e := b.r.start(q).GetError(); e.GetCode() != agentv1.AgentError_CODE_INVALID || !strings.Contains(e.GetMessage(), want) {
			t.Errorf("answered %v, want %q", e, want)
		}
	}
	beside := whole()
	beside.Folder = "restored"
	refused(beside, "does not go into a folder")
	refused(whole(fileItem("notes")), "one in the other")
	refused(whole(fileItem("../x")), "not valid")
	b.objects[account.Kind][0].GetAccount().Held = false
	refused(whole(), "cannot be put back while it runs")
	refused(restoreRequest("", fileItem("")), "choose single sites")
}

// TestRestoreWholeFiles puts back a project that has files only.
func TestRestoreWholeFiles(t *testing.T) {
	b := wholeBed(t)
	b.objects[container.Kind] = nil
	if got := b.restore(whole()); got == nil || got.GetProblem() != "" || got.GetMissing() != "" || b.read("home/alice/notes") != "before" {
		t.Errorf("result %v", got)
	}
	b.tidy()
}

// TestRestoreWholeFails: what cannot be loaded is named, and the rest comes
// back; what cannot be read changes nothing.
func TestRestoreWholeFails(t *testing.T) {
	b := wholeBed(t)
	b.m.load = func(name string) error {
		if name == "alice_press" {
			return os.ErrInvalid
		}
		return nil
	}
	b.file("snap/databases/mariadb/alice_late.sql", "late", 0o600)
	got := b.restore(whole(databaseItem("alice_press", "alice_press"), databaseItem("alice_late", "alice_late"), appItem("shop")))
	if !strings.Contains(got.GetProblem(), "The database alice_press could not be loaded: invalid argument. alice_press is empty.") {
		t.Errorf("result %v", got)
	}
	if b.m.data["alice_press"] != "" || b.m.data["alice_late"] != "late" || b.read("home/alice/notes") != "before" {
		t.Errorf("the databases are %v", b.m.data)
	}
	b.tidy()

	b = wholeBed(t)
	b.objects[container.Kind] = nil
	got = b.restore(whole(appItem("shop")))
	if got.GetProblem() != "the container app shop: it is not on this server. Nothing was changed." || b.read("home/alice/notes") != "now" {
		t.Errorf("result %v", got)
	}
	b.tidy()
}

// TestRestoreWholeGoesOn cuts the agent short at every step.
func TestRestoreWholeGoesOn(t *testing.T) {
	steps := 0
	for at := 0; ; at++ {
		b := wholeBed(t)
		if resp := b.r.start(whole(databaseItem("alice_press", "alice_press"), databaseItem("alice_late", "alice_late"), appItem("shop"))); resp.GetError() != nil {
			t.Fatal(resp)
		}
		ctx, stop := context.WithCancel(t.Context())
		var n atomic.Int64
		b.tick = func() error {
			if n.Add(1) > int64(at) {
				stop()
				return context.Canceled
			}
			return nil
		}
		b.r.step(ctx)
		stop()
		if b.result() != nil {
			steps = at
			break
		}
		b.tick = func() error { return nil }
		b.restart()
		b.ready()
		b.r.step(t.Context())
		if got := b.result(); got == nil || !strings.HasPrefix(got.GetProblem(), "The backup does not have the MariaDB database alice_late") || !strings.Contains(got.GetMissing(), "volume cache") {
			t.Errorf("cut short at step %d: %v", at, got)
		}
		b.wantWhole()
	}
	if steps < 12 {
		t.Errorf("only %d steps", steps)
	}
}

// TestMoveHomeGoesOn: cut short while a home's files take their places, it goes
// on with those that are left.
func TestMoveHomeGoesOn(t *testing.T) {
	b := wholeBed(t)
	if resp := b.r.start(whole(databaseItem("alice_press", "alice_press"))); resp.GetError() != nil {
		t.Fatal(resp)
	}
	st := b.r.states["alice"]
	j, err := b.r.job("alice", st)
	if err != nil {
		t.Fatal(err)
	}
	j.uid, j.web = uint32(b.uid), uint32(b.web) //nolint:gosec // IDs
	at := b.root + "/home/alice/" + j.gather(1)
	for _, name := range []string{"/sites/press", "/notes-folder"} {
		if err := os.MkdirAll(at+name, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	// notes was moved already, and sites was only put aside.
	b.file("home/alice/notes", "before", 0o600)
	if err := os.MkdirAll(at+replaced, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(b.root+"/home/alice/sites", at+replaced+"/sites-0"); err != nil {
		t.Fatal(err)
	}
	b.folder("home/alice/sites", 0o700, false) // and something made it again
	for range 2 {
		if err := j.moveHome(1); err != nil {
			t.Fatal(err)
		}
	}
	if left, _ := os.ReadDir(at); len(left) != 0 {
		t.Errorf("not moved: %v", left)
	}
	if b.read("home/alice/notes") != "before" || b.read("home/alice/sites/press/public/index.php") != "none" {
		t.Error("the home is not as it was gathered")
	}
	if _, err := os.Stat(b.root + "/home/alice/notes-folder"); err != nil {
		t.Error(err)
	}
	if err := j.removeFetched(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(at + replaced); !os.IsNotExist(err) {
		t.Errorf("what was replaced is left: %v", err)
	}
}

func TestDeleteRepository(t *testing.T) {
	b := newRestoreBed(t)
	b.file("srv/backups/.innkeeper-backups", "", 0o644)
	b.file("srv/backups/projects/"+backupRepo+"/keys/k", "", 0o600)
	b.objects[account.Kind][0].Id = backupRepo
	ask := func(repository string) *agentv1.AgentResponse {
		resp, ok := b.r.backups.answer(t.Context(), &agentv1.AgentRequest{Body: &agentv1.AgentRequest_DeleteRepository{DeleteRepository: &agentv1.DeleteRepositoryRequest{
			Place: &agentv1.BackupPlace{Place: &agentv1.BackupPlace_Directory{Directory: "/srv/backups"}}, Repository: repository,
		}}})
		if !ok {
			t.Fatal("not answered")
		}
		return resp
	}
	if e := ask(backupRepo).GetError(); !strings.Contains(e.GetMessage(), "the project is on this server") {
		t.Errorf("a project that is there: %v", e)
	}
	if e := ask("../x").GetError(); !strings.Contains(e.GetMessage(), "not valid") {
		t.Errorf("a path: %v", e)
	}
	b.objects[account.Kind] = nil
	if resp := ask(backupRepo); resp.GetDeleteRepository() == nil || resp.GetDeleteRepository().GetMore() {
		t.Errorf("answered %v", resp)
	}
	if _, err := os.Stat(b.root + "/srv/backups/projects/" + backupRepo); !os.IsNotExist(err) {
		t.Errorf("it is left: %v", err)
	}
	if e := (&backups{isRoot: func() bool { return false }, log: slog.New(slog.DiscardHandler)}).deleteRepository(t.Context(), &agentv1.DeleteRepositoryRequest{
		Place: &agentv1.BackupPlace{Place: &agentv1.BackupPlace_Directory{Directory: "/srv/backups"}},
	}).GetError(); e.GetCode() != agentv1.AgentError_CODE_FAILED {
		t.Errorf("without root: %v", e)
	}
}
