// SPDX-License-Identifier: AGPL-3.0-only

package siterules

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestClean(t *testing.T) {
	r := Rules{
		Redirects: []Redirect{
			{From: " /old/ ", To: "/new"}, {From: "/shop/*", To: "https://shop.example.com/*", ForNow: true}, {From: "/caf%C3%A9", To: "/kaffee/ö?a=1#top"}, {From: "/a//b", To: "http://x.example"},
		},
		Access: []Access{
			{Path: "/", Kind: Password, Users: []User{{Name: " anna ", Hash: "h"}}, Networks: []string{"x"}},
			{Path: "/api/", Kind: Everybody, Users: []User{{Name: "x"}}},
			{Path: "/wp-admin", Kind: OnlyFrom, Networks: []string{"2001:db8::1/32", " 203.0.113.7", "203.0.113.7/32", "::ffff:198.51.100.1"}},
		},
		Headers: []Header{{Name: "referrer-policy", Value: " no-referrer "}, {Name: "X-Powered-By"}},
		Pages:   Pages{NotFound: "/404.html", Broken: "/errors/broken.HTM"},
	}
	if err := r.Clean(); err != nil {
		t.Fatal(err)
	}
	const want = `{"redirects":[{"from":"/old","to":"/new"},{"from":"/shop/*","to":"https://shop.example.com/*","for_now":true},{"from":"/café","to":"/kaffee/%C3%B6?a=1#top"},{"from":"/a/b","to":"http://x.example"}],` +
		`"access":[{"path":"/","kind":"password","users":[{"name":"anna","hash":"h"}]},{"path":"/api","kind":"everybody"},{"path":"/wp-admin","kind":"only_from","networks":["198.51.100.1","203.0.113.7","2001:db8::/32"]}],` +
		`"headers":[{"name":"Referrer-Policy","value":"no-referrer"},{"name":"X-Powered-By"}],"pages":{"not_found":"/404.html","broken":"/errors/broken.HTM"}}`
	b, err := json.Marshal(r)
	if err != nil || string(b) != want {
		t.Errorf("%s\nwant\n%s\n%v", b, want, err)
	}
	var again Rules
	if err := json.Unmarshal(b, &again); err != nil || !again.Equal(&r) || again.IsZero() || !(&Rules{}).Equal(nil) || again.Equal(nil) {
		t.Errorf("read again: %+v, %v", again, err)
	}

	user := []User{{Name: "anna", Hash: "h"}}
	for name, r := range map[string]Rules{
		"twice":                {Redirects: []Redirect{{From: "/a", To: "/b"}, {From: "/a/", To: "/c"}}},
		"first page":           {Redirects: []Redirect{{From: "/", To: "/b"}}},
		"no path":              {Redirects: []Redirect{{From: "a", To: "/b"}}},
		"with a query":         {Redirects: []Redirect{{From: "/a?b=1", To: "/b"}}},
		"with dots":            {Redirects: []Redirect{{From: "/a/%2e%2e/b", To: "/b"}}},
		"a script":             {Redirects: []Redirect{{From: "/a", To: "javascript:alert(1)"}}},
		"another host":         {Redirects: []Redirect{{From: "/a", To: "//evil.example"}}},
		"a new line":           {Redirects: []Redirect{{From: "/a", To: "/b\r\nSet-Cookie: x=1"}}},
		"with a password":      {Redirects: []Redirect{{From: "/a", To: "https://a:b@x.example/"}}},
		"a star for one":       {Redirects: []Redirect{{From: "/a", To: "/b/*"}}},
		"a star within":        {Redirects: []Redirect{{From: "/a/*", To: "/b*"}}},
		"to itself":            {Redirects: []Redirect{{From: "/a", To: "/a"}}},
		"in a circle":          {Redirects: []Redirect{{From: "/a", To: "/b"}, {From: "/b", To: "/c/x"}, {From: "/c/*", To: "/a"}}},
		"ever deeper":          {Redirects: []Redirect{{From: "/a/*", To: "/a/b/*"}}},
		"all to one page":      {Redirects: []Redirect{{From: "/*", To: "/soon"}}},
		"no name":              {Access: []Access{{Path: "/", Kind: Password}}},
		"no password":          {Access: []Access{{Path: "/", Kind: Password, Users: []User{{Name: "anna"}}}}},
		"a colon":              {Access: []Access{{Path: "/", Kind: Password, Users: []User{{Name: "a:b", Hash: "h"}}}}},
		"two for a path":       {Access: []Access{{Path: "/a", Kind: Password, Users: user}, {Path: "/a/", Kind: Everybody}}},
		"no address":           {Access: []Access{{Path: "/", Kind: OnlyFrom}}},
		"a wrong address":      {Access: []Access{{Path: "/", Kind: NeverFrom, Networks: []string{"203.0.113"}}}},
		"nobody knows":         {Access: []Access{{Path: "/", Kind: "friends"}}},
		"a session":            {Headers: []Header{{Name: "set-cookie", Value: "a=b"}}},
		"two lines":            {Headers: []Header{{Name: "X-A", Value: "a\nX-B: b"}}},
		"no header":            {Headers: []Header{{Name: "X A", Value: "a"}}},
		"one twice":            {Headers: []Header{{Name: "X-A", Value: "a"}, {Name: "x-a", Value: "b"}}},
		"a hidden page":        {Pages: Pages{NotFound: "/.git/404.html"}},
		"a page that runs":     {Pages: Pages{NotFound: "/404.php"}},
		"a page with a quote":  {Pages: Pages{NotFound: "/a%22b.html"}},
		"a page outside":       {Pages: Pages{NotFound: "/../404.html"}},
		"too many to lead":     {Redirects: make([]Redirect, MaxRedirects+1)},
		"too many who come in": {Access: make([]Access, MaxAccess+1)},
	} {
		if err := r.Clean(); err == nil {
			t.Errorf("%s: %+v was taken", name, r)
		} else if s := err.Error(); s == "" || strings.ContainsAny(s, "\r\n") {
			t.Errorf("%s: %q", name, s)
		}
	}
}

