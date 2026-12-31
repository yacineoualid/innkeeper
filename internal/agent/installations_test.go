// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/cage"
	"github.com/yacineoualid/innkeeper/internal/hosting/account"
	"github.com/yacineoualid/innkeeper/internal/hosting/installation"
)

const installTestUnit = "innkeeper-install-alice-blog.service"

type installTest struct {
	*installations
	root     string
	units    *fakeUnits
	runtimes *fakeRuntimes
	// toolErr is what downloading a tool answers, and asked which were.
	toolErr error
	asked   []string
	// mariadbErr is what making MariaDB ready answers, and mariadbs how often
	// it was asked for.
	mariadbErr error
	mariadbs   int
}

func newInstallTest(t *testing.T) *installTest {
	t.Helper()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "home", "alice"), 0o710); err != nil {
		t.Fatal(err)
	}
	users := newFakeUsers(root)
	users.users["alice"] = User{Name: "alice", UID: 100000, GID: 100000}
	users.groups[account.WebGroup] = Group{Name: account.WebGroup, GID: 990}
	h := &installTest{root: root, units: &fakeUnits{running: true, states: map[string]unitState{}}, runtimes: &fakeRuntimes{}}
	procs := &processes{
		root: root, units: h.units, users: users, runtimes: h.runtimes,
		isRoot: func() bool { return true }, selinux: func() bool { return false }, now: time.Now,
	}
	h.installations = &installations{
		procs: procs, wordpress: newWordPress(procs), sites: &sites{users: users, root: root, fchown: func(int, int, int) error { return nil }},
		tool: func(_ context.Context, tool string) error { h.asked = append(h.asked, tool); return h.toolErr },
		mariadb: func(context.Context) error {
			if calls := h.units.calls; slices.ContainsFunc(calls, func(c string) bool { return strings.HasPrefix(c, "start") }) {
				t.Error("the installation started before MariaDB was ready")
			}
			h.mariadbs++
			return h.mariadbErr
		},
	}
	return h
}

func installObject(generation int64) *agentv1.DesiredObject {
	return &agentv1.DesiredObject{Kind: installation.Kind, Id: "i1", Generation: generation, Spec: &agentv1.DesiredObject_AppInstallation{
		AppInstallation: &agentv1.AppInstallationSpec{
			Account: "alice", Uid: 100000, Site: "blog", PhpVersion: "8.4", Database: "alice_blog", DatabaseUser: "alice_blog",
			DatabasePassword: &agentv1.SealedValue{Value: "hunter2hunter2"}, Url: "https://blog.example",
			App: &agentv1.AppInstallationSpec_Wordpress{Wordpress: &agentv1.WordPressInstallation{
				Title: "Ada's \"blog\"", Language: "fr_FR", AdminUser: "ada", AdminEmail: "ada@example.com",
			}},
		},
	}}
}

func (h *installTest) path(parts ...string) string {
	return filepath.Join(append([]string{h.root, "home/alice/sites/blog"}, parts...)...)
}

