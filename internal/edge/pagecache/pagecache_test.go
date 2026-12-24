// SPDX-License-Identifier: AGPL-3.0-only

package pagecache

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

// origin is a site. It counts its requests and gives each answer its number.
type origin struct {
	mu     sync.Mutex
	asked  []*http.Request
	answer func(w http.ResponseWriter, r *http.Request, n int) error
}

func (o *origin) serve(w http.ResponseWriter, r *http.Request) error {
	o.mu.Lock()
	o.asked = append(o.asked, r)
	n, answer := len(o.asked), o.answer
	o.mu.Unlock()
	if answer != nil {
		return answer(w, r, n)
	}
	return html(w, fmt.Sprintf("page %d", n))
}

func (o *origin) count() int {
	o.mu.Lock()
	defer o.mu.Unlock()
	return len(o.asked)
}

func (o *origin) set(answer func(w http.ResponseWriter, r *http.Request, n int) error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.answer = answer
}

func html(w http.ResponseWriter, body string) error {
	w.Header().Set("Content-Type", "text/html; charset=UTF-8")
	_, err := io.WriteString(w, body)
	return err
}

type lab struct {
	*testing.T
	*Cache
	site   Site
	origin *origin
}

func newLab(t *testing.T) *lab {
	return &lab{T: t, Cache: New(8 << 20), site: Site{Host: "shop.test", Account: 100001, Keep: time.Minute}, origin: &origin{}}
}

func ask(path string, header ...string) *http.Request {
	r := httptest.NewRequest(http.MethodGet, "https://shop.test"+path, nil)
	r.RemoteAddr = "198.51.100.7:4711"
	r.Header.Set("User-Agent", "Mozilla/5.0 (X11; Linux x86_64; rv:140.0) Gecko/20100101 Firefox/140.0")
	r.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8")
	r.Header.Set("Accept-Language", "de,en;q=0.5")
	r.Header.Set("Accept-Encoding", "gzip, deflate, br, zstd")
	r.Header.Set("Sec-Fetch-Mode", "navigate")
	for i := 0; i < len(header); i += 2 {
		r.Header.Set(header[i], header[i+1])
	}
	return r
}

// get returns how a request was answered, and the text.
func (l *lab) get(r *http.Request) (how, body string, w *httptest.ResponseRecorder) {
	l.Helper()
	w = httptest.NewRecorder()
	if err := l.Serve(w, r, l.site, l.origin.serve, l.origin.serve); err != nil {
		return w.Header().Get(Header), "error: " + err.Error(), w
	}
	text := w.Body.String()
	if w.Header().Get("Content-Encoding") == "gzip" && r.Method != http.MethodHead {
		z, err := gzip.NewReader(bytes.NewReader(w.Body.Bytes()))
		if err != nil {
			l.Error(err)
			return "", "", w
		}
		b, err := io.ReadAll(z)
		if err != nil {
			l.Error(err)
			return "", "", w
		}
		text = string(b)
	}
	return w.Header().Get(Header), text, w
}

func (l *lab) expect(r *http.Request, how, body string) *httptest.ResponseRecorder {
	l.Helper()
	gotHow, got, w := l.get(r)
	if gotHow != how || got != body {
		l.Errorf("%s %s: %s %q, want %s %q", r.Method, r.URL, gotHow, got, how, body)
	}
	return w
}

// warm has a page kept: the first request shows that it can be, and the second
// has it fetched.
func (l *lab) warm(path string) {
	l.Helper()
	l.get(ask(path))
	l.get(ask(path))
	if how, _, _ := l.get(ask(path)); how != Hit {
		l.Fatalf("%s is not there: %s", path, how)
	}
}

func TestLifeOfAPage(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLab(t)
		// The first visitor gets the site's own answer to their own request.
		l.expect(ask("/a"), Miss, "page 1")
		if r := l.origin.asked[0]; r.Header.Get("Accept-Language") != "de,en;q=0.5" || r.RemoteAddr != "198.51.100.7:4711" {
			t.Errorf("the first request was not passed on: %v", r)
		}
		// The second has the cache fetch it.
		l.expect(ask("/a"), Miss, "page 2")
		time.Sleep(30 * time.Second)
		w := l.expect(ask("/a"), Hit, "page 2")
		if w.Header().Get("Age") != "30" || w.Header().Get("Content-Type") != "text/html; charset=UTF-8" || w.Header().Get("Vary") != "Accept-Encoding" {
			t.Errorf("a hit's header: %v", w.Header())
		}
		// Near its end, somebody still gets it at once, and it is fetched anew.
		time.Sleep(20 * time.Second)
		l.expect(ask("/a"), Hit, "page 2")
		synctest.Wait()
		l.expect(ask("/a"), Hit, "page 3")
		// Nobody asked for a while: it is not shown any more.
		time.Sleep(time.Minute)
		l.expect(ask("/a"), Miss, "page 4")
		if n := l.origin.count(); n != 4 {
			t.Errorf("the site was asked %d times", n)
		}
	})
}

