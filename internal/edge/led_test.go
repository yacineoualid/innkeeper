// SPDX-License-Identifier: AGPL-3.0-only

package edge

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"

	"github.com/caddyserver/caddy/v2/modules/caddyhttp"

	"github.com/yacineoualid/innkeeper/internal/edge/edgeapi"
)

// A visitor whom an old server leads here counts with their own address, and nobody can say
// that they are somebody else (ADR-0064).
func TestLedBy(t *testing.T) {
	const old, stranger = "203.0.113.7:4711", "198.51.100.9:4711"
	via := []netip.Addr{netip.MustParseAddr("203.0.113.7"), netip.MustParseAddr("2001:db8::7")}
	for _, tc := range []struct {
		name, peer string
		lines      []string
		via        []netip.Addr
		from       string
		led        bool
	}{
		{"by way of it", old, []string{"192.0.2.1"}, via, "192.0.2.1:4711", true},
		{"with an entry of the visitor's own", old, []string{"8.8.8.8, 192.0.2.1"}, via, "192.0.2.1:4711", true},
		{"with a line of the visitor's own", old, []string{"8.8.8.8", "192.0.2.1"}, via, "192.0.2.1:4711", true},
		{"over IPv6", "[2001:db8::7]:4711", []string{"2001:db8:1::1"}, via, "[2001:db8:1::1]:4711", true},
		{"mapped", "[::ffff:203.0.113.7]:4711", []string{"::ffff:192.0.2.1"}, via, "192.0.2.1:4711", true},
		{"from a stranger who says so", stranger, []string{"192.0.2.1"}, via, stranger, false},
		{"to a site that it does not lead to", old, []string{"192.0.2.1"}, nil, old, false},
		{"by itself", old, nil, via, old, false},
		{"with a word", old, []string{"unknown"}, via, old, true},
		{"with nothing at the end", old, []string{"192.0.2.1,"}, via, old, true},
		{"from a program on it", old, []string{"127.0.0.1"}, via, old, true},
		{"and over IPv6", old, []string{"::1"}, via, old, true},
	} {
		r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "https://app.test/", nil)
		r.RemoteAddr = tc.peer
		for _, l := range tc.lines {
			r.Header.Add(forwardedFor, l)
		}
		if got, led := ledBy(r, tc.via); got.RemoteAddr != tc.from || led != tc.led || r.RemoteAddr != tc.peer {
			t.Errorf("%s: %s, %v; the request itself has %s", tc.name, got.RemoteAddr, led, r.RemoteAddr)
		}
	}
}

// Without encryption, everybody is sent to HTTPS, but for those whom an old server leads here:
// over there, a site may have no certificate.
func TestPlain(t *testing.T) {
	table := NewTable()
	table.Replace([]Route{{Host: "app.test", Backend: "127.0.0.1:1", Via: []netip.Addr{netip.MustParseAddr("203.0.113.7")}}, {Host: "other.test", Backend: "127.0.0.1:1"}})
	h := &Handler{Plain: true, app: &App{sh: &shared{table: table}}}
	next := caddyhttp.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) error { w.WriteHeader(http.StatusOK); return nil })
	for _, tc := range []struct{ host, peer, visitor, to string }{
		{"app.test", "203.0.113.7:1", "192.0.2.1", ""},
		{"app.test:80", "203.0.113.7:1", "192.0.2.1", ""},
		{"app.test", "192.0.2.1:1", "192.0.2.2", "https://app.test/a%2Fb?x=1"},
		{"app.test:8080", "192.0.2.1:1", "", "https://app.test/a%2Fb?x=1"},
		{"other.test", "203.0.113.7:1", "192.0.2.1", "https://other.test/a%2Fb?x=1"},
		{"unknown.test", "203.0.113.7:1", "192.0.2.1", "https://unknown.test/a%2Fb?x=1"},
	} {
		r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+tc.host+"/a%2Fb?x=1", nil)
		if r.RemoteAddr = tc.peer; tc.visitor != "" {
			r.Header.Set(forwardedFor, tc.visitor)
		}
		r = r.WithContext(context.WithValue(r.Context(), caddyhttp.VarsCtxKey, map[string]any{}))
		w := httptest.NewRecorder()
		if err := h.ServeHTTP(w, r, next); err != nil || w.Header().Get("Location") != tc.to || (w.Code == http.StatusPermanentRedirect) != (tc.to != "") {
			t.Errorf("%s from %s: %d to %q, %v", tc.host, tc.peer, w.Code, w.Header().Get("Location"), err)
		}
	}
}

// Visitors by way of an old server have a limit each, and are counted.
func TestLedVisitors(t *testing.T) {
	table := NewTable()
	routes := []Route{{Host: "app.test", Backend: "127.0.0.1:1", Via: []netip.Addr{netip.MustParseAddr("203.0.113.7")}}}
	if err := CheckRoutes(routes); err != nil {
		t.Fatal(err)
	}
	table.Replace(routes)
	if got := table.Routes(); len(got) != 1 || !got[0].Equal(routes[0]) {
		t.Errorf("the table has %+v", got)
	}
	h := &Handler{app: &App{sh: &shared{table: table}}}
	var from string
	next := caddyhttp.HandlerFunc(func(w http.ResponseWriter, r *http.Request) error {
		from = r.RemoteAddr
		w.WriteHeader(http.StatusOK) // WordPress shows its form again
		return nil
	})
	try := func(peer, visitor string) int {
		r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "https://app.test/wp-login.php", strings.NewReader("log=x"))
		r.RemoteAddr = peer
		if visitor != "" {
			r.Header.Set(forwardedFor, visitor)
		}
		r = r.WithContext(context.WithValue(r.Context(), caddyhttp.VarsCtxKey, map[string]any{}))
		w := httptest.NewRecorder()
		if err := h.ServeHTTP(w, r, next); err != nil {
			t.Fatal(err)
		}
		return w.Code
	}
	const old = "203.0.113.7:4711"
	for range maxFailed {
		if got := try(old, "192.0.2.1"); got != http.StatusOK || from != "192.0.2.1:4711" {
			t.Fatalf("a try: %d from %s", got, from)
		}
	}
	if got := try(old, "192.0.2.1"); got != http.StatusTooManyRequests {
		t.Errorf("one too many: %d", got)
	}
	if got := try(old, "192.0.2.2"); got != http.StatusOK {
		t.Errorf("another visitor: %d", got)
	}
	// Straight here, it is the same one.
	if got := try("192.0.2.1:99", ""); got != http.StatusTooManyRequests {
		t.Errorf("without the old server: %d", got)
	}
	if got := table.traffic.report().Hosts["app.test"]; got.Led != maxFailed+2 || got.Requests() != maxFailed+3 {
		t.Errorf("counted: %+v", got)
	}
	for _, bad := range []string{"127.0.0.1", "0.0.0.0", "::ffff:203.0.113.7", "224.0.0.1"} {
		routes[0].Via = []netip.Addr{netip.MustParseAddr(bad)}
		if CheckRoutes(routes) == nil {
			t.Errorf("%s leads visitors here", bad)
		}
	}
	routes[0].Via = make([]netip.Addr, edgeapi.MaxVia+1)
	if CheckRoutes(routes) == nil {
		t.Error("an old server has any number of addresses")
	}
}
