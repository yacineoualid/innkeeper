// SPDX-License-Identifier: AGPL-3.0-only

package edge

import (
	"context"
	"crypto/tls"
	"encoding/json"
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
	if err != nil || len(got) != 1 || got[0] != want[0] {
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
	a := &App{State: filepath.Join(t.TempDir(), "routes.json"), table: NewTable()}
	srv := httptest.NewServer(a.controlAPI())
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
	if saved, err := readState(a.State); err != nil || len(saved) != 1 {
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
	code, body := do("GET", "/status", "")
	var st Status
	if code != http.StatusOK || json.Unmarshal([]byte(body), &st) != nil || st.Hosts != 1 {
		t.Errorf("GET /status: %d %s", code, body)
	}

	// A table that cannot be saved is refused and not used.
	a.State = filepath.Join(t.TempDir(), "missing", "routes.json")
	if code, _ := do("PUT", "/routes", `[]`); code != http.StatusInternalServerError {
		t.Errorf("PUT with an unwritable state file: %d", code)
	}
	if a.table.Len() != 1 {
		t.Error("the table changed although it could not be saved")
	}
}

func TestCaddyConfigRefuses(t *testing.T) {
	good := Defaults()
	good.ACMEEmail = "admin@example.com"
	if _, err := CaddyConfig(good); err != nil {
		t.Fatalf("the defaults with an email: %v", err)
	}
	// Without an email the edge runs, but issues no certificate.
	noEmail := good
	noEmail.ACMEEmail = ""
	b, err := CaddyConfig(noEmail)
	if err != nil || noEmail.Issuing() || !strings.Contains(string(b), `"on_demand":false`) {
		t.Errorf("without an email: issuing %v, %v", noEmail.Issuing(), err)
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
	tr := &http.Transport{
		TLSClientConfig: &tls.Config{ServerName: host, InsecureSkipVerify: true}, //nolint:gosec // the test CA is not trusted; the name is checked below
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "tcp", net.JoinHostPort(c.Bind, strconv.Itoa(c.HTTPSPort)))
		},
	}
	defer tr.CloseIdleConnections()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "https://"+host+"/", nil)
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
	})

	// After a restart, the saved table is back without the agent's help.
	run(func(c Config) {
		code, body, _, err := fetch(t, c, "site.test")
		if err != nil || code != http.StatusOK || body != "hello from site.test" {
			t.Errorf("after a restart: %d %q, %v", code, body, err)
		}
	})
}

// startEdge runs the edge with Caddy's internal CA until ctx ends. Run's
// result arrives on the channel.
func startEdge(ctx context.Context, t *testing.T, dir string) (Config, <-chan error) {
	t.Helper()
	c := Defaults()
	c.Bind = "127.0.0.1"
	c.HTTPPort, c.HTTPSPort = freePort(ctx, t), freePort(ctx, t)
	c.Control = filepath.Join(dir, "control.sock")
	c.State = filepath.Join(dir, "routes.json")
	c.Storage = filepath.Join(dir, "caddy")
	c.Issuer = IssuerInternal
	c.LogLevel = "ERROR"
	done := make(chan error, 1)
	go func() { done <- Run(ctx, c) }()
	for range 200 {
		var d net.Dialer
		if conn, err := d.DialContext(ctx, "unix", c.Control); err == nil {
			_ = conn.Close()
			return c, done
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("the edge did not start")
	return c, done
}
