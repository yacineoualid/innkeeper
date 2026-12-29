// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/agent/backup"
	"github.com/yacineoualid/innkeeper/internal/agent/dump"
	"github.com/yacineoualid/innkeeper/internal/agent/mailserver"
	"github.com/yacineoualid/innkeeper/internal/agent/podman"
	"github.com/yacineoualid/innkeeper/internal/hosting/account"
	"github.com/yacineoualid/innkeeper/internal/hosting/container"
	"github.com/yacineoualid/innkeeper/internal/hosting/database"
	"github.com/yacineoualid/innkeeper/internal/hosting/process"
)

const (
	restoreID       = "2f7a1a50-5b32-4b8e-9d5e-0a4c9f6d1b13"
	restoreSnapshot = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
)

// restoreBed is a server with a project, alice, and a backup of it.
type restoreBed struct {
	t    *testing.T
	root string
	// snap is the backup: files, databases and config.
	snap    string
	uid     int
	web     int
	m       *fakeEngine
	units   *fakeUnits
	podman  *fakePodman
	objects map[string][]*agentv1.DesiredObject
	r       *restores
	apps    *containerApps
	mailer  *mailserver.Server // see withMail
	// tick is called before each thing that takes time; an error from it is
	// what that comes to.
	tick func() error
	// end is how an archive ends, once all of it was written; nil for well.
	end error
	// requeued are the container apps that were asked for again.
	requeued []string
	// seen are the rights that the project's user was given, one after another.
	seen []string
}

func newRestoreBed(t *testing.T) *restoreBed {
	t.Helper()
	b := &restoreBed{
		t: t, root: t.TempDir(), uid: os.Getuid(), web: os.Getgid(), m: &fakeEngine{installed: true, data: map[string]string{"alice_press": "the database now"}},
		units: &fakeUnits{running: true, states: map[string]unitState{}}, podman: &fakePodman{}, tick: func() error { return nil },
	}
	if b.uid == 0 {
		b.web = 33
	}
	b.snap = b.root + "/snap"
	b.objects = map[string][]*agentv1.DesiredObject{
		account.Kind:  {{Id: "a", Spec: &agentv1.DesiredObject_Account{Account: &agentv1.AccountSpec{Name: "alice", Uid: uint32(b.uid)}}}}, //nolint:gosec // an ID
		database.Kind: {dbObject("alice", database.MariaDB, "alice_press")},
		database.UserKind: {userObject(t, func(u *agentv1.DatabaseUserSpec) {
			u.Grants = []*agentv1.DatabaseGrantSpec{{Database: "alice_press", Preset: "all"}, {Database: "alice_other", Preset: "all"}}
		})},
	}
	// The project now, and as it was.
	b.folder("home/alice", 0o700, false)
	for _, at := range []string{"home/alice", "snap/files"} {
		b.folder(at, 0o700, false)
		b.folder(at+"/sites", 0o710, true)
		b.folder(at+"/sites/press", 0o710, true)
		b.folder(at+"/sites/press/public", 0o2750, true)
	}
	b.file("home/alice/sites/press/public/index.php", "now", 0o644)
	b.file("home/alice/sites/press/public/newer.php", "a stranger's", 0o644)
	b.file("home/alice/notes", "now", 0o600)
	b.file("snap/files/sites/press/public/index.php", "before", 0o640)
	b.folder("snap/files/sites/press/public/img", 0o2755, true)
	b.file("snap/files/sites/press/public/img/a", "a", 0o604)
	b.file("snap/files/sites/press/settings", "s", 0o600)
	b.file("snap/files/notes", "before", 0o640)
	if err := errors.Join(os.Symlink("img/a", b.snap+"/files/sites/press/public/link"), unix.Mkfifo(b.snap+"/files/sites/press/fifo", 0o600)); err != nil {
		t.Fatal(err)
	}
	b.file("snap/databases/mariadb/alice_press.sql", "the database before", 0o600)
	b.file("snap/databases/mariadb/alice_press2.sql", "another", 0o600)
	b.file("snap/config/server.json", fmt.Sprintf(`{"format":1,"uid":%d,"web_gid":%d}`, b.uid, b.web), 0o600)
	b.restart()
	if err := os.MkdirAll(b.root+"/srv/backups/projects/"+backupRepo, 0o755); err != nil { //nolint:gosec // as on a server
		t.Fatal(err)
	}
	return b
}

// volumes is where the project's Podman keeps volumes.
const volumes = "home/.innkeeper/containers/alice/.local/share/containers/storage/volumes/"

// withApp gives the project a container app with two volumes, one of which has
// data now and before.
func (b *restoreBed) withApp() {
	b.t.Helper()
	b.objects[container.Kind] = []*agentv1.DesiredObject{{Id: "shop", Kind: container.Kind, Generation: 1, Spec: &agentv1.DesiredObject_ContainerApp{ContainerApp: &agentv1.ContainerAppSpec{
		Account: "alice", Uid: 100000, Name: "shop", IdBase: 1_000_000_000, IdCount: 65536, Network: 3, Volumes: []string{"data", "cache"},
		Services: []*agentv1.ContainerServiceSpec{
			{Name: "db", Image: "docker.io/library/postgres:16", Restart: "always", Mounts: []*agentv1.ContainerMount{{Kind: "volume", Source: "data", Target: "/data"}}},
			{Name: "web", Image: "docker.io/library/nginx:1", Restart: "always", Mounts: []*agentv1.ContainerMount{{Kind: "folder", Source: "site", Target: "/site"}}},
		},
	}}}}
	b.apps.users.(*fakeUsers).users["alice"] = User{Name: "alice", UID: 100000} //nolint:forcetypeassert // it is
	b.file("usr/bin/podman", "", 0o600)
	b.file(volumes+"shop_data/_data/rows", "now", 0o600)
	b.file(volumes+"shop_data/_data/newer", "now", 0o600)
	if err := b.apps.host.SaveApp("alice", "shop", podman.App{Network: 3, Hosts: map[string]uint32{"db": 10, "web": 11}}); err != nil {
		b.t.Fatal(err)
	}
	b.units.states[appUnit("db")] = unitState{Active: "active", Sub: "running"}
	b.units.states[appUnit("web")] = unitState{Active: "active", Sub: "running"}
	b.file("snap/volumes/shop_data/_data/rows", "before", 0o640)
	b.folder("snap/volumes/shop_data/_data/sub", 0o2750, false)
	b.file("snap/volumes/shop_data/_data/sub/tool", "x", 0o4755)
	b.file("snap/volumes/shop_old/_data/a", "a", 0o600)
	b.file("snap/volumes/shopping_data/_data/a", "another app's", 0o600)
}

func appUnit(service string) string { return "innkeeper-ctr-alice-shop." + service + ".service" }

func appItem(name string) *agentv1.RestoreItem {
	return &agentv1.RestoreItem{Item: &agentv1.RestoreItem_ContainerApp{ContainerApp: name}}
}

func (b *restoreBed) folder(name string, mode uint32, web bool) {
	b.t.Helper()
	gid := os.Getgid()
	if web {
		gid = b.web
	}
	full := filepath.Join(b.root, name)
	if err := errors.Join(os.MkdirAll(full, 0o700), os.Chown(full, b.uid, gid), unix.Chmod(full, mode)); err != nil {
		b.t.Fatal(err)
	}
}

func (b *restoreBed) file(name, body string, mode os.FileMode) {
	b.t.Helper()
	full := filepath.Join(b.root, name)
	if err := errors.Join(os.MkdirAll(filepath.Dir(full), 0o700), os.WriteFile(full, []byte(body), 0o600), unix.Chmod(full, uint32(mode))); err != nil {
		b.t.Fatal(err)
	}
}

