// SPDX-License-Identifier: AGPL-3.0-only

package edge

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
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

	"github.com/yacineoualid/innkeeper/internal/edge/edgeapi"
)

// answer is what the edge answered, read to its end.
type answer struct {
	StatusCode int
	Header     http.Header
	cookies    []*http.Cookie
}

func lockOf(key string) string {
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:])
}

func TestParseLock(t *testing.T) {
	good := lockOf("key")
	if b, err := parseLock(good); err != nil || !opens(b, "key") || opens(b, "Key") || opens(b, "") {
		t.Errorf("parseLock(%q) = %x, %v", good, b, err)
	}
	if b, err := parseLock(""); err != nil || b != nil {
		t.Errorf("no lock = %x, %v", b, err)
	}
	for _, bad := range []string{"x", good[:62], good + "00", strings.ToUpper(good), " " + good} {
		if _, err := parseLock(bad); err == nil {
			t.Errorf("parseLock(%q) took it", bad)
		}
	}
	// Whatever comes past CheckRoutes, a lock never leaves a site open.
	tb := NewTable()
	tb.Replace([]Route{{Host: "a.test", Backend: "a:1", Lock: "broken"}})
	r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "https://a.test/", nil)
	r.AddCookie(&http.Cookie{Name: keyCookie, Value: ""})
	if entry(tb, "a.test").admits(r) {
		t.Error("a site with a lock that cannot be read is open")
	}
}

