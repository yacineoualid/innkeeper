// SPDX-License-Identifier: AGPL-3.0-only

package edge

import (
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yacineoualid/innkeeper/internal/edge/edgeapi"
	"github.com/yacineoualid/innkeeper/internal/edge/pagecache"
)

// ownAddress is an address of this machine's that is not loopback: who comes
// from there is a visitor.
func ownAddress(t *testing.T) string {
	t.Helper()
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && n.IP.To4() != nil && !n.IP.IsLoopback() && !n.IP.IsLinkLocalUnicast() {
			return n.IP.String()
		}
	}
	t.Skip("this machine has only loopback addresses")
	return ""
}

// TestPageCache runs the edge with a PHP site and an app whose pages it keeps.
// The rules of the cache have tests of their own.
func TestPageCache(t *testing.T) {
	if testing.Short() {
		t.Skip("runs Caddy")
	}
	address := ownAddress(t)
	var mu sync.Mutex
	n, last := 0, http.Header{}
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		n++
		last = r.Header.Clone()
		answer := fmt.Sprintf("page %d of %s", n, r.Host)
		mu.Unlock()
		w.Header().Set("Content-Type", "text/html")
		if r.URL.Path == "/cut" {
			w.Header().Set("Content-Length", "1000")
		}
		_, _ = io.WriteString(w, answer)
	}))
	defer backend.Close()
	ctx, cancel := context.WithCancel(context.Background())
	c, done := startEdgeWith(ctx, t, t.TempDir(), func(c *Config) { c.Bind = "" })
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	}()
	api := edgeapi.NewClient(c.Control)
	uid := uint32(os.Getuid()) //nolint:gosec // not negative
	addr := strings.TrimPrefix(backend.URL, "http://")
	routes := []Route{
		{Host: "php.test", Backend: addr, Cache: &edgeapi.Cache{Seconds: 60, Site: "one", Account: 7}},
		{Host: "www.php.test", Backend: addr, Cache: &edgeapi.Cache{Seconds: 60, Site: "one", Account: 7}},
		{Host: "app.test", Backend: addr, Owner: &uid, Cache: &edgeapi.Cache{Seconds: 60, Site: "two", Account: 7}},
		{Host: "other.test", Backend: addr, Cache: &edgeapi.Cache{Seconds: 60, Site: "three", Account: 8}},
		{Host: "plain.test", Backend: addr},
	}
	put := func() {
		t.Helper()
		if err := api.PutRoutes(t.Context(), routes); err != nil {
			t.Fatal(err)
		}
	}
	put()
	client := func(from string) *http.Client {
		return &http.Client{Transport: &http.Transport{
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, //nolint:gosec // the edge's own CA
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return new(net.Dialer).DialContext(ctx, "tcp", net.JoinHostPort(from, strconv.Itoa(c.HTTPSPort)))
			},
		}}
	}
	visitor, server := client(address), client("127.0.0.1")
	get := func(by *http.Client, url string) (how, body string, status int) {
		t.Helper()
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "https://"+url, nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := by.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		b, _ := io.ReadAll(resp.Body)
		return resp.Header.Get(pagecache.Header), string(b), resp.StatusCode
	}
	// warm asks until there is a page, and returns it.
	warm := func(url string) string {
		t.Helper()
		get(visitor, url)
		_, page, _ := get(visitor, url)
		if how, body, status := get(visitor, url); how != pagecache.Hit || body != page || status != http.StatusOK {
			t.Fatalf("%s: %s %d %q, want a hit of %q", url, how, status, body, page)
		}
		return page
	}

	page := warm("php.test/")
	if !strings.HasSuffix(page, " of php.test") {
		t.Errorf("the page: %q", page)
	}
	mu.Lock()
	if last.Get("X-Forwarded-For") != pagecache.Nobody || last.Get("X-Forwarded-Proto") != "https" || last.Get("Accept-Encoding") != "identity" {
		t.Errorf("the cache's own request: %v", last)
	}
	mu.Unlock()
	if how, body, _ := get(server, "php.test/"); how != "" || body == page {
		t.Errorf("Innkeeper's own check: %s %q", how, body)
	}
	if how, _, _ := get(visitor, "plain.test/"); how != "" {
		t.Errorf("a site without a cache: %s", how)
	}
	warm("www.php.test/")
	warm("app.test/")
	other := warm("other.test/")
	st, err := api.Status(t.Context())
	if err != nil || st.CachedPages != 4 || st.CacheBytes == 0 || st.CacheLimit < leastRoom {
		t.Errorf("status: %+v, %v", st, err)
	}

	// New settings reload Caddy; the pages stay.
	if err := api.PutSettings(t.Context(), edgeapi.Settings{ACMEEmail: "admin@example.com"}); err != nil {
		t.Fatal(err)
	}
	if how, body, _ := get(visitor, "php.test/"); how != pagecache.Hit || body != page {
		t.Errorf("after a reload: %s %q", how, body)
	}

	// Emptied by site, by account, and by a change of the route.
	pages := func(want int, what string) {
		t.Helper()
		if st, err := api.Status(t.Context()); err != nil || st.CachedPages != want {
			t.Errorf("%s: %d pages, want %d (%v)", what, st.CachedPages, want, err)
		}
	}
	if err := api.EmptyCache(t.Context(), "one"); err != nil {
		t.Fatal(err)
	}
	pages(2, "a site emptied")
	if err := api.EmptyAccountCache(t.Context(), 7); err != nil {
		t.Fatal(err)
	}
	pages(1, "an account emptied")
	put()
	pages(1, "the same table again")
	if how, body, _ := get(visitor, "other.test/"); how != pagecache.Hit || body != other {
		t.Errorf("another account's site: %s %q", how, body)
	}
	// A program of the site's own project has it emptied, over loopback.
	word := func(by *http.Client, method, host, body string) int {
		t.Helper()
		req, err := http.NewRequestWithContext(t.Context(), method, "https://"+host+edgeapi.CachePath, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		resp, err := by.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		return resp.StatusCode
	}
	if uid != 0 { // root's sites are nobody's
		routes[3].Cache.Account = uid
		put()
		for _, p := range []string{"other.test/", "other.test/a", "other.test/a/b", "other.test/c"} {
			warm(p)
		}
		for name, tc := range map[string]struct {
			by           *http.Client
			method, host string
			body         string
			status, left int
		}{
			"a visitor":           {visitor, http.MethodPost, "other.test", "", http.StatusNotFound, 4},
			"another project":     {server, http.MethodPost, "php.test", "", http.StatusForbidden, 4},
			"of no cache":         {server, http.MethodPost, "plain.test", "", http.StatusNotFound, 4},
			"a question":          {server, http.MethodGet, "other.test", "", http.StatusMethodNotAllowed, 4},
			"what is no path":     {server, http.MethodPost, "other.test", "/a\nb", http.StatusBadRequest, 4},
			"a long list":         {server, http.MethodPost, "other.test", "/" + strings.Repeat("x", maxEmpty), http.StatusRequestEntityTooLarge, 4},
			"one that is unknown": {server, http.MethodPost, "other.test", "/z", http.StatusNoContent, 4},
		} {
			if got := word(tc.by, tc.method, tc.host, tc.body); got != tc.status {
				t.Errorf("%s: %d, want %d", name, got, tc.status)
			}
			pages(tc.left, name)
		}
		if got := word(server, http.MethodPost, "other.test", "/\n/a"); got != http.StatusNoContent {
			t.Errorf("two pages: %d", got)
		}
		pages(1, "the home page, /a and what is under it")
		if got := word(server, http.MethodPost, "other.test", ""); got != http.StatusNoContent {
			t.Errorf("all: %d", got)
		}
		pages(0, "all of the site")
		warm("other.test/")
	}

	routes[3].Lock = strings.Repeat("ab", 32)
	put()
	pages(0, "a site that was closed")
	if how, _, status := get(visitor, "other.test/"); how != "" || status != http.StatusServiceUnavailable {
		t.Errorf("a closed site: %s %d", how, status)
	}

	// An answer that ends early is not kept.
	for range 3 {
		req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, "https://php.test/cut", nil)
		if resp, err := visitor.Do(req); err == nil {
			_ = resp.Body.Close()
			if how := resp.Header.Get(pagecache.Header); how == pagecache.Hit || how == pagecache.Stale {
				t.Errorf("an answer that ends early was kept: %s", how)
			}
		}
	}

	// The site fails: a page that is still good is there, and Innkeeper sees it.
	page = warm("app.test/")
	if tr, err := api.Traffic(t.Context()); err != nil || tr.Hosts["app.test"].Kept < 2 || tr.Hosts["app.test"].Kept >= tr.Hosts["app.test"].Requests() || tr.Hosts["plain.test"].Kept != 0 {
		t.Errorf("counted: %+v, %v", tr.Hosts, err)
	}
	backend.Close()
	if how, body, status := get(visitor, "app.test/"); how != pagecache.Hit || body != page || status != http.StatusOK {
		t.Errorf("a site that fails: %s %d %q", how, status, body)
	}
	if _, _, status := get(server, "app.test/"); status != http.StatusBadGateway {
		t.Errorf("Innkeeper's own check of a site that fails: %d", status)
	}
	if _, _, status := get(visitor, "app.test/new"); status != http.StatusBadGateway {
		t.Errorf("a page that is not there of a site that fails: %d", status)
	}
}

