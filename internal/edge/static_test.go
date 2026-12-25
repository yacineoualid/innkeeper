// SPDX-License-Identifier: AGPL-3.0-only

package edge

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/caddyserver/caddy/v2/modules/caddyhttp"
)

func TestCheckRouteKinds(t *testing.T) {
	for name, tc := range map[string]struct {
		r  Route
		ok bool
	}{
		"backend":            {Route{Host: "a.test", Backend: "127.0.0.1:80"}, true},
		"static":             {Route{Host: "a.test", Home: "/home/alice", Root: "sites/blog/public"}, true},
		"redirect":           {Route{Host: "www.a.test", Redirect: "a.test"}, true},
		"nothing":            {Route{Host: "a.test"}, false},
		"two kinds":          {Route{Host: "a.test", Backend: "127.0.0.1:80", Redirect: "b.test"}, false},
		"relative home":      {Route{Host: "a.test", Home: "home/alice", Root: "public"}, false},
		"root out of home":   {Route{Host: "a.test", Home: "/home/alice", Root: "../bob/public"}, false},
		"absolute root":      {Route{Host: "a.test", Home: "/home/alice", Root: "/etc"}, false},
		"home without root":  {Route{Host: "a.test", Home: "/home/alice"}, false},
		"redirect with path": {Route{Host: "a.test", Redirect: "b.test/x"}, false},
	} {
		if err := CheckRoutes([]Route{tc.r}); (err == nil) != tc.ok {
			t.Errorf("%s: %v, want ok %v", name, err, tc.ok)
		}
	}
}

// TestServeStatic tries a static site's files and the attacks of the
// static-file spike (ADR-0017): a link out of the site, a FIFO, hidden
// files.
func TestServeStatic(t *testing.T) {
	home := t.TempDir()
	root := "sites/blog/public"
	pub := filepath.Join(home, root)
	for dir, mode := range map[string]os.FileMode{pub: 0o755, filepath.Join(pub, "docs"): 0o755, filepath.Join(pub, "empty"): 0o755} {
		if err := os.MkdirAll(dir, mode); err != nil {
			t.Fatal(err)
		}
	}
	write := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(pub, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("index.html", "home page")
	write("docs/index.html", "docs page")
	write("style.css", "body{}")
	write(".env", "SECRET=1")
	write("wp-config.php", "<?php define('DB_PASSWORD', 'x');")
	write("old.PHTML", "<?php echo 1;")
	secret := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(secret, []byte("other account"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secret, filepath.Join(pub, "link.txt")); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(filepath.Join(pub, "pipe"), 0o644); err != nil {
		t.Fatal(err)
	}

	get := func(method, target string) (int, string, string) {
		t.Helper()
		w := httptest.NewRecorder()
		err := serveStatic(w, httptest.NewRequest(method, target, nil), home, root)
		var he caddyhttp.HandlerError
		if errors.As(err, &he) {
			return he.StatusCode, "", ""
		}
		if err != nil {
			t.Fatalf("%s %s: %v", method, target, err)
		}
		return w.Code, w.Body.String(), w.Header().Get("Location")
	}
	for target, want := range map[string]struct {
		code int
		body string
		loc  string
	}{
		"/":              {http.StatusOK, "home page", ""},
		"/style.css":     {http.StatusOK, "body{}", ""},
		"/docs/":         {http.StatusOK, "docs page", ""},
		"/docs?x=1":      {http.StatusPermanentRedirect, "", "/docs/?x=1"},
		"/empty/":        {http.StatusNotFound, "", ""},
		"/missing":       {http.StatusNotFound, "", ""},
		"/.env":          {http.StatusNotFound, "", ""},
		"/wp-config.php": {http.StatusNotFound, "", ""},
		"/old.PHTML":     {http.StatusNotFound, "", ""},
		"/link.txt":      {http.StatusNotFound, "", ""},
		"/pipe":          {http.StatusForbidden, "", ""},
		"/../../x":       {http.StatusNotFound, "", ""},
	} {
		code, body, loc := get(http.MethodGet, target)
		if code != want.code || body != want.body || loc != want.loc {
			t.Errorf("GET %s = %d %q %q, want %d %q %q", target, code, body, loc, want.code, want.body, want.loc)
		}
	}
	if code, _, _ := get(http.MethodPost, "/"); code != http.StatusMethodNotAllowed {
		t.Errorf("POST: %d", code)
	}
	// A site whose document root is missing answers 404.
	w := httptest.NewRecorder()
	var he caddyhttp.HandlerError
	if err := serveStatic(w, httptest.NewRequest(http.MethodGet, "/", nil), home, "sites/none/public"); !errors.As(err, &he) || he.StatusCode != http.StatusNotFound {
		t.Errorf("missing root: %v", err)
	}
}

// TestServiceAllowsOpenat2: the edge opens static files with openat2, which
// systemd refuses to a service with RestrictSUIDSGID=.
func TestServiceAllowsOpenat2(t *testing.T) {
	b, err := os.ReadFile("../../packaging/systemd/innkeeper-edge.service")
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range strings.Split(string(b), "\n") {
		if v, ok := strings.CutPrefix(l, "RestrictSUIDSGID="); ok && v != "no" {
			t.Errorf("the edge's service has %s: no static site is served", l)
		}
	}
}