// TestWhatTheSiteIsTold: the request that fills the cache has nothing of the
// visitor's but the address.
func TestWhatTheSiteIsTold(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLab(t)
		l.origin.set(func(w http.ResponseWriter, r *http.Request, _ int) error {
			// A site that writes into its page whatever it is told.
			return html(w, fmt.Sprint(r.Host, r.RemoteAddr, r.URL, r.Header))
		})
		evil := func() *http.Request {
			return ask("/a?x=1&utm_source=evil&fbclid=evil", "X-Forwarded-Host", "evil.test", "X-Forwarded-For", "evil", "Referer", "https://evil.test/",
				"Accept-Language", "evil", "User-Agent", "evil", "Forwarded", "host=evil.test", "Cookie", "_ga=evil", "Via", "evil", "Cf-Connecting-Ip", "evil")
		}
		l.get(evil())
		if how, body, _ := l.get(evil()); how != Miss || strings.Contains(body, "evil") {
			t.Errorf("filled with what a visitor sent: %s %s", how, body)
		}
		r := l.origin.asked[1]
		if r.Host != "shop.test" || r.URL.String() != "/a?x=1" || r.RemoteAddr != "192.0.2.1:0" || r.Method != http.MethodGet || r.TLS == nil {
			t.Errorf("the cache's own request: %s %s %s from %s", r.Method, r.Host, r.URL, r.RemoteAddr)
		}
		for name := range r.Header {
			switch name {
			case "Accept", "Accept-Encoding", "Sec-Ch-Ua-Mobile", "User-Agent":
			default:
				t.Errorf("the cache's own request has a header %s", name)
			}
		}
		// Whoever comes from elsewhere gets the same page.
		if how, body, _ := l.get(ask("/a?utm_campaign=x&x=1&gclid=1")); how != Hit || strings.Contains(body, "evil") {
			t.Errorf("without what tracks: %s %s", how, body)
		}
	})
}