func (h *installTest) write(t *testing.T, name, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func there(name string) bool {
	_, err := os.Lstat(name)
	return err == nil
}

// prepared does what the installer does, up to its end.
func (h *installTest) prepared(t *testing.T) {
	t.Helper()
	h.write(t, h.path(installFolder, "wp-config.php"), "<?php")
	h.write(t, h.path(installFolder, "index.php"), "<?php")
	h.units.states[installTestUnit] = unitState{Active: "active", Sub: "exited", Run: "last"}
}

func TestInstallation(t *testing.T) {
	h := newInstallTest(t)
	obj := installObject(1)
	r := h.Apply(bg, obj)
	if r.State != agentv1.ObjectState_OBJECT_STATE_PROGRESSING || r.Reason != "Installing" {
		t.Fatalf("%+v", r)
	}
	if calls := h.units.take(); !slices.Equal(calls, []string{"daemon-reload", "start --no-block " + installTestUnit}) {
		t.Errorf("calls %q", calls)
	}
	if !slices.Equal(h.runtimes.ensured, []string{"php-8.4"}) {
		t.Errorf("runtimes %q", h.runtimes.ensured)
	}
	if fi, err := os.Stat(h.path(installFolder)); err != nil || fi.Mode()&(os.ModePerm|os.ModeSetgid) != 0o750|os.ModeSetgid {
		t.Errorf("the folder: %v, %v", fi, err)
	}
	// The unit, which everyone can read, has nothing that people wrote.
	unit, err := os.ReadFile(filepath.Join(h.root, unitDir, installTestUnit))
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{
		"Type=oneshot", "RemainAfterExit=yes", "User=alice", "Slice=user-100000.slice", "ExecStart=/usr/libexec/innkeeper/ik-cage -service",
		"StandardInput=file:/etc/innkeeper/installations/i1.json", "BindPaths=/home/alice", "NoNewPrivileges=yes", "TimeoutStartSec=1800",
	} {
		if !strings.Contains(string(unit), line+"\n") {
			t.Errorf("the unit has no %s", line)
		}
	}
	// RestrictSUIDSGID= would keep WordPress from making folders.
	for _, secret := range []string{"RestrictSUIDSGID", "hunter2", "ada@example.com", "blog.example", "Ada"} {
		if strings.Contains(string(unit), secret) {
			t.Errorf("the unit has %s", secret)
		}
	}
	file := filepath.Join(h.root, installFile("i1"))
	f, err := os.Open(file)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	s, err := cage.ReadService(f)
	if err != nil || s.Command != wordpressInstaller || s.Folder != "/home/alice/sites/blog/.innkeeper-new" || s.Env["WP_ROOT"] != s.Folder ||
		s.Env["DB_PASSWORD"] != "hunter2hunter2" || s.Env["WP_URL"] != "https://blog.example" || !strings.HasPrefix(s.Env["PATH"], "/opt/innkeeper/runtimes/php-8.4/bin:") {
		t.Errorf("%+v, %v", s, err)
	}
	if s.Env["WP_SHOP"] != "" {
		t.Error("it would be a shop, though nobody asked for one")
	}
	if fi, err := f.Stat(); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("its mode: %v, %v", fi.Mode(), err)
	}

	// It says how far it is, and is not started twice.
	h.units.states[installTestUnit] = unitState{Active: "activating", Sub: "start", Run: "last"}
	h.units.journal = []string{"Waiting for the database."}
	if r := h.Apply(bg, obj); r.State != agentv1.ObjectState_OBJECT_STATE_PROGRESSING || r.Message != "Waiting for the database." || len(h.units.take()) != 0 {
		t.Errorf("%+v", r)
	}
	if there(h.path("public", "index.php")) || !there(h.path("public", "index.html")) {
		t.Error("the site changed before the app was whole")
	}

	// Whole, it takes the place of the new site's page. SELinux learns of its
	// files, which were made elsewhere, before it counts as ready.
	h.prepared(t)
	web := &fakeWeb{err: errors.New("semanage failed")}
	h.sites.web = web
	if r := h.Apply(bg, obj); r.State != agentv1.ObjectState_OBJECT_STATE_FAILED || r.Reason != "WebStack" {
		t.Fatalf("without labels: %+v", r)
	}
	web.err = nil
	if r := h.Apply(bg, obj); r.State != agentv1.ObjectState_OBJECT_STATE_READY {
		t.Fatalf("%+v", r)
	}
	if !slices.Equal(web.relabelled, []string{"/home/alice", "/home/alice"}) {
		t.Errorf("labelled again: %q", web.relabelled)
	}
	// The app itself, before visitors get it.
	for _, names := range web.prepared {
		if !strings.Contains(names, "index.php") {
			t.Errorf("labelled before: %q", web.prepared)
		}
	}
	if len(web.prepared) == 0 {
		t.Error("nothing was labelled before it took the site's place")
	}
	if !there(h.path("public", "wp-config.php")) || there(h.path("public", "index.html")) || there(h.path(installFolder)) {
		t.Error("the app is not in the site's place")
	}
	if there(file) || there(filepath.Join(h.root, unitDir, installTestUnit)) {
		t.Error("the service stays, with the password")
	}
	h.units.take()
	if r := h.Apply(bg, obj); r.State != agentv1.ObjectState_OBJECT_STATE_READY || len(h.units.take()) != 0 {
		t.Errorf("applied again: %+v", r)
	}
	// What its owner does with the site then is not undone.
	if err := os.Remove(h.path("public", "wp-config.php")); err != nil {
		t.Fatal(err)
	}
	if r := h.Apply(bg, obj); r.State != agentv1.ObjectState_OBJECT_STATE_READY || !there(h.path("public", "index.php")) {
		t.Errorf("after a change: %+v", r)
	}
	if r := h.Delete(bg, &agentv1.DesiredObject{Id: "i1", Deleted: true, Spec: obj.GetSpec()}); r.State != agentv1.ObjectState_OBJECT_STATE_DELETED {
		t.Errorf("%+v", r)
	}
	if !there(h.path("public", "index.php")) || there(filepath.Join(h.root, installState("i1"))) {
		t.Error("the app went with its installation, or its state stayed")
	}
}

