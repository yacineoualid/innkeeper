// SPDX-License-Identifier: AGPL-3.0-only

package edge

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/caddyserver/caddy/v2"
	"github.com/caddyserver/caddy/v2/modules/caddyhttp"
)

func TestSignInLimit(t *testing.T) {
	table := NewTable()
	table.Replace([]Route{
		{Host: "blog.test", Backend: "127.0.0.1:1"},
		{Host: "www.blog.test", Redirect: "blog.test"},
		{Host: "shop.test", Backend: "127.0.0.1:1"},
		{Host: "free.test", Backend: "127.0.0.1:1", FreeSignIns: true},
	})
	now := time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)
	table.signIns.now = func() time.Time { return now }
	h := &Handler{MaxHold: caddy.Duration(time.Second), app: &App{sh: &shared{table: table}}}
	const visitor = "198.51.100.7:4711"
	// WordPress shows the form again with 200, and sends whoever signed in on.
	answer := http.StatusOK
	var fail error
	reached := 0
	ask := func(method, url, from string) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequestWithContext(t.Context(), method, "https://"+url, nil)
		r.RemoteAddr = from
		r = r.WithContext(context.WithValue(r.Context(), caddyhttp.VarsCtxKey, map[string]any{}))
		w := httptest.NewRecorder()
		if err := h.ServeHTTP(w, r, caddyhttp.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) error {
			reached++
			if fail != nil {
				return fail
			}
			w.WriteHeader(answer)
			return nil
		})); err != nil && !errors.Is(err, fail) {
			t.Fatal(err)
		}
		return w
	}
	// tries returns how many of n requests reached WordPress.
	tries := func(n int, method, url, from string) int {
		t.Helper()
		reached = 0
		for range n {
			ask(method, url, from)
		}
		return reached
	}
	const login = "blog.test/wp-login.php"
	if n := tries(15, http.MethodPost, login, visitor); n != 10 {
		t.Errorf("%d wrong passwords reached WordPress", n)
	}
	w := ask(http.MethodPost, login, visitor)
	if wait, err := strconv.Atoi(w.Header().Get("Retry-After")); w.Code != http.StatusTooManyRequests || err != nil || wait != 300 || !strings.Contains(w.Body.String(), "Too many attempts") {
		t.Errorf("refused with %d %v %s", w.Code, w.Header(), w.Body)
	}
	// Whatever else its name in the path looks like, it is the same script.
	for _, p := range []string{"/wp-login.php?action=x", "//wp-login.php", "/a/../wp-login.php", "/wp-login.php/more", "/%77p-login.php", "/blog/wp-login.php"} {
		if n := tries(1, http.MethodPost, "blog.test"+p, visitor); n != 0 {
			t.Errorf("%s reached WordPress", p)
		}
	}
	for name, c := range map[string]struct{ method, url, from string }{
		"the form": {http.MethodGet, login, visitor}, "another page": {http.MethodPost, "blog.test/wp-comments-post.php", visitor},
		"a script with a longer name": {http.MethodPost, "blog.test/my-wp-login.php", visitor}, "another site": {http.MethodPost, "shop.test/wp-login.php", visitor},
		"another visitor": {http.MethodPost, login, "198.51.100.8:1"}, "a site without the limit": {http.MethodPost, "free.test/wp-login.php", visitor},
		"xmlrpc.php": {http.MethodPost, "blog.test/xmlrpc.php", visitor},
	} {
		if n := tries(1, c.method, c.url, c.from); n != 1 {
			t.Errorf("%s was refused", name)
		}
	}
	if n := tries(20, http.MethodPost, "free.test/wp-login.php", visitor); n != 20 {
		t.Errorf("a site without the limit had %d", n)
	}
	if w := ask(http.MethodPost, "www.blog.test/wp-login.php", visitor); w.Code != http.StatusPermanentRedirect {
		t.Errorf("a redirect: %d", w.Code)
	}
	now = now.Add(5*time.Minute - time.Second)
	if n := tries(1, http.MethodPost, login, visitor); n != 0 {
		t.Error("in again too early")
	}
	now = now.Add(time.Second)
	if n := tries(12, http.MethodPost, login, visitor); n != 10 {
		t.Errorf("after five minutes, %d", n)
	}

	// Who signs in may do so as often as they like, but that does not give them
	// more tries. An error of the site's own is not theirs.
	const v6, sameNetwork = "[2001:db8:1:2::1]:1", "[2001:db8:1:2:ffff::9]:1"
	tries(9, http.MethodPost, login, v6)
	answer = http.StatusFound
	if n := tries(30, http.MethodPost, login, v6); n != 30 {
		t.Errorf("signed in %d times", n)
	}
	answer = http.StatusOK
	fail = caddyhttp.Error(http.StatusBadGateway, errors.New("refused"))
	if n := tries(30, http.MethodPost, login, v6); n != 30 {
		t.Errorf("a site that is down was asked %d times", n)
	}
	fail = nil
	if n := tries(2, http.MethodPost, login, sameNetwork); n != 1 {
		t.Errorf("%d of another address of the network", n)
	}

	// One call to xmlrpc.php can try many passwords, and says nothing of it.
	answer = http.StatusFound
	if n := tries(70, http.MethodPost, "shop.test/xmlrpc.php", visitor); n != 60 {
		t.Errorf("xmlrpc.php was called %d times", n)
	}
}