// TestWhoIsAsked: which requests may be answered from the cache.
func TestWhoIsAsked(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLab(t)
		l.warm("/a")
		for name, change := range map[string]func(r *http.Request){
			"plain": func(*http.Request) {},
			"cookies that say nothing": func(r *http.Request) {
				r.Header.Set("Cookie", "_ga=GA1.1.1; _ga_ABC=GS1.1; _pk_id.1.1fff=1; _fbp=fb.1; cmplz_marketing=allow; wordpress_test_cookie=x")
			},
			"a search engine": func(r *http.Request) {
				r.Header = http.Header{"User-Agent": {"Mozilla/5.0 (compatible; Googlebot/2.1)"}, "From": {"googlebot"}, "Accept-Encoding": {"gzip, br"}}
			},
			"reload":               func(r *http.Request) { r.Header.Set("Cache-Control", "no-cache"); r.Header.Set("Pragma", "no-cache") },
			"curl":                 func(r *http.Request) { r.Header = http.Header{"User-Agent": {"curl/8"}, "Accept": {"*/*"}} },
			"a browser's prefetch": func(r *http.Request) { r.Header.Set("Sec-Purpose", "prefetch"); r.Header.Set("Purpose", "prefetch") },
			"kept alive":           func(r *http.Request) { r.Header.Set("Connection", "keep-alive") },
		} {
			r := ask("/a")
			change(r)
			if how, _, _ := l.get(r); how != Hit {
				t.Errorf("%s: %s, want a hit", name, how)
			}
		}
		for name, change := range map[string]func(r *http.Request){
			"signed in to WordPress": func(r *http.Request) { r.Header.Set("Cookie", "_ga=1; wordpress_logged_in_abc=x") },
			"a session":              func(r *http.Request) { r.Header.Set("Cookie", "PHPSESSID=x") },
			"a second cookie line":   func(r *http.Request) { r.Header["Cookie"] = []string{"_ga=1", "cart=1"} },
			"a basket":               func(r *http.Request) { r.Header.Set("Cookie", "woocommerce_items_in_cart=1") },
			"a cookie of any name":   func(r *http.Request) { r.Header.Set("Cookie", "gaestebuch=1") },
			"a password":             func(r *http.Request) { r.Header.Set("Authorization", "Basic x") },
			"a form":                 func(r *http.Request) { r.Method = http.MethodPost },
			"a body":                 func(r *http.Request) { r.ContentLength = 3; r.Body = io.NopCloser(strings.NewReader("a=1")) },
			"a body of no length":    func(r *http.Request) { r.ContentLength = -1; r.TransferEncoding = []string{"chunked"} },
			"a script's request":     func(r *http.Request) { r.Header.Set("X-Requested-With", "XMLHttpRequest") },
			"a part of the page":     func(r *http.Request) { r.Header.Set("Hx-Request", "true") },
			"data":                   func(r *http.Request) { r.Header.Set("Accept", "application/json, text/plain, */*") },
			"a component":            func(r *http.Request) { r.Header.Set("Accept", "text/x-component") },
			"a part of a file":       func(r *http.Request) { r.Header.Set("Range", "bytes=0-9") },
			"another method":         func(r *http.Request) { r.Header.Set("X-Http-Method-Override", "DELETE") },
			"another origin":         func(r *http.Request) { r.Header.Set("Origin", "https://other.test") },
			"a WebSocket":            func(r *http.Request) { r.Header.Set("Connection", "Upgrade"); r.Header.Set("Upgrade", "websocket") },
			"a port in the host":     func(r *http.Request) { r.Host = "shop.test:1234" },
			"capitals in the host":   func(r *http.Request) { r.Host = "SHOP.test" },
			"a long address":         func(r *http.Request) { r.URL.RawQuery = strings.Repeat("x", maxTarget) },
		} {
			r := ask("/a")
			change(r)
			before := l.origin.count()
			if how, _, _ := l.get(r); how != Pass || l.origin.count() != before+1 {
				t.Errorf("%s: %s, the site was asked %d times", name, how, l.origin.count()-before)
			}
			if got := l.origin.asked[len(l.origin.asked)-1]; got != r {
				t.Errorf("%s: the site did not get the visitor's request", name)
			}
		}
		// None of that changed the page.
		l.expect(ask("/a"), Hit, "page 2")
	})
}