func (b *restoreBed) read(name string) string {
	body, err := os.ReadFile(filepath.Join(b.root, name)) //nolint:gosec // a test's
	if err != nil {
		return "none"
	}
	return string(body)
}

// restart makes the agent anew, as after a restart of it.
func (b *restoreBed) restart() {
	engine := &tickingEngine{fakeEngine: b.m, bed: b}
	objects := func(kind string) []*agentv1.DesiredObject { return b.objects[kind] }
	dbs := &databases{engines: map[string]Engine{database.MariaDB: engine}, objects: objects, log: slog.New(slog.DiscardHandler)}
	users := newFakeUsers(b.root)
	users.groups[account.WebGroup] = Group{Name: account.WebGroup, GID: uint32(b.web)} //nolint:gosec // an ID
	web := &sites{root: b.root, users: users, fchown: unix.Fchown}
	bk := &backups{
		databases: dbs, units: b.units, isRoot: func() bool { return true }, log: dbs.log, wake: make(chan struct{}, 1), poll: time.Millisecond, objects: objects, webGroup: web.webGroupID,
		host: &backup.Host{
			Root: b.root, Now: time.Now, Tool: func(context.Context, string) error { return nil }, Chown: os.Chown,
			Owner: func() (int, int, error) { return b.uid, os.Getgid(), nil }, Run: b.restic,
			Dumper: func() (int, int, error) { return b.uid, os.Getgid(), nil },
		},
	}
	procs := &processes{units: b.units, isRoot: func() bool { return true }, objects: objects, now: time.Now, started: map[string]time.Time{}, health: map[string]*health{}}
	b.apps = &containerApps{
		root: b.root, host: &podman.Host{Root: b.root, Ubuntu: true}, podman: b.podman, units: b.units, users: users, isRoot: func() bool { return true },
		now: time.Now, log: dbs.log, objects: objects, requeue: func(_, id string) { b.requeued = append(b.requeued, id) },
	}
	b.r = newRestores(bk, web, procs, b.apps)
	b.r.objects, b.r.waitDatabase = objects, 50*time.Millisecond
	b.r.unpackVolume = func(ctx context.Context, _ podman.Account, dir string, how backup.Unpacking, archive io.Reader) error {
		if err := errors.Join(b.tick(), ctx.Err()); err != nil {
			return err
		}
		if b.uid != 0 { // only root may give files away
			how.Owners = nil
		}
		defer syscall.Umask(syscall.Umask(0))
		return backup.Unpack(archive, dir, how)
	}
	b.r.unpack = func(ctx context.Context, _ uint32, dir string, how backup.Unpacking, archive io.Reader) error {
		if err := b.tick(); err != nil {
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		defer syscall.Umask(syscall.Umask(0))
		return backup.Unpack(archive, b.root+dir, how)
	}
}

// restic answers readings as restic does, from the folder snap.
func (b *restoreBed) restic(ctx context.Context, dir, _ string, _ backup.Source, w io.Writer) error {
	if err := errors.Join(b.tick(), ctx.Err()); err != nil {
		return err
	}
	var t backup.Task
	body, err := os.ReadFile(dir + "/task") //nolint:gosec // a test's
	if err == nil {
		err = json.Unmarshal(body, &t)
	}
	if err != nil {
		return err
	}
	q := t.Read
	top := b.snap + q.Path
	if !q.List && q.Archive == "" {
		body, err := os.ReadFile(top) //nolint:gosec // a test's
		if err != nil {
			return errors.New("Could not read from the backup: cannot dump file") //nolint:staticcheck // as the service says it
		}
		_, err = w.Write(body)
		return err
	}
	archive := tar.NewWriter(w)
	err = filepath.WalkDir(top, func(name string, _ fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) && name == top {
			return fs.SkipAll
		}
		if err != nil {
			return err
		}
		fi, err := os.Lstat(name)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(top, name)
		kind := map[fs.FileMode]string{0: "file", fs.ModeDir: "dir", fs.ModeSymlink: "symlink", fs.ModeNamedPipe: "fifo"}[fi.Mode().Type()]
		if q.List {
			n := map[string]any{"struct_type": "node", "path": strings.TrimPrefix(name, b.snap), "type": kind, "mode": fi.Mode(), "uid": fi.Sys().(*syscall.Stat_t).Uid, "gid": fi.Sys().(*syscall.Stat_t).Gid, "mtime": fi.ModTime()}
			if kind == "file" {
				n["size"] = fi.Size()
			}
			line, _ := json.Marshal(n)
			if _, err := w.Write(append(line, '\n')); err != nil {
				return err
			}
			if kind == "dir" && rel != "." && !q.Below {
				return fs.SkipDir
			}
			return nil
		}
		if rel == "." || kind == "fifo" && strings.Contains(rel, "/") { // restic leaves those out
			return nil
		}
		link, _ := os.Readlink(name)
		h, err := tar.FileInfoHeader(fi, link)
		if err != nil {
			return err
		}
		h.Name = rel
		if kind == "fifo" { // as restic does
			h.Typeflag, h.Size = tar.TypeReg, 0
		}
		if err := archive.WriteHeader(h); err != nil {
			return err
		}
		if kind == "file" {
			body, _ := os.ReadFile(name) //nolint:gosec // a test's
			_, err = archive.Write(body)
		}
		return err
	})
	if err == nil && q.Archive != "" {
		err = errors.Join(archive.Close(), b.end)
	}
	return err
}

// tickingEngine is a fake engine that can be cut short.
type tickingEngine struct {
	*fakeEngine
	bed *restoreBed
}

func (e *tickingEngine) Reset(ctx context.Context, name string) error {
	if err := errors.Join(e.bed.tick(), ctx.Err()); err != nil {
		return err
	}
	return e.fakeEngine.Reset(ctx, name)
}

func (e *tickingEngine) Load(ctx context.Context, r dump.LoadRequest) error {
	if err := errors.Join(e.bed.tick(), ctx.Err()); err != nil {
		e.data[r.Database] = "cut short"
		return err
	}
	return e.fakeEngine.Load(ctx, r)
}

func (e *tickingEngine) Dump(ctx context.Context, r dump.Request) error {
	if err := errors.Join(e.bed.tick(), ctx.Err()); err != nil {
		return err
	}
	return e.fakeEngine.Dump(ctx, r)
}

func (e *tickingEngine) ApplyUser(ctx context.Context, u database.User) error {
	if err := errors.Join(e.bed.tick(), ctx.Err()); err != nil {
		return err
	}
	_, in := u.Grants["alice_press"]
	_, other := u.Grants["alice_other"]
	e.bed.seen = append(e.bed.seen, fmt.Sprintf("%v %v with %s", in, other, e.data["alice_press"]))
	return e.fakeEngine.ApplyUser(ctx, u)
}

func fileItem(p string) *agentv1.RestoreItem {
	return &agentv1.RestoreItem{Item: &agentv1.RestoreItem_File{File: p}}
}

func databaseItem(name, to string) *agentv1.RestoreItem {
	return &agentv1.RestoreItem{Item: &agentv1.RestoreItem_Database{Database: &agentv1.RestoreDatabase{Engine: database.MariaDB, Name: name, To: to}}}
}

func restoreRequest(folder string, items ...*agentv1.RestoreItem) *agentv1.StartRestoreRequest {
	return &agentv1.StartRestoreRequest{Id: restoreID, Folder: folder, Items: items, Source: &agentv1.BackupSource{
		Account: "alice", Repository: backupRepo, Password: backupSecret, Snapshot: restoreSnapshot,
		Place: &agentv1.BackupPlace{Place: &agentv1.BackupPlace_Directory{Directory: "/srv/backups"}},
	}}
}

