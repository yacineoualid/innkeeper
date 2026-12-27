// SPDX-License-Identifier: AGPL-3.0-only

package edge

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/libdns/libdns"

	"github.com/yacineoualid/innkeeper/internal/edge/edgeapi"
)

func TestState(t *testing.T) {
	path := filepath.Join(t.TempDir(), "routes.json")
	if routes, err := readState(path); err != nil || routes != nil {
		t.Fatalf("missing file = %v, %v; want an empty table", routes, err)
	}
	want := []Route{{Host: "a.test", Backend: "127.0.0.1:8080"}}
	if err := writeState(path, want); err != nil {
		t.Fatal(err)
	}
	got, err := readState(path)
	if err != nil || len(got) != 1 || !got[0].Equal(want[0]) {
		t.Fatalf("readState = %v, %v", got, err)
	}
	if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("the state file's mode: %v, %v", fi.Mode().Perm(), err)
	}
	// A broken file stops the edge rather than leave it with no sites.
	if err := os.WriteFile(path, []byte(`[{"host":"a.test","backend":"nope"}]`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := readState(path); err == nil {
		t.Error("a table with a bad backend was read")
	}
}

func TestControlAPI(t *testing.T) {
	sh := &shared{state: filepath.Join(t.TempDir(), "routes.json"), table: NewTable()}
	srv := httptest.NewServer(sh.controlAPI())
	defer srv.Close()
	do := func(method, path, body string) (int, string) {
		t.Helper()
		req, err := http.NewRequestWithContext(t.Context(), method, srv.URL+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}

	if code, _ := do("PUT", "/routes", `[{"host":"a.test","backend":"127.0.0.1:1"},{"host":"A.test","backend":"127.0.0.1:2"}]`); code != http.StatusBadRequest {
		t.Errorf("a repeated host: %d", code)
	}
	if code, _ := do("PUT", "/routes", `not json`); code != http.StatusBadRequest {
		t.Errorf("not JSON: %d", code)
	}
	if code, _ := do("PUT", "/routes", `[{"host":"a.test","backend":"127.0.0.1:1"}]`); code != http.StatusNoContent {
		t.Fatalf("PUT /routes: %d", code)
	}
	if saved, err := readState(sh.state); err != nil || len(saved) != 1 {
		t.Errorf("the table was not saved: %v, %v", saved, err)
	}
	if code, body := do("GET", "/routes", ""); code != http.StatusOK || !strings.Contains(body, `"a.test"`) {
		t.Errorf("GET /routes: %d %s", code, body)
	}
	if code, _ := do("POST", "/hold?host=a.test", ""); code != http.StatusNoContent {
		t.Errorf("hold: %d", code)
	}
	if code, _ := do("POST", "/hold?host=a.test", ""); code != http.StatusConflict {
		t.Errorf("a second hold: %d", code)
	}
	if code, _ := do("POST", "/release?host=a.test&backend=127.0.0.1:3", ""); code != http.StatusNoContent {
		t.Errorf("release: %d", code)
	}
	if code, _ := do("POST", "/hold?host=b.test", ""); code != http.StatusConflict {
		t.Errorf("hold of an unknown host: %d", code)
	}
	for query, want := range map[string]int{"": 400, "?account=0": 400, "?account=x": 400, "?account=100000": 204, "?site=one": 204} {
		if code, _ := do("POST", "/cache/empty"+query, ""); code != want {
			t.Errorf("empty the cache with %q: %d, want %d", query, code, want)
		}
	}
	code, body := do("GET", "/status", "")
	var st edgeapi.Status
	if code != http.StatusOK || json.Unmarshal([]byte(body), &st) != nil || st.Hosts != 1 {
		t.Errorf("GET /status: %d %s", code, body)
	}

	// A table that cannot be saved is refused and not used.
	sh.state = filepath.Join(t.TempDir(), "missing", "routes.json")
	if code, _ := do("PUT", "/routes", `[]`); code != http.StatusInternalServerError {
		t.Errorf("PUT with an unwritable state file: %d", code)
	}
	if sh.table.Len() != 1 {
		t.Error("the table changed although it could not be saved")
	}
}

func TestSettings(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "settings.json")
	sh, err := newShared("", "", file)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(sh.controlAPI())
	defer srv.Close()
	put := func(body string) int {
		t.Helper()
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPut, srv.URL+"/settings", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		return resp.StatusCode
	}

	// Without Run, nothing can apply them.
	if code := put(`{"acme_email":"a@example.com"}`); code != http.StatusConflict {
		t.Errorf("without Run: %d, want 409", code)
	}
	if _, err := os.Stat(file); err == nil {
		t.Error("settings that were not used were saved")
	}

	var applied []edgeapi.Settings
	fail := false
	sh.apply = func(s edgeapi.Settings) error {
		if fail {
			return errors.New("refused")
		}
		applied = append(applied, s)
		return nil
	}
	for _, bad := range []string{
		`not json`, `{"acme_email":"not an address"}`, `{"acme_email":"Admin <a@example.com>"}`, `{"other":1}`,
		`{"acme_email":"","wildcards":["example.com"]}`, `{"acme_email":"","wildcards":["*.com"]}`, `{"acme_email":"","wildcards":["*.b.example","*.a.example"]}`, `{"acme_email":"","wildcards":["*.*.example.com"]}`,
	} {
		if code := put(bad); code != http.StatusBadRequest {
			t.Errorf("%s: %d, want 400", bad, code)
		}
	}
	if code := put(`{"acme_email":"a@example.com"}`); code != http.StatusNoContent {
		t.Fatalf("PUT /settings: %d", code)
	}
	if code := put(`{"acme_email":"a@example.com"}`); code != http.StatusNoContent || len(applied) != 1 {
		t.Errorf("the same settings again: %d, applied %d times", code, len(applied))
	}
	if s, ok, err := readSettings(file); err != nil || !ok || s.ACMEEmail != "a@example.com" {
		t.Errorf("saved settings = %+v, %v, %v", s, ok, err)
	}

	// Settings Caddy refuses are not kept.
	fail = true
	if code := put(`{"acme_email":"b@example.com"}`); code != http.StatusInternalServerError {
		t.Errorf("refused settings: %d, want 500", code)
	}
	if s, _, _ := readSettings(file); s.ACMEEmail != "a@example.com" {
		t.Errorf("after a refusal the file holds %+v", s)
	}
	if s, _ := sh.current(); s.ACMEEmail != "a@example.com" {
		t.Errorf("after a refusal the edge uses %+v", s)
	}

	// A broken file stops the edge rather than leave it with other settings.
	if err := os.WriteFile(file, []byte(`{"acme_email":"bad address"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := newShared("", "", file); err == nil {
		t.Error("settings with a bad email were read")
	}
}

func TestCaddyConfigRefuses(t *testing.T) {
	good := Defaults()
	good.ACMEEmail = "admin@example.com"
	if _, err := CaddyConfig(good); err != nil {
		t.Fatalf("the defaults with an email: %v", err)
	}
	// An email is not needed.
	noEmail := good
	noEmail.ACMEEmail = ""
	if _, err := CaddyConfig(noEmail); err != nil {
		t.Errorf("without an email: %v", err)
	}
	for name, change := range map[string]func(*Config){
		"no ACME directory": func(c *Config) { c.ACMEDirectory = "" },
		"same ports":        func(c *Config) { c.HTTPSPort = c.HTTPPort },
		"unknown issuer":    func(c *Config) { c.Issuer = "self" },
		"no control":        func(c *Config) { c.Control = "" },
		"no hold time":      func(c *Config) { c.MaxHold = 0 },
		"port out of range": func(c *Config) { c.HTTPPort = 70000 },
	} {
		c := good
		change(&c)
		if _, err := CaddyConfig(c); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

// freePort returns a port that was free a moment ago.
func freePort(ctx context.Context, t *testing.T) int {
	t.Helper()
	var lc net.ListenConfig
	ln, err := lc.Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	return ln.Addr().(*net.TCPAddr).Port //nolint:forcetypeassert // a TCP listener
}

// control returns a client for the edge's control socket.
func control(c Config) *http.Client {
	return &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, "unix", c.Control)
	}}}
}

// fetch asks the edge for https://HOST/ and returns the status, the body and
// the name the certificate was issued for.
func fetch(t *testing.T, c Config, host string) (int, string, string, error) {
	t.Helper()
	return fetchPath(t, c, host, "/")
}

// fetchPath asks the edge for a path of a host, over HTTPS.
func fetchPath(t *testing.T, c Config, host, path string) (int, string, string, error) {
	t.Helper()
	tr := &http.Transport{
		TLSClientConfig: &tls.Config{ServerName: host, InsecureSkipVerify: true}, //nolint:gosec // the test CA is not trusted; the name is checked below
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "tcp", net.JoinHostPort(c.Bind, strconv.Itoa(c.HTTPSPort)))
		},
	}
	defer tr.CloseIdleConnections()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "https://"+host+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := (&http.Client{Transport: tr, Timeout: 10 * time.Second}).Do(req)
	if err != nil {
		return 0, "", "", err
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	name := ""
	if resp.TLS != nil && len(resp.TLS.PeerCertificates) > 0 {
		if dns := resp.TLS.PeerCertificates[0].DNSNames; len(dns) > 0 {
			name = dns[0]
		}
	}
	return resp.StatusCode, string(b), name, nil
}

// TestEdge runs the whole edge: a route given through the control socket,
// a certificate issued on demand for it, the request proxied to the
// backend, an unknown host refused, and the table kept across a restart.
func TestEdge(t *testing.T) {
	if testing.Short() {
		t.Skip("runs Caddy")
	}
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "hello from "+r.Host)
	}))
	defer backend.Close()
	dir := t.TempDir()

	run := func(check func(c Config)) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		c, done := startEdge(ctx, t, dir)
		check(c)
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("Run: %v", err)
			}
		case <-time.After(10 * time.Second):
			t.Error("the edge did not stop")
		}
	}

	run(func(c Config) {
		routes := `[{"host":"site.test","backend":"` + strings.TrimPrefix(backend.URL, "http://") + `"}]`
		req, _ := http.NewRequestWithContext(t.Context(), http.MethodPut, "http://edge/routes", strings.NewReader(routes))
		resp, err := control(c).Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusNoContent {
			t.Fatalf("PUT /routes: %d", resp.StatusCode)
		}

		code, body, name, err := fetch(t, c, "site.test")
		if err != nil || code != http.StatusOK || body != "hello from site.test" || name != "site.test" {
			t.Errorf("site.test: %d %q, certificate for %q, %v", code, body, name, err)
		}
		if _, _, _, err := fetch(t, c, "unknown.test"); err == nil {
			t.Error("unknown.test got a certificate and an answer")
		}
		// This test comes over loopback, as Innkeeper's own checks do, so
		// nothing is counted.
		if tr, err := edgeapi.NewClient(c.Control).Traffic(t.Context()); err != nil || tr.Started == 0 || len(tr.Hosts) != 0 {
			t.Errorf("traffic %+v, %v", tr, err)
		}
		// The certificate is listed, from Caddy's storage.
		var certs []edgeapi.Certificate
		waitUntil(t, "site.test's certificate in the list", func() bool {
			var err error
			certs, err = edgeapi.NewClient(c.Control).Certificates(t.Context())
			return err == nil && len(certs) == 1
		})
		if certs[0].Host != "site.test" || !strings.Contains(certs[0].Issuer, "Caddy Local Authority") ||
			certs[0].NotAfter.Before(time.Now()) {
			t.Errorf("certificates = %+v", certs)
		}

		// Plain HTTP is redirected to HTTPS.
		client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		req, _ = http.NewRequestWithContext(t.Context(), http.MethodGet, "http://127.0.0.1:"+strconv.Itoa(c.HTTPPort)+"/", nil)
		req.Host = "site.test"
		resp, err = client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode/100 != 3 || !strings.HasPrefix(resp.Header.Get("Location"), "https://site.test") {
			t.Errorf("plain HTTP: %d, Location %q", resp.StatusCode, resp.Header.Get("Location"))
		}

		// New settings reload Caddy; the table and the control API stay.
		api := edgeapi.NewClient(c.Control)
		if err := api.PutSettings(t.Context(), edgeapi.Settings{ACMEEmail: "admin@example.com"}); err != nil {
			t.Fatal(err)
		}
		code, body, _, err = fetch(t, c, "site.test")
		if err != nil || code != http.StatusOK || body != "hello from site.test" {
			t.Errorf("after new settings: %d %q, %v", code, body, err)
		}
		if st, err := api.Status(t.Context()); err != nil || st.Hosts != 1 || !st.Issuing || st.CertsAllowed == 0 {
			t.Errorf("status after new settings = %+v, %v", st, err)
		}
	})

	// After a restart, the saved table and settings are back without the
	// agent's help.
	run(func(c Config) {
		if s, err := edgeapi.NewClient(c.Control).Settings(t.Context()); err != nil || s.ACMEEmail != "admin@example.com" {
			t.Errorf("settings after a restart = %+v, %v", s, err)
		}
		code, body, _, err := fetch(t, c, "site.test")
		if err != nil || code != http.StatusOK || body != "hello from site.test" {
			t.Errorf("after a restart: %d %q, %v", code, body, err)
		}
	})
}

// waitUntil polls ok for a few seconds.
func waitUntil(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for range 100 {
		if ok() {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

// startEdge runs the edge with Caddy's internal CA until ctx ends. Run's
// result arrives on the channel.
func startEdge(ctx context.Context, t *testing.T, dir string) (Config, <-chan error) {
	t.Helper()
	return startEdgeWith(ctx, t, dir, func(*Config) {})
}

// startEdgeWith is startEdge with settings of the test's own. Somebody else may
// take a port that was free a moment ago: then it tries others.
func startEdgeWith(ctx context.Context, t *testing.T, dir string, change func(*Config)) (Config, <-chan error) {
	t.Helper()
	for try := 1; ; try++ {
		c := Defaults()
		c.Bind = "127.0.0.1"
		c.HTTPPort, c.HTTPSPort = freePort(ctx, t), freePort(ctx, t)
		c.Control = filepath.Join(dir, "control.sock")
		c.State = filepath.Join(dir, "routes.json")
		c.Settings = filepath.Join(dir, "settings.json")
		c.Storage = filepath.Join(dir, "caddy")
		c.Issuer = IssuerInternal
		c.LogLevel = "ERROR"
		change(&c)
		done := make(chan error, 1)
		go func() { done <- Run(ctx, c) }()
		err := edgeStarted(ctx, c, done)
		if err == nil {
			return c, done
		}
		if try == 5 || !strings.Contains(err.Error(), "address already in use") {
			t.Fatalf("the edge did not start: %v", err)
		}
	}
}

// edgeStarted waits until the edge's control API answers, which it does once
// Caddy has started whole.
func edgeStarted(ctx context.Context, c Config, done <-chan error) error {
	late := time.After(20 * time.Second)
	for {
		var d net.Dialer
		if conn, err := d.DialContext(ctx, "unix", c.Control); err == nil {
			_ = conn.Close()
			if _, err := edgeapi.NewClient(c.Control).Status(ctx); err == nil {
				return nil
			}
		}
		select {
		case err := <-done:
			return fmt.Errorf("it ended: %w", err)
		case <-late:
			return errors.New("it does not answer after 20 seconds")
		case <-time.After(20 * time.Millisecond):
		}
	}
}

// TestEdgeApps runs the edge with apps behind it (ADR-0025): a backend is
// used only when its listener belongs to the route's owner, path prefixes
// go to backends of their own, and WebSockets pass through.
func TestEdgeApps(t *testing.T) {
	if testing.Short() {
		t.Skip("runs Caddy")
	}
	answer := func(name string) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.WriteString(w, name+" "+r.URL.Path)
		}))
	}
	site, api := answer("site"), answer("api")
	defer site.Close()
	defer api.Close()
	// A WebSocket echo: the handshake, then every byte back.
	ws := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
			http.Error(w, "not a WebSocket", http.StatusBadRequest)
			return
		}
		conn, rw, err := http.NewResponseController(w).Hijack()
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		_, _ = rw.WriteString("HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n" +
			"Sec-WebSocket-Accept: s3pPLMBiTxaQ9kYGzzhZRbK+xOo=\r\n\r\n")
		_ = rw.Flush()
		buf := make([]byte, 64)
		for {
			n, err := rw.Read(buf)
			if err != nil {
				return
			}
			if _, err := conn.Write(buf[:n]); err != nil {
				return
			}
		}
	}))
	defer ws.Close()
	addr := func(s *httptest.Server) string { return strings.TrimPrefix(s.URL, "http://") }
	me, other := uint32(os.Getuid()), uint32(os.Getuid()+1) //nolint:gosec // UIDs

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	c, done := startEdge(ctx, t, t.TempDir())
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("Run: %v", err)
		}
	}()
	routes := []Route{
		{Host: "app.test", Backend: addr(site), Owner: &me},
		{Host: "squatted.test", Backend: addr(site), Owner: &other},
		{Host: "paths.test", Backend: addr(site), Paths: []PathRoute{
			{Prefix: "/api", Backend: addr(api), Owner: &me},
			{Prefix: "/api/other", Backend: addr(api), Owner: &other},
			{Prefix: "/ws", Backend: addr(ws), Owner: &me},
		}},
	}
	if err := edgeapi.NewClient(c.Control).PutRoutes(t.Context(), routes); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		host, path string
		code       int
		body       string
	}{
		{"app.test", "/", http.StatusOK, "site /"},
		// The backend's listener is not the owner's: 502, and nothing of it.
		{"squatted.test", "/", http.StatusBadGateway, ""},
		{"paths.test", "/", http.StatusOK, "site /"},
		{"paths.test", "/api/users", http.StatusOK, "api /api/users"},
		{"paths.test", "/apix", http.StatusOK, "site /apix"},
		{"paths.test", "/api/other/x", http.StatusBadGateway, ""},
	} {
		code, body, _, err := fetchPath(t, c, tc.host, tc.path)
		if err != nil || code != tc.code || (tc.body != "" && body != tc.body) || (tc.body == "" && strings.Contains(body, "site")) {
			t.Errorf("%s%s: %d %q, %v; want %d %q", tc.host, tc.path, code, body, err, tc.code, tc.body)
		}
	}

	// A WebSocket through a path route.
	conn, err := tls.Dial("tcp", net.JoinHostPort(c.Bind, strconv.Itoa(c.HTTPSPort)), &tls.Config{
		ServerName: "paths.test", InsecureSkipVerify: true, NextProtos: []string{"http/1.1"}, //nolint:gosec // the test CA
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	_, _ = io.WriteString(conn, "GET /ws HTTP/1.1\r\nHost: paths.test\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n"+
		"Sec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\nSec-WebSocket-Version: 13\r\n\r\n")
	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, nil)
	if err != nil {
		t.Fatalf("WebSocket handshake: %v", err)
	}
	_ = resp.Body.Close() // empty: the connection is the WebSocket's now
	if resp.StatusCode != http.StatusSwitchingProtocols {
		t.Fatalf("WebSocket handshake: %s", resp.Status)
	}
	_, _ = io.WriteString(conn, "ping")
	got := make([]byte, 4)
	if _, err := io.ReadFull(br, got); err != nil || string(got) != "ping" {
		t.Errorf("echo %q, %v", got, err)
	}
}