// TestWhatIsKept: which answers may be kept, and for how long.
func TestWhatIsKept(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		at := func(d time.Duration) string { return time.Now().Add(d).UTC().Format(http.TimeFormat) }
		for _, tc := range []struct {
			name   string
			status int
			header http.Header
			keep   time.Duration
		}{
			{"a page", 200, http.Header{"Content-Type": {"text/html"}}, time.Minute},
			{"a style sheet", 200, http.Header{"Content-Type": {"text/css; charset=utf-8"}, "Cache-Control": {"max-age=31536000, immutable"}}, time.Minute},
			{"a drawing", 200, http.Header{"Content-Type": {"image/svg+xml"}}, time.Minute},
			{"a feed", 200, http.Header{"Content-Type": {"application/rss+xml; charset=UTF-8"}}, time.Minute},
			{"a page for a shorter time", 200, http.Header{"Content-Type": {"text/html"}, "Cache-Control": {"public, max-age=20"}}, 20 * time.Second},
			{"the time for shared caches goes first", 200, http.Header{"Content-Type": {"text/html"}, "Cache-Control": {"s-maxage=30, max-age=0"}}, 30 * time.Second},
			{"a page until a moment", 200, http.Header{"Content-Type": {"text/html"}, "Expires": {at(25 * time.Second)}}, 25 * time.Second},
			{"which depends on cookies", 200, http.Header{"Content-Type": {"text/html"}, "Vary": {"Accept-Encoding, Cookie"}}, time.Minute},
			{"data with a time", 200, http.Header{"Content-Type": {"application/json"}, "Cache-Control": {"max-age=15"}}, 15 * time.Second},

			{"data", 200, http.Header{"Content-Type": {"application/json"}}, 0},
			{"text", 200, http.Header{"Content-Type": {"text/plain"}}, 0},
			{"a photograph", 200, http.Header{"Content-Type": {"image/jpeg"}}, 0},
			{"events", 200, http.Header{"Content-Type": {"text/event-stream"}, "Cache-Control": {"max-age=60"}}, 0},
			{"nothing said of its kind", 200, http.Header{}, 0},
			{"a cookie", 200, http.Header{"Content-Type": {"text/html"}, "Set-Cookie": {"a=1"}}, 0},
			{"private", 200, http.Header{"Content-Type": {"text/html"}, "Cache-Control": {"Private, max-age=60"}}, 0},
			{"WordPress for somebody signed in", 200, http.Header{"Content-Type": {"text/html"}, "Cache-Control": {"no-cache, must-revalidate, max-age=0, no-store, private"}}, 0},
			{"in a second line", 200, http.Header{"Content-Type": {"text/html"}, "Cache-Control": {"public", "no-store"}}, 0},
			{"no-cache for one header", 200, http.Header{"Content-Type": {"text/html"}, "Cache-Control": {`no-cache="Set-Cookie"`}}, 0},
			{"no time", 200, http.Header{"Content-Type": {"text/html"}, "Cache-Control": {"max-age=0"}}, 0},
			{"a time that is none", 200, http.Header{"Content-Type": {"text/html"}, "Cache-Control": {"max-age=soon"}}, 0},
			{"an old session of PHP's", 200, http.Header{"Content-Type": {"text/html"}, "Expires": {"Thu, 19 Nov 1981 08:52:00 GMT"}}, 0},
			{"a time long over, badly", 200, http.Header{"Content-Type": {"text/html"}, "Expires": {"0"}}, 0},
			{"pragma", 200, http.Header{"Content-Type": {"text/html"}, "Pragma": {"no-cache"}}, 0},
			{"which depends on the language", 200, http.Header{"Content-Type": {"text/html"}, "Vary": {"Accept-Encoding, Accept-Language"}}, 0},
			{"which depends on all", 200, http.Header{"Content-Type": {"text/html"}, "Vary": {"*"}}, 0},
			{"a number used once", 200, http.Header{"Content-Type": {"text/html"}, "Content-Security-Policy": {"script-src 'nonce-abc'"}}, 0},
			{"too large", 200, http.Header{"Content-Type": {"text/html"}, "Content-Length": {strconv.Itoa(maxPage + 1)}}, 0},
			{"not found", 404, http.Header{"Content-Type": {"text/html"}}, 0},
			{"elsewhere", 301, http.Header{"Content-Type": {"text/html"}, "Location": {"/b"}}, 0},
			{"a part", 206, http.Header{"Content-Type": {"text/html"}}, 0},
			{"a mistake", 500, http.Header{"Content-Type": {"text/html"}}, 0},
		} {
			if got := judge(tc.status, tc.header, time.Minute).keep; got != tc.keep {
				t.Errorf("%s: kept for %s, want %s", tc.name, got, tc.keep)
			}
		}
	})
}

// TestNotKept: an address whose answers cannot be kept is asked once for each
// visitor, with their own request, and no more.
func TestNotKept(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLab(t)
		l.origin.set(func(w http.ResponseWriter, _ *http.Request, n int) error {
			w.Header().Set("Set-Cookie", "session="+strconv.Itoa(n))
			return html(w, fmt.Sprintf("page %d", n))
		})
		for n := 1; n <= 5; n++ {
			r := ask("/login?token=once")
			w := l.expect(r, Pass, fmt.Sprintf("page %d", n))
			if w.Header().Get("Set-Cookie") != fmt.Sprintf("session=%d", n) || l.origin.asked[n-1] != r {
				t.Errorf("visitor %d did not get an answer of their own", n)
			}
			time.Sleep(20 * time.Second)
		}
		if s := l.Stats(); s.Pages != 0 || s.Bytes != 0 {
			t.Errorf("kept: %+v", s)
		}
	})
}

// TestAnswersThatChange: the site's answer to the cache itself may be another
// one than that to the first visitor.
func TestAnswersThatChange(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLab(t)
		l.origin.set(func(w http.ResponseWriter, r *http.Request, n int) error {
			if r.RemoteAddr == Nobody+":0" {
				w.Header().Set("Cache-Control", "private")
			}
			return html(w, fmt.Sprintf("page %d", n))
		})
		l.expect(ask("/a"), Miss, "page 1")
		l.expect(ask("/a"), Pass, "page 3") // 2 was the cache's
		l.expect(ask("/a"), Pass, "page 4") // which does not try each time
		time.Sleep(notFor)
		l.expect(ask("/a"), Miss, "page 5")

		// One that grew too large, and one that has gone.
		l.origin.set(nil)
		l.warm("/b")
		l.origin.set(func(w http.ResponseWriter, _ *http.Request, _ int) error {
			return html(w, strings.Repeat("x", maxPage+1))
		})
		time.Sleep(2 * time.Minute)
		if how, body, _ := l.get(ask("/b")); how != Pass || len(body) != maxPage+1 {
			t.Errorf("too large: %s, %d bytes", how, len(body))
		}
		l.origin.set(nil)
		l.warm("/c")
		l.origin.set(func(w http.ResponseWriter, _ *http.Request, _ int) error {
			w.WriteHeader(http.StatusNotFound)
			return nil
		})
		time.Sleep(2 * time.Minute)
		if _, _, w := l.get(ask("/c")); w.Code != http.StatusNotFound || l.Stats().Pages != 0 {
			t.Errorf("a page that is gone: %d, %+v", w.Code, l.Stats())
		}
	})
}