// restore puts something back, and returns what came of it.
func (b *restoreBed) restore(q *agentv1.StartRestoreRequest) *agentv1.RestoreResult {
	b.t.Helper()
	if resp := b.r.start(q); resp.GetError() != nil {
		b.t.Fatal(resp)
	}
	b.r.step(b.t.Context())
	return b.result()
}

func (b *restoreBed) result() *agentv1.RestoreResult {
	return b.r.read(&agentv1.ReadRestoreRequest{Id: restoreID, Account: "alice"}).GetReadRestore().GetResult()
}

// tidy checks that nothing is left of a restore but its state.
func (b *restoreBed) tidy() {
	b.t.Helper()
	_ = filepath.WalkDir(b.root+"/home", func(name string, _ fs.DirEntry, _ error) error {
		if strings.Contains(name, backup.RestoreFolder) {
			b.t.Errorf("%s is left", name)
		}
		return nil
	})
	if left, _ := os.ReadDir(b.root + restoreDir + "/alice"); len(left) != 1 || left[0].Name() != restoreStateFile {
		b.t.Errorf("the agent keeps %v", left)
	}
	if body := b.read(restoreDir[1:] + "/alice/state"); strings.Contains(body, backupSecret) {
		b.t.Error("the state has the password")
	}
}

// wantBefore checks that WordPress is as it was in the backup.
func (b *restoreBed) wantBefore() {
	b.t.Helper()
	for name, want := range map[string]string{
		"index.php": "before", "newer.php": "none", "img/a": "a", "../settings": "s", "../fifo": "none", "link": "a",
	} {
		if got := b.read("home/alice/sites/press/public/" + name); got != want {
			b.t.Errorf("%s is %q", name, got)
		}
	}
	if got := b.m.data["alice_press"]; got != "the database before" {
		b.t.Errorf("the database is %q", got)
	}
	for name, want := range map[string]uint32{
		"": 0o40710, "/public": 0o42750, "/public/img": 0o42755, "/public/index.php": 0o100640, "/public/img/a": 0o100604, "/settings": 0o100600,
	} {
		var st unix.Stat_t
		if err := unix.Lstat(b.root+"/home/alice/sites/press"+name, &st); err != nil || st.Mode != want {
			b.t.Errorf("press%s has the mode %o, %v", name, st.Mode, err)
		}
		if wantGID := b.web; name != "/settings" && int(st.Gid) != wantGID {
			b.t.Errorf("press%s has the group %d", name, st.Gid)
		}
	}
}

func TestRestoreInPlace(t *testing.T) {
	b := newRestoreBed(t)
	b.objects[process.Kind] = nil
	if err := os.Symlink("img/a", b.root+"/home/alice/sites/press/old-link"); err != nil {
		t.Fatal(err)
	}
	got := b.restore(restoreRequest("", fileItem("sites/press"), databaseItem("alice_press", "alice_press"), fileItem("notes")))
	if got == nil || got.GetProblem() != "" || got.GetMissing() != "" || got.GetFolder() != "" {
		t.Fatalf("result %v", got)
	}
	b.wantBefore()
	b.tidy()
	if got := b.read("home/alice/notes"); got != "before" {
		t.Errorf("the file is %q", got)
	}
	// The site's user is out before anything is copied, and in again once all
	// is back; its other database is no part of it.
	if want := []string{"false true with the database now", "true true with the database before"}; !slices.Equal(b.seen, want) {
		t.Errorf("the user's rights, in turn: %q", b.seen)
	}
	want := "apply user alice_app; end sessions alice_press; temporary alice_press; dump alice_press; drop temporary; reset alice_press; load alice_press; apply user alice_app"
	var calls []string
	for _, c := range b.m.calls {
		c, _, _ = strings.Cut(c, " until ")
		c, _, _ = strings.Cut(c, " as ")
		c, _, _ = strings.Cut(c, " ik_tmp")
		if c != "ensure" {
			calls = append(calls, c)
		}
	}
	if got := strings.Join(calls, "; "); got != want {
		t.Errorf("the engine was asked: %s", got)
	}
	if b.r.goesOn("alice") || b.r.step(t.Context()) {
		t.Error("it goes on still")
	}
	// What is no longer there comes back, with the folders above it.
	if err := os.RemoveAll(b.root + "/home/alice/sites/press"); err != nil {
		t.Fatal(err)
	}
	q := restoreRequest("", fileItem("sites/press/public/img/a"))
	q.Id = backupID
	if resp := b.r.start(q); resp.GetError() != nil {
		t.Fatal(resp)
	}
	b.r.step(t.Context())
	if got := b.read("home/alice/sites/press/public/img/a"); got != "a" {
		t.Errorf("a file whose folders are gone: %q, %v", got, b.r.states["alice"].Result)
	}
}

func TestRestoreBeside(t *testing.T) {
	b := newRestoreBed(t)
	b.folder("home/alice/restored-2026-12-23", 0o700, false)
	// Loading may take long: the agent's other work must not wait for it.
	b.m.load = func(db string) error {
		if !b.r.closed(db) || b.r.closed("alice_press") {
			t.Errorf("while %s is loaded: closed %v, the one beside it %v", db, b.r.closed(db), b.r.closed("alice_press"))
		}
		return nil
	}
	b.objects[database.Kind] = append(b.objects[database.Kind], dbObject("alice", database.MariaDB, "alice_press_1223"))
	got := b.restore(restoreRequest("restored-2026-12-23", fileItem("sites/press"), fileItem("notes"), databaseItem("alice_press", "alice_press_1223")))
	if got.GetProblem() != "" || got.GetFolder() != "restored-2026-12-23-2" {
		t.Fatalf("result %v", got)
	}
	for name, want := range map[string]string{
		"sites/press/public/index.php": "now", "sites/press/public/newer.php": "a stranger's", "notes": "now",
		"restored-2026-12-23-2/sites/press/public/index.php": "before", "restored-2026-12-23-2/notes": "before", "restored-2026-12-23-2/sites/press/public/img/a": "a",
	} {
		if got := b.read("home/alice/" + name); got != want {
			t.Errorf("%s is %q", name, got)
		}
	}
	if b.m.data["alice_press"] != "the database now" || b.m.data["alice_press_1223"] != "the database before" || len(b.seen) != 0 {
		t.Errorf("databases %v, rights %v", b.m.data, b.seen)
	}
	b.tidy()

	// All of the home, too.
	q := restoreRequest("all", fileItem(""))
	q.Id = backupID
	if resp := b.r.start(q); resp.GetError() != nil {
		t.Fatal(resp)
	}
	b.r.step(t.Context())
	if got := b.read("home/alice/all/sites/press/public/index.php") + b.read("home/alice/all/notes"); got != "beforebefore" {
		t.Errorf("all of the home: %q, %+v", got, b.r.states["alice"].Result)
	}

	// A database that does not load leaves the rest, and no half of itself.
	b.m.load = func(string) error { return errors.New("a table is broken.") } //nolint:staticcheck // as an engine says it
	q = restoreRequest("again", fileItem("notes"), databaseItem("alice_press", "alice_press_1223"))
	q.Id = backupIDTwo
	if resp := b.r.start(q); resp.GetError() != nil {
		t.Fatal(resp)
	}
	b.r.step(t.Context())
	if res := b.r.states["alice"].Result; res.Problem != "The database alice_press could not be loaded: a table is broken. alice_press_1223 is empty." || res.Folder != "again" ||
		b.read("home/alice/again/notes") != "before" || b.m.data["alice_press_1223"] != "" {
		t.Errorf("a database that does not load: %+v, %q", res, b.m.data)
	}
}

