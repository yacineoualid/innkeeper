// SPDX-License-Identifier: AGPL-3.0-only

package edge

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/caddyserver/caddy/v2"
	"github.com/caddyserver/caddy/v2/modules/caddyhttp"
)

const firefox = "Mozilla/5.0 (X11; Linux x86_64; rv:150.0) Gecko/20100101 Firefox/150.0"

func TestFromBrowser(t *testing.T) {
	for agent, want := range map[string]bool{
		firefox: true,
		"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/146.0.0.0 Safari/537.36 Edg/146.0.0.0":  true,
		"Mozilla/5.0 (iPhone; CPU iPhone OS 19_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/19.0 Mobile Safari/604": true,
		"Mozilla/5.0 (Linux; Android 14; CUBOT KINGKONG 9) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/140.0.0.0 Mobile Safari/537.36": true,
		"Mozilla/5.0 (compatible; MSIE 10.0; Windows NT 6.2; Trident/6.0)":                                                               true,
		"Opera/9.80 (Windows NT 6.1) Presto/2.12.388 Version/12.18":                                                                      true,
		"":                  false,
		"curl/8.14.1":       false,
		"Innkeeper-Check/1": false,
		"WhatsApp/2.23.20":  false,
		"facebookexternalhit/1.1 (+http://www.facebook.com/externalhit_uatext.php)":                                                      false,
		"Mozilla/5.0 (compatible; Googlebot/2.1; +http://www.google.com/bot.html)":                                                       false,
		"Mozilla/5.0 (Linux; Android 6.0.1) AppleWebKit/537.36 Chrome/145.0.0.0 Mobile Safari/537.36 (compatible; GoogleOther)":          false,
		"Mozilla/5.0 AppleWebKit/537.36 (KHTML, like Gecko; compatible; GPTBot/1.2; +https://openai.com/gptbot)":                         false,
		"Mozilla/5.0 AppleWebKit/537.36 (KHTML, like Gecko; compatible; Claude-User/1.0; +Claude-User@anthropic.com)":                    false,
		"Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) HeadlessChrome/146.0.0.0 Safari/537.36":                  false,
		"Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/146 Safari/537 Chrome-Lighthouse": false,
		"Mozilla/5.0 (compatible; Yahoo! Slurp; something)":                                                                              false,
	} {
		if got := fromBrowser(agent); got != want {
			t.Errorf("%q is a browser: %t", agent, got)
		}
	}
}

func TestPageViews(t *testing.T) {
	table := NewTable()
	table.Replace([]Route{
		{Host: "app.test", Backend: "127.0.0.1:1"},
		{Host: "www.app.test", Redirect: "app.test"},
		{Host: "closed.test", Backend: "127.0.0.1:1", Lock: strings.Repeat("ab", 32)},
	})
	h := &Handler{MaxHold: caddy.Duration(10 * time.Millisecond), app: &App{sh: &shared{table: table}}}
	const page = "text/html; charset=UTF-8"
	views := func(host string) uint64 { return table.traffic.of(host).views.Load() }
	for _, c := range []struct {
		what   string
		host   string // app.test if empty
		method string // GET if empty
		path   string // /hello/ if empty
		from   string // somebody outside if empty
		header map[string]string
		status int    // 200 if 0
		kind   string // a page if empty
		want   bool
	}{
		{what: "somebody opens a page", header: map[string]string{"Sec-Fetch-Dest": "document"}, want: true},
		{what: "an old browser, or one over plain HTTP", want: true},
		{what: "the browser fetches it ahead as a link is pressed", header: map[string]string{"Sec-Fetch-Dest": "document", "Sec-Purpose": "prefetch"}, want: true},
		{what: "the browser's copy still holds", header: map[string]string{"Sec-Fetch-Dest": "document", "If-None-Match": `"a"`}, status: 304, kind: "-", want: true},
		{what: "a frame, as the panel's picture of a site is", header: map[string]string{"Sec-Fetch-Dest": "iframe"}},
		{what: "a script fetches a part of a page", header: map[string]string{"Sec-Fetch-Dest": "empty"}},
		{what: "the same from an old browser", header: map[string]string{"X-Requested-With": "XMLHttpRequest"}},
		{what: "a picture", path: "/a.webp", header: map[string]string{"Sec-Fetch-Dest": "image", "Accept": "image/webp,*/*"}, kind: "image/webp"},
		{what: "a picture from an old browser", path: "/a.png", header: map[string]string{"Accept": "*/*"}, kind: "image/png"},
		{what: "a file that is opened like a page", path: "/a.pdf", header: map[string]string{"Sec-Fetch-Dest": "document"}, kind: "application/pdf"},
		{what: "a copy of a file still holds", path: "/a.pdf", header: map[string]string{"Sec-Fetch-Dest": "document"}, status: 304, kind: "-"},
		{what: "a robot", header: map[string]string{"User-Agent": "Mozilla/5.0 (compatible; bingbot/2.0; +http://www.bing.com/bingbot.htm)"}},
		{what: "a program", header: map[string]string{"User-Agent": "python-requests/2.32"}},
		{what: "a form is sent", method: http.MethodPost},
		{what: "only its headers", method: http.MethodHead},
		{what: "not found", status: 404},
		{what: "refused", status: 403},
		{what: "led elsewhere by the site", status: 302},
		{what: "led elsewhere by its address", host: "www.app.test"},
		{what: "an error", status: 500},
		{what: "WordPress behind the sign-in", path: "/blog/wp-admin/edit.php"},
		{what: "its sign-in", path: "/wp-login.php"},
		{what: "Innkeeper looks whether it works", from: "127.0.0.1:4711"},
		{what: "a closed site", host: "closed.test"},
	} {
		host, method, path, from, status, kind := c.host, c.method, c.path, c.from, c.status, c.kind
		for _, d := range []struct {
			to *string
			is string
		}{{&host, "app.test"}, {&method, http.MethodGet}, {&path, "/hello/"}, {&from, "198.51.100.7:4711"}, {&kind, page}} {
			if *d.to == "" {
				*d.to = d.is
			}
		}
		if status == 0 {
			status = http.StatusOK
		}
		r := httptest.NewRequestWithContext(t.Context(), method, "https://"+host+path, nil)
		r.RemoteAddr = from
		r.Header.Set("User-Agent", firefox)
		r.Header.Set("Accept", "text/html,application/xhtml+xml,*/*;q=0.8")
		for k, v := range c.header {
			r.Header.Set(k, v)
		}
		r = r.WithContext(context.WithValue(r.Context(), caddyhttp.VarsCtxKey, map[string]any{}))
		before := views(host)
		err := h.ServeHTTP(httptest.NewRecorder(), r, caddyhttp.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) error {
			if kind != "-" {
				w.Header().Set("Content-Type", kind)
			}
			w.WriteHeader(status)
			return nil
		}))
		if err != nil {
			t.Fatalf("%s: %v", c.what, err)
		}
		if got := views(host) - before; (got == 1) != c.want || got > 1 {
			t.Errorf("%s: %d page views", c.what, got)
		}
	}
	if r := table.traffic.report().Hosts["app.test"]; r.Views != 4 {
		t.Errorf("the report: %+v", r)
	}
}