func TestDropKey(t *testing.T) {
	const k = keyCookie + "=secret"
	for _, c := range []struct{ in, want []string }{
		{nil, nil},
		{[]string{"a=1; b=2"}, []string{"a=1; b=2"}},
		{[]string{k}, nil},
		{[]string{k + "; a=1"}, []string{"a=1"}},
		{[]string{"a=1; " + k}, []string{"a=1"}},
		{[]string{"a=1; " + k + "; b=\"x y\";c"}, []string{"a=1; b=\"x y\";c"}},
		{[]string{"a=1;" + k + " ; " + k, k, "b=2"}, []string{"a=1", "b=2"}},
		// Another cookie whose name or value has the name in it stays.
		{[]string{"x" + k + "; y=" + k}, []string{"x" + k + "; y=" + k}},
	} {
		h := http.Header{}
		if c.in != nil {
			h["Cookie"] = slices.Clone(c.in)
		}
		dropKey(h)
		if got := h["Cookie"]; !slices.Equal(got, c.want) {
			t.Errorf("dropKey(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestPages(t *testing.T) {
	if strings.Contains(closedPage.body, "<script") || strings.Contains(closedPage.policy, "script-src") {
		t.Error("the page of a closed site has a script")
	}
	for _, p := range []page{closedPage, openPage} {
		if strings.Contains(p.body, "{{") {
			t.Error("a page has a part that was not filled in")
		}
		if strings.Contains(p.policy, "unsafe") {
			t.Errorf("policy: %s", p.policy)
		}
	}
}

// TestClosedSite runs the edge with sites that are closed to visitors
// (ADR-0027, decision 4).
func TestClosedSite(t *testing.T) {
	if testing.Short() {
		t.Skip("runs Caddy")
	}
	// An app that says what it gets, and must see nothing of the key.
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "app "+r.Method+" "+r.URL.Path+" cookies "+strings.Join(r.Header["Cookie"], "|"))
	}))
	defer app.Close()
	backend := strings.TrimPrefix(app.URL, "http://")
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "index.html"), []byte("files"), 0o600); err != nil {
		t.Fatal(err)
	}
	const key, old = "the-key-of-a.test", "the-key-before"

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
		{Host: "closed.test", Backend: backend, Lock: lockOf(key), Paths: []PathRoute{{Prefix: "/api", Backend: backend}}},
		{Host: "files.test", Home: filepath.Dir(home), Root: filepath.Base(home), Lock: lockOf("another")},
		{Host: "suspended.test", Backend: backend, Lock: strings.Repeat("0", 64), Suspended: true, Paths: []PathRoute{{Prefix: "/api", Backend: backend}}},
		{Host: "suspended-blue.test", Backend: backend, Lock: strings.Repeat("0", 64), Suspended: true, Panel: "panel.blue.test"},
		{Host: "www.closed.test", Redirect: "closed.test"},
		{Host: "open.test", Backend: backend},
	}
	controlClient := control(c)
	api := edgeapi.NewClient(c.Control)
	if err := api.PutRoutes(t.Context(), routes); err != nil {
		t.Fatal(err)
	}
	if got, err := api.Routes(t.Context()); err != nil || !got[0].Equal(routes[0]) || got[0].Equal(Route{Host: "closed.test", Backend: backend, Paths: routes[0].Paths}) {
		t.Errorf("the table as read back: %+v, %v", got, err)
	}

	compared := false
	do := func(method, host, path, cookie, body string) (answer, string) {
		t.Helper()
		tr := &http.Transport{
			TLSClientConfig: &tls.Config{ServerName: host, InsecureSkipVerify: true}, //nolint:gosec // the test CA
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				var d net.Dialer
				return d.DialContext(ctx, "tcp", net.JoinHostPort(c.Bind, strconv.Itoa(c.HTTPSPort)))
			},
			ForceAttemptHTTP2: true,
		}
		defer tr.CloseIdleConnections()
		req, err := http.NewRequestWithContext(t.Context(), method, "https://"+host+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		if cookie != "" {
			req.Header.Set("Cookie", cookie)
		}
		if compared {
			req.Header.Set(edgeapi.CompareHeader, "1")
		}
		cl := &http.Client{Transport: tr, Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		resp, err := cl.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		b, _ := io.ReadAll(resp.Body)
		return answer{resp.StatusCode, resp.Header, resp.Cookies()}, string(b)
	}
	closed := func(what string, resp answer, body string) {
		t.Helper()
		if resp.StatusCode != http.StatusServiceUnavailable || !strings.Contains(body, "being set up") || strings.Contains(body, "app ") || strings.Contains(body, "files") {
			t.Errorf("%s: %d %.80q, want the page of a closed site", what, resp.StatusCode, body)
		}
		if resp.Header.Get("Cache-Control") != "no-store" || resp.Header.Get("Retry-After") == "" || resp.Header.Get("Content-Security-Policy") == "" || resp.Header.Get("X-Robots-Tag") != "" {
			t.Errorf("%s: headers %v", what, resp.Header)
		}
	}
	jar := func(value string) string { return keyCookie + "=" + value }

	// Every site says that it is here, also one that is closed, suspended or leads on.
	for _, host := range []string{"closed.test", "suspended.test", "www.closed.test", "open.test"} {
		want, err := api.Here(t.Context(), host, "42")
		if err != nil || len(want) != 64 {
			t.Fatalf("%q, %v", want, err)
		}
		if resp, body := do(http.MethodGet, host, edgeapi.HerePath+"?q=42", "", ""); resp.StatusCode != http.StatusOK || body != want || resp.Header.Get("Cache-Control") != "no-store" {
			t.Errorf("%s says where it is: %d %q", host, resp.StatusCode, body)
		}
		if _, body := do(http.MethodGet, host, edgeapi.HerePath+"?q=43", "", ""); body == want || len(body) != 64 {
			t.Errorf("%s says the same to another question: %q", host, body)
		}
	}
	if resp, body := do(http.MethodGet, "open.test", edgeapi.HerePath, "", ""); resp.StatusCode != http.StatusBadRequest || body != "" {
		t.Errorf("without a question: %d %q", resp.StatusCode, body)
	}

	// The server itself gets in to compare the site, if it says so. No other user does.
	compared = true
	resp, body := do(http.MethodGet, "closed.test", "/x", "", "")
	if want := "app GET /x cookies "; os.Getuid() == 0 && (resp.StatusCode != http.StatusOK || body != want) {
		t.Errorf("the server itself: %d %q", resp.StatusCode, body)
	} else if os.Getuid() != 0 {
		closed("somebody who says that they are the server", resp, body)
	}
	compared = false

	// Without the key nothing of the site answers: no path, method or kind.
	for _, path := range []string{"/", "/ghost", "/api/users", "/.innkeeper/", "/.innkeeper/open/", "/.innkeeper//open", "/x/../.innkeeper/other"} {
		resp, body := do(http.MethodGet, "closed.test", path, "", "")
		closed("GET "+path, resp, body)
	}
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodDelete, http.MethodOptions} {
		resp, body := do(method, "closed.test", "/api", "", "x=1")
		closed(method, resp, body)
	}
	for _, cookie := range []string{jar(""), jar("wrong"), jar(lockOf(key)), jar("another"), "innkeeper-open=" + key} {
		resp, body := do(http.MethodGet, "closed.test", "/", cookie, "")
		closed("with "+cookie, resp, body)
	}
	resp, body = do(http.MethodGet, "files.test", "/", jar(key), "")
	closed("another site's key", resp, body)

	// A suspended one says so, whatever it is asked, and has no page that opens it.
	for _, path := range []string{"/", "/api/users", edgeapi.OpenPath} {
		resp, body := do(http.MethodPost, "suspended.test", path, jar(key), key)
		if resp.StatusCode != http.StatusServiceUnavailable || !strings.Contains(body, "This site is not available") || resp.Header.Get("Retry-After") == "" || resp.Header.Get("Cache-Control") != "no-store" || resp.Header.Get("X-Robots-Tag") != "" {
			t.Errorf("suspended, %s: %d %v %.80q", path, resp.StatusCode, resp.Header, body)
		}
	}

	// Whoever has something to report finds the panel that its customer knows.
	if _, body := do(http.MethodGet, "suspended-blue.test", "/", "", ""); !strings.Contains(body, `<a href="https://panel.blue.test/report?address=`) {
		t.Errorf("the page of a brand's customer leads elsewhere: %s", body)
	}

	// The page takes the key, and gives the cookie for it.
	resp, body = do(http.MethodGet, "closed.test", edgeapi.OpenPath, "", "")
	if csp := resp.Header.Get("Content-Security-Policy"); resp.StatusCode != http.StatusOK || !strings.Contains(body, "Opening the site") ||
		!strings.Contains(csp, "script-src 'sha256-") || !strings.Contains(csp, "frame-ancestors 'none'") || resp.Header.Get("Referrer-Policy") != "no-referrer" {
		t.Errorf("the page that opens a site: %d %v", resp.StatusCode, resp.Header)
	}
	for _, wrong := range []string{"", "wrong", lockOf(key), key + "\n"} {
		if resp, _ := do(http.MethodPost, "closed.test", edgeapi.OpenPath, "", wrong); resp.StatusCode != http.StatusForbidden || len(resp.cookies) != 0 {
			t.Errorf("the key %.20q: %d, cookies %v", wrong, resp.StatusCode, resp.cookies)
		}
	}
	if resp, _ := do(http.MethodPost, "closed.test", edgeapi.OpenPath, "", strings.Repeat("x", 4096)); resp.StatusCode != http.StatusBadRequest || len(resp.cookies) != 0 {
		t.Errorf("a key without an end: %d", resp.StatusCode)
	}
	if resp, _ := do(http.MethodPut, "closed.test", edgeapi.OpenPath, "", key); resp.StatusCode != http.StatusMethodNotAllowed {
		t.Errorf("PUT of the key: %d", resp.StatusCode)
	}
	resp, _ = do(http.MethodPost, "closed.test", edgeapi.OpenPath, "", key)
	if resp.StatusCode != http.StatusNoContent || len(resp.cookies) != 1 {
		t.Fatalf("the key: %d, cookies %v", resp.StatusCode, resp.cookies)
	}
	got := resp.cookies[0]
	if got.Name != keyCookie || got.Value != key || got.Path != "/" || got.Domain != "" || !got.Secure || !got.HttpOnly || got.SameSite != http.SameSiteLaxMode || got.MaxAge <= 0 {
		t.Errorf("the cookie: %+v", got)
	}

	// With it the site answers, and the app sees its own cookies only.
	for _, tc := range []struct{ path, cookie, want string }{
		{"/", jar(key), "app GET / cookies "},
		{"/api/x", "a=1; " + jar(key) + "; b=2", "app GET /api/x cookies a=1; b=2"},
		{"/", jar(old) + "; " + jar(key), "app GET / cookies "},
	} {
		if resp, body := do(http.MethodGet, "closed.test", tc.path, tc.cookie, ""); resp.StatusCode != http.StatusOK || body != tc.want {
			t.Errorf("%s with the key: %d %q, want %q", tc.path, resp.StatusCode, body, tc.want)
		}
	}
	if resp, body := do(http.MethodGet, "files.test", "/", jar("another"), ""); resp.StatusCode != http.StatusOK || body != "files" {
		t.Errorf("a static site with its key: %d %q", resp.StatusCode, body)
	}

	// An alias leads to the page, and browsers keep what is after the #.
	if resp, _ := do(http.MethodGet, "www.closed.test", edgeapi.OpenPath, "", ""); resp.Header.Get("Location") != "https://closed.test"+edgeapi.OpenPath {
		t.Errorf("the alias: %d %v", resp.StatusCode, resp.Header)
	}
	// A site that is open takes the panel's link too, and gives no cookie; a
	// browser that still has one does not show it to the app.
	if resp, _ := do(http.MethodPost, "open.test", edgeapi.OpenPath, "", key); resp.StatusCode != http.StatusNoContent || len(resp.cookies) != 0 {
		t.Errorf("the key on an open site: %d, cookies %v", resp.StatusCode, resp.cookies)
	}
	if _, body := do(http.MethodGet, "open.test", "/", jar(key), ""); body != "app GET / cookies " {
		t.Errorf("an open site with an old cookie: %q", body)
	}

	// Closed again with another key, the old one no longer opens it.
	routes[0].Lock = lockOf("a new key")
	if err := api.PutRoutes(t.Context(), routes); err != nil {
		t.Fatal(err)
	}
	resp, body = do(http.MethodGet, "closed.test", "/", jar(key), "")
	closed("the old key", resp, body)

	// A newer agent's table with something this edge does not know.
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPut, "http://edge/routes", strings.NewReader(`[{"host":"a.test","backend":"127.0.0.1:1","moat":true}]`))
	if err != nil {
		t.Fatal(err)
	}
	refused, err := controlClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = refused.Body.Close()
	if refused.StatusCode != http.StatusBadRequest {
		t.Errorf("a table with an unknown field: %d", refused.StatusCode)
	}
}

// TestSuspendedPage: whoever came to report something finds the way, and nothing of the address
// that they asked for gets out of the link.
func TestSuspendedPage(t *testing.T) {
	serve := func(panel, target string) string {
		w := httptest.NewRecorder()
		serveSuspended(w, httptest.NewRequest(http.MethodGet, target, nil), panel)
		return w.Body.String()
	}
	if body := serve("panel.example.com", "https://bad.example/bank?a=1&b=%22%3E%3Cscript%3E"); !strings.Contains(body, `<a href="https://panel.example.com/report?address=https%3A%2F%2Fbad.example%2Fbank%3Fa%3D1%26b%3D%2522%253E%253Cscript%253E" rel="nofollow">Report something</a>`) {
		t.Errorf("the way there:\n%s", body)
	}
	if body := serve("panel.example.com", "https://bad.example/"+strings.Repeat("x", 3000)); !strings.Contains(body, `address=https%3A%2F%2Fbad.example%2F" `) {
		t.Errorf("a long address:\n%.1500s", body)
	}
	if body := serve("", "https://bad.example/"); strings.Contains(body, "report") || strings.Contains(body, "{{") {
		t.Errorf("without a panel here:\n%s", body)
	}
}