// TestRestoreFails: what cannot be done as a whole changes nothing.
func TestRestoreFails(t *testing.T) {
	now := func(b *restoreBed) {
		b.t.Helper()
		if b.read("home/alice/sites/press/public/index.php") != "now" || b.read("home/alice/sites/press/public/newer.php") == "none" || b.m.data["alice_press"] != "the database now" {
			b.t.Errorf("something was changed: %s, %v", b.read("home/alice/sites/press/public/index.php"), b.m.data)
		}
		if last := b.seen; len(last) > 0 && last[len(last)-1] != "true true with the database now" {
			b.t.Errorf("the user's rights at the end: %q", last)
		}
		b.tidy()
	}
	all := func() []*agentv1.RestoreItem {
		return []*agentv1.RestoreItem{fileItem("sites/press"), databaseItem("alice_press", "alice_press")}
	}

	b := newRestoreBed(t)
	b.m.load = func(string) error {
		b.m.load = nil // the state from before loads
		return errors.New("a table is broken")
	}
	if got := b.restore(restoreRequest("", all()...)); got.GetProblem() != "The database alice_press could not be loaded: a table is broken. Everything is as it was before." {
		t.Errorf("a database that does not load: %v", got)
	}
	now(b)

	b = newRestoreBed(t)
	b.m.load = func(string) error { return errors.New("no room") }
	if got := b.restore(restoreRequest("", all()...)); got.GetProblem() != "The database alice_press could not be loaded: no room. The database alice_press could not get back what it had, and is empty now: no room. The backup that was made before this restore has it." {
		t.Errorf("nothing loads: %v", got)
	}

	b = newRestoreBed(t)
	b.m.load = func(string) error { return &dump.PartialError{Missing: "view totals: no such table"} }
	if got := b.restore(restoreRequest("", all()...)); got.GetProblem() != "" || got.GetMissing() != "Of the MariaDB database alice_press, this could not be made again: view totals: no such table." {
		t.Errorf("a view that cannot be made: %v", got)
	}
	b.wantBefore()

	// The disk has room, and the project's folders show how little of it is its.
	little := func(dir string) (uint64, error) {
		if filepath.Base(dir) == "home" {
			return 1 << 40, nil
		}
		return 3, nil
	}
	for name, tc := range map[string]struct {
		change func(b *restoreBed)
		items  []*agentv1.RestoreItem
		want   string
	}{
		"not in the backup":  {nil, []*agentv1.RestoreItem{databaseItem("alice_press", "alice_press"), fileItem("sites/none")}, "~/sites/none: it is not in the backup. Nothing was changed."},
		"no such database":   {func(b *restoreBed) { _ = os.Remove(b.snap + "/databases/mariadb/alice_press.sql") }, all(), "the database alice_press: it is not in the backup. Nothing was changed."},
		"a link":             {nil, []*agentv1.RestoreItem{fileItem("sites/press/public/link")}, "~/sites/press/public/link: a link is put back only with the folder that it is in. Nothing was changed."},
		"no room of its own": {func(b *restoreBed) { b.r.host.Free = little }, all(), "~/sites/press: the project has not enough disk space for it: it takes 0 MB, and 0 MB are left. Nothing was changed."},
		"no room":            {func(b *restoreBed) { b.r.host.Free = func(string) (uint64, error) { return backup.MinFree, nil } }, all(), "~/sites/press: there is not enough room for it on the server's disk: it takes 0 MB. Nothing was changed."},
		"a link in the way":  {func(b *restoreBed) { b.link("sites/press", b.root+"/snap/files/sites/press") }, []*agentv1.RestoreItem{fileItem("sites/press/public")}, "~/sites/press/public: open press (it must be a folder, not a link): not a directory. Nothing was changed."},
		"unpacking fails":    {func(b *restoreBed) { b.r.unpack = failedUnpack }, all(), "~/sites/press: write public/index.php: disk quota exceeded. Nothing was changed."},
		"the disk goes away": {func(b *restoreBed) { _ = os.RemoveAll(b.root + "/srv/backups/projects/" + backupRepo) }, all(), "the backups are not in /srv/backups any longer: if it is on a disk of its own, that is not mounted. Nothing was changed."},
	} {
		b := newRestoreBed(t)
		if tc.change != nil {
			tc.change(b)
		}
		if got := b.restore(restoreRequest("", tc.items...)); got.GetProblem() != tc.want {
			t.Errorf("%s: %v", name, got)
		}
		if name != "a link in the way" {
			now(b)
		} else if b.read("snap/files/sites/press/public/index.php") != "before" {
			t.Error("what a link leads to was changed")
		}
	}
}

func failedUnpack(_ context.Context, _ uint32, _ string, _ backup.Unpacking, archive io.Reader) error {
	_, _ = archive.Read(make([]byte, 512))
	return errors.New("write public/index.php: disk quota exceeded")
}

func (b *restoreBed) link(name, to string) {
	full := b.root + "/home/alice/" + name
	if err := errors.Join(os.RemoveAll(full), os.Symlink(to, full)); err != nil {
		b.t.Fatal(err)
	}
}

// TestRestoreGoesOn cuts a restore short at each of its steps. Another agent
// then ends it, with the same outcome.
func TestRestoreGoesOn(t *testing.T) {
	steps := 0
	for at := 0; ; at++ {
		b := newRestoreBed(t)
		if resp := b.r.start(restoreRequest("", databaseItem("alice_press", "alice_press"), fileItem("sites/press"))); resp.GetError() != nil {
			t.Fatal(resp)
		}
		ctx, stop := context.WithCancel(t.Context())
		var n atomic.Int64 // reading and unpacking go on side by side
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
		if b.r.closed("alice_press") && b.m.data["alice_press"] == "cut short" {
			// A site must not see this.
			if len(b.seen) == 0 || strings.HasPrefix(b.seen[len(b.seen)-1], "true") {
				t.Errorf("cut short at step %d: the site's rights were %q", at, b.seen)
			}
		}
		b.tick = func() error { return nil }
		b.restart()
		b.r.step(t.Context())
		if got := b.result(); got == nil || got.GetProblem() != "" {
			t.Errorf("cut short at step %d: %v", at, got)
		}
		b.wantBefore()
		b.tidy()
	}
	if steps < 10 {
		t.Errorf("only %d steps", steps)
	}
}

// TestRestoreSweep: an agent that is cut short once a restore ended leaves the
// rest to the next one, which does not take it for a new restore.
func TestRestoreSweep(t *testing.T) {
	b := newRestoreBed(t)
	q := restoreRequest("", fileItem("sites/press"), databaseItem("alice_press", "alice_press"))
	if resp := b.r.start(q); resp.GetError() != nil {
		t.Fatal(resp)
	}
	request := b.read(restoreDir[1:] + "/alice/request")
	b.r.step(t.Context())
	want := b.read(restoreDir[1:] + "/alice/state")
	id, _, _ := strings.Cut(restoreID, "-")
	b.file("home/alice/sites/"+backup.RestoreFolder+id+"-0/press/public/index.php", "now", 0o644)
	b.file(restoreDir[1:]+"/alice/1.before/alice_press.sql", "now", 0o600)
	b.file(restoreDir[1:]+"/alice/request", request, 0o600)
	b.file("run/innkeeper/backup-read/0123/password", backupSecret, 0o600)
	b.restart()
	b.r.sweep()
	if got := b.read("run/innkeeper/backup-read/0123/password"); got != "none" {
		t.Error("a reading's password is left")
	}
	b.tidy()
	b.wantBefore()
	if got := b.read(restoreDir[1:] + "/alice/state"); got != want || b.r.step(t.Context()) {
		t.Errorf("the state became %s", got)
	}
}

