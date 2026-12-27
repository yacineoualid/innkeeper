// SPDX-License-Identifier: AGPL-3.0-only

package core

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/yacineoualid/innkeeper/internal/pay/stripe"
)

func TestPayPage(t *testing.T) {
	s, err := New(Config{
		Pay:       stripe.Sources(""),
		WebAssets: fstest.MapFS{"index.html": {Data: []byte("the panel")}, "pay.html": {Data: []byte("the page for paying")}},
	}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	get := func(path, host string) (http.Header, string) {
		t.Helper()
		r := httptest.NewRequest(http.MethodGet, path, nil)
		r.Host = host
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, r)
		return w.Header(), w.Body.String()
	}
	h, body := get("/pay/0123456789abcdef0123456789abcdef", "panel.example.com:8443")
	if body != "the page for paying" {
		t.Fatalf("it is %q", body)
	}
	rules := map[string]string{}
	for r := range strings.SplitSeq(h.Get("Content-Security-Policy"), "; ") {
		name, what, _ := strings.Cut(r, " ")
		rules[name] = what
	}
	for name, want := range map[string]string{
		"default-src": "'none'",
		"script-src":  "'self' https://js.stripe.com https://*.js.stripe.com",
		"frame-src":   "https://js.stripe.com https://*.js.stripe.com https://hooks.stripe.com https://link.com https://*.link.com",
		// The panel's own service for paying, and no other.
		"connect-src":     "panel.example.com:8443/rpc/innkeeper.billing.v1.PayService/ https://api.stripe.com https://link.com https://*.link.com",
		"frame-ancestors": "'none'",
		"form-action":     "'none'",
	} {
		if rules[name] != want {
			t.Errorf("%s is %q, want %q", name, rules[name], want)
		}
	}
	if h.Get("Cross-Origin-Opener-Policy") != "same-origin-allow-popups" || h.Get("Cache-Control") != "no-store" || h.Get("Permissions-Policy") != `payment=(self "https://js.stripe.com" "https://hooks.stripe.com" "https://link.com")` {
		t.Errorf("the headers are %v", h)
	}

	// A host that would add a rule of its own is not named.
	h, _ = get("/pay/x", "evil;script-src")
	if p := h.Get("Content-Security-Policy"); strings.Contains(p, "evil") || !strings.Contains(p, "connect-src 'self' https://api.stripe.com") {
		t.Errorf("an odd host: %s", p)
	}

	// Every other page is as strict as before, and has nothing from outside.
	for _, path := range []string{"/", "/pay", "/pay/x/y", "/panel/bills", "/console/sales/ways-to-pay"} {
		h, body := get(path, "panel.example.com")
		if body != "the panel" || strings.Contains(h.Get("Content-Security-Policy"), "stripe") || h.Get("Cross-Origin-Opener-Policy") != "same-origin" {
			t.Errorf("%s: %q with %v", path, body, h)
		}
	}
}
