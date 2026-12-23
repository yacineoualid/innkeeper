// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"archive/tar"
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
	"github.com/yacineoualid/innkeeper/internal/hosting/account"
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
	objects map[string][]*agentv1.DesiredObject
	r       *restores
	// tick is called before each thing that takes time; an error from it is
	// what that comes to.
	tick func() error
	// seen are the rights that the project's user was given, one after another.
	seen []string
}

func newRestoreBed(t *testing.T) *restoreBed {
	t.Helper()
	b := &restoreBed{
		t: t, root: t.TempDir(), uid: os.Getuid(), web: os.Getgid(), m: &fakeEngine{installed: true, data: map[string]string{"alice_press": "the database now"}},
		units: &fakeUnits{running: true, states: map[string]unitState{}}, tick: func() error { return nil },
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
	if err := errors.Join(os.MkdirAll(filepath.Dir(full), 0o700), os.WriteFile(full, []byte(body), 0o600), os.Chmod(full, mode)); err != nil { //nolint:gosec // a test's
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
		},
	}
	procs := &processes{units: b.units, isRoot: func() bool { return true }, objects: objects, now: time.Now, started: map[string]time.Time{}, health: map[string]*health{}}
	b.r = newRestores(bk, web, procs, nil)
	b.r.objects, b.r.waitDatabase = objects, 50*time.Millisecond
	b.r.unpack = func(ctx context.Context, _ uint32, dir string, skip []string, archive io.Reader) error {
		if err := b.tick(); err != nil {
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		defer syscall.Umask(syscall.Umask(0))
		return backup.Unpack(archive, b.root+dir, skip...)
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
	if !q.List && !q.Folder {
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
			n := map[string]any{"struct_type": "node", "path": strings.TrimPrefix(name, b.snap), "type": kind, "mode": fi.Mode(), "gid": fi.Sys().(*syscall.Stat_t).Gid, "mtime": fi.ModTime()}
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
		if rel == "." {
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
	if err == nil && q.Folder {
		err = archive.Close()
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

	for name, tc := range map[string]struct {
		change func(b *restoreBed)
		items  []*agentv1.RestoreItem
		want   string
	}{
		"not in the backup":  {nil, []*agentv1.RestoreItem{databaseItem("alice_press", "alice_press"), fileItem("sites/none")}, "~/sites/none: it is not in the backup. Nothing was changed."},
		"no such database":   {func(b *restoreBed) { _ = os.Remove(b.snap + "/databases/mariadb/alice_press.sql") }, all(), "the database alice_press: it is not in the backup. Nothing was changed."},
		"a link":             {nil, []*agentv1.RestoreItem{fileItem("sites/press/public/link")}, "~/sites/press/public/link: a link is put back only with the folder that it is in. Nothing was changed."},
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

// TestUnpackFrom: of two halves that fail, the first one knows why.
func TestUnpackFrom(t *testing.T) {
	b := newRestoreBed(t)
	j := &restoreJob{restores: b.r}
	stop, full := errors.New("the network went away"), errors.New("disk quota exceeded")
	for name, tc := range map[string]struct {
		read   func(io.Writer) error
		unpack func(io.Reader) error
		want   error
	}{
		"both work":          {func(w io.Writer) error { _, err := io.WriteString(w, "x"); return err }, func(r io.Reader) error { _, err := io.ReadAll(r); return err }, nil},
		"reading fails":      {func(io.Writer) error { return stop }, func(r io.Reader) error { _, err := io.ReadAll(r); return fmt.Errorf("cut short: %w", err) }, stop},
		"unpacking fails":    {func(w io.Writer) error { _, _ = io.WriteString(w, "xx"); return errors.New("exit status -1") }, func(io.Reader) error { return full }, full},
		"unpacking stops":    {func(w io.Writer) error { _, err := w.Write(make([]byte, 1<<20)); return err }, func(io.Reader) error { return full }, full},
		"reading fails last": {func(w io.Writer) error { _, _ = io.WriteString(w, "x"); return stop }, func(r io.Reader) error { _, err := io.ReadAll(r); return err }, stop},
	} {
		b.r.unpack = func(_ context.Context, _ uint32, _ string, _ []string, archive io.Reader) error {
			return tc.unpack(archive)
		}
		if err := j.unpackFrom(t.Context(), "/x", nil, tc.read); !errors.Is(err, tc.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func failedUnpack(_ context.Context, _ uint32, _ string, _ []string, archive io.Reader) error {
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
	b.restart()
	b.r.sweep()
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
			if err := j.swap(n, name); err != nil {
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
	if err := j.swap(1, "notes"); err == nil {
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
	b.r.unpack = func(ctx context.Context, _ uint32, _ string, _ []string, _ io.Reader) error {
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
