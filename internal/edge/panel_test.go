// SPDX-License-Identifier: AGPL-3.0-only

package edge

import (
	"context"
	"crypto/tls"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yacineoualid/innkeeper/internal/edge/edgeapi"
)

// TestPanel serves the panel at its host over the control plane's socket: with
// the visitor's own address, whatever the visitor says it is, and before a
// site that has the same host.
func TestPanel(t *testing.T) {
	if testing.Short() {
		t.Skip("runs Caddy")
	}
	dir := t.TempDir()
	socket := filepath.Join(dir, "panel.sock")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	c, done := startEdgeWith(ctx, t, dir, func(c *Config) {
		c.Panel, c.PanelSocket, c.PanelWait = "panel.test", socket, 2*time.Second
	})
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("Run: %v", err)
		}
	}()
	if err := edgeapi.NewClient(c.Control).PutRoutes(t.Context(), []Route{{Host: "panel.test", Redirect: "site.test"}, {Host: "site.test", Redirect: "elsewhere.test"}}); err != nil {
		t.Fatal(err)
	}

	askAt := func(host string) (int, string, http.Header) {
		t.Helper()
		tr := &http.Transport{
			TLSClientConfig: &tls.Config{ServerName: host, InsecureSkipVerify: true}, //nolint:gosec // the test CA is not trusted
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				var d net.Dialer
				return d.DialContext(ctx, "tcp", net.JoinHostPort(c.Bind, strconv.Itoa(c.HTTPSPort)))
			},
		}
		defer tr.CloseIdleConnections()
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, "https://"+host+"/rpc/x", strings.NewReader("body"))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("X-Forwarded-For", "9.9.9.9")
		req.Header.Set("Forwarded", "for=9.9.9.9")
		resp, err := (&http.Client{Transport: tr, Timeout: 20 * time.Second}).Do(req)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		return resp.StatusCode, string(b), resp.Header
	}
	ask := func() (int, string, http.Header) { t.Helper(); return askAt("panel.test") }

	// The control plane starts while the request waits. It sees it once.
	var calls atomic.Int32
	srv := &http.Server{ReadHeaderTimeout: time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		b, _ := io.ReadAll(r.Body)
		_, _ = io.WriteString(w, r.Host+" "+r.URL.Path+" "+string(b)+" "+strings.Join(r.Header.Values("X-Forwarded-For"), "|"))
	})}
	go func() {
		time.Sleep(700 * time.Millisecond)
		var lc net.ListenConfig
		if ln, err := lc.Listen(ctx, "unix", socket); err == nil {
			_ = srv.Serve(ln)
		}
	}()
	if code, body, _ := ask(); code != http.StatusOK || body != "panel.test /rpc/x body 127.0.0.1" || calls.Load() != 1 {
		t.Errorf("%d %q after %d calls", code, body, calls.Load())
	}
	if code, _, _, err := fetch(t, c, "site.test"); err == nil && code == http.StatusOK {
		t.Error("a site leads to the panel")
	}

	// The address of a brand is as good, before a site that has the same host, and it is gone as
	// soon as the control plane says so.
	settings := func(s edgeapi.Settings) {
		t.Helper()
		if err := edgeapi.NewClient(c.Control).PutSettings(t.Context(), s); err != nil {
			t.Fatal(err)
		}
	}
	if code, _, _, err := fetch(t, c, "panel.blue.test"); err == nil && code == http.StatusOK {
		t.Error("the panel is at a name that nobody named")
	}
	if err := edgeapi.NewClient(c.Control).PutRoutes(t.Context(), []Route{{Host: "panel.test", Redirect: "site.test"}, {Host: "site.test", Redirect: "elsewhere.test"}, {Host: "panel.blue.test", Redirect: "site.test"}}); err != nil {
		t.Fatal(err)
	}
	settings(edgeapi.Settings{Panels: []string{"panel.blue.test", "panel.red.test"}})
	for _, host := range []string{"panel.blue.test", "panel.red.test", "panel.test"} {
		if code, body, _ := askAt(host); code != http.StatusOK || body != host+" /rpc/x body 127.0.0.1" {
			t.Errorf("at %s: %d %q", host, code, body)
		}
	}
	settings(edgeapi.Settings{Panels: []string{"panel.red.test"}})
	if _, body, _ := askAt("panel.blue.test"); strings.Contains(body, "/rpc/x body") {
		t.Errorf("it is served after its brand is gone: %q", body)
	}

	// It is away: a page that says so and tries again.
	_ = srv.Close()
	if code, body, _ := askAt("panel.red.test"); code != http.StatusBadGateway || !strings.Contains(body, "Back in a moment") || strings.Contains(body, "nnkeeper") {
		t.Errorf("away, at a brand's: %d %q", code, body)
	}
	began := time.Now()
	code, body, header := ask()
	if code != http.StatusBadGateway || !strings.Contains(body, "Innkeeper does not answer") || header.Get("Retry-After") == "" {
		t.Errorf("away: %d %q", code, body)
	}
	if strings.Contains(body, "How the server is") || strings.Contains(body, "{{") {
		t.Errorf("away, and without a status page: %q", body)
	}
	if took := time.Since(began); took < c.PanelWait/2 || took > c.PanelWait+5*time.Second {
		t.Errorf("it waited %s", took)
	}
	// A status page elsewhere is there now. One on the panel is not.
	for at, there := range map[string]bool{"https://status.example.com/index.html": true, "https://Panel.test/status/": false} {
		if err := edgeapi.NewClient(c.Control).PutSettings(t.Context(), edgeapi.Settings{StatusURL: at}); err != nil {
			t.Fatal(err)
		}
		if _, body, _ := ask(); strings.Contains(body, `<a href="`+at) != there || strings.Contains(body, "How the server is") != there {
			t.Errorf("away, with a status page at %s: %q", at, body)
		}
	}
}