// TestAtTheSameMoment: of many who ask at once, one asks the site.
func TestAtTheSameMoment(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLab(t)
		l.origin.set(func(w http.ResponseWriter, _ *http.Request, n int) error {
			time.Sleep(300 * time.Millisecond)
			return html(w, fmt.Sprintf("page %d", n))
		})
		crowd := func(path string, want int) {
			t.Helper()
			before := l.origin.count()
			var wg sync.WaitGroup
			for range 100 {
				wg.Go(func() {
					if _, body, w := l.get(ask(path)); w.Code != http.StatusOK || !strings.HasPrefix(body, "page ") {
						t.Errorf("one of many: %d %q", w.Code, body)
					}
				})
			}
			wg.Wait()
			if n := l.origin.count() - before; n != want {
				t.Errorf("%s: a hundred visitors asked the site %d times, want %d", path, n, want)
			}
		}
		begun := time.Now()
		crowd("/a", 2) // the first of them, and the cache
		if d := time.Since(begun); d != 600*time.Millisecond {
			t.Errorf("they waited %s", d)
		}
		crowd("/a", 0)
		time.Sleep(2 * time.Minute)
		crowd("/a", 1)

		// Where nothing can be kept, they do not wait for each other but once.
		l.origin.set(func(w http.ResponseWriter, _ *http.Request, n int) error {
			time.Sleep(300 * time.Millisecond)
			w.Header().Set("Cache-Control", "no-store")
			return html(w, fmt.Sprintf("page %d", n))
		})
		begun = time.Now()
		crowd("/mine", 100)
		crowd("/mine", 100)
		if d := time.Since(begun); d != 900*time.Millisecond {
			t.Errorf("they waited %s", d)
		}

		// A first answer that does not come holds nobody up for long.
		l.origin.set(func(w http.ResponseWriter, r *http.Request, _ int) error {
			if r.Header.Get("Save-Data") != "" {
				time.Sleep(time.Hour)
			}
			return html(w, "page")
		})
		go l.get(ask("/slow", "Save-Data", "on"))
		synctest.Wait()
		begun = time.Now()
		if how, _, _ := l.get(ask("/slow")); how != Miss || time.Since(begun) != guess {
			t.Errorf("behind a slow one: %s after %s", how, time.Since(begun))
		}
		time.Sleep(time.Hour) // until that one is over
	})
}

