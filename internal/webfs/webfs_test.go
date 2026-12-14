// SPDX-License-Identifier: AGPL-3.0-only

package webfs

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"testing/fstest"
	"time"

	"golang.org/x/sys/unix"
)

const secret = "DB_PASSWORD=other-account"

// homes builds two account homes in a temporary directory:
//
//	a/public_html/index.html      "hello"
//	a/public_html/sub/page.html   "page"
//	a/private.txt                 "private"
//	b/app/.env                    the secret
//
// and returns the path of a's home and of b's secret.
func homes(t *testing.T) (homeA, secretB string) {
	t.Helper()
	base := t.TempDir()
	homeA = filepath.Join(base, "a")
	write(t, filepath.Join(homeA, "public_html", "index.html"), "hello")
	write(t, filepath.Join(homeA, "public_html", "sub", "page.html"), "page")
	write(t, filepath.Join(homeA, "private.txt"), "private")
	secretB = filepath.Join(base, "b", "app", ".env")
	write(t, secretB, secret)
	return homeA, secretB
}

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func symlink(t *testing.T, target, path string) {
	t.Helper()
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}
}

func openDocroot(t *testing.T, home string) *Docroot {
	t.Helper()
	d, err := OpenDocroot(home, "public_html")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	return d
}

// read opens name and returns its content, or the error.
func read(d *Docroot, name string) (string, error) {
	f, _, err := d.Open(name)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	b, err := io.ReadAll(f)
	return string(b), err
}

func TestOpen(t *testing.T) {
	homeA, secretB := homes(t)
	pub := filepath.Join(homeA, "public_html")
	symlink(t, "index.html", filepath.Join(pub, "own.txt"))
	symlink(t, "../index.html", filepath.Join(pub, "sub", "up.txt"))
	symlink(t, "sub", filepath.Join(pub, "alias"))
	symlink(t, secretB, filepath.Join(pub, "leak.txt"))
	symlink(t, "../../b/app/.env", filepath.Join(pub, "leak-relative.txt"))
	symlink(t, filepath.Dir(secretB), filepath.Join(pub, "dir-b"))
	symlink(t, "../private.txt", filepath.Join(pub, "home-file.txt"))
	symlink(t, "/proc/self/root"+secretB, filepath.Join(pub, "magic.txt"))
	symlink(t, "loop", filepath.Join(pub, "loop"))
	if err := syscall.Mkfifo(filepath.Join(pub, "pipe.txt"), 0o644); err != nil {
		t.Fatal(err)
	}
	d := openDocroot(t, homeA)

	tests := []struct {
		name string
		want string // content, or "" when Open must fail
	}{
		{"index.html", "hello"},
		{"/index.html", "hello"},
		{"sub/page.html", "page"},
		{"own.txt", "hello"},
		{"sub/up.txt", "hello"},
		{"alias/page.html", "page"},
		{"leak.txt", ""},
		{"leak-relative.txt", ""},
		{"dir-b/.env", ""},
		{"home-file.txt", ""}, // inside the home, but outside the document root
		{"magic.txt", ""},
		{"../private.txt", ""},
		{"sub/../../private.txt", ""},
		{"../b/app/.env", ""},
		{"loop", ""},
		{"pipe.txt", ""},
		{"missing.html", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			done := make(chan struct{})
			var got string
			var err error
			go func() {
				got, err = read(d, tt.name)
				close(done)
			}()
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Fatal("Open blocked")
			}
			if tt.want == "" {
				if err == nil {
					t.Fatalf("Open(%q) = %q, want an error", tt.name, got)
				}
				return
			}
			if err != nil || got != tt.want {
				t.Fatalf("Open(%q) = %q, %v; want %q", tt.name, got, err, tt.want)
			}
		})
	}
}

func TestOpenKinds(t *testing.T) {
	homeA, _ := homes(t)
	pub := filepath.Join(homeA, "public_html")
	if err := syscall.Mkfifo(filepath.Join(pub, "pipe.txt"), 0o644); err != nil {
		t.Fatal(err)
	}
	d := openDocroot(t, homeA)

	_, _, err := d.Open("pipe.txt")
	if !errors.Is(err, ErrNotRegular) {
		t.Errorf("Open(FIFO) error = %v, want ErrNotRegular", err)
	}
	_, _, err = d.Open("missing.html")
	if !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("Open(missing) error = %v, want fs.ErrNotExist", err)
	}
	for _, name := range []string{"", "/", ".", "sub"} {
		f, fi, err := d.Open(name)
		if err != nil {
			t.Fatalf("Open(%q): %v", name, err)
		}
		if !fi.IsDir() {
			t.Errorf("Open(%q) is not a directory", name)
		}
		_ = f.Close()
	}
}

func TestOpenDocroot(t *testing.T) {
	homeA, secretB := homes(t)

	// A document root that is a link to another account's directory.
	if err := os.Rename(filepath.Join(homeA, "public_html"), filepath.Join(homeA, "site")); err != nil {
		t.Fatal(err)
	}
	symlink(t, filepath.Dir(secretB), filepath.Join(homeA, "public_html"))
	if _, err := OpenDocroot(homeA, "public_html"); err == nil {
		t.Error("OpenDocroot followed a link out of the home")
	}
	// Relative, through the parent of the home.
	if err := os.Remove(filepath.Join(homeA, "public_html")); err != nil {
		t.Fatal(err)
	}
	symlink(t, "../b/app", filepath.Join(homeA, "public_html"))
	if _, err := OpenDocroot(homeA, "public_html"); err == nil {
		t.Error("OpenDocroot followed a relative link out of the home")
	}
	if _, err := OpenDocroot(homeA, "../b/app"); err == nil {
		t.Error("OpenDocroot accepted a document root outside the home")
	}
	// The home path itself must not go through a link.
	alias := filepath.Join(filepath.Dir(homeA), "alias")
	symlink(t, "b", alias)
	if _, err := OpenDocroot(alias, "app"); err == nil {
		t.Error("OpenDocroot accepted a home path with a link in it")
	}
	// A link that stays inside the home is the account's own business, as
	// with atomic deploys: public_html -> releases/42.
	if err := os.Remove(filepath.Join(homeA, "public_html")); err != nil {
		t.Fatal(err)
	}
	symlink(t, "site", filepath.Join(homeA, "public_html"))
	d := openDocroot(t, homeA)
	if got, err := read(d, "index.html"); err != nil || got != "hello" {
		t.Errorf("Open through an own link = %q, %v", got, err)
	}
}

