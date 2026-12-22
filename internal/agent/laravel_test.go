// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/agent/runtimes"
	"github.com/yacineoualid/innkeeper/internal/cage"
)

func laravelObject() *agentv1.DesiredObject {
	o := installObject(1)
	o.GetAppInstallation().App = &agentv1.AppInstallationSpec_Laravel{Laravel: &agentv1.LaravelInstallation{}}
	return o
}

// laravelTop are some of the files and folders that Laravel has beside its
// public folder.
var laravelTop = []string{".env", "artisan", "composer.json", "routes/web.php", "storage/logs/laravel.log", "vendor/autoload.php"}

// preparedLaravel does what the installer does, up to its end.
func (h *installTest) preparedLaravel(t *testing.T) {
	t.Helper()
	for _, f := range laravelTop {
		h.write(t, h.path(installFolder, laravelApp, f), "app")
	}
	h.write(t, h.path(installFolder, "public", "index.php"), "<?php")
	h.units.states[installTestUnit] = unitState{Active: "active", Sub: "exited", Run: "last"}
}

// laravelThere reports whether all of Laravel is in the site, and nothing is
// left of its installation.
func (h *installTest) laravelThere(t *testing.T) {
	t.Helper()
	for _, f := range append(slices.Clone(laravelTop), "public/index.php") {
		if !there(h.path(f)) {
			t.Errorf("%s is not in the site", f)
		}
	}
	for _, f := range []string{installFolder, "public/index.html", "app"} {
		if there(h.path(f)) {
			t.Errorf("%s is in the site", f)
		}
	}
	// Apache may pass through to what the app publishes, and list nothing on
	// the way.
	for f, mode := range map[string]os.FileMode{"storage": 0o710, "storage/app": 0o710, "storage/app/public": 0o750 | os.ModeSetgid} {
		if fi, err := os.Stat(h.path(f)); err != nil || fi.Mode()&(os.ModePerm|os.ModeSetgid) != mode {
			t.Errorf("%s: %v, %v", f, fi, err)
		}
	}
}

func TestLaravelInstallation(t *testing.T) {
	h := newInstallTest(t)
	obj := laravelObject()
	if r := h.Apply(bg, obj); r.State != agentv1.ObjectState_OBJECT_STATE_PROGRESSING {
		t.Fatalf("%+v", r)
	}
	if !slices.Equal(h.asked, []string{runtimes.Composer}) || !slices.Equal(h.runtimes.ensured, []string{"php-8.4"}) {
		t.Errorf("tools %q, runtimes %q", h.asked, h.runtimes.ensured)
	}
	for f, mode := range map[string]os.FileMode{installFolder: 0o700, installFolder + "/public": 0o750 | os.ModeSetgid} {
		if fi, err := os.Stat(h.path(f)); err != nil || fi.Mode()&(os.ModePerm|os.ModeSetgid) != mode {
			t.Errorf("%s: %v, %v", f, fi, err)
		}
	}
	f, err := os.Open(filepath.Join(h.root, installFile("i1")))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	s, err := cage.ReadService(f)
	if err != nil || s.Command != laravelInstaller || s.Folder != "/home/alice/sites/blog/.innkeeper-new" || s.Env["APP_ROOT"] != s.Folder ||
		s.Env["APP_NAME"] != "blog" || s.Env["APP_URL"] != "https://blog.example" || s.Env["DB_PASSWORD"] != "hunter2hunter2" || s.Env["COMPOSER_PHAR"] != runtimes.Composer {
		t.Errorf("%+v, %v", s, err)
	}
	h.preparedLaravel(t)
	if r := h.Apply(bg, obj); r.State != agentv1.ObjectState_OBJECT_STATE_READY {
		t.Fatalf("%+v", r)
	}
	h.laravelThere(t)
	if r := h.Delete(bg, &agentv1.DesiredObject{Id: "i1", Deleted: true, Spec: obj.GetSpec()}); r.State != agentv1.ObjectState_OBJECT_STATE_DELETED {
		t.Errorf("%+v", r)
	}
	h.laravelThere(t)
}

