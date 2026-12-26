// SPDX-License-Identifier: AGPL-3.0-only

// Package attackfilter measures what Coraza costs with the OWASP Core Rule Set, before
// Innkeeper has it (ADR-0040).
package attackfilter

import (
	"bytes"
	"fmt"
	"io"
	"math/rand"
	"mime/multipart"
	"net/url"
	"runtime"
	"strings"
	"testing"
	"time"

	coreruleset "github.com/corazawaf/coraza-coreruleset/v4"
	"github.com/corazawaf/coraza/v3"
	"github.com/corazawaf/coraza/v3/types"
)

func build(tb testing.TB, more string) coraza.WAF {
	tb.Helper()
	w, err := coraza.NewWAF(coraza.NewWAFConfig().WithRootFS(coreruleset.FS).WithDirectives(`
Include @coraza.conf-recommended
SecRuleEngine On
SecRequestBodyLimit 13107200
SecRequestBodyInMemoryLimit 131072
SecRequestBodyLimitAction ProcessPartial
SecResponseBodyAccess Off
SecAuditEngine Off
` + more + `
Include @crs-setup.conf.example
Include @owasp_crs/*.conf
`))
	if err != nil {
		tb.Fatal(err)
	}
	return w
}

type req struct {
	name   string
	method string
	url    string
	head   map[string]string
	body   []byte
}

func browser(more map[string]string) map[string]string {
	h := map[string]string{
		"User-Agent": "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/143.0.0.0 Safari/537.36", "Accept": "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8",
		"Accept-Language": "en-GB,en;q=0.9,de;q=0.8", "Accept-Encoding": "gzip, deflate, br, zstd", "Referer": "https://example.com/blog/", "Sec-Fetch-Site": "same-origin", "Sec-Fetch-Mode": "navigate",
		"Cookie": "_ga=GA1.1.1234567890.1700000000; _gid=GA1.2.987654321.1700000000; wp-settings-1=libraryContent%3Dbrowse%26editor%3Dtinymce; wp-settings-time-1=1700000000; wordpress_logged_in_0123456789abcdef=admin%7C1701209600%7Cabcdefghijklmnopqrstuvwxyz0123456789ABCDEFG%7C0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef; PHPSESSID=0123456789abcdef0123456789",
	}
	for k, v := range more {
		h[k] = v
	}
	return h
}

func requests() []req {
	text := strings.Repeat("Hello there, I read your post about the garden, and I think that the roses need more water in summer. ", 5)
	form := url.Values{"comment": {text}, "author": {"Anna Example"}, "email": {"anna@example.com"}, "url": {"https://anna.example"}, "submit": {"Post Comment"}, "comment_post_ID": {"12"}, "comment_parent": {"0"}}.Encode()
	para := `<!-- wp:paragraph -->\n<p>The <strong>roses</strong> of my garden, and <a href=\"https://example.com/what?a=1&amp;b=2\">what they need</a>. If you select a table from the shop, order by size.</p>\n<!-- /wp:paragraph -->\n\n`
	save := []byte(`{"id":12,"title":"Garden","content":"` + strings.Repeat(para, 100<<10/len(para)) + `","status":"publish"}`)
	var up bytes.Buffer
	mw := multipart.NewWriter(&up)
	p, _ := mw.CreateFormFile("async-upload", "rose.jpg")
	img := make([]byte, 8<<20)
	rand.New(rand.NewSource(1)).Read(img)
	_, _ = p.Write(img)
	_ = mw.WriteField("name", "rose.jpg")
	_ = mw.WriteField("action", "upload-attachment")
	_ = mw.Close()
	return []req{
		{"page", "GET", "/blog/2026/12/garden/?utm_source=news&utm_medium=email", browser(nil), nil},
		{"picture", "GET", "/wp-content/uploads/2026/12/rose.jpg", browser(map[string]string{"Accept": "image/avif,image/webp,*/*"}), nil},
		{"comment", "POST", "/wp-comments-post.php", browser(map[string]string{"Content-Type": "application/x-www-form-urlencoded", "Origin": "https://example.com"}), []byte(form)},
		{"save-100KB", "POST", "/wp-json/wp/v2/posts/12?_locale=user", browser(map[string]string{"Content-Type": "application/json", "X-WP-Nonce": "abcdef0123", "Accept": "application/json, */*;q=0.1"}), save},
		{"upload-8MB", "POST", "/wp-admin/async-upload.php", browser(map[string]string{"Content-Type": mw.FormDataContentType()}), up.Bytes()},
		{"attack", "GET", "/?id=1%27%20UNION%20SELECT%20user_pass%20FROM%20wp_users--", browser(nil), nil},
	}
}

