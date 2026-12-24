// SPDX-License-Identifier: AGPL-3.0-only

package edge

import (
	"bufio"
	"compress/gzip"
	"context"
	"crypto/tls"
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

	"github.com/klauspost/compress/zstd"

	"github.com/yacineoualid/innkeeper/internal/edge/edgeapi"
)

// TestCompression runs the edge with a static site, a PHP site and an app, and
// asks for their text as browsers do.
func TestCompression(t *testing.T) {
	if testing.Short() {
		t.Skip("runs Caddy")
	}
	page := "<!doctype html><title>Long enough</title>" + strings.Repeat("<p>All work and no play makes a page dull.</p>\n", 200)
	var asked string
	release := make(chan struct{})
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = r.Header.Get("Accept-Encoding")
		switch r.URL.Path {
		case "/short":
			_, _ = io.WriteString(w, "<p>Short.")
		case "/image":
			w.Header().Set("Content-Type", "image/png")
			_, _ = io.WriteString(w, page)
		case "/ready":
			w.Header().Set("Content-Type", "text/css")
			w.Header().Set("Content-Encoding", "br")
			_, _ = io.WriteString(w, page)
		case "/tagged":
			w.Header().Set("ETag", `"one"`)
			if r.Header.Get("If-None-Match") == `"one"` {
				w.WriteHeader(http.StatusNotModified)
				return
			}
			_, _ = io.WriteString(w, page)
		case "/events":
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, "data: first\n\n")
			w.(http.Flusher).Flush() //nolint:forcetypeassert // the test server's can
			select {
			case <-release:
			case <-r.Context().Done():
			}
		default:
			_, _ = io.WriteString(w, page)
		}
	}))
	defer backend.Close()
	defer close(release)       // before the backend, which waits for its answers to end
	uid := uint32(os.Getuid()) //nolint:gosec // not negative
	home := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, "public"), 0o750); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"index.html", "app.js", "logo.svg", "photo.jpg"} {
		if err := os.WriteFile(filepath.Join(home, "public", name), []byte(page), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	c, done := startEdge(ctx, t, t.TempDir())
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	}()
	addr := strings.TrimPrefix(backend.URL, "http://")
	if err := edgeapi.NewClient(c.Control).PutRoutes(t.Context(), []Route{
		{Host: "static.test", Home: home, Root: "public"}, {Host: "php.test", Backend: addr}, {Host: "app.test", Backend: addr, Owner: &uid},
	}); err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Transport: &http.Transport{
		DisableCompression: true,
		TLSClientConfig:    &tls.Config{InsecureSkipVerify: true}, //nolint:gosec // the edge's own CA
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return new(net.Dialer).DialContext(ctx, "tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(c.HTTPSPort)))
		},
	}}
	ask := func(address string, header ...string) (*http.Response, error) {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "https://"+address, nil)
		if err != nil {
			return nil, err
		}
		for i := 0; i < len(header); i += 2 {
			req.Header.Set(header[i], header[i+1])
		}
		return client.Do(req)
	}
	// get returns the answer's text, however it was compressed, and its header,
	// which says how.
	get := func(address string, header ...string) (status int, h http.Header, text string) {
		t.Helper()
		resp, err := ask(address, header...)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		var r io.Reader = resp.Body
		switch resp.Header.Get("Content-Encoding") {
		case "zstd":
			r, err = zstd.NewReader(r)
		case "gzip":
			r, err = gzip.NewReader(r)
		}
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(r)
		if err != nil {
			t.Error(err)
		}
		return resp.StatusCode, resp.Header, string(b)
	}
	const browser, how = "gzip, deflate, br, zstd", "Content-Encoding"

	for _, tc := range []struct{ address, accept, want, asked string }{
		{"static.test/", browser, "zstd", ""},
		{"static.test/app.js", "gzip, deflate", "gzip", ""},
		{"static.test/logo.svg", browser, "zstd", ""},
		{"static.test/photo.jpg", browser, "", ""},
		{"static.test/app.js", "identity", "", ""},
		// Apache is not asked to do it too.
		{"php.test/", browser, "zstd", "identity"},
		// An app may have it ready.
		{"app.test/", browser, "zstd", browser},
		{"app.test/ready", browser, "br", browser},
		{"app.test/image", browser, "", browser},
	} {
		asked = ""
		_, h, text := get(tc.address, "Accept-Encoding", tc.accept)
		if h.Get(how) != tc.want || text != page || asked != tc.asked {
			t.Errorf("%s for %q: %q, %d bytes, asked for %q", tc.address, tc.accept, h.Get(how), len(text), asked)
		}
		if tc.want == "zstd" && !strings.Contains(strings.Join(h.Values("Vary"), ","), "Accept-Encoding") {
			t.Errorf("%s does not say that it depends on what the browser takes: %q", tc.address, h.Values("Vary"))
		}
	}
	if _, h, text := get("app.test/short", "Accept-Encoding", browser); h.Get(how) != "" || text != "<p>Short." {
		t.Errorf("a short answer: %q, %q", h.Get(how), text)
	}

	// Parts of a file, and an answer that the browser has already.
	status, h, text := get("static.test/app.js", "Accept-Encoding", browser, "Range", "bytes=0-99")
	if status != http.StatusPartialContent || h.Get(how) != "" || text != page[:100] {
		t.Errorf("a part: %d, %q, %q", status, h.Get(how), text)
	}
	_, h, _ = get("php.test/tagged", "Accept-Encoding", browser)
	if status, _, _ := get("php.test/tagged", "Accept-Encoding", browser, "If-None-Match", h.Get("ETag")); status != http.StatusNotModified {
		t.Errorf("asked again with %s: %d", h.Get("ETag"), status)
	}

	// What an app sends little by little arrives so.
	line := make(chan string, 1)
	events, err := ask("app.test/events", "Accept-Encoding", browser)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = events.Body.Close() }()
	if events.Header.Get(how) != "" {
		t.Errorf("events are compressed: %s", events.Header.Get(how))
	}
	go func() {
		s, _ := bufio.NewReader(events.Body).ReadString('\n')
		line <- s
	}()
	select {
	case s := <-line:
		if s != "data: first\n" {
			t.Errorf("the first event: %q", s)
		}
	case <-time.After(5 * time.Second):
		t.Error("the first event did not come")
	}

	// Another site has somebody's browser ask, who may be signed in.
	for _, tc := range []struct {
		site, cookie, user, dest string
		plain                    bool
	}{
		{"cross-site", "session=1", "", "image", true},
		{"cross-site", "session=1", "", "document", true},
		{"cross-site", "session=1", "?1", "iframe", true},
		{"cross-site", "session=1", "?1", "document", false}, // a link that somebody followed
		{"same-site", "session=1", "", "image", true},        // a neighbour under the same domain
		{"cross-site", "", "", "image", false},
		{"same-origin", "session=1", "", "image", false},
		{"none", "session=1", "", "document", false},
		{"", "session=1", "", "", false},
	} {
		header := []string{"Accept-Encoding", browser, "Sec-Fetch-Site", tc.site, "Cookie", tc.cookie, "Sec-Fetch-User", tc.user, "Sec-Fetch-Dest", tc.dest}
		for _, host := range []string{"app.test/", "php.test/", "static.test/"} {
			asked = ""
			_, h, text := get(host, header...)
			if (h.Get(how) == "") != tc.plain || text != page || tc.plain && asked != "" && asked != "identity" {
				t.Errorf("%s with %+v: %q, asked for %q", host, tc, h.Get(how), asked)
			}
		}
	}
}