func TestLead(t *testing.T) {
	r := Rules{Redirects: []Redirect{
		{From: "/shop/*", To: "https://shop.example.com/*"}, {From: "/shop/old", To: "/shop-is-new"}, {From: "/blog/*", To: "/news"}, {From: "/blog/2025/*", To: "/archive/*", ForNow: true}, {From: "/q", To: "/s?x=1"}, {From: "/café", To: "/kaffee"},
	}}
	if err := r.Clean(); err != nil {
		t.Fatal(err)
	}
	for at, want := range map[string]string{
		"/shop": "https://shop.example.com/", "/shop/": "https://shop.example.com/", "/shop/a%20b/c?d=e": "https://shop.example.com/a%20b/c?d=e", "/shop/c/": "https://shop.example.com/c/", "/shop/old": "/shop-is-new", "/shop/old/": "/shop-is-new", "/shop/old/x": "https://shop.example.com/old/x",
		"/shopping": "-", "/": "-", "/blog/x/y": "/news", "/blog/2025/12/x": "/archive/12/x (for now)", "/q?y=2": "/s?x=1", "/caf%C3%A9": "/kaffee", "//shop//old": "/shop-is-new", "/x/../shop/old": "/shop-is-new",
		"/shop/%0d%0aSet-Cookie:%20a": "https://shop.example.com/%0D%0ASet-Cookie:%20a", "/shop//evil.example": "https://shop.example.com/evil.example",
	} {
		p, q, _ := strings.Cut(at, "?")
		to, forNow, ok := r.Lead(p, q)
		got := "-"
		if ok {
			got = to
		}
		if forNow {
			got += " (for now)"
		}
		if got != want {
			t.Errorf("%s leads to %s, want %s", at, got, want)
		}
	}
}

func TestFor(t *testing.T) {
	r := Rules{Access: []Access{
		{Path: "/", Kind: NeverFrom, Networks: []string{"203.0.113.7"}},
		{Path: "/", Kind: Password, Users: []User{{Name: "a", Hash: "h"}}},
		{Path: "/api", Kind: Everybody},
		{Path: "/api/admin", Kind: Password, Users: []User{{Name: "b", Hash: "h"}}},
		{Path: "/office", Kind: OnlyFrom, Networks: []string{"198.51.100.0/24"}},
		{Path: "/office/open", Kind: Everybody},
	}}
	if err := r.Clean(); err != nil {
		t.Fatal(err)
	}
	for p, want := range map[string]string{
		"/": "1 /", "/x": "1 /", "/api": "1 -", "/api/x": "1 -", "/apis": "1 /", "/office/open/x": "1 -", "/office/Open": "2 /", "/api/admin/x": "1 /api/admin", "/api/Admin": "1 /api/admin", "/api/admin;a=b/x": "1 /api/admin", "/api/x/../admin": "1 /api/admin", "/api//admin": "1 /api/admin",
		// What opens a path does not open what a program might take for another.
		"/API/x": "1 /", "/api/..;/x": "1 /", "/api/../x": "1 /", "/office/x": "2 /", "/OFFICE": "2 /", `/office\x`: "2 /",
	} {
		addresses, who := r.For(p)
		got := fmt.Sprintf("%d ", len(addresses))
		if who == nil {
			got += "-"
		} else {
			got += who.Path
		}
		if got != want {
			t.Errorf("%s has %s, want %s", p, got, want)
		}
	}
	if a, who := (&Rules{}).For("/"); a != nil || who != nil {
		t.Error("there are rules where there are none")
	}
}
