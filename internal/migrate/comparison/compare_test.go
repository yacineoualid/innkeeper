// SPDX-License-Identifier: AGPL-3.0-only

package comparison

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// made is a server with sites for a test.
type made struct {
	https, http *httptest.Server
	mu          sync.Mutex
	asked       []string
}

func certificate(t *testing.T, names ...string) tls.Certificate {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	c := &x509.Certificate{SerialNumber: big.NewInt(1), DNSNames: names, NotBefore: time.Now().Add(-48 * time.Hour), NotAfter: time.Now().Add(-time.Hour)}
	b, err := x509.CreateCertificate(rand.Reader, c, c, k.Public(), k)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{b}, PrivateKey: k}
}

// serve starts a server that has the pages under their host and path. Its certificate, which
// ran out, has the names.
func serve(t *testing.T, names []string, pages map[string]http.HandlerFunc) *made {
	t.Helper()
	m := &made{}
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		m.mu.Lock()
		m.asked = append(m.asked, r.Host+r.URL.String())
		m.mu.Unlock()
		if p := pages[r.Host+r.URL.String()]; p != nil {
			p(w, r)
			return
		}
		http.NotFound(w, r)
	})
	m.http = httptest.NewServer(h)
	m.https = httptest.NewUnstartedServer(h)
	m.https.TLS = &tls.Config{Certificates: []tls.Certificate{certificate(t, names...)}, MinVersion: tls.VersionTLS12}
	m.https.StartTLS()
	t.Cleanup(m.http.Close)
	t.Cleanup(m.https.Close)
	return m
}

func (m *made) server() Server {
	return Server{HTTPS: m.https.Listener.Addr().String(), HTTP: m.http.Listener.Addr().String()}
}

func page200(body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte("<!doctype html><html><head><title>Anna's shop</title></head><body>" + body + "</body></html>"))
	}
}

func file(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("x")) }

const text = `<nav><a href="/about">About</a> <a href="/shop.php?id=3">Shop</a></nav><p>We sell all sorts of tea from many countries, and the pots and cups that go with it.</p>`

