// SPDX-License-Identifier: AGPL-3.0-only

package oldservertest

import (
	"fmt"
	"math/rand/v2"
	"net"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"
)

// Apache gives the World a real one at the loopback, until the test ends. It is to be
// called before Plant. Where there is none, the test is skipped, but not on GitHub.
func (w *World) Apache(t testing.TB) {
	t.Helper()
	for _, a := range []struct{ program, modules, user string }{
		{"/usr/sbin/apache2", "/usr/lib/apache2/modules", "www-data"}, {"/usr/sbin/httpd", "/usr/lib64/httpd/modules", "apache"},
	} {
		if exists(a.program) && exists(a.modules) {
			w.Web.Program, w.Web.Modules, w.Web.User = a.program, a.modules, a.user
			break
		}
	}
	if w.Web.Program == "" {
		if os.Getenv("CI") != "" {
			t.Fatal("there is no Apache")
		}
		t.Skip("there is no Apache")
	}
	if os.Getuid() != 0 {
		me, err := user.Current()
		if err != nil {
			t.Fatal(err)
		}
		w.Web.User = me.Username
	}
	w.Web.HTTP, w.Web.HTTPS = free(t), free(t)
	// Apache's own user has to get to the sites.
	for d := w.Dir; d != "/" && d != os.TempDir(); d = filepath.Dir(d) {
		if err := os.Chmod(d, 0o755); err != nil { //nolint:gosec // a test's own
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		conf := filepath.Join(w.Dir, "etc/apache2/conf")
		if !exists(filepath.Join(conf, "pid")) {
			return
		}
		//nolint:noctx // the test is over, and so is its context
		_ = exec.Command(w.Web.Program, "-f", filepath.Join(conf, "httpd.conf"), "-k", "stop").Run() //nolint:gosec // as above
		for range 100 {
			if !exists(filepath.Join(conf, "pid")) {
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Error("Apache does not end")
	})
}

// StartWeb starts the World's web server, once it is planted.
func (w *World) StartWeb(t testing.TB) {
	t.Helper()
	// Whatever the test's own umask is.
	for _, a := range w.Accounts {
		dirs := []string{filepath.Dir(w.at(Home(a))), w.at(Home(a))}
		_ = filepath.WalkDir(filepath.Join(w.at(Home(a)), "public_html"), func(p string, _ os.DirEntry, _ error) error {
			dirs = append(dirs, p)
			return nil
		})
		for _, d := range dirs {
			if fi, err := os.Lstat(d); err == nil && fi.Mode()&os.ModeSymlink == 0 {
				if err := os.Chmod(d, fi.Mode().Perm()|0o055); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	for _, name := range []string{"rebuildhttpdconf", "restartsrv_httpd"} {
		if out, err := exec.CommandContext(t.Context(), w.at(panel+"/scripts/"+name)).CombinedOutput(); err != nil { //nolint:gosec // as above
			t.Fatalf("%s: %v: %s", name, err, out)
		}
	}
}

// handedOut has the addresses that free has given to somebody, who may not listen there yet.
var handedOut sync.Map

// free returns an address at which nobody listens, for a server that starts later. Its port is
// below those that the kernel hands out: one of them could be a connection's by then. Nobody gets
// it a second time.
func free(t testing.TB) string {
	t.Helper()
	first := 32768
	if b, err := os.ReadFile("/proc/sys/net/ipv4/ip_local_port_range"); err == nil {
		_, _ = fmt.Sscan(string(b), &first)
	}
	first = max(first, 12_000)
	for range 100 {
		address := net.JoinHostPort("127.0.0.1", strconv.Itoa(first-1-rand.IntN(10_000))) //nolint:gosec // nothing here is secret
		if l, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", address); err == nil {
			_ = l.Close()
			if _, had := handedOut.LoadOrStore(address, true); !had {
				return address
			}
		}
	}
	t.Fatal("no port is free")
	return ""
}