// TestRestoreSwap: done again, a swap does not swap back.
func TestRestoreSwap(t *testing.T) {
	b := newRestoreBed(t)
	q := restoreRequest("", fileItem("sites/press"), fileItem("notes"))
	if resp := b.r.start(q); resp.GetError() != nil {
		t.Fatal(resp)
	}
	st := b.r.states["alice"]
	j := &restoreJob{restores: b.r, acct: "alice", uid: uint32(b.uid), web: uint32(b.web), st: st, req: q} //nolint:gosec // IDs
	j.reader, _ = b.r.reader(t.Context(), q.GetSource())
	if err := j.fetch(t.Context()); err != nil {
		t.Fatal(err)
	}
	// Until then, only the project sees it.
	if fi, err := os.Stat(b.root + "/home/alice/sites/" + j.gather(0)); err != nil || fi.Mode().Perm() != 0o700 {
		t.Errorf("gathered in %v, %v", fi, err)
	}
	for range 3 {
		for n, name := range []string{"sites/press", "notes"} {
			if err := j.swap(n, j.inHome(name), st.Items[n].Inode); err != nil {
				t.Fatal(err)
			}
		}
		if b.read("home/alice/sites/press/public/index.php") != "before" || b.read("home/alice/notes") != "before" {
			t.Fatal("it was swapped back")
		}
	}
	// What the project puts there instead stays where it is. (The backup's file
	// is kept, or the new one may get its inode.)
	if err := errors.Join(os.Rename(b.root+"/home/alice/notes", b.root+"/home/alice/kept"), os.WriteFile(b.root+"/home/alice/notes", []byte("mine"), 0o600)); err != nil {
		t.Fatal(err)
	}
	if err := j.swap(1, j.inHome("notes"), st.Items[1].Inode); err == nil {
		t.Error("a file that the project made meanwhile was taken for the backup's")
	}
}

func TestRestoreRefuses(t *testing.T) {
	b := newRestoreBed(t)
	file := func(p string) func(*agentv1.StartRestoreRequest) {
		return func(q *agentv1.StartRestoreRequest) { q.Items = []*agentv1.RestoreItem{fileItem(p)} }
	}
	for name, change := range map[string]func(*agentv1.StartRestoreRequest){
		"no ID":              func(q *agentv1.StartRestoreRequest) { q.Id = "../x" },
		"another's account":  func(q *agentv1.StartRestoreRequest) { q.Source.Account = "bob" },
		"no snapshot":        func(q *agentv1.StartRestoreRequest) { q.Source.Snapshot = "latest" },
		"no place":           func(q *agentv1.StartRestoreRequest) { q.Source.Place = nil },
		"nothing":            func(q *agentv1.StartRestoreRequest) { q.Items = nil },
		"an empty part":      func(q *agentv1.StartRestoreRequest) { q.Items = []*agentv1.RestoreItem{{}} },
		"the home in place":  file(""),
		"all sites in place": file("sites"),
		"Innkeeper's own":    file(".innkeeper/wordpress"),
		"out of the home":    file("../bob"),
		"an absolute path":   file("/etc"),
		"a path that is odd": file("a/./b"),
		"a dot":              file("."),
		"a NUL":              file("a\x00"),
		"one in the other":   func(q *agentv1.StartRestoreRequest) { q.Items = append(q.Items, fileItem("sites/press/public")) },
		"a new name in place": func(q *agentv1.StartRestoreRequest) {
			q.Items = []*agentv1.RestoreItem{databaseItem("alice_press", "alice_new")}
		},
		"another's database": func(q *agentv1.StartRestoreRequest) {
			q.Items = []*agentv1.RestoreItem{databaseItem("bob_shop", "bob_shop")}
		},
		"a database twice": func(q *agentv1.StartRestoreRequest) {
			q.Items = []*agentv1.RestoreItem{databaseItem("alice_a", "alice_a"), databaseItem("alice_a", "alice_a")}
		},
		"the same beside": func(q *agentv1.StartRestoreRequest) {
			q.Folder, q.Items = "x", []*agentv1.RestoreItem{databaseItem("alice_a", "alice_a")}
		},
		"an app that is not there": func(q *agentv1.StartRestoreRequest) { q.Items = []*agentv1.RestoreItem{appItem("shop")} },
		"an app that is a path": func(q *agentv1.StartRestoreRequest) {
			q.Folder, q.Items = "x", []*agentv1.RestoreItem{appItem("../shop")}
		},
		"an app twice": func(q *agentv1.StartRestoreRequest) {
			q.Folder, q.Items = "x", []*agentv1.RestoreItem{appItem("shop"), appItem("shop")}
		},
		"a folder that is a path": func(q *agentv1.StartRestoreRequest) { q.Folder = "a/b" },
		"a hidden folder":         func(q *agentv1.StartRestoreRequest) { q.Folder = ".ssh" },
	} {
		q := restoreRequest("", fileItem("sites/press"))
		change(q)
		if resp := b.r.start(q); resp.GetError() == nil {
			t.Errorf("%s: it started", name)
		}
	}
	if b.r.goesOn("alice") {
		t.Fatal("something goes on")
	}
	// A project is backed up or restored, not both; and one restore runs at a
	// time.
	bk := b.r.backups
	if _, err := bk.host.Try(t.Context(), backup.Place{Directory: "/srv/backups"}); err != nil {
		t.Fatal(err)
	}
	if resp := bk.start(startBackup(backupID, "alice")); resp.GetError() != nil {
		t.Fatal(resp)
	}
	q := restoreRequest("", fileItem("notes"))
	if resp := b.r.start(q); resp.GetError().GetCode() != agentv1.AgentError_CODE_BUSY {
		t.Errorf("while the project is backed up: %v", resp)
	}
	bk.states["alice"].Phase = backupEnded
	if resp := b.r.start(q); resp.GetError() != nil {
		t.Fatal(resp)
	}
	if resp := b.r.start(q); resp.GetError() != nil || b.result() != nil {
		t.Errorf("asked again: %v", resp)
	}
	if resp := bk.start(startBackup(backupIDTwo, "alice")); resp.GetError().GetCode() != agentv1.AgentError_CODE_BUSY {
		t.Errorf("a backup while a restore waits: %v", resp)
	}
	q = restoreRequest("", fileItem("notes"))
	q.Id = backupIDTwo
	if resp := b.r.start(q); resp.GetError().GetCode() != agentv1.AgentError_CODE_BUSY {
		t.Errorf("a second restore: %v", resp)
	}
}

// TestRestoreWithoutItsAccount: nothing is written once the account is gone.
func TestRestoreWithoutItsAccount(t *testing.T) {
	b := newRestoreBed(t)
	if resp := b.r.start(restoreRequest("", fileItem("sites/press"))); resp.GetError() != nil {
		t.Fatal(resp)
	}
	at := make(chan struct{}, 100)
	b.r.unpack = func(ctx context.Context, _ uint32, _ string, _ backup.Unpacking, _ io.Reader) error {
		at <- struct{}{}
		<-ctx.Done()
		return ctx.Err()
	}
	done := make(chan struct{})
	go func() { b.r.step(t.Context()); close(done) }()
	<-at
	if err := b.r.removeAccount(t.Context(), "alice"); err != nil {
		t.Fatal(err)
	}
	<-done
	if _, err := os.Stat(b.root + restoreDir + "/alice"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("something is left: %v", err)
	}
	if b.r.step(t.Context()) {
		t.Error("it goes on without its account")
	}
}