func TestInstallationFails(t *testing.T) {
	h := newInstallTest(t)
	h.toolErr = errors.New("no\nnetwork")
	if r := h.Apply(bg, installObject(1)); r.Reason != "ToolNotInstalled" || !strings.Contains(r.Message, "no network") {
		t.Errorf("%+v", r)
	}
	h.toolErr = nil
	// The database's server is there first: the cage would not show its
	// socket otherwise.
	h.mariadbErr = errors.New("no\nroom")
	if r := h.Apply(bg, installObject(1)); r.Reason != "MariaDB" || r.Message != "no room" || len(h.units.take()) != 1 {
		t.Errorf("%+v", r)
	}
	h.mariadbErr = nil
	if r := h.Apply(bg, installObject(1)); r.State != agentv1.ObjectState_OBJECT_STATE_PROGRESSING || h.mariadbs != 2 {
		t.Errorf("%+v, MariaDB was asked for %d times", r, h.mariadbs)
	}
	h.units.states[installTestUnit] = unitState{Active: "failed", Sub: "failed", Result: "exit-code", Run: "last"}
	h.units.journal = []string{"Downloading WordPress.", "Error: no such language"}
	h.units.take()
	for range 2 { // it stays as it is until someone asks
		r := h.Apply(bg, installObject(1))
		if r.State != agentv1.ObjectState_OBJECT_STATE_FAILED || !strings.Contains(r.Message, "exit-code") || !strings.HasSuffix(r.Message, "\nError: no such language") {
			t.Errorf("%+v", r)
		}
	}
	if calls := h.units.take(); len(calls) != 0 {
		t.Errorf("calls %q", calls)
	}
	// Asked again, while the tool cannot be downloaded: the old failure does
	// not come back, and it starts once it can.
	h.toolErr = errors.New("no network")
	h.units.fail = nil
	if r := h.Apply(bg, installObject(2)); r.Reason != "ToolNotInstalled" {
		t.Errorf("%+v", r)
	}
	if calls := h.units.take(); !slices.Equal(calls, []string{"reset-failed " + installTestUnit}) {
		t.Errorf("calls %q", calls)
	}
	h.units.states[installTestUnit] = unitState{Active: "inactive"} // what reset-failed does
	h.toolErr = nil
	if r := h.Apply(bg, installObject(2)); r.State != agentv1.ObjectState_OBJECT_STATE_PROGRESSING {
		t.Errorf("%+v", r)
	}
	if calls := h.units.take(); !slices.Equal(calls, []string{"start --no-block " + installTestUnit}) {
		t.Errorf("calls %q", calls)
	}
}