// TestControlAPIWaitsUntilReady checks that the control API answers only
// once Run has started Caddy whole.
func TestControlAPIWaitsUntilReady(t *testing.T) {
	sh := &shared{ready: make(chan struct{})}
	h := sh.whenReady(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "ok") }))
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequestWithContext(ctx, http.MethodGet, "/status", nil))
	if rec.Body.Len() != 0 {
		t.Errorf("answered before ready: %q", rec.Body.String())
	}
	sh.markReady()
	sh.markReady() // once is enough; twice is harmless
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/status", nil))
	if rec.Body.String() != "ok" {
		t.Errorf("after ready: %q", rec.Body.String())
	}
}

// TestEdgeUnlisted: search engines are told not to list a site at the address that it has until
// it gets a domain, whatever answers there (ADR-0051).
func TestEdgeUnlisted(t *testing.T) {
	if testing.Short() {
		t.Skip("runs Caddy")
	}
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/says" {
			w.Header().Set("X-Robots-Tag", "noarchive")
		}
		_, _ = io.WriteString(w, "hello")
	}))
	defer backend.Close()
	home := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, "public"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "public", "index.html"), []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c, done := startEdge(ctx, t, t.TempDir())
	addr := strings.TrimPrefix(backend.URL, "http://")
	routes := []Route{
		{Host: "calm-otter.sites.test", Backend: addr, Unlisted: true},
		{Host: "example.test", Backend: addr},
		{Host: "keen-fox.sites.test", Home: home, Root: "public", Unlisted: true},
	}
	client := edgeapi.NewClient(c.Control)
	if err := client.PutRoutes(t.Context(), routes); err != nil {
		t.Fatal(err)
	}
	if got, err := client.Routes(t.Context()); err != nil || !slices.EqualFunc(got, routes, Route.Equal) || got[0].Equal(Route{Host: routes[0].Host, Backend: addr}) {
		t.Errorf("the edge has %+v, %v", got, err)
	}
	for _, tc := range []struct{ host, path, want string }{
		{"calm-otter.sites.test", "/", "noindex"},
		{"calm-otter.sites.test", "/says", "noindex noarchive"},
		{"keen-fox.sites.test", "/", "noindex"},
		{"keen-fox.sites.test", "/nothing", "noindex"},
		{"example.test", "/", ""},
		{"example.test", "/says", "noarchive"},
	} {
		tr := &http.Transport{
			TLSClientConfig: &tls.Config{ServerName: tc.host, InsecureSkipVerify: true}, //nolint:gosec // the test CA is not trusted
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				var d net.Dialer
				return d.DialContext(ctx, "tcp", net.JoinHostPort(c.Bind, strconv.Itoa(c.HTTPSPort)))
			},
		}
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "https://"+tc.host+tc.path, nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := (&http.Client{Transport: tr, Timeout: 10 * time.Second}).Do(req)
		if err != nil {
			t.Fatalf("%s%s: %v", tc.host, tc.path, err)
		}
		_ = resp.Body.Close()
		tr.CloseIdleConnections()
		if got := strings.Join(resp.Header.Values("X-Robots-Tag"), " "); got != tc.want {
			t.Errorf("%s%s: %q, want %q", tc.host, tc.path, got, tc.want)
		}
	}
	cancel()
	if err := <-done; err != nil {
		t.Errorf("Run: %v", err)
	}
}