func TestSignInsAtOnce(t *testing.T) {
	s := newSignIns()
	ask := func(from netip.Addr) (func(int), time.Duration) {
		r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "https://blog.test/wp-login.php", nil)
		r.RemoteAddr = netip.AddrPortFrom(from, 1).String()
		return s.begin(r, false)
	}
	one := netip.MustParseAddr("192.0.2.7")
	var done []func(int)
	for i := range 20 {
		d, wait := ask(one)
		if (wait > 0) != (i >= maxFailed) {
			t.Fatalf("attempt %d at once waits %v", i+1, wait)
		}
		if d != nil {
			done = append(done, d)
		}
	}
	done[0](http.StatusFound)
	if _, wait := ask(one); wait != 0 {
		t.Error("one of them went well, and the next is refused")
	}
	// Many addresses take no more memory than they may, and what is old goes.
	for i := range maxSignInKeys + 100 {
		ask(netip.AddrFrom4([4]byte{10, byte(i >> 16), byte(i >> 8), byte(i)}))
	}
	if len(s.tries) != maxSignInKeys {
		t.Errorf("%d addresses are remembered", len(s.tries))
	}
	s.now = func() time.Time { return time.Now().Add(time.Hour) }
	ask(one)
	if len(s.tries) != 1 {
		t.Errorf("%d addresses are remembered an hour later", len(s.tries))
	}
}

// TestWebmailSignIns: whoever guesses a mailbox's password gets as few tries, and whoever
// reads mail is not counted (ADR-0039, decision 9).
func TestWebmailSignIns(t *testing.T) {
	for _, tc := range []struct {
		method, url string
		webmail     bool
		want        int
	}{
		{"POST", "/?_task=login", true, maxFailed},
		{"POST", "/index.php?_task=login", true, maxFailed},
		{"GET", "/?_task=login", true, 0},
		{"POST", "/?_task=mail&_action=list", true, 0},
		{"POST", "/wp-login.php", true, 0},
		{"POST", "/?_task=login", false, 0},
	} {
		if got := signInLimit(httptest.NewRequest(tc.method, tc.url, nil), tc.webmail); got != tc.want {
			t.Errorf("%s %s, webmail %t: %d, want %d", tc.method, tc.url, tc.webmail, got, tc.want)
		}
	}
	s := newSignIns()
	r := httptest.NewRequest(http.MethodPost, "https://webmail.example.com/?_task=login", nil)
	for i := range maxFailed + 1 {
		done, wait := s.begin(r, true)
		if (wait > 0) != (i == maxFailed) {
			t.Fatalf("try %d waits %v", i+1, wait)
		}
		if done != nil {
			done(http.StatusOK) // the form again
		}
	}
}