// TestSearchPermissionOnly checks that directories the web server may pass
// through but not list, as account homes are (0710), do not stop it. As
// root the test proves nothing; CI runs it as an ordinary user.
func TestSearchPermissionOnly(t *testing.T) {
	homeA, _ := homes(t)
	for _, dir := range []string{homeA, filepath.Join(homeA, "public_html", "sub")} {
		if err := os.Chmod(dir, 0o311); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
	}
	d := openDocroot(t, homeA)
	if got, err := read(d, "sub/page.html"); err != nil || got != "page" {
		t.Errorf("Open through search-only directories = %q, %v", got, err)
	}
}

func TestClose(t *testing.T) {
	homeA, _ := homes(t)
	d, err := OpenDocroot(homeA, "public_html")
	if err != nil {
		t.Fatal(err)
	}
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	if err := d.Close(); err != nil {
		t.Errorf("second Close: %v", err)
	}
	if _, _, err := d.Open("index.html"); !errors.Is(err, fs.ErrClosed) {
		t.Errorf("Open after Close error = %v, want fs.ErrClosed", err)
	}
}

// TestSwapRace swaps a harmless file with a link to another account's file
// as fast as the kernel allows, while other goroutines open the name. No
// open may ever return the other account's content. A web server that
// checks a path and then opens it (Apache's SymLinksIfOwnerMatch) loses
// this race; see spikes/static-files.
func TestSwapRace(t *testing.T) {
	homeA, secretB := homes(t)
	pub := filepath.Join(homeA, "public_html")
	write(t, filepath.Join(pub, "race.txt"), "harmless")
	symlink(t, secretB, filepath.Join(pub, ".race-alt"))
	dirLink := filepath.Join(pub, "race-dir")
	if err := os.Mkdir(dirLink, 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(dirLink, ".env"), "harmless")
	symlink(t, filepath.Dir(secretB), filepath.Join(pub, ".race-dir-alt"))
	d := openDocroot(t, homeA)

	duration := 2 * time.Second
	if testing.Short() {
		duration = 200 * time.Millisecond
	}
	var stop atomic.Bool
	var swaps atomic.Int64
	var wg sync.WaitGroup
	swap := func(a, b string) {
		defer wg.Done()
		for !stop.Load() {
			if err := unix.Renameat2(unix.AT_FDCWD, a, unix.AT_FDCWD, b, unix.RENAME_EXCHANGE); err != nil {
				t.Errorf("renameat2: %v", err)
				return
			}
			swaps.Add(1)
		}
	}
	wg.Add(2)
	go swap(filepath.Join(pub, "race.txt"), filepath.Join(pub, ".race-alt"))
	go swap(dirLink, filepath.Join(pub, ".race-dir-alt"))

	var opens, served, leaks atomic.Int64
	var readers sync.WaitGroup
	for range 4 {
		readers.Add(1)
		go func() {
			defer readers.Done()
			for !stop.Load() {
				for _, name := range []string{"race.txt", "race-dir/.env"} {
					opens.Add(1)
					got, err := read(d, name)
					if err != nil {
						continue
					}
					served.Add(1)
					if strings.Contains(got, "other-account") {
						leaks.Add(1)
					}
				}
			}
		}()
	}
	time.Sleep(duration)
	stop.Store(true)
	readers.Wait()
	wg.Wait()

	t.Logf("%d swaps, %d opens, %d served", swaps.Load(), opens.Load(), served.Load())
	if leaks.Load() > 0 {
		t.Fatalf("%d of %d opens returned the other account's file", leaks.Load(), opens.Load())
	}
	if served.Load() == 0 {
		t.Fatal("no open succeeded: the test did not exercise the harmless file")
	}
}

func TestCheckHost(t *testing.T) {
	tests := []struct {
		name      string
		hardlinks string
		fuse      string
		want      int
	}{
		{"protected", "1\n", "", 0},
		{"fuse defaults", "1\n", "# mount_max = 1000\n#user_allow_other\n", 0},
		{"hard links allowed", "0\n", "", 1},
		{"unreadable", "", "", 1},
		{"fuse allow other", "1\n", "mount_max = 1000\n user_allow_other\n", 1},
		{"both", "0\n", "user_allow_other\n", 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fsys := fstest.MapFS{}
			if tt.hardlinks != "" {
				fsys["proc/sys/fs/protected_hardlinks"] = &fstest.MapFile{Data: []byte(tt.hardlinks)}
			}
			if tt.fuse != "" {
				fsys["etc/fuse.conf"] = &fstest.MapFile{Data: []byte(tt.fuse)}
			}
			if got := CheckHost(fsys); len(got) != tt.want {
				t.Errorf("CheckHost() = %q, want %d problems", got, tt.want)
			}
		})
	}
}
