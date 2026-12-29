// SPDX-License-Identifier: AGPL-3.0-only

package edgeapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
)

func TestSettingsCheck(t *testing.T) {
	for email, ok := range map[string]bool{
		"":                          true,
		"admin@example.com":         true,
		"a.b+certs@sub.example.org": true,
		"not an address":            false,
		"Admin <admin@example.com>": false,
		"admin@example.com\n":       false,
		"<admin@example.com>":       false,
		strings.Repeat("a", 250) + "@example.com": false,
	} {
		if err := (Settings{ACMEEmail: email}).Check(); (err == nil) != ok {
			t.Errorf("Check(%q) = %v, want ok %v", email, err, ok)
		}
	}
	for names, ok := range map[string]bool{
		"host1.example.com": true, "a.example.com b.example.com": true, "b.example.com a.example.com": false, "a.example.com a.example.com": false,
		"localhost": false, "*.example.com": false, "Host1.example.com": false, "a.example.com:25": false,
	} {
		if err := (Settings{Names: strings.Fields(names)}).Check(); (err == nil) != ok {
			t.Errorf("Check(%q) = %v, want ok %v", names, err, ok)
		}
		if err := (Settings{Panels: strings.Fields(names)}).Check(); (err == nil) != ok {
			t.Errorf("Check(%q) of the panel's = %v, want ok %v", names, err, ok)
		}
	}
	if (Settings{Panels: []string{"panel.example.com"}}).Equal(Settings{}) {
		t.Error("settings with another address of the panel are the same")
	}
	for at, ok := range map[string]bool{"": true, "https://status.example.com/index.html": true, "http://localhost:8443/status/": true, "javascript:alert(1)": false, "ftp://status.example.com/": false, "status.example.com": false, "https://": false} {
		if err := (Settings{StatusURL: at}).Check(); (err == nil) != ok {
			t.Errorf("Check(%q) = %v, want ok %v", at, err, ok)
		}
	}
	if (Settings{StatusURL: "https://status.example.com/"}).Equal(Settings{}) {
		t.Error("settings with a status page are the same")
	}
	if (Settings{Names: []string{"host1.example.com"}}).Equal(Settings{}) {
		t.Error("settings with another name are the same")
	}
}

// serve answers on a Unix socket in a temporary directory.
func serve(t *testing.T, h http.Handler) string {
	t.Helper()
	sock := filepath.Join(t.TempDir(), "control.sock")
	var lc net.ListenConfig
	ln, err := lc.Listen(t.Context(), "unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: h} //nolint:gosec // a test server
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	return sock
}

func TestClient(t *testing.T) {
	var got Settings
	mux := http.NewServeMux()
	mux.HandleFunc("PUT /settings", func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(b, &got); err != nil || got.ACMEEmail == "refuse@example.com" {
			http.Error(w, "refused here", http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("GET /settings", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(got)
	})
	mux.HandleFunc("GET /certificates", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `[{"host":"a.test","issuer":"Test CA","not_after":"2027-03-01T00:00:00Z"}]`)
	})
	mux.HandleFunc("GET /status", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"hosts":3,"issuing":true,"certs_allowed":2}`)
	})
	c := NewClient(serve(t, mux))
	ctx := context.Background()

	if err := c.PutSettings(ctx, Settings{ACMEEmail: "admin@example.com"}); err != nil {
		t.Fatal(err)
	}
	if s, err := c.Settings(ctx); err != nil || s.ACMEEmail != "admin@example.com" {
		t.Errorf("Settings = %+v, %v", s, err)
	}
	if st, err := c.Status(ctx); err != nil || st.Hosts != 3 || !st.Issuing || st.CertsAllowed != 2 {
		t.Errorf("Status = %+v, %v", st, err)
	}
	if certs, err := c.Certificates(ctx); err != nil || len(certs) != 1 || certs[0].Host != "a.test" ||
		certs[0].Issuer != "Test CA" || certs[0].NotAfter.Year() != 2027 {
		t.Errorf("Certificates = %+v, %v", certs, err)
	}
	err := c.PutSettings(ctx, Settings{ACMEEmail: "refuse@example.com"})
	if err == nil || !strings.Contains(err.Error(), "refused here") {
		t.Errorf("a refusal = %v; want the edge's message", err)
	}
}

func TestClientNotRunning(t *testing.T) {
	c := NewClient(filepath.Join(t.TempDir(), "control.sock"))
	if _, err := c.Status(context.Background()); !errors.Is(err, ErrNotRunning) {
		t.Errorf("no socket: %v, want ErrNotRunning", err)
	}
}

func TestHaveCertificate(t *testing.T) {
	has := HaveCertificate([]Certificate{{Host: "example.com"}, {Host: "*.sites.example.com"}})
	for host, want := range map[string]bool{
		"example.com": true, "quiet-otter.sites.example.com": true, "*.sites.example.com": true,
		"www.example.com": false, "sites.example.com": false, "a.b.sites.example.com": false, "com": false, "": false,
	} {
		if has(host) != want {
			t.Errorf("%q: %v", host, !want)
		}
	}
}