// TestEdgeWildcard: the names below a domain have one certificate together, and
// nobody can have the edge get one for each that they think of.
func TestEdgeWildcard(t *testing.T) {
	if testing.Short() {
		t.Skip("runs Caddy")
	}
	backend := func(name string) string {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, name+" "+r.Host) }))
		t.Cleanup(srv.Close)
		return strings.TrimPrefix(srv.URL, "http://")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c, done := startEdge(ctx, t, t.TempDir())
	client := edgeapi.NewClient(c.Control)
	if err := client.PutRoutes(t.Context(), []Route{
		{Host: "*.shop.test", Backend: backend("all")}, {Host: "own.shop.test", Backend: backend("own")}, {Host: "shop.test", Backend: backend("top")},
	}); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := fetch(t, c, "early.shop.test"); err == nil {
		t.Error("a name below got a certificate of its own")
	}
	if err := client.PutSettings(t.Context(), edgeapi.Settings{Wildcards: []string{"*.shop.test"}}); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "the certificate for *.shop.test", func() bool {
		certs, err := client.Certificates(t.Context())
		return err == nil && len(certs) == 1 && certs[0].Host == "*.shop.test"
	})
	// It is stored a moment before connections get it.
	waitUntil(t, "an answer with that certificate", func() bool {
		_, _, _, err := fetch(t, c, "first.shop.test")
		return err == nil
	})
	for host, want := range map[string]string{
		"any.shop.test": "all any.shop.test *.shop.test", "Other.Shop.test": "all Other.Shop.test *.shop.test",
		"own.shop.test": "own own.shop.test *.shop.test", "shop.test": "top shop.test shop.test",
	} {
		code, body, name, err := fetch(t, c, host)
		if got := body + " " + name; err != nil || code != http.StatusOK || got != want {
			t.Errorf("%s: %d %q, %v, want %q", host, code, got, err, want)
		}
	}
	for _, host := range []string{"a.b.shop.test", "other.test"} {
		if _, _, _, err := fetch(t, c, host); err == nil {
			t.Errorf("%s got an answer", host)
		}
	}
	if err := client.PutSettings(t.Context(), edgeapi.Settings{}); err != nil {
		t.Fatal(err)
	}
	// A connection that is being made while the settings change is dropped.
	waitUntil(t, "an answer without a wildcard", func() bool {
		code, body, _, err := fetch(t, c, "shop.test")
		return err == nil && code == http.StatusOK && body == "top shop.test"
	})
	cancel()
	if err := <-done; err != nil {
		t.Errorf("Run: %v", err)
	}
}