// TestRestoreRestarts: programs are still in the folder that was there before.
func TestRestoreRestarts(t *testing.T) {
	b := newRestoreBed(t)
	add := func(name, kind, folder string, stopped bool) {
		b.objects[process.Kind] = append(b.objects[process.Kind], &agentv1.DesiredObject{Id: name, Kind: process.Kind, Spec: &agentv1.DesiredObject_Process{Process: &agentv1.ProcessSpec{
			Account: "alice", Uid: 100000, Name: name, Kind: kind, Command: "x", Folder: folder, Stopped: stopped,
		}}})
	}
	add("queue", process.KindWorker, "/home/alice/sites/press", false)
	add("other", process.KindWorker, "/home/alice/apps/other", false)
	add("ended", process.KindWorker, "/home/alice/sites/press", true)
	if got := b.restore(restoreRequest("", fileItem("sites/press/public"))); got.GetProblem() != "" || got.GetMissing() != "" {
		t.Fatalf("result %v", got)
	}
	var restarted []string
	for _, c := range b.units.take() {
		if strings.HasPrefix(c, "restart ") {
			restarted = append(restarted, c)
		}
	}
	if !slices.Equal(restarted, []string{"restart innkeeper-proc-alice-queue.service"}) {
		t.Errorf("restarted %q", restarted)
	}
}

// wantVolume checks that the app's data is as it was in the backup.
func (b *restoreBed) wantVolume() {
	b.t.Helper()
	for name, want := range map[string]string{"rows": "before", "newer": "none", "sub/tool": "x"} {
		if got := b.read(volumes + "shop_data/_data/" + name); got != want {
			b.t.Errorf("%s is %q", name, got)
		}
	}
	if left, _ := os.ReadDir(b.root + "/" + volumes + "shop_data"); len(left) != 1 {
		b.t.Errorf("the volume's folder has %v", left)
	}
	if b.uid != 0 {
		return
	}
	for name, want := range map[string]uint32{"rows": 0o100640, "sub": 0o42750, "sub/tool": 0o104755} {
		var st unix.Stat_t
		if err := unix.Lstat(b.root+"/"+volumes+"shop_data/_data/"+name, &st); err != nil || st.Mode != want {
			b.t.Errorf("%s has the mode %o, %v", name, st.Mode, err)
		}
	}
}

func TestRestoreApp(t *testing.T) {
	b := newRestoreBed(t)
	b.withApp()
	// The app is stopped when its data changes, and does not start before it
	// is there.
	held := false
	b.tick = func() error {
		if b.r.holds("alice", "shop") {
			held = true
			for _, s := range []string{"db", "web"} {
				if st := b.units.states[appUnit(s)]; st.Active != "inactive" {
					t.Errorf("%s is %s while its data changes", s, st.Active)
				}
			}
			if r := b.apps.Apply(t.Context(), b.objects[container.Kind][0]); r.Reason != "Restoring" {
				t.Errorf("the app is %+v", r)
			}
			if resp := b.apps.restart(t.Context(), &agentv1.RestartContainerAppRequest{Account: "alice", App: "shop"}); resp.GetError() == nil {
				t.Error("it was restarted")
			}
		} else if !held && b.read(volumes+"shop_data/_data/rows") != "now" {
			t.Error("the data changed while the app runs")
		}
		return nil
	}
	got := b.restore(restoreRequest("", appItem("shop"), databaseItem("alice_press", "alice_press"), fileItem("containers/shop/site")))
	if got.GetProblem() != "~/containers/shop/site: it is not in the backup. Nothing was changed." {
		t.Fatalf("result %v", got)
	}
	if b.units.states[appUnit("db")].Active != "active" || b.read(volumes+"shop_data/_data/rows") != "now" {
		t.Error("something was changed")
	}
	b.tidy()
	b.file("snap/files/containers/shop/site/index.html", "before", 0o644)
	q := restoreRequest("", appItem("shop"), databaseItem("alice_press", "alice_press"), fileItem("containers/shop/site"))
	q.Id = backupIDTwo
	if resp := b.r.start(q); resp.GetError() != nil {
		t.Fatal(resp)
	}
	b.r.step(t.Context())
	got = b.r.read(&agentv1.ReadRestoreRequest{Id: q.GetId(), Account: "alice"}).GetReadRestore().GetResult()
	if got.GetProblem() != "" || got.GetMissing() != "The container app shop no longer has the volume old, which was left out. The backup does not have the volume cache of shop, which stays as it is." {
		t.Fatalf("result %v", got)
	}
	b.wantVolume()
	b.tidy()
	if b.r.holds("alice", "shop") || !slices.Equal(b.requeued, []string{"shop"}) {
		t.Errorf("the app was asked for again: %q", b.requeued)
	}
	if calls := strings.Join(b.units.take(), "\n"); strings.Contains(calls, "restart") {
		t.Errorf("it was started in two ways: %s", calls)
	}
	if b.read("home/alice/containers/shop/site/index.html") != "before" || b.m.data["alice_press"] != "the database before" {
		t.Error("the rest is not as it was")
	}
}

// TestRestoreAppFails: the app runs again with what it had.
func TestRestoreAppFails(t *testing.T) {
	b := newRestoreBed(t)
	b.withApp()
	b.m.load = func(string) error {
		if b.m.data["alice_press"] == "" && b.units.states[appUnit("db")].Active == "active" {
			t.Error("the app runs")
		}
		return errors.New("a table is broken")
	}
	got := b.restore(restoreRequest("", appItem("shop"), databaseItem("alice_press", "alice_press")))
	if !strings.HasPrefix(got.GetProblem(), "The database alice_press could not be loaded: a table is broken.") {
		t.Fatalf("result %v", got)
	}
	if b.read(volumes+"shop_data/_data/rows") != "now" || b.r.holds("alice", "shop") || !slices.Equal(b.requeued, []string{"shop"}) {
		t.Errorf("the data is %q, asked again %q", b.read(volumes+"shop_data/_data/rows"), b.requeued)
	}
	b.tidy()

	b = newRestoreBed(t)
	b.withApp()
	b.units.fail = map[string]error{"stop": errors.New("systemd is\nin a state")}
	got = b.restore(restoreRequest("", appItem("shop"), fileItem("notes")))
	if got.GetProblem() != "the container app shop could not be stopped: systemd is in a state. Nothing was changed." || b.read("home/alice/notes") != "now" {
		t.Errorf("an app that does not stop: %v", got)
	}
	b.tidy()

	b = newRestoreBed(t)
	b.withApp()
	b.objects[container.Kind][0].GetContainerApp().Volumes = []string{"new"}
	if got := b.restore(restoreRequest("", appItem("shop"))); got.GetProblem() != "the data of shop: the backup has none of the volumes that the app has now. Nothing was changed." {
		t.Errorf("other volumes: %v", got)
	}
}