// TestSiteThatFails: visitors get the last page that worked, for an hour.
func TestSiteThatFails(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLab(t)
		l.warm("/a")
		broken := func(w http.ResponseWriter, _ *http.Request, _ int) error {
			w.Header().Set("Set-Cookie", "for=one")
			w.WriteHeader(http.StatusInternalServerError)
			return html(w, "a mistake")
		}
		for name, fails := range map[string]func(w http.ResponseWriter, r *http.Request, n int) error{
			"a mistake":      broken,
			"nobody answers": func(http.ResponseWriter, *http.Request, int) error { return errors.New("connection refused") },
			"it ends early": func(w http.ResponseWriter, _ *http.Request, _ int) error {
				_ = html(w, "half a pa")
				panic(http.ErrAbortHandler)
			},
			"the edge's fault": func(http.ResponseWriter, *http.Request, int) error { panic("oh") },
		} {
			l.origin.set(nil)
			l.Empty("shop.test")
			l.warm("/a")
			_, page, _ := l.get(ask("/a"))
			l.origin.set(fails)
			time.Sleep(2 * time.Minute)
			before := l.origin.count()
			w := l.expect(ask("/a"), Stale, page)
			if w.Code != http.StatusOK || w.Header().Get("Age") != "120" {
				t.Errorf("%s: %d, age %s", name, w.Code, w.Header().Get("Age"))
			}
			// The site is left alone for a while.
			for range 5 {
				l.expect(ask("/a"), Stale, page)
			}
			synctest.Wait()
			if n := l.origin.count() - before; n != 1 {
				t.Errorf("%s: the site was asked %d times", name, n)
			}
			// Somebody who is signed in sees how it is.
			if how, _, _ := l.get2(ask("/a", "Cookie", "session=1")); how != Pass && how != "" {
				t.Errorf("%s: signed in: %s", name, how)
			}
			// It works again: whoever asks next still gets the old page, and has a
			// new one fetched.
			l.origin.set(nil)
			time.Sleep(retry + time.Second)
			l.expect(ask("/a"), Stale, page)
			synctest.Wait()
			if how, body, _ := l.get(ask("/a")); how != Hit || body == page {
				t.Errorf("%s: after it: %s %q", name, how, body)
			}
		}

		// Not for more than an hour.
		l.origin.set(broken)
		time.Sleep(time.Hour + 2*time.Minute)
		_, body, w := l.get(ask("/a"))
		if body != "a mistake" || w.Code != http.StatusInternalServerError {
			t.Errorf("an hour later: %d %q", w.Code, body)
		}

		// A site may forbid it. Then all who wait see the mistake, without what
		// was for one of them.
		l.origin.set(func(w http.ResponseWriter, _ *http.Request, _ int) error {
			w.Header().Set("Cache-Control", "max-age=60, must-revalidate")
			return html(w, "a price")
		})
		l.warm("/price")
		l.origin.set(broken)
		time.Sleep(2 * time.Minute)
		if _, body, w := l.get(ask("/price")); w.Code != http.StatusInternalServerError || w.Header().Get("Set-Cookie") != "" {
			t.Errorf("must-revalidate: %d %q %v", w.Code, body, w.Header())
		}

		// One that does not answer at all.
		l.origin.set(nil)
		l.warm("/hangs")
		l.origin.set(func(w http.ResponseWriter, _ *http.Request, _ int) error {
			time.Sleep(40 * time.Second)
			return html(w, "late")
		})
		time.Sleep(2 * time.Minute)
		begun := time.Now()
		if how, _, _ := l.get(ask("/hangs")); how != Stale || time.Since(begun) != patience {
			t.Errorf("a site that hangs: %s after %s", how, time.Since(begun))
		}
		time.Sleep(31 * time.Second)
		l.expect(ask("/hangs"), Hit, "late")
		time.Sleep(time.Minute)
	})
}

// get2 is get for a site that may panic, as Caddy's server deals with that.
func (l *lab) get2(r *http.Request) (how, body string, w *httptest.ResponseRecorder) {
	defer func() { _ = recover() }()
	return l.get(r)
}

func TestVisitorLeaves(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLab(t)
		l.get(ask("/a"))
		l.origin.set(func(w http.ResponseWriter, r *http.Request, n int) error {
			select {
			case <-time.After(3 * time.Second):
			case <-r.Context().Done():
				return r.Context().Err()
			}
			return html(w, fmt.Sprintf("page %d", n))
		})
		ctx, cancel := context.WithCancel(t.Context())
		go l.get(ask("/a").WithContext(ctx))
		synctest.Wait()
		done := make(chan struct{})
		go func() {
			defer close(done)
			l.expect(ask("/a"), Miss, "page 2")
		}()
		synctest.Wait()
		cancel() // the one for whom it is fetched
		<-done
	})
}