func TestCompare(t *testing.T) {
	t.Parallel()
	const host = "shop.example"
	broken := func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusInternalServerError) }
	for _, c := range []struct {
		name     string
		old, now map[string]http.HandlerFunc
		word     Word
		what     []Difference
		check    func(t *testing.T, s Site)
	}{
		{
			name: "the same", old: map[string]http.HandlerFunc{"/": page200(text + "<p>Seen 41 times</p>")}, now: map[string]http.HandlerFunc{"/": page200(text + "<p>Seen 42 times</p>")},
			word: Same,
		},
		{
			name: "a news item", old: map[string]http.HandlerFunc{"/": page200(text)}, now: map[string]http.HandlerFunc{"/": page200(text + "<p>New: green tea from the hills</p>")},
			word: Different, what: []Difference{OtherText}, check: func(t *testing.T, s Site) {
				t.Helper()
				if o := s.Pages[0].New.Only; len(o) != 1 || o[0] != "New: green tea from the hills" {
					t.Errorf("only here: %q", o)
				}
			},
		},
		{
			name: "no answer here", old: map[string]http.HandlerFunc{"/": page200(text)}, now: map[string]http.HandlerFunc{"/": broken},
			word: Worse, what: []Difference{NoAnswer},
		},
		{
			name: "a warning of PHP", old: map[string]http.HandlerFunc{"/": page200(text)},
			now:  map[string]http.HandlerFunc{"/": page200("<br />\n<b>Warning</b>:  Undefined variable $x in <b>/home/anna/public_html/index.php</b> on line <b>3</b><br />" + text)},
			word: Worse, what: []Difference{PHPMessage, OtherText}, check: func(t *testing.T, s Site) {
				t.Helper()
				if p := s.Pages[0].New.PHP; len(p) != 1 || p[0] != "Warning: Undefined variable $x in /home/anna/public_html/index.php on line 3" {
					t.Errorf("PHP: %q", p)
				}
			},
		},
		{
			name: "a warning that both have", old: map[string]http.HandlerFunc{"/": page200("<b>Warning</b>: old thing in <b>/home2/anna/a.php</b> on line <b>3</b><br>" + text)},
			now:  map[string]http.HandlerFunc{"/": page200("<b>Warning</b>: old thing in <b>/home/anna/a.php</b> on line <b>3</b><br>" + text)},
			word: Different, what: []Difference{OtherText},
		},
		{
			name: "a picture that is missing",
			old:  map[string]http.HandlerFunc{"/": page200(text + `<img src="/a.png"><img src="b.png"><img src="https://other.example/c.png"><link rel="stylesheet" href="//shop.example/s.css?v=2">`), "/a.png": file, "/s.css?v=2": file},
			now:  map[string]http.HandlerFunc{"/": page200(text), "/s.css?v=2": file},
			word: Worse, what: []Difference{PartsMissing}, check: func(t *testing.T, s Site) {
				t.Helper()
				if m := s.Pages[0].Missing; !slices.Equal(m, []string{"/a.png"}) {
					t.Errorf("missing: %q", m)
				}
			},
		},
		{
			name: "hardly any text", old: map[string]http.HandlerFunc{"/": page200(text)}, now: map[string]http.HandlerFunc{"/": page200("<p>Index of /</p>")},
			word: Worse, what: []Difference{LessText},
		},
		{
			name: "sent elsewhere", old: map[string]http.HandlerFunc{"/": page200(text)},
			now:  map[string]http.HandlerFunc{"/": func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/setup", http.StatusFound) }, "/setup": page200(text)},
			word: Different, what: []Difference{Elsewhere}, check: func(t *testing.T, s Site) {
				t.Helper()
				if to := s.Pages[0].New.To; to != "shop.example/setup" {
					t.Errorf("to %q", to)
				}
			},
		},
		{
			name: "both closed", old: map[string]http.HandlerFunc{}, now: map[string]http.HandlerFunc{}, word: Same,
		},
		{
			name: "it works here alone", old: map[string]http.HandlerFunc{"/": broken}, now: map[string]http.HandlerFunc{"/": page200(text)}, word: Different, what: []Difference{BetterHere},
		},
		{
			name: "it works nowhere", old: map[string]http.HandlerFunc{"/": broken}, now: map[string]http.HandlerFunc{}, word: Unknown,
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			on := func(p map[string]http.HandlerFunc) map[string]http.HandlerFunc {
				out := map[string]http.HandlerFunc{}
				for at, h := range p {
					out[host+at] = h
				}
				return out
			}
			old, now := serve(t, []string{host}, on(c.old)), serve(t, []string{host}, on(c.now))
			s := Compare(t.Context(), old.server(), now.server(), host, nil)
			if s.Word != c.word || len(s.Pages) == 0 || !slices.Equal(s.Pages[0].What, c.what) {
				t.Fatalf("%s, %+v", s.Word, s.Pages)
			}
			if c.check != nil {
				c.check(t, s)
			}
		})
	}
}

func TestComparePages(t *testing.T) {
	t.Parallel()
	links := `<a href="/about">a</a><a href="/logout">x</a><a href="/shop.php?id=3">b</a><a href="/shop.php?add-to-cart=3">x</a><a href="/list.pdf">x</a><a href="https://other.example/">x</a>` +
		`<a href="mailto:a@shop.example">x</a><a href="https://www.shop.example/address#top">c</a><a href="/deleteuser.php?id=1">x</a><a href="/broken">d</a><a href="http://shop.example:8080/">x</a>`
	pages := map[string]http.HandlerFunc{"shop.example/": page200(text + links), "shop.example/about": page200("<p>About us"), "shop.example/shop.php?id=3": page200("<p>Tea"), "shop.example/address": page200("<p>Here"), "shop.example/broken": page200("<p>fine")}
	old := serve(t, []string{"shop.example"}, pages)
	pages = map[string]http.HandlerFunc{"shop.example/": page200(text + links), "shop.example/about": page200("<p>About us"), "shop.example/shop.php?id=3": page200("<p>Tea"), "shop.example/address": page200("<p>Here")}
	now := serve(t, []string{"shop.example"}, pages)
	s := Compare(t.Context(), old.server(), now.server(), "shop.example", nil)
	var got []string
	for _, p := range s.Pages {
		got = append(got, p.Path+" "+string(p.Word))
	}
	if want := "/ same,/about same,/shop.php?id=3 same,/address same,/broken worse"; strings.Join(got, ",") != want || s.Word != Worse {
		t.Errorf("%s: %s", s.Word, strings.Join(got, ","))
	}
}

