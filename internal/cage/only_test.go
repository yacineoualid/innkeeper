// SPDX-License-Identifier: AGPL-3.0-only

package cage

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
)

func TestBuildOnly(t *testing.T) {
	p, err := Build(jdoe, []string{"/bin/true"}, Options{Root: t.TempDir(), Only: "/home/jdoe/sites/blog", ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	if p.Folder != "/home/jdoe/sites/blog" || !slices.ContainsFunc(pairs(p.Args, "--ro-bind", 2), func(b []string) bool { return b[0] == "/proc/self/fd/3" && b[1] == p.Folder }) {
		t.Errorf("%q: %q", p.Folder, p.Args)
	}
	for _, b := range append(pairs(p.Args, "--bind", 2), pairs(p.Args, "--ro-bind", 2)...) {
		if b[0] == "/home/jdoe" {
			t.Error("the home is there, too")
		}
	}
	// The first handle is the folder's, and the files come after it.
	if f := pairs(p.Args, "--file", 2); f[0][0] != "4" {
		t.Errorf("files begin with %s", f[0][0])
	}
	for _, only := range []string{"/home/jdoe", "/home", "/etc", "/home/jdoe/../anna", "sites"} {
		if _, err := Build(jdoe, nil, Options{Root: t.TempDir(), Only: only}); err == nil {
			t.Errorf("%s can be shown", only)
		}
	}
}

func TestOpenFolder(t *testing.T) {
	home := t.TempDir()
	if err := os.Symlink("sites/blog", filepath.Join(home, "www")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/etc", filepath.Join(home, "etc")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "file"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	defer syscall.Umask(syscall.Umask(0o077)) // the agent's
	if err := os.Chmod(home, 0o750|os.ModeSetgid); err != nil {
		t.Fatal(err)
	}
	for _, good := range []string{"sites/blog", "www", "sites"} {
		f, err := openFolder(home, good)
		if err != nil {
			t.Errorf("%s: %v", good, err)
			continue
		}
		if fi, err := f.Stat(); err != nil || fi.Mode() != os.ModeDir|os.ModeSetgid|0o755 {
			t.Errorf("%s: %v, %v", good, fi.Mode(), err)
		}
		_ = f.Close()
	}
	for _, bad := range []string{"etc", "file", "..", "../x", "/etc", "a/../b", ".", "sites/"} {
		if f, err := openFolder(home, bad); err == nil {
			t.Errorf("%s can be opened", bad)
			_ = f.Close()
		}
	}
}

// TestOnlyForReal runs bubblewrap, where it can make a cage.
func TestOnlyForReal(t *testing.T) {
	if err := exec.CommandContext(t.Context(), Bwrap, "--unshare-user", "--unshare-pid", "--ro-bind", "/", "/", "--", "/bin/true").Run(); err != nil {
		t.Skip("no cage can be made here:", err)
	}
	// Not below /tmp, which the cage has for itself.
	base, err := os.MkdirTemp("/var/lib", "ikcage")
	if err != nil {
		t.Skip(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(base) })
	a := Account{Name: "anna", UID: 100001, GID: 100001, Home: filepath.Join(base, "anna"), Shell: "/bin/sh"}
	blog := filepath.Join(a.Home, "sites", "blog")
	if err := os.MkdirAll(blog, 0o750); err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{filepath.Join(a.Home, "secret"): "secret", filepath.Join(base, "others"): "secret", filepath.Join(blog, "page"): "a page"} {
		if err := os.WriteFile(name, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for name, to := range map[string]string{"up": "../../secret", "home": a.Home, "handle": "/proc/self/fd/3/../../secret"} {
		if err := os.Symlink(to, filepath.Join(blog, name)); err != nil {
			t.Fatal(err)
		}
	}
	try := func(readOnly bool, script string) string {
		var out bytes.Buffer
		if _, err := launch(a, []string{"/bin/sh", "-c", script}, LaunchOptions{Only: "sites/blog", ReadOnly: readOnly, Stdout: &out, Stderr: &out}); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	out := try(false, "pwd; cat page; echo; ls "+a.Home+"; cat up handle home/secret "+filepath.Join(base, "others")+"; ls /proc/self/fd; echo new > new && echo written")
	if !strings.HasPrefix(out, blog+"\na page\nsites\n") || strings.Contains(out, "\nsecret") || strings.HasSuffix(out, "secret") || !strings.HasSuffix(out, "written\n") {
		t.Errorf("in the folder: %s", out)
	}
	if n := strings.Count(out, "No such file"); n != 4 {
		t.Errorf("%d of 4 ways out lead nowhere: %s", n, out)
	}
	if out := try(true, "cat page; echo x > newer && echo written; rm page; true"); !strings.HasPrefix(out, "a page") || strings.Contains(out, "written") || strings.Count(out, "Read-only") != 2 {
		t.Errorf("read-only: %s", out)
	}
}