func run(w coraza.WAF, r req, body io.Reader) *types.Interruption {
	tx := w.NewTransaction()
	defer func() { tx.ProcessLogging(); _ = tx.Close() }()
	tx.ProcessConnection("198.51.100.7", 40000, "203.0.113.10", 443)
	tx.ProcessURI(r.url, r.method, "HTTP/1.1")
	for k, v := range r.head {
		tx.AddRequestHeader(k, v)
	}
	tx.AddRequestHeader("Host", "example.com")
	tx.SetServerName("example.com")
	if it := tx.ProcessRequestHeaders(); it != nil {
		return it
	}
	if r.body != nil {
		tx.AddRequestHeader("Content-Length", fmt.Sprint(len(r.body)))
		if it, _, err := tx.ReadRequestBodyFrom(body); it != nil || err != nil {
			return it
		}
	}
	it, _ := tx.ProcessRequestBody()
	return it
}

// cost is how long one request takes, over a second of them.
func cost(w coraza.WAF, r req) time.Duration {
	run(w, r, bytes.NewReader(r.body))
	n, begun := 0, time.Now()
	for time.Since(begun) < time.Second || n < 3 {
		run(w, r, bytes.NewReader(r.body))
		n++
	}
	return time.Since(begun) / time.Duration(n)
}

func TestRequests(t *testing.T) {
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	begun := time.Now()
	w := build(t, "")
	took := time.Since(begun)
	runtime.GC()
	runtime.ReadMemStats(&after)
	t.Logf("the rules are read in %v and take %d MiB", took.Round(time.Millisecond), (after.HeapAlloc-before.HeapAlloc)>>20)
	for _, r := range requests() {
		t.Logf("%-12s %8v, refused %t", r.name, cost(w, r).Round(10*time.Microsecond), run(w, r, bytes.NewReader(r.body)) != nil)
	}
	runtime.KeepAlive(w)
}

// TestSizes: what a body costs, by its length.
func TestSizes(t *testing.T) {
	w := build(t, "")
	for _, kb := range []int{2, 8, 16, 32, 64, 128} {
		r := requests()[2]
		r.body = []byte("comment_post_ID=12&comment=" + strings.Repeat("Hello+there%2C+I+read+your+post+about+the+garden%2C+and+I+think+that+the+roses+need+more+water+in+summer.+", kb<<10/106))
		t.Logf("a form of %3d KB %v", kb, cost(w, r).Round(100*time.Microsecond))
	}
}

// TestHeads: which headers cost the most.
func TestHeads(t *testing.T) {
	w, full := build(t, ""), browser(nil)
	ask := func(h map[string]string) time.Duration {
		return cost(w, req{"", "GET", "/wp-content/uploads/2026/12/rose.jpg", h, nil}).Round(10 * time.Microsecond)
	}
	t.Logf("all headers %v, next to none %v", ask(full), ask(map[string]string{"Accept": "*/*", "User-Agent": "x"}))
	for _, k := range []string{"Cookie", "User-Agent", "Referer"} {
		h := map[string]string{"Accept": "*/*", "User-Agent": "x"}
		h[k] = full[k]
		t.Logf("with %s %v", k, ask(h))
	}
}