// TestLaravelCutShort: an agent that stops between any two of its steps goes
// on from there, and public comes last.
func TestLaravelCutShort(t *testing.T) {
	for moved := range len(laravelTop) {
		h := newInstallTest(t)
		obj := laravelObject()
		h.Apply(bg, obj)
		h.preparedLaravel(t)
		if err := h.writeState("i1", stateMoving); err != nil {
			t.Fatal(err)
		}
		entries, err := os.ReadDir(h.path(installFolder, laravelApp))
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries[:min(moved, len(entries))] {
			if err := os.Rename(h.path(installFolder, laravelApp, e.Name()), h.path(e.Name())); err != nil {
				t.Fatal(err)
			}
		}
		if there(h.path("public", "index.php")) {
			t.Error("public came before what it needs")
		}
		if r := h.Apply(bg, obj); r.State != agentv1.ObjectState_OBJECT_STATE_READY {
			t.Errorf("after %d: %+v", moved, r)
		}
		h.laravelThere(t)
	}

	// After the swap, before its folder went.
	h := newInstallTest(t)
	h.Apply(bg, laravelObject())
	h.preparedLaravel(t)
	h.Apply(bg, laravelObject())
	if err := os.Remove(filepath.Join(h.root, installState("i1"))); err != nil {
		t.Fatal(err)
	}
	if err := h.writeState("i1", stateMoving); err != nil {
		t.Fatal(err)
	}
	h.write(t, h.path(installFolder, "public", "index.html"), "old")
	if r := h.Apply(bg, laravelObject()); r.State != agentv1.ObjectState_OBJECT_STATE_READY {
		t.Errorf("%+v", r)
	}
	h.laravelThere(t)
}

// TestLaravelKeepsFiles never takes the place of what is beside the document
// root either, nor follows a link there.
func TestLaravelKeepsFiles(t *testing.T) {
	outside := t.TempDir()
	for name, put := range map[string]func(h *installTest) error{
		"a folder":            func(h *installTest) error { return os.Mkdir(h.path("vendor"), 0o755) },
		"a file":              func(h *installTest) error { return os.WriteFile(h.path("notes.txt"), []byte("mine"), 0o600) },
		"a page":              func(h *installTest) error { return os.WriteFile(h.path("public", "x.php"), nil, 0o600) },
		"a link":              func(h *installTest) error { return os.Symlink(outside, h.path("storage")) },
		"a link that is dead": func(h *installTest) error { return os.Symlink("/nowhere", h.path(".env")) },
	} {
		t.Run(name, func(t *testing.T) {
			h := newInstallTest(t)
			dir, err := h.openSite(laravelObject().GetAppInstallation())
			if err != nil {
				t.Fatal(err)
			}
			_ = syscall.Close(dir)
			if err := put(h); err != nil {
				t.Fatal(err)
			}
			if r := h.Apply(bg, laravelObject()); r.Reason != "SiteNotEmpty" {
				t.Errorf("before it begins: %+v", r)
			}
			// At the last moment, and also when it was cut short.
			for _, again := range []bool{false, true} {
				h = newInstallTest(t)
				h.Apply(bg, laravelObject())
				h.preparedLaravel(t)
				if err := put(h); err != nil {
					t.Fatal(err)
				}
				if again {
					if name == "a file" {
						continue // in nobody's way
					}
					if err := h.writeState("i1", stateMoving); err != nil {
						t.Fatal(err)
					}
				}
				if r := h.Apply(bg, laravelObject()); r.Reason != "SiteNotEmpty" || there(h.path("public", "index.php")) {
					t.Errorf("again %v: %+v", again, r)
				}
			}
			if names, err := os.ReadDir(outside); err != nil || len(names) != 0 {
				t.Errorf("outside: %v, %v", names, err)
			}
		})
	}
}

// TestLaravelStorageLink: links in the app that was prepared lead the agent,
// which is root, nowhere.
func TestLaravelStorageLink(t *testing.T) {
	outside := t.TempDir()
	if err := os.Chmod(outside, 0o700); err != nil { //nolint:gosec // a directory
		t.Fatal(err)
	}
	h := newInstallTest(t)
	h.Apply(bg, laravelObject())
	h.preparedLaravel(t)
	storage := h.path(installFolder, laravelApp, "storage")
	if err := os.RemoveAll(storage); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, storage); err != nil {
		t.Fatal(err)
	}
	if r := h.Apply(bg, laravelObject()); r.State != agentv1.ObjectState_OBJECT_STATE_FAILED || !strings.Contains(r.Message, "must be a directory, not a link") {
		t.Errorf("%+v", r)
	}
	if fi, err := os.Stat(outside); err != nil || fi.Mode().Perm() != 0o700 {
		t.Errorf("the mode of what the link leads to: %v, %v", fi.Mode(), err)
	}

	// So is an app that is a link as a whole, or that has too much.
	from := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(from, "app")); err != nil {
		t.Fatal(err)
	}
	fd, err := unix.Open(from, unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = unix.Close(fd) }()
	if err := moveEntries(fd, "app", fd); err == nil {
		t.Error("a link was followed")
	}
	for i := range maxAppEntries + 1 {
		h.write(t, filepath.Join(from, "big", strings.Repeat("x", i+1)), "")
	}
	if err := moveEntries(fd, "big", fd); err == nil || !strings.Contains(err.Error(), "more than") {
		t.Errorf("too much: %v", err)
	}
}