func TestEmpty(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLab(t)
		for _, p := range []string{"/", "/news/", "/news/one/", "/news/one/comment-page-2/", "/newsletter/"} {
			l.warm(p)
		}
		if n := l.Stats().Pages; n != 5 {
			t.Fatalf("%d pages", n)
		}
		l.Empty("other.test")
		l.Empty("shop.test", "/news/one/", "/")
		for path, want := range map[string]string{"/news/": Hit, "/newsletter/": Hit, "/": Miss, "/news/one/": Miss, "/news/one/comment-page-2/": Miss} {
			if how, _, _ := l.get(ask(path)); how != want {
				t.Errorf("%s: %s, want %s", path, how, want)
			}
		}
		l.warm("/gr%C3%BC%C3%9Fe/")
		l.Empty("shop.test", "/gr%c3%bc%c3%9fe/") // as WordPress writes it
		if how, _, _ := l.get(ask("/gr%C3%BC%C3%9Fe/")); how != Miss {
			t.Errorf("an address in other letters: %s", how)
		}
		l.Empty("shop.test")
		if s := l.Stats(); s.Pages != 0 || s.Bytes != 0 || len(l.accounts) != 0 {
			t.Errorf("empty: %+v, %d accounts", s, len(l.accounts))
		}

		// What the site was asked for before it changed is not kept, and who asks
		// after that does not get it.
		l.origin.set(func(w http.ResponseWriter, _ *http.Request, n int) error {
			time.Sleep(time.Second)
			return html(w, fmt.Sprintf("page %d", n))
		})
		n := l.origin.count()
		old := make(chan string, 1)
		go func() {
			_, body, _ := l.get(ask("/news/"))
			old <- body
		}()
		synctest.Wait()
		l.Empty("shop.test")
		l.expect(ask("/news/"), Miss, fmt.Sprintf("page %d", n+2))
		if got := <-old; got != fmt.Sprintf("page %d", n+1) {
			t.Errorf("who asked before: %q", got)
		}
		l.expect(ask("/news/"), Hit, fmt.Sprintf("page %d", n+2))

		// Nor does somebody who waits for a site that hangs, or fails, get an old
		// page that was emptied meanwhile.
		for name, took := range map[string]time.Duration{"hangs": time.Minute, "fails": time.Second} {
			l.origin.set(nil)
			l.warm("/gone")
			time.Sleep(2 * time.Minute)
			l.origin.set(func(w http.ResponseWriter, r *http.Request, _ int) error {
				if r.RemoteAddr != Nobody+":0" {
					return html(w, "their own")
				}
				time.Sleep(took)
				return errors.New("no answer")
			})
			go func() {
				how, body, _ := l.get(ask("/gone"))
				old <- how + " " + body
			}()
			synctest.Wait()
			l.Empty("shop.test")
			if got := <-old; strings.HasPrefix(got, Stale) {
				t.Errorf("the site %s: %q", name, got)
			}
			time.Sleep(time.Minute)
		}
	})
}

func TestPhones(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLab(t)
		l.origin.set(func(w http.ResponseWriter, r *http.Request, _ int) error {
			if phone(r.Header) {
				return html(w, "small")
			}
			return html(w, "large")
		})
		iPhone := []string{"User-Agent", "Mozilla/5.0 (iPhone; CPU iPhone OS 19_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/19.0 Mobile/15E148 Safari/604.1"}
		android := []string{"User-Agent", "Mozilla/5.0 (Linux; Android 10; K) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/140.0.0.0 Mobile Safari/537.36", "Sec-Ch-Ua-Mobile", "?1"}
		tablet := []string{"User-Agent", "Mozilla/5.0 (Linux; Android 10; K) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/140.0.0.0 Safari/537.36", "Sec-Ch-Ua-Mobile", "?0"}
		l.warm("/")
		l.get(ask("/", iPhone...))
		l.expect(ask("/", iPhone...), Miss, "small")
		l.expect(ask("/", android...), Hit, "small")
		l.expect(ask("/", tablet...), Hit, "large")
		l.expect(ask("/"), Hit, "large")
	})
}

// TestHowItIsSent: compressed or not, and only if the browser does not have it.
func TestHowItIsSent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLab(t)
		body := strings.Repeat("All work and no play. ", 500)
		l.origin.set(func(w http.ResponseWriter, _ *http.Request, _ int) error {
			w.Header().Set("ETag", `"of the site"`)
			w.Header().Set("Link", `</a>; rel="canonical"`)
			w.Header().Set("Accept-Ranges", "bytes")
			return html(w, body)
		})
		l.warm("/a")
		w := l.expect(ask("/a"), Hit, body)
		tag := w.Header().Get("ETag")
		if w.Header().Get("Content-Encoding") != "gzip" || w.Header().Get("Content-Length") != strconv.Itoa(w.Body.Len()) || w.Body.Len() > len(body)/10 ||
			w.Header().Get("Link") == "" || w.Header().Get("Accept-Ranges") != "" || !strings.HasPrefix(tag, `W/"`) {
			t.Errorf("compressed: %d bytes, %v", w.Body.Len(), w.Header())
		}
		for accept, zipped := range map[string]bool{
			"": false, "identity": false, "br": false, "gzip;q=0": false, "*;q=0": false, "GZIP": true, "br, gzip; q=0.5": true, "*": true, "gzip;q=0, *": false,
		} {
			w := l.expect(ask("/a", "Accept-Encoding", accept), Hit, body)
			if (w.Header().Get("Content-Encoding") == "gzip") != zipped || w.Header().Get("Content-Length") != strconv.Itoa(w.Body.Len()) {
				t.Errorf("for %q: %v", accept, w.Header())
			}
		}
		r := ask("/a")
		r.Method = http.MethodHead
		if how, text, w := l.get(r); how != Hit || text != "" || w.Header().Get("Content-Length") == "" {
			t.Errorf("HEAD: %s %q %v", how, text, w.Header())
		}
		for match, status := range map[string]int{tag: 304, strings.TrimPrefix(tag, "W/"): 304, `"x", ` + tag: 304, "*": 304, `"x"`: 200} {
			if how, _, w := l.get(ask("/a", "If-None-Match", match)); how != Hit || w.Code != status {
				t.Errorf("If-None-Match %s: %s %d", match, how, w.Code)
			}
		}
		// Of a page that is not there, HEAD asks the site.
		r = ask("/b")
		r.Method = http.MethodHead
		if how, _, _ := l.get(r); how != Pass {
			t.Errorf("HEAD of a page that is not there: %s", how)
		}
	})
}