// TestCacheAndPlaces: a page that is kept needs no place with Apache, and one
// that the cache asks for itself does (ADR-0035, decision 11).
func TestCacheAndPlaces(t *testing.T) {
	if testing.Short() {
		t.Skip("runs Caddy")
	}
	address := ownAddress(t)
	answers := make(chan struct{})
	var asked atomic.Int64
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/slow" {
			asked.Add(1)
			<-answers
		}
		w.Header().Set("Content-Type", "text/html")
		_, _ = io.WriteString(w, "served "+r.URL.Path)
	}))
	defer backend.Close()
	ctx, cancel := context.WithCancel(context.Background())
	c, done := startEdgeWith(ctx, t, t.TempDir(), func(c *Config) { c.Bind, c.MaxWait = "", 300*time.Millisecond })
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	}()
	if err := edgeapi.NewClient(c.Control).PutRoutes(t.Context(), []Route{{
		Host: "php.test", Backend: strings.TrimPrefix(backend.URL, "http://"), Places: &edgeapi.Places{Project: "alice", Most: 1},
		Cache: &edgeapi.Cache{Seconds: 60, Site: "one", Account: 7},
	}}); err != nil {
		t.Fatal(err)
	}
	visitor := &http.Client{Transport: &http.Transport{
		TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, //nolint:gosec // the edge's own CA
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return new(net.Dialer).DialContext(ctx, "tcp", net.JoinHostPort(address, strconv.Itoa(c.HTTPSPort)))
		},
	}}
	get := func(path string) (string, int) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://php.test"+path, nil)
		if err != nil {
			return err.Error(), 0
		}
		resp, err := visitor.Do(req)
		if err != nil {
			return err.Error(), 0
		}
		defer func() { _ = resp.Body.Close() }()
		_, _ = io.Copy(io.Discard, resp.Body)
		return resp.Header.Get(pagecache.Header), resp.StatusCode
	}
	waitUntil(t, "the page is kept", func() bool {
		how, status := get("/kept")
		return status == http.StatusOK && how == pagecache.Hit
	})
	// The first visitor of an address is asked for as they are, so that the
	// cache learns whether it is worth it; the second has the cache ask.
	get("/later")
	slow := make(chan int, 1)
	go func() {
		_, status := get("/slow")
		slow <- status
	}()
	waitUntil(t, "the slow page has the only place", func() bool { return asked.Load() == 1 })
	if how, status := get("/kept"); how != pagecache.Hit || status != http.StatusOK {
		t.Errorf("a kept page while all places are taken: %s %d", how, status)
	}
	if how, status := get("/later"); status != http.StatusServiceUnavailable {
		t.Errorf("a page that the cache asks for: %s %d", how, status)
	}
	if how, status := get("/new"); status != http.StatusServiceUnavailable {
		t.Errorf("a page that nobody asked for: %s %d", how, status)
	}
	close(answers)
	if status := <-slow; status != http.StatusOK {
		t.Errorf("the slow page: %d", status)
	}
	waitUntil(t, "the place is free again", func() bool {
		_, status := get("/later")
		return status == http.StatusOK
	})
}