// TestInstallationKeepsFiles never takes the place of what its owner put
// into the site.
func TestInstallationKeepsFiles(t *testing.T) {
	page := func(h *installTest) string { return h.path("public", "index.html") }
	for name, put := range map[string]func(t *testing.T, h *installTest){
		"a file": func(t *testing.T, h *installTest) { h.write(t, h.path("public", "shop.php"), "x") },
		"another first page": func(t *testing.T, h *installTest) {
			h.write(t, page(h), "mine")
		},
		"a FIFO": func(t *testing.T, h *installTest) {
			if err := errors.Join(os.Remove(page(h)), syscall.Mkfifo(page(h), 0o600)); err != nil {
				t.Fatal(err)
			}
		},
		"a link": func(t *testing.T, h *installTest) {
			if err := errors.Join(os.Rename(page(h), h.path("page")), os.Symlink(h.path("page"), page(h))); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			// Before it begins.
			h := newInstallTest(t)
			dir, err := h.openSite(installObject(1).GetAppInstallation())
			if err != nil {
				t.Fatal(err)
			}
			_ = syscall.Close(dir)
			put(t, h)
			if r := h.Apply(bg, installObject(1)); r.Reason != "SiteNotEmpty" {
				t.Errorf("%+v", r)
			}
			// While it goes on.
			h = newInstallTest(t)
			h.Apply(bg, installObject(1))
			put(t, h)
			h.prepared(t)
			if r := h.Apply(bg, installObject(1)); r.Reason != "SiteNotEmpty" || there(h.path("public", "wp-config.php")) {
				t.Errorf("at the end: %+v", r)
			}
			// Once they are gone, it goes on by itself.
			if err := os.RemoveAll(h.path("public")); err != nil {
				t.Fatal(err)
			}
			if r := h.Apply(bg, installObject(1)); r.State != agentv1.ObjectState_OBJECT_STATE_READY || !there(h.path("public", "wp-config.php")) {
				t.Errorf("without them: %+v", r)
			}
		})
	}
}

// TestInstallationCutShort stops the agent or the server at the worst moments.
func TestInstallationCutShort(t *testing.T) {
	// Between the note and the swap, then a restart, which forgets the unit.
	h := newInstallTest(t)
	h.Apply(bg, installObject(1))
	h.prepared(t)
	if err := h.writeState("i1", stateMoving); err != nil {
		t.Fatal(err)
	}
	delete(h.units.states, installTestUnit)
	if r := h.Apply(bg, installObject(1)); r.State != agentv1.ObjectState_OBJECT_STATE_READY || !there(h.path("public", "wp-config.php")) {
		t.Errorf("before the swap: %+v", r)
	}
	// Between the swap and the end.
	h = newInstallTest(t)
	h.Apply(bg, installObject(1))
	h.prepared(t)
	if err := errors.Join(h.writeState("i1", stateMoving), os.Rename(h.path("public"), h.path("x")),
		os.Rename(h.path(installFolder), h.path("public")), os.Rename(h.path("x"), h.path(installFolder))); err != nil {
		t.Fatal(err)
	}
	delete(h.units.states, installTestUnit)
	if r := h.Apply(bg, installObject(1)); r.State != agentv1.ObjectState_OBJECT_STATE_READY || !there(h.path("public", "wp-config.php")) || there(h.path(installFolder)) {
		t.Errorf("after the swap: %+v", r)
	}
	// While the app is prepared: it starts again.
	h = newInstallTest(t)
	h.Apply(bg, installObject(1))
	h.write(t, h.path(installFolder, "wp-load.php"), "half")
	delete(h.units.states, installTestUnit)
	h.units.take()
	if r := h.Apply(bg, installObject(1)); r.State != agentv1.ObjectState_OBJECT_STATE_PROGRESSING || !slices.Contains(h.units.take(), "start --no-block "+installTestUnit) {
		t.Errorf("half-way: %+v", r)
	}
}