// TestRoom: the cache keeps to its size, and one account to its share.
func TestRoom(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLab(t)
		l.Cache = New(1 << 20)
		// Text that does not get smaller.
		l.origin.set(func(w http.ResponseWriter, r *http.Request, n int) error {
			return html(w, noise(r.URL.Path, 30<<10))
		})
		l.warm("/first")
		for i := range 50 {
			l.warm("/" + strconv.Itoa(i))
			l.expect(ask("/first"), Hit, noise("/first", 30<<10)) // in use, so it stays
		}
		s := l.Stats()
		if s.Bytes > 1<<18 || s.Bytes < 1<<17 {
			t.Errorf("one account has %d of %d bytes", s.Bytes, s.Limit)
		}
		// Others have their own shares, and all together the whole.
		for a := range uint32(6) {
			l.site = Site{Host: fmt.Sprintf("s%d.test", a), Account: a, Keep: time.Minute}
			for i := range 20 {
				r := ask("/" + strconv.Itoa(i))
				r.Host = l.site.Host
				l.get(r)
				l.get(r.Clone(t.Context()))
			}
		}
		s = l.Stats()
		if s.Bytes > s.Limit || s.Bytes < s.Limit*3/4 {
			t.Errorf("all have %d of %d bytes", s.Bytes, s.Limit)
		}
		sum := int64(0)
		for _, pages := range l.pages {
			for _, e := range pages {
				sum += e.cost()
			}
		}
		if sum != s.Bytes || l.used.Len() != s.Pages {
			t.Errorf("counted %d bytes, there are %d", s.Bytes, sum)
		}
		for h := range l.pages {
			l.Empty(h)
		}
		if s := l.Stats(); s.Bytes != 0 || s.Pages != 0 || len(l.accounts) != 0 {
			t.Errorf("emptied: %+v", s)
		}
	})
}

func noise(seed string, n int) string {
	b := make([]byte, n)
	x := uint32(2166136261)
	for _, c := range []byte(seed) {
		x = (x ^ uint32(c)) * 16777619
	}
	for i := range b {
		x ^= x << 13
		x ^= x >> 17
		x ^= x << 5
		b[i] = byte(x)
	}
	return string(b)
}

// TestManyAddresses: whoever asks for ever new addresses does not have the site
// asked more often than without a cache, nor fill the memory.
func TestManyAddresses(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLab(t)
		for i := range maxVerdicts + 1000 {
			l.get(ask("/?x=" + strconv.Itoa(i)))
		}
		if n := l.origin.count(); n != maxVerdicts+1000 {
			t.Errorf("the site was asked %d times", n)
		}
		if len(l.verdicts) > maxVerdicts || l.Stats().Pages != 0 || len(l.looks) != 0 {
			t.Errorf("%d are remembered, %+v", len(l.verdicts), l.Stats())
		}

		// One account cannot take all the cache's own requests.
		for i := range 20 {
			l.get(ask("/slow/" + strconv.Itoa(i)))
		}
		before := l.origin.count()
		l.origin.set(func(w http.ResponseWriter, _ *http.Request, _ int) error {
			time.Sleep(time.Second)
			return html(w, "slow")
		})
		var wg sync.WaitGroup
		for i := range 20 {
			wg.Go(func() { l.get(ask("/slow/" + strconv.Itoa(i))) })
		}
		synctest.Wait()
		l.mu.Lock()
		if n := len(l.fetches); n != maxShare {
			t.Errorf("%d requests of the cache's own at once", n)
		}
		l.mu.Unlock()
		wg.Wait()
		if n := l.origin.count() - before; n != 20 {
			t.Errorf("the site was asked %d times", n)
		}
	})
}
