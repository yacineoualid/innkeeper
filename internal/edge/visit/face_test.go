// SPDX-License-Identifier: AGPL-3.0-only

package visit

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
)

const words = `<p>We grow tulips in the open field, and send them to you in the morning after they were cut.</p>`

func own(host string) bool { return host == "example.com" || host == "www.example.com" }

func TestRead(t *testing.T) {
	for _, c := range []struct {
		what, page string
		says       bool
		want       Face
	}{
		{"a plain page", `<html><head><title>Tulips</title></head><body>` + words, true, Face{}},
		{
			"what it names", `<head><meta property="og:image" content="/tulips.jpg?a=1&amp;b=2#x"><meta name="theme-color" content="#ABC"><link rel="icon" href="/favicon.ico"><link rel="apple-touch-icon" href="touch.png"></head><body>` + words, true,
			Face{Image: "https://example.com/tulips.jpg?a=1&b=2", Icon: "https://example.com/shop/touch.png", Color: "#aabbcc"},
		},
		{"icons by their size", `<link rel="shortcut icon" sizes="16x16 32x32" href="a.png"><link rel="icon" sizes="512x512" href="b.png"><link rel="icon" sizes="any" href="c.svg">`, false, Face{Icon: "https://example.com/shop/b.png"}},
		{"pictures elsewhere", `<meta property="og:image" content="https://cdn.test/a.jpg"><meta name="twitter:image" content="http://WWW.example.com/b.jpg"><link rel="icon" href="//evil.test/i.png">`, false, Face{Image: "https://www.example.com/b.jpg"}},
		{"addresses that are none", `<meta property="og:image" content="javascript:alert(1)"><link rel="icon" href="data:image/png;base64,AAAA"><meta property="twitter:image" content="https://user@example.com/x"><meta name="twitter:image" content="https://example.com:8443/x">`, false, Face{}},
		{"with a base", `<base href="https://www.example.com/deep/"><link rel="icon" href="i.png">`, false, Face{Icon: "https://www.example.com/deep/i.png"}},
		{"the colour for the dark", `<meta name="theme-color" media="(prefers-color-scheme: dark)" content="#000000"><meta name="theme-color" content="#ffffff">`, false, Face{Color: "#ffffff"}},
		{"no colour", `<meta name="theme-color" content="red;background:url(x)">`, false, Face{}},
		{"only with scripts", `<body><div id="root"></div><noscript>` + words + words + `</noscript><script>` + strings.Repeat("words that nobody sees ", 50) + `</script>`, false, Face{}},
		{"pictures and few words", `<body><img src=a><img src=b><h1>Tulips</h1>`, true, Face{}},
		{"never closed", `<body><script>` + words + `<style>` + words, false, Face{}},
		{"words outside of the body", words, false, Face{}},
	} {
		var f Face
		at, _ := url.Parse("https://example.com/shop/")
		if says := f.read(strings.NewReader(c.page), at, own); says != c.says || f != c.want {
			t.Errorf("%s: %t, %+v", c.what, says, f)
		}
	}
}

func TestMayBeFramed(t *testing.T) {
	for _, c := range []struct {
		header http.Header
		want   bool
	}{
		{http.Header{}, true},
		{http.Header{"X-Frame-Options": {"SAMEORIGIN"}}, false},
		{http.Header{"X-Frame-Options": {"deny"}}, false},
		{http.Header{"Content-Security-Policy": {"default-src 'self'; img-src *"}}, true},
		{http.Header{"Content-Security-Policy": {"default-src 'self'; Frame-Ancestors 'self'"}}, false},
		{http.Header{"Content-Security-Policy": {"frame-ancestors 'none'"}}, false},
		{http.Header{"Content-Security-Policy": {"frame-ancestors https://partner.test"}}, false},
		{http.Header{"Content-Security-Policy": {"frame-ancestors *"}, "X-Frame-Options": {"SAMEORIGIN"}}, true},
		{http.Header{"Content-Security-Policy": {"frame-ancestors *, frame-ancestors 'self'"}}, false},
		{http.Header{"Content-Security-Policy": {"frame-ancestors *", "frame-ancestors 'self'"}}, false},
	} {
		if got := mayBeFramed(c.header); got != c.want {
			t.Errorf("%v: %t", c.header, got)
		}
	}
}

func TestLook(t *testing.T) {
	var answer func(w http.ResponseWriter, r *http.Request)
	var asked []string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.Host+r.URL.Path)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		answer(w, r)
	}))
	defer srv.Close()
	address := srv.Listener.Addr().String()
	look := func() *Face {
		t.Helper()
		asked = nil
		f, err := Look(t.Context(), address, "example.com", own)
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	page := func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("<body>" + words)) }

	answer = page
	if f := look(); *f != (Face{Page: "https://example.com/", Framed: true}) {
		t.Errorf("a page: %+v", f)
	}
	answer = func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Frame-Options", "SAMEORIGIN")
		page(w, r)
	}
	if f := look(); f.Framed || f.Page == "" {
		t.Errorf("one that does not let itself be framed: %+v", f)
	}
	// It leads to its language, and that is where the page is.
	answer = func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" {
			http.Redirect(w, r, "/de/", http.StatusFound)
			return
		}
		page(w, r)
	}
	if f := look(); f.Page != "https://example.com/de/" || !f.Framed {
		t.Errorf("one that leads on: %+v", f)
	}
	for what, to := range map[string]string{"elsewhere": "https://evil.test/", "to another port": "https://example.com:8443/", "without encryption": "http://example.com/", "in circles": "/"} {
		answer = func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, to, http.StatusFound) }
		if f := look(); *f != (Face{}) || len(asked) > maxHops+2 {
			t.Errorf("one that leads %s: %+v, asked %v", what, f, asked)
		}
	}
	for what, a := range map[string]func(http.ResponseWriter, *http.Request){
		"an error":      func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusInternalServerError) },
		"for a sign-in": func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusUnauthorized) },
		"no page": func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte("{}"))
		},
	} {
		answer = a
		if f := look(); *f != (Face{}) {
			t.Errorf("%s: %+v", what, f)
		}
	}
	// It never ends, and is read up to where it is enough.
	// The server may still write while we look at what it sent.
	var sent atomic.Int64
	answer = func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`<body>` + words + `<a href="`))
		for range 40000 {
			n, err := w.Write([]byte(strings.Repeat("x", 1024)))
			if sent.Add(int64(n)); err != nil {
				return
			}
		}
	}
	if f := look(); !f.Framed || sent.Load() > 20<<20 {
		t.Errorf("an endless page: %+v, %d bytes", f, sent.Load())
	}
	if _, err := Look(t.Context(), address, "other.test", func(string) bool { return true }); err == nil {
		t.Error("a certificate for another name was taken")
	}
}