func TestChallenges(t *testing.T) {
	sh := &shared{table: NewTable()}
	srv := httptest.NewServer(sh.controlAPI())
	defer srv.Close()
	list := func() string {
		req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, srv.URL+"/challenges", nil)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		b, _ := io.ReadAll(resp.Body)
		return strings.TrimSpace(string(b))
	}
	p := &Records{app: &App{sh: sh}}
	one := []libdns.Record{libdns.RR{Type: "TXT", Name: "_acme-challenge.shop", Data: "abc"}}
	two := []libdns.Record{libdns.RR{Type: "TXT", Name: "_acme-challenge.shop", Data: "ABC"}}
	for range 2 {
		if _, err := p.AppendRecords(t.Context(), "Example.com.", one); err != nil {
			t.Fatal(err)
		}
	}
	_, _ = p.AppendRecords(t.Context(), "example.com.", two)
	if got := list(); got != `[{"name":"_acme-challenge.shop.example.com","value":"ABC"},{"name":"_acme-challenge.shop.example.com","value":"abc"}]` {
		t.Errorf("wanted: %s", got)
	}
	_, _ = p.DeleteRecords(t.Context(), "example.com.", two)
	_, _ = p.DeleteRecords(t.Context(), "example.com.", one)
	if got := list(); got != "[]" && got != "null" {
		t.Errorf("wanted at the end: %s", got)
	}
}

