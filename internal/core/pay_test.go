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

// TestShopPage: the shop may call its own service and no other, and only the page for ordering
// has something of the payment service.
func TestShopPage(t *testing.T) {
	s, err := New(Config{
		Pay:       stripe.Sources(""),
		WebAssets: fstest.MapFS{"index.html": {Data: []byte("the panel")}, "shop.html": {Data: []byte("the shop")}},
	}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]struct{ stripe, listed, stored bool }{
		"/store": {false, true, true}, "/store/": {false, false, true}, "/store/text/1": {false, false, true}, "/store/help": {false, true, true}, "/store/help/a-page": {false, true, true}, "/store/helpless": {false, false, true}, "/store/news": {false, true, true},
		"/store/done/0123456789abcdef0123456789abcdef": {false, false, false}, "/store/order/1": {true, false, true}, "/store/order/1?period=year": {true, false, true},
	} {
		r := httptest.NewRequest(http.MethodGet, path, nil)
		r.Host = "panel.example.com"
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, r)
		h, policy := w.Header(), w.Header().Get("Content-Security-Policy")
		if w.Body.String() != "the shop" {
			t.Errorf("%s is %q", path, w.Body)
		}
		if strings.Contains(policy, "stripe") != want.stripe || !strings.Contains(policy, "connect-src panel.example.com/rpc/innkeeper.shop.v1.ShopService/"+map[bool]string{true: " ", false: " panel.example.com/rpc/innkeeper.answers.v1.HelpPageService/ panel.example.com/rpc/innkeeper.answers.v1.NewsService/;"}[want.stripe]) || !strings.Contains(policy, "default-src 'none'") || !strings.Contains(policy, "frame-ancestors 'none'") {
			t.Errorf("%s: %s", path, policy)
		}
		if !want.stripe && (!strings.Contains(policy, "frame-src 'none'") || h.Get("Cross-Origin-Opener-Policy") != "same-origin") {
			t.Errorf("%s: %v", path, h)
		}
		if (h.Get("X-Robots-Tag") == "") != want.listed || (h.Get("Cache-Control") != "no-store") != want.stored {
			t.Errorf("%s: %v", path, h)
		}
	}
	r := httptest.NewRequest(http.MethodGet, "/storehouse", nil)
	w := httptest.NewRecorder()
	if s.Handler().ServeHTTP(w, r); w.Body.String() != "the panel" {
		t.Errorf("another page is %q", w.Body)
	}
}
