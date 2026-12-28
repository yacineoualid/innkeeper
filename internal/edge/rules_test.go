// SPDX-License-Identifier: AGPL-3.0-only

package edge

import (
	"context"
	"crypto/tls"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/yacineoualid/innkeeper/internal/edge/edgeapi"
	"github.com/yacineoualid/innkeeper/internal/hosting/siterules"
)

func hashOf(t *testing.T, password string) string {
	t.Helper()
	h, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	return string(h)
}

// TestSiteRules runs the edge with an app, a static site and an app that is down.
func TestSiteRules(t *testing.T) {
	if testing.Short() {
		t.Skip("runs Caddy")
	}
	address := ownAddress(t)
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Powered-By", "app")
		if r.URL.Path == "/gone" {
			w.WriteHeader(http.StatusNotFound)
		}
		_, _ = io.WriteString(w, "app "+r.URL.Path+" ["+r.Header.Get("Authorization")+r.Header.Get("X-Original-Url")+"]")
	}))
	defer app.Close()
	home := t.TempDir()
	for name, text := range map[string]string{"index.html": "files", "404.html": "<p>not here", "away.html": "<p>come back"} {
		if err := os.WriteFile(filepath.Join(home, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	files := func(r siterules.Rules) *edgeapi.Rules {
		return &edgeapi.Rules{Rules: r, Home: filepath.Dir(home), Root: filepath.Base(home)}
	}
	backend, anna := strings.TrimPrefix(app.URL, "http://"), []siterules.User{{Name: "anna", Hash: hashOf(t, "s3cret:1")}}

	ctx, cancel := context.WithCancel(context.Background())
	c, done := startEdgeWith(ctx, t, t.TempDir(), func(c *Config) { c.Bind = "" })
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	}()
	api := edgeapi.NewClient(c.Control)
	routes := []Route{
		{Host: "app.test", Backend: backend, Rules: &edgeapi.Rules{Rules: siterules.Rules{
			Redirects: []siterules.Redirect{{From: "/old", To: "/new"}, {From: "/soon/*", To: "https://x.test/*", ForNow: true}, {From: "/private/old", To: "/new"}},
			Access: []siterules.Access{
				{Path: "/private", Kind: siterules.Password, Users: anna},
				{Path: "/private/hook", Kind: siterules.Everybody},
				{Path: "/office", Kind: siterules.OnlyFrom, Networks: []string{"203.0.113.0/24"}},
				{Path: "/here", Kind: siterules.OnlyFrom, Networks: []string{"127.0.0.1", address}},
				{Path: "/away", Kind: siterules.NeverFrom, Networks: []string{address}},
			},
			Headers: []siterules.Header{{Name: "Referrer-Policy", Value: "no-referrer"}, {Name: "X-Powered-By"}},
		}}},
		{Host: "files.test", Home: filepath.Dir(home), Root: filepath.Base(home), Rules: files(siterules.Rules{Pages: siterules.Pages{NotFound: "/404.html"}, Headers: []siterules.Header{{Name: "X-A", Value: "b"}}})},
		{Host: "bare.test", Home: filepath.Dir(home), Root: filepath.Base(home)},
		{Host: "down.test", Backend: "127.0.0.1:1", Rules: files(siterules.Rules{Pages: siterules.Pages{Broken: "/away.html"}})},
		{Host: "lost.test", Backend: "127.0.0.1:1", Rules: files(siterules.Rules{Pages: siterules.Pages{Broken: "/none.html"}})},
	}
	// They are kept in one order, whatever this machine's address is.
	if err := routes[0].Rules.Clean(); err != nil {
		t.Fatal(err)
	}
	if err := api.PutRoutes(t.Context(), routes); err != nil {
		t.Fatal(err)
	}
	if got, err := api.Routes(t.Context()); err != nil || !got[0].Equal(routes[0]) || got[0].Equal(Route{Host: "app.test", Backend: backend}) {
		t.Errorf("the table as read back: %+v, %v", got, err)
	}
	bad := routes[0]
	bad.Rules = &edgeapi.Rules{Rules: siterules.Rules{Access: []siterules.Access{{Path: "/", Kind: "friends"}}}}
	if err := api.PutRoutes(t.Context(), []Route{bad}); err == nil {
		t.Error("rules that nobody knows were taken")
	}

	type opts struct {
		method, user, password string
		header                 http.Header
	}
	ask := func(url string, o opts) (int, string, http.Header) {
		t.Helper()
		tr := &http.Transport{
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, //nolint:gosec // the test CA
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return new(net.Dialer).DialContext(ctx, "tcp", net.JoinHostPort(address, strconv.Itoa(c.HTTPSPort)))
			},
		}
		defer tr.CloseIdleConnections()
		if o.method == "" {
			o.method = http.MethodGet
		}
		req, err := http.NewRequestWithContext(t.Context(), o.method, "https://"+url, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Accept", "text/html,*/*")
		for k, v := range o.header {
			req.Header[k] = v
		}
		if o.user != "" {
			req.SetBasicAuth(o.user, o.password)
		}
		resp, err := (&http.Client{Transport: tr, Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}).Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b), resp.Header
	}
	right := opts{user: "anna", password: "s3cret:1"}
	for _, tc := range []struct {
		url    string
		o      opts
		status int
		body   string
		header string
	}{
		{"app.test/", opts{}, 200, "app / []", "Referrer-Policy: no-referrer"},
		{"app.test/old", opts{}, 301, "", "Location: /new"},
		{"app.test/old?a=b", opts{method: http.MethodPost}, 308, "", "Location: /new?a=b"},
		{"app.test/soon/x", opts{}, 302, "", "Location: https://x.test/x"},
		{"app.test/soon/x", opts{method: http.MethodPut}, 307, "", "Location: https://x.test/x"},
		{"app.test/office", opts{}, 403, "You may not come in here", "Referrer-Policy: no-referrer"},
		{"app.test/office", opts{header: http.Header{"X-Forwarded-For": {"203.0.113.7"}}}, 403, "You may not", ""},
		{"app.test/here", opts{}, 200, "app /here", ""},
		{"app.test/away/x", opts{}, 403, "You may not", ""},
		{"app.test/private", opts{}, 401, "needs a password", `Www-Authenticate: Basic realm="app.test/private", charset="UTF-8"`},
		// All that a program might take for the same path.
		{"app.test//private", opts{}, 401, "", ""},
		{"app.test/./private/x", opts{}, 401, "", ""},
		{"app.test/x/../private", opts{}, 401, "", ""},
		{"app.test/%70rivate", opts{}, 401, "", ""},
		{"app.test/Private;a=b/x", opts{method: http.MethodDelete}, 401, "", ""},
		{"app.test/private/hook/..;/x", opts{}, 401, "", ""},
		// It leads elsewhere only for who may come in.
		{"app.test/private/old", opts{}, 401, "", ""},
		{"app.test/private/old", right, 301, "", "Location: /new"},
		{"app.test/private/hook", opts{}, 200, "app /private/hook []", ""},
		// The app sees neither the password, nor another path than the one that was looked at.
		{"app.test/private/x", right, 200, "app /private/x []", ""},
		{"app.test/", opts{header: http.Header{"X-Original-Url": {"/private"}}}, 200, "app / []", ""},
		{"app.test/gone", opts{}, 404, "app /gone", ""},
		{"files.test/none", opts{}, 404, "<p>not here", "X-A: b"},
		{"files.test/none", opts{header: http.Header{"Accept": {"image/png"}}}, 404, "", "X-A: b"},
		{"files.test/", opts{}, 200, "files", "X-A: b"},
		{"bare.test/none", opts{}, 404, "There is nothing here", ""},
		{"down.test/", opts{}, 502, "<p>come back", "Content-Type: text/html; charset=utf-8"},
		{"lost.test/", opts{}, 502, "This site does not answer", ""},
	} {
		status, body, header := ask(tc.url, tc.o)
		name, value, _ := strings.Cut(tc.header, ": ")
		if status != tc.status || !strings.Contains(body, tc.body) || name != "" && header.Get(name) != value {
			t.Errorf("%s %+v: %d %.80q, %s %q", tc.url, tc.o, status, body, name, header.Get(name))
		}
		if header.Get("X-Powered-By") != "" {
			t.Errorf("%s has a header that was to go", tc.url)
		}
	}

	// Whoever finds a site that does not answer finds the host's status page, once there is one.
	if _, body, _ := ask("lost.test/", opts{}); strings.Contains(body, "How the server is") || strings.Contains(body, "{{") {
		t.Errorf("without a status page: %s", body)
	}
	if err := api.PutSettings(t.Context(), edgeapi.Settings{StatusURL: `https://status.example.com/"x"/`}); err != nil {
		t.Fatal(err)
	}
	if _, body, _ := ask("lost.test/", opts{}); !strings.Contains(body, `<p><a href="https://status.example.com/&#34;x&#34;/" rel="nofollow">How the server is</a></p>`) {
		t.Errorf("with a status page: %s", body)
	}

	// Ten wrong passwords stop an address, and nobody who was let in already.
	for i := range 11 {
		o := opts{user: "anna", password: "wrong"}
		if i%2 == 1 {
			o.user = "nobody"
		}
		want := http.StatusUnauthorized
		if i == 10 {
			want = http.StatusTooManyRequests
		}
		if status, _, _ := ask("app.test/private", o); status != want {
			t.Errorf("wrong password %d: %d, want %d", i+1, status, want)
		}
	}
	if status, _, _ := ask("app.test/private", right); status != http.StatusOK {
		t.Errorf("somebody who was let in before: %d", status)
	}
}

// TestIsServer: only checks of root's on this machine pass the rules.
func TestIsServer(t *testing.T) {
	uid := uint32(0)
	h := &Handler{owner: func(near, far *net.TCPAddr) (uint32, error) {
		if near.Port != 443 || far.Port != 4000 {
			t.Errorf("asked for %v and %v", near, far)
		}
		return uid, nil
	}}
	ask := func(from string) bool {
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		r.RemoteAddr = from
		return h.isServer(r.WithContext(context.WithValue(r.Context(), http.LocalAddrContextKey, &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 443})))
	}
	if !ask("127.0.0.1:4000") || ask("203.0.113.7:4000") {
		t.Error("root's check, or that of a visitor")
	}
	if uid = 100000; ask("127.0.0.1:4000") {
		t.Error("a project's program passes the rules")
	}
}

func TestPasswordsKept(t *testing.T) {
	p, now := newPasswords(), time.Now()
	p.now = func() time.Time { return now }
	hash := hashOf(t, "one")
	if ok, err := p.right(t.Context(), hash, "two"); ok || err != nil || p.known(hash, "two") {
		t.Errorf("a wrong password: %t, %v", ok, err)
	}
	if ok, err := p.right(t.Context(), hash, "one"); !ok || err != nil || !p.known(hash, "one") || p.known(hashOf(t, "one"), "one") {
		t.Errorf("the right one: %t, %v", ok, err)
	}
	if now = now.Add(passwordKept); p.known(hash, "one") {
		t.Error("it is known for ever")
	}
	for range cap(p.work) {
		p.work <- struct{}{}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := p.right(ctx, hash, "one"); err == nil {
		t.Error("it is hashed beside all others")
	}
}