// One that has no certificate for the name is asked without. This one shows another site to
// whoever comes with HTTPS.
func TestOldWithoutCertificate(t *testing.T) {
	t.Parallel()
	pages := map[string]http.HandlerFunc{"shop.example/": page200(text)}
	old, now := serve(t, []string{"another.example"}, pages), serve(t, []string{"shop.example"}, pages)
	if s := Compare(t.Context(), old.server(), now.server(), "shop.example", nil); s.Word != Same || s.Pages[0].Old.Status != 200 {
		t.Errorf("%s: %+v", s.Word, s.Pages)
	}
	// Here, it is greeted by a name that has one.
	here := serve(t, []string{"panel.example"}, pages)
	n := here.server()
	n.HTTP, n.Name = "", func(string) string { return "panel.example" }
	if s := Compare(t.Context(), now.server(), n, "shop.example", nil); s.Word != Same || s.Pages[0].New.Status != 200 {
		t.Errorf("%s: %+v", s.Word, s.Pages)
	}
}

func TestNobodyThere(t *testing.T) {
	t.Parallel()
	l, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	away := l.Addr().String()
	_ = l.Close()
	now := serve(t, []string{"shop.example"}, map[string]http.HandlerFunc{"shop.example/": page200(text)})
	s := Compare(t.Context(), Server{HTTPS: away, HTTP: away}, now.server(), "shop.example", nil)
	if s.Word != Different || s.Pages[0].Old.Problem != "nobody answers there" {
		t.Errorf("%s: %+v", s.Word, s.Pages)
	}
	s = Compare(t.Context(), now.server(), Server{HTTPS: away}, "shop.example", nil)
	if s.Word != Worse || s.Pages[0].New.Problem != "nobody answers there" {
		t.Errorf("%s: %+v", s.Word, s.Pages)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if s = Compare(ctx, now.server(), now.server(), "shop.example", nil); s.Word != Unknown {
		t.Errorf("%s: %+v", s.Word, s.Pages)
	}
}

// Whatever a page says, only the two servers are asked, and what comes back has an end.
func TestHostilePage(t *testing.T) {
	t.Parallel()
	var body strings.Builder
	body.WriteString(`<a href="http://169.254.169.254/latest">x</a><img src="http://127.0.0.1:1/x"><a href="//[::1]/">x</a><a href="javascript:alert(1)">x</a>`)
	for range 20000 {
		body.WriteString("<div><p>long \x00\u202e line</p>")
	}
	body.WriteString("<title>" + strings.Repeat("<", 100000))
	pages := map[string]http.HandlerFunc{
		"shop.example/":  page200(body.String() + `<a href="/round">r</a><a href="/away">r</a>`),
		"shop.example/x": page200("x"),
		"shop.example/round": func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "/round", http.StatusFound)
		},
	}
	old := serve(t, []string{"shop.example"}, pages)
	began := time.Now()
	s := Compare(t.Context(), old.server(), old.server(), "shop.example", nil)
	if took := time.Since(began); took > 20*time.Second {
		t.Errorf("it took %s", took)
	}
	old.mu.Lock()
	defer old.mu.Unlock()
	for _, a := range old.asked {
		if !strings.HasPrefix(a, "shop.example/") {
			t.Errorf("asked for %s", a)
		}
	}
	for _, p := range s.Pages {
		if len(p.Old.Only) > maxOnly || len(p.Old.Title) > 4*maxTitle || strings.ContainsAny(strings.Join(p.Old.Only, "")+p.Old.Title, "\x00\u202e") {
			t.Errorf("%+v", p.Old)
		}
	}
}

func TestHarmless(t *testing.T) {
	t.Parallel()
	for at, want := range map[string]bool{
		"/": true, "/about-us/": true, "/address.html": true, "/?p=12": true, "/index.php?option=com_content&view=article&id=3": true, "/border": true,
		"/wp-login.php": false, "/logout": false, "/?add-to-cart=3": false, "/cart/": false, "/a.zip": false, "/x?token=1": false, "/buy": false, "/user/delete/3": false, "/unsubscribe?id=3": false,
	} {
		if got := harmless(at); got != want {
			t.Errorf("%s: %t", at, got)
		}
	}
}

func FuzzRead(f *testing.F) {
	f.Add([]byte("<title>a</title><p>b<script>c</script>d<img src=x>"), "text/html")
	f.Add([]byte("<svg><svg></svg><a href=//x>"), "text/html; charset=iso-8859-1")
	f.Fuzz(func(t *testing.T, b []byte, kind string) {
		p := &page{}
		if err := p.read(strings.NewReader(string(b)), kind); err != nil {
			t.Fatal(err)
		}
		if len(p.Lines) > maxLines || len(p.links) > maxFound {
			t.Error("too much")
		}
	})
}