func TestCacheRoutes(t *testing.T) {
	good := edgeapi.Cache{Seconds: 60, Site: "one", Account: 7}
	if err := CheckRoutes([]Route{{Host: "a.test", Backend: "127.0.0.1:1", Cache: &good}}); err != nil {
		t.Error(err)
	}
	for name, r := range map[string]Route{
		"a static site":  {Home: "/home/a", Root: "public", Cache: &good},
		"a redirect":     {Redirect: "b.test", Cache: &good},
		"no time":        {Backend: "127.0.0.1:1", Cache: &edgeapi.Cache{Site: "one", Account: 7}},
		"for ever":       {Backend: "127.0.0.1:1", Cache: &edgeapi.Cache{Seconds: 1e9, Site: "one", Account: 7}},
		"no site":        {Backend: "127.0.0.1:1", Cache: &edgeapi.Cache{Seconds: 60, Account: 7}},
		"root's account": {Backend: "127.0.0.1:1", Cache: &edgeapi.Cache{Seconds: 60, Site: "one"}},
	} {
		r.Host = "a.test"
		if err := CheckRoutes([]Route{r}); err == nil {
			t.Errorf("%s was taken", name)
		}
	}
	a := Route{Host: "a.test", Backend: "127.0.0.1:1", Cache: &good}
	b := a
	other := good
	b.Cache = &other
	if !a.Equal(b) {
		t.Error("the same cache is another")
	}
	other.Seconds = 10
	if a.Equal(b) || a.Equal(Route{Host: "a.test", Backend: "127.0.0.1:1"}) {
		t.Error("another cache is the same")
	}
}

func TestRoomOf(t *testing.T) {
	for memory, want := range map[uint64]int64{512 << 20: 32 << 20, 4 << 30: (4 << 30) / 20, 64 << 30: 512 << 20} {
		if got := roomOf(memory); got != want {
			t.Errorf("of %d bytes: %d, want %d", memory, got, want)
		}
	}
	if cacheRoom() < leastRoom {
		t.Error("no room")
	}
}