// TestCaddyConfigWildcards: a certificate for all names below a domain takes a
// record in its DNS, and all others go on as they did.
func TestCaddyConfigWildcards(t *testing.T) {
	c := Defaults()
	without, err := CaddyConfig(c)
	if err != nil || strings.Contains(string(without), "automate") || strings.Contains(string(without), "challenges") {
		t.Errorf("without: %v\n%s", err, without)
	}
	b, err := CaddyConfig(c.with(edgeapi.Settings{Wildcards: []string{"*.example.com"}}))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`"certificates":{"automate":["*.example.com"]}`, `"subjects":["*.example.com"]`,
		`"challenges":{"dns":{"propagation_timeout":"10m0s","provider":{"name":"innkeeper"}}}`, `"on_demand":true`,
	} {
		if !strings.Contains(string(b), want) {
			t.Errorf("the configuration lacks %s:\n%s", want, b)
		}
	}
}

// TestCaddyConfigNames: the server's own names get a certificate before anybody
// visits, as sites get theirs otherwise.
func TestCaddyConfigNames(t *testing.T) {
	b, err := CaddyConfig(Defaults().with(edgeapi.Settings{Wildcards: []string{"*.example.com"}, Names: []string{"host1.example.net"}}))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"certificates":{"automate":["*.example.com","host1.example.net"]}`, `"subjects":["host1.example.net"]`, `"subjects":["*.example.com"]`, `"on_demand":true`} {
		if !strings.Contains(string(b), want) {
			t.Errorf("the configuration lacks %s:\n%s", want, b)
		}
	}
	if strings.Count(string(b), `"dns":`) != 1 {
		t.Errorf("a record in the DNS for the server's own name, which may be elsewhere:\n%s", b)
	}
}