// TestRestoreAppGoesOn cuts a restore of an app's data short at each of its
// steps.
func TestRestoreAppGoesOn(t *testing.T) {
	steps := 0
	for at := 0; ; at++ {
		b := newRestoreBed(t)
		b.withApp()
		if resp := b.r.start(restoreRequest("", appItem("shop"), databaseItem("alice_press", "alice_press"))); resp.GetError() != nil {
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
		if b.r.holds("alice", "shop") && b.units.states[appUnit("db")].Active == "active" {
			t.Errorf("cut short at step %d: the app runs", at)
		}
		b.tick = func() error { return nil }
		b.restart()
		b.r.step(t.Context())
		if got := b.result(); got == nil || got.GetProblem() != "" {
			t.Errorf("cut short at step %d: %v", at, got)
		}
		b.wantVolume()
		b.tidy()
	}
	if steps < 10 {
		t.Errorf("only %d steps", steps)
	}
}

func TestRestoreAppBeside(t *testing.T) {
	b := newRestoreBed(t)
	b.withApp()
	b.objects[container.Kind] = nil // the app is gone
	got := b.restore(restoreRequest("again", appItem("shop"), fileItem("")))
	if got.GetProblem() != "" || got.GetMissing() != "" || got.GetFolder() != "again" {
		t.Fatalf("result %v", got)
	}
	for name, want := range map[string]string{
		"container-data/shop/data/rows": "before", "container-data/shop/data/sub/tool": "x", "container-data/shop/old/a": "a", "notes": "before", "container-data/shopping": "none",
	} {
		if got := b.read("home/alice/again/" + name); got != want {
			t.Errorf("%s is %q", name, got)
		}
	}
	var st unix.Stat_t
	if err := unix.Lstat(b.root+"/home/alice/again/container-data/shop/data/sub/tool", &st); err != nil || st.Mode != 0o100755 {
		t.Errorf("the project's copy has the mode %o, %v", st.Mode, err)
	}
	if b.read(volumes+"shop_data/_data/rows") != "now" {
		t.Error("the present data changed")
	}
	b.tidy()
}

// TestHaltWaits: whoever began to start the app before it was held is waited
// for, and stopped again.
func TestHaltWaits(t *testing.T) {
	b := newRestoreBed(t)
	b.withApp()
	defer func(d time.Duration) { haltPoll = d }(haltPoll)
	haltPoll = time.Millisecond
	over := b.apps.mayStart("shop")
	done := make(chan error, 1)
	go func() { done <- b.apps.halt(t.Context(), "alice", "shop") }()
	select {
	case err := <-done:
		t.Fatalf("it did not wait: %v", err)
	case <-time.After(30 * time.Millisecond):
	}
	over()
	if err := <-done; err != nil || b.units.states[appUnit("db")].Active != "inactive" {
		t.Errorf("halted: %v", err)
	}
	if err := b.apps.halt(t.Context(), "alice", "none"); err == nil {
		t.Error("an app that is not there was stopped")
	}
}

func TestDownloadBackup(t *testing.T) {
	b := newRestoreBed(t)
	b.withApp()
	get := func(change func(*agentv1.DownloadBackupRequest)) (string, *agentv1.AgentResponse, *agentv1.TunnelEnd) {
		q := &agentv1.DownloadBackupRequest{Source: restoreRequest("").GetSource()}
		change(q)
		tun := newFakeTunnel()
		ctx := withTunnels(t.Context(), tunnelOpener{base: t.Context(), open: func(context.Context, string) (tunnel, error) { return tun, nil }})
		resp, ok := b.r.answer(ctx, &agentv1.AgentRequest{Id: "1", Body: &agentv1.AgentRequest_DownloadBackup{DownloadBackup: q}})
		if !ok || resp.GetError() != nil {
			return "", resp, nil
		}
		var got strings.Builder
		for m := range tun.out {
			if m.GetEnd() != nil {
				return got.String(), resp, m.GetEnd()
			}
			got.Write(m.GetData())
		}
		return got.String(), resp, nil
	}
	file := func(p string) func(*agentv1.DownloadBackupRequest) {
		return func(q *agentv1.DownloadBackupRequest) { q.Part = &agentv1.DownloadBackupRequest_Path{Path: p} }
	}
	db := func(name string) func(*agentv1.DownloadBackupRequest) {
		return func(q *agentv1.DownloadBackupRequest) {
			q.Part = &agentv1.DownloadBackupRequest_Database{Database: &agentv1.BackupDatabase{Engine: database.MariaDB, Name: name}}
		}
	}
	mailbox := func(address string) func(*agentv1.DownloadBackupRequest) {
		return func(q *agentv1.DownloadBackupRequest) {
			q.Part = &agentv1.DownloadBackupRequest_Mailbox{Mailbox: address}
		}
	}
	big := strings.Repeat("0123456789", 20_000)
	b.file("snap/files/big", big, 0o600)
	body, resp, end := get(file("/files/big"))
	if body != big || end.GetExitCode() != 0 || resp.GetDownloadBackup().GetSize() != 200_000 || resp.GetDownloadBackup().GetType() != agentv1.BackupFileType_BACKUP_FILE_TYPE_FILE {
		t.Errorf("a file: %d bytes, %v, %v", len(body), resp, end)
	}
	for _, p := range []string{"/files/sites/press", "/volumes/shop_data/_data", "/files"} {
		body, resp, end = get(file(p))
		if body == "" || end.GetExitCode() != 0 || resp.GetDownloadBackup().Size != nil || resp.GetDownloadBackup().GetType() != agentv1.BackupFileType_BACKUP_FILE_TYPE_FOLDER {
			t.Errorf("%s: %d bytes, %v, %v", p, len(body), resp, end)
		}
	}
	body, _, end = get(db("alice_press"))
	z, err := gzip.NewReader(strings.NewReader(body))
	if err != nil {
		t.Fatal(err, end)
	}
	if script, err := io.ReadAll(z); err != nil || string(script) != "-- as SQL: the database before" || z.Name != "alice_press.sql" {
		t.Errorf("a database: %s %q, %v", z.Name, script, err)
	}
	for name, tc := range map[string]struct {
		change func(*agentv1.DownloadBackupRequest)
		want   agentv1.AgentError_Code
	}{
		"nothing":             {func(*agentv1.DownloadBackupRequest) {}, agentv1.AgentError_CODE_UNSUPPORTED},
		"a file that is gone": {file("/files/none"), agentv1.AgentError_CODE_NOT_FOUND},
		"a link":              {file("/files/sites/press/public/link"), agentv1.AgentError_CODE_INVALID},
		"a FIFO":              {file("/files/sites/press/fifo"), agentv1.AgentError_CODE_INVALID},
		"the settings":        {file("/config/server.json"), agentv1.AgentError_CODE_INVALID},
		"a dump":              {file("/databases/mariadb"), agentv1.AgentError_CODE_INVALID},
		"out of the files":    {file("/files/../config"), agentv1.AgentError_CODE_FAILED},
		"mail as a path":      {file("/mail"), agentv1.AgentError_CODE_INVALID},
		"no such mailbox":     {mailbox("bert@example.com"), agentv1.AgentError_CODE_NOT_FOUND},
		"another's database":  {db("bob_shop"), agentv1.AgentError_CODE_INVALID},
		"no such database":    {db("alice_none"), agentv1.AgentError_CODE_NOT_FOUND},
		"another's backup":    {func(q *agentv1.DownloadBackupRequest) { q.Source.Account = "bob"; file("/files")(q) }, agentv1.AgentError_CODE_NOT_FOUND},
	} {
		if _, resp, _ := get(tc.change); resp.GetError().GetCode() != tc.want {
			t.Errorf("%s: %v", name, resp)
		}
	}
	b.withMail()
	// One that is in the backup, and not in the project any more.
	for address, want := range map[string]string{"anna@example.com": "two", "gone@example.com": "four"} {
		body, resp, end = get(mailbox(address))
		if !strings.Contains(body, want) || strings.Contains(body, "contacts") || end.GetExitCode() != 0 || resp.GetDownloadBackup().GetType() != agentv1.BackupFileType_BACKUP_FILE_TYPE_FOLDER {
			t.Errorf("%s: %q, %v, %v", address, body, resp, end)
		}
	}
	if n := len(b.r.downloads); n != 0 {
		t.Fatalf("%d downloads go on", n)
	}
	// One that breaks off says so, and a server allows a few at a time.
	b.tick = func() error {
		if len(b.r.downloads) == 1 && b.read("half") == "none" {
			b.file("half", "x", 0o600)
			return nil
		}
		return errors.New("the network went away")
	}
	if _, _, end = get(file("/files/big")); end.GetExitCode() != 1 || end.GetReason() != "the network went away" {
		t.Errorf("one that breaks off: %v", end)
	}
	b.tick = func() error { return nil }
	for range maxBackupDownloads {
		b.r.downloads <- struct{}{}
	}
	if _, resp, _ := get(file("/files/big")); resp.GetError().GetCode() != agentv1.AgentError_CODE_BUSY {
		t.Errorf("too many: %v", resp)
	}
}

// TestDownloadAll: all of a project, as one archive that people open on any computer.
func TestDownloadAll(t *testing.T) {
	b := newRestoreBed(t)
	b.withApp()
	b.withMail()
	b.file(mailBefore+"then-1/Maildir/cur/5.e.h,S=4:2,RS", "five", 0o600)
	b.file("snap/files/sites/press/a:b?.txt", "odd", 0o600)
	b.file("snap/databases/mariadb/bob_shop.sql", "another's", 0o600)
	leadsTo, err := os.Readlink(b.root + "/snap/files/sites/press/public/link")
	if err != nil {
		t.Fatal(err)
	}
	texts := []*agentv1.TextFile{{Name: "README.html", Text: "<h1>Hello"}, {Name: "dns/example.com.zone", Text: "$ORIGIN"}}
	get := func(texts []*agentv1.TextFile) (*zip.Reader, *agentv1.AgentResponse, *agentv1.TunnelEnd) {
		tun := newFakeTunnel()
		ctx := withTunnels(t.Context(), tunnelOpener{base: t.Context(), open: func(context.Context, string) (tunnel, error) { return tun, nil }})
		resp, _ := b.r.answer(ctx, &agentv1.AgentRequest{Id: "1", Body: &agentv1.AgentRequest_DownloadBackup{DownloadBackup: &agentv1.DownloadBackupRequest{
			Source: restoreRequest("").GetSource(), Part: &agentv1.DownloadBackupRequest_All{All: &agentv1.AllOfBackup{Texts: texts}},
		}}})
		if resp.GetError() != nil {
			return nil, resp, nil
		}
		var got bytes.Buffer
		for m := range tun.out {
			if m.GetEnd() != nil {
				z, _ := zip.NewReader(bytes.NewReader(got.Bytes()), int64(got.Len()))
				return z, resp, m.GetEnd()
			}
			got.Write(m.GetData())
		}
		return nil, resp, nil
	}
	z, resp, end := get(texts)
	if z == nil || end.GetExitCode() != 0 || resp.GetDownloadBackup().GetType() != agentv1.BackupFileType_BACKUP_FILE_TYPE_FOLDER {
		t.Fatalf("no archive: %v, %v", resp, end)
	}
	got := map[string]string{}
	for _, f := range z.File {
		r, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(r)
		if err != nil {
			t.Fatal(err)
		}
		if f.Mode()&fs.ModeSymlink != 0 {
			body = append([]byte("-> "), body...)
		}
		if _, twice := got[f.Name]; twice {
			t.Errorf("%s is there twice", f.Name)
		}
		got[f.Name] = string(body)
	}
	if z.File[0].Name != "README.html" {
		t.Errorf("first comes %s", z.File[0].Name)
	}
	for name, want := range map[string]string{
		"README.html": "<h1>Hello", "dns/example.com.zone": "$ORIGIN",
		"databases/mariadb/alice_press.sql": "-- as SQL: the database before", "databases/mariadb/alice_press2.sql": "-- as SQL: another",
		"volumes/shop_data/_data/rows": "before", "volumes/shop_data/_data/sub/": "", "files/sites/press/settings": b.read("snap/files/sites/press/settings"),
		"files/sites/press/a:b?.txt": "odd", "files/sites/press/public/link": "-> " + leadsTo,
		"mail/anna@example.com/INBOX/1.a.h.eml": "one", "mail/anna@example.com/INBOX/2.b.h.eml": "two", "mail/anna@example.com/INBOX/5.e.h-RS.eml": "five",
		"mail/anna@example.com/Old/Entwürfe/3.c.h-Da.eml": "three", "mail/anna@example.com/rules.sieve": "keep;", "mail/gone@example.com/INBOX/4.d.h.eml": "four",
	} {
		if body, ok := got[name]; !ok || body != want {
			t.Errorf("%s: %q, %t, want %q", name, body, ok, want)
		}
	}
	for name := range got {
		for _, no := range []string{"bob", "fifo", "webmail.sqlite", "subscriptions", "tmp", "config"} {
			if strings.Contains(name, no) {
				t.Errorf("%s is in it", name)
			}
		}
	}
	for _, name := range []string{"../x", "/x", "a//b", ""} {
		if _, resp, _ := get([]*agentv1.TextFile{{Name: name}}); resp.GetError().GetCode() != agentv1.AgentError_CODE_INVALID {
			t.Errorf("a text at %q: %v", name, resp)
		}
	}
	// One that breaks off is no archive, so nobody takes it for all that they had. Neither is one
	// of which it only shows at the very end.
	b.end = errors.New("a pack was damaged")
	if z, _, end := get(texts); z != nil || end.GetExitCode() != 1 || !strings.Contains(end.GetReason(), "a pack was damaged") {
		t.Errorf("one that fails at the end: %v, %v", z, end)
	}
	b.end = nil
	b.tick = func() error {
		if len(b.r.downloads) == 1 && b.read("half") == "none" {
			b.file("half", "x", 0o600)
			return nil
		}
		return errors.New("the network went away")
	}
	if z, _, end := get(texts); z != nil || end.GetExitCode() != 1 {
		t.Errorf("one that breaks off: %v, %v", z, end)
	}
}

func TestListBackupFiles(t *testing.T) {
	b := newRestoreBed(t)
	list := func(p string, below bool) (*agentv1.ListBackupFilesResponse, string) {
		q := &agentv1.ListBackupFilesRequest{Source: restoreRequest("").GetSource(), Path: p, Below: below}
		resp := b.r.list(t.Context(), q)
		return resp.GetListBackupFiles(), resp.GetError().GetCode().String()
	}
	names := func(l *agentv1.ListBackupFilesResponse) string {
		var out []string
		for _, f := range l.GetFiles() {
			out = append(out, fmt.Sprintf("%s %d %d", f.GetPath(), f.GetType(), f.GetSize()))
		}
		slices.Sort(out)
		return strings.Join(out, ", ")
	}
	if l, code := list("/files/sites/press", false); names(l) != "fifo 4 0, public 2 0, settings 1 1" || l.GetTruncated() {
		t.Errorf("listed %s, %s", names(l), code)
	}
	if l, code := list("/databases", true); names(l) != "mariadb 2 0, mariadb/alice_press.sql 1 19, mariadb/alice_press2.sql 1 7" {
		t.Errorf("listed %s, %s", names(l), code)
	}
	b.withApp()
	sizes := b.r.list(t.Context(), &agentv1.ListBackupFilesRequest{Source: restoreRequest("").GetSource(), Path: "/volumes", FolderSizes: true})
	if got := names(sizes.GetListBackupFiles()); got != "shop_data 2 7, shop_old 2 1, shopping_data 2 13" {
		t.Errorf("the volumes are %s", got)
	}
	for _, p := range []string{"/files/none", "/files/notes"} {
		if _, code := list(p, false); code != "CODE_NOT_FOUND" {
			t.Errorf("%s: %s", p, code)
		}
	}
	for _, p := range []string{"/etc", "/files/../config", ""} {
		if _, code := list(p, false); code != "CODE_FAILED" {
			t.Errorf("%s: %s", p, code)
		}
	}
	for i := range 6000 {
		b.file(path.Join("snap/files/many", fmt.Sprintf("%0200d", i)), "", 0o600)
	}
	if l, _ := list("/files/many", false); !l.GetTruncated() || len(l.GetFiles()) < 3000 {
		t.Errorf("many files: %d, %v", len(l.GetFiles()), l.GetTruncated())
	}
}