func TestPanelSettings(t *testing.T) {
	for host, fine := range map[string]bool{
		"": true, "panel.example.com": true, "panel.203-0-113-5.sslip.io": true,
		"Panel.example.com": false, "panel.example.com.": false, "panel": false, "https://panel.example.com": false, "203.0.113.5": false, "panel.example.com:443": false,
	} {
		c := Defaults()
		c.Panel = host
		if _, err := CaddyConfig(c); (err == nil) != fine {
			t.Errorf("%q: %v", host, err)
		}
	}
	c := Defaults()
	c.Panel, c.PanelSocket = "panel.example.com", "edge.sock"
	if _, err := CaddyConfig(c); err == nil {
		t.Error("a relative socket was accepted")
	}
}

// TestFirstAccount: without a contact address, one certificate is asked for
// first, and the others wait until its account is there.
func TestFirstAccount(t *testing.T) {
	c := Defaults()
	if c.ACMEEmail = "admin@example.com"; c.accounts() != "" {
		t.Error("with an address there is nothing to wait for")
	}
	c.ACMEEmail = ""
	c.Storage = t.TempDir()
	dir := c.accounts()
	if want := filepath.Join(c.Storage, "acme/acme-v02.api.letsencrypt.org-directory/users"); dir != want {
		t.Fatalf("accounts in %s, not %s", dir, want)
	}

	var f firstAccount
	if err := f.wait(t.Context(), dir); err != nil {
		t.Fatal(err)
	}
	var through atomic.Int32
	var wg sync.WaitGroup
	for range 5 {
		wg.Go(func() {
			if err := f.wait(t.Context(), dir); err != nil {
				t.Error(err)
			}
			through.Add(1)
		})
	}
	// Half made: the folder, and the account without its key.
	account := filepath.Join(dir, "default")
	if err := os.MkdirAll(account, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(account, "default.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond)
	if n := through.Load(); n != 0 {
		t.Errorf("%d did not wait", n)
	}
	if err := os.WriteFile(filepath.Join(account, "default.key"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	wg.Wait()

	// Who hangs up does not wait on.
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := f.wait(ctx, filepath.Join(c.Storage, "none")); err == nil {
		t.Error("it did not say that the caller is gone")
	}
}

// TestStatusURLOnly: that the status page is elsewhere now is no reason to start the edge's servers anew.
func TestStatusURLOnly(t *testing.T) {
	applied, file := 0, filepath.Join(t.TempDir(), "settings.json")
	sh := &shared{settingsFile: file, apply: func(edgeapi.Settings) error { applied++; return nil }}
	put := func(s edgeapi.Settings, want int) {
		t.Helper()
		if err := sh.putSettings(s); err != nil {
			t.Fatal(err)
		}
		saved, ok, err := readSettings(file)
		if now, _ := sh.current(); applied != want || !now.Equal(s) || !ok || err != nil || !saved.Equal(s) {
			t.Errorf("%+v: applied %d times, now %+v, saved %+v, %v", s, applied, now, saved, err)
		}
	}
	put(edgeapi.Settings{StatusURL: "https://status.example.com/"}, 1) // the first ones
	put(edgeapi.Settings{StatusURL: "https://panel.example.com/status/"}, 1)
	put(edgeapi.Settings{}, 1)
	put(edgeapi.Settings{ACMEEmail: "ada@example.com", StatusURL: "https://status.example.com/"}, 2)
}