// TestInstallationDelete gives up an installation, without following a link
// out of the home.
func TestInstallationDelete(t *testing.T) {
	gone := func() *agentv1.DesiredObject {
		o := installObject(2)
		o.Deleted = true
		o.GetAppInstallation().DatabasePassword = nil
		return o
	}
	h := newInstallTest(t)
	h.Apply(bg, installObject(1))
	victim := filepath.Join(h.root, "home/bobby/sites/blog", installFolder, "keep.php")
	h.write(t, victim, "x")
	if err := os.Symlink(filepath.Dir(victim), h.path(installFolder, "link")); err != nil {
		t.Fatal(err)
	}
	h.units.take()
	if r := h.Delete(bg, gone()); r.State != agentv1.ObjectState_OBJECT_STATE_DELETED {
		t.Errorf("%+v", r)
	}
	if calls := h.units.take(); len(calls) == 0 || calls[0] != "stop "+installTestUnit {
		t.Errorf("calls %q", calls)
	}
	if there(h.path(installFolder)) || there(filepath.Join(h.root, installFile("i1"))) || !there(h.path("public", "index.html")) || !there(victim) {
		t.Error("something of it is left, or too much is gone")
	}
	// The site's folder is a link to another project's.
	h = newInstallTest(t)
	victim = filepath.Join(h.root, "home/bobby/sites/blog", installFolder, "keep.php")
	h.write(t, victim, "x")
	if err := errors.Join(os.MkdirAll(filepath.Dir(h.path()), 0o755), os.Symlink(filepath.Join(h.root, "home/bobby/sites/blog"), h.path())); err != nil {
		t.Fatal(err)
	}
	if r := h.Delete(bg, gone()); r.State == agentv1.ObjectState_OBJECT_STATE_DELETED || !there(victim) {
		t.Errorf("another project's folder: %+v, still there %v", r, there(victim))
	}
	if r := h.Apply(bg, installObject(1)); r.Reason != "DocumentRoot" {
		t.Errorf("installed through a link: %+v", r)
	}
	// The home went first.
	if err := os.RemoveAll(filepath.Join(h.root, "home/alice")); err != nil {
		t.Fatal(err)
	}
	if r := h.Delete(bg, gone()); r.State != agentv1.ObjectState_OBJECT_STATE_DELETED {
		t.Errorf("without a home: %+v", r)
	}
}

func TestInstallationSpec(t *testing.T) {
	for name, change := range map[string]func(s *agentv1.AppInstallationSpec){
		"an account":     func(s *agentv1.AppInstallationSpec) { s.Account = "../x" },
		"a UID":          func(s *agentv1.AppInstallationSpec) { s.Uid = 0 },
		"a site":         func(s *agentv1.AppInstallationSpec) { s.Site = "a/b" },
		"PHP":            func(s *agentv1.AppInstallationSpec) { s.PhpVersion = "8" },
		"a database":     func(s *agentv1.AppInstallationSpec) { s.Database = "bobby_shop" },
		"a user":         func(s *agentv1.AppInstallationSpec) { s.DatabaseUser = "root" },
		"no password":    func(s *agentv1.AppInstallationSpec) { s.DatabasePassword = nil },
		"plain HTTP":     func(s *agentv1.AppInstallationSpec) { s.Url = "http://blog.example" },
		"a path":         func(s *agentv1.AppInstallationSpec) { s.Url = "https://blog.example/x" },
		"no app":         func(s *agentv1.AppInstallationSpec) { s.App = nil },
		"a title":        func(s *agentv1.AppInstallationSpec) { s.GetWordpress().Title = "a\nb" },
		"a language":     func(s *agentv1.AppInstallationSpec) { s.GetWordpress().Language = "--x" },
		"a user name":    func(s *agentv1.AppInstallationSpec) { s.GetWordpress().AdminUser = "-x" },
		"a mail address": func(s *agentv1.AppInstallationSpec) { s.GetWordpress().AdminEmail = "x" },
	} {
		h := newInstallTest(t)
		o := installObject(1)
		change(o.GetAppInstallation())
		if r := h.Apply(bg, o); r.Reason != "BadSpec" || len(h.units.take()) != 0 {
			t.Errorf("%s: %+v", name, r)
		}
	}
}

func TestInstallationLook(t *testing.T) {
	h := newInstallTest(t)
	var asked []string
	h.useDesired(func(string) []*agentv1.DesiredObject { return []*agentv1.DesiredObject{installObject(1)} })
	h.useRequeue(func(kind, id string) { asked = append(asked, kind+"/"+id) })
	h.units.states[installTestUnit] = unitState{Active: "activating", Run: "last"}
	h.units.journal = []string{"Downloading WordPress."}
	h.look(bg)
	h.look(bg) // nothing new
	h.units.journal = []string{"Setting up WordPress."}
	h.look(bg)
	h.units.states[installTestUnit] = unitState{Active: "active", Run: "last"}
	h.look(bg)
	if want := slices.Repeat([]string{"app_installation/i1"}, 3); !slices.Equal(asked, want) {
		t.Errorf("asked for %q", asked)
	}
	if err := h.writeState("i1", stateDone); err != nil {
		t.Fatal(err)
	}
	h.units.states[installTestUnit] = unitState{Active: "inactive"}
	if h.look(bg); len(asked) != 3 {
		t.Error("asked for what is done")
	}
}
