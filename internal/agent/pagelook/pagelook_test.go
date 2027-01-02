// SPDX-License-Identifier: AGPL-3.0-only

package pagelook

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
)

// shop is a site with a basket, whose pages a test can change.
type shop struct {
	pages map[string]string
	codes map[string]int
	asks  atomic.Int64
	ways  string
}

func (s *shop) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	n := s.asks.Add(1)
	if r.Host != "shop.example" || r.Header.Get("X-Forwarded-Proto") != "https" {
		http.Error(w, "who asks?", http.StatusBadRequest)
		return
	}
	if r.URL.Query().Has("add-to-cart") {
		http.SetCookie(w, &http.Cookie{Name: "basket", Value: "one", Secure: true, HttpOnly: true})
		w.Header().Set("Location", "https://shop.example/")
		w.WriteHeader(http.StatusFound)
		return
	}
	_, err := r.Cookie("basket")
	full := err == nil
	switch r.URL.Path {
	case "/wp-json/wc/store/v1/cart":
		if full {
			_, _ = fmt.Fprintf(w, `{"items_count": 1, "payment_methods": [%s]}`, s.ways)
		}
		return
	case "/checkout/":
		if !full {
			w.Header().Set("Location", "/cart/")
			w.WriteHeader(http.StatusFound)
			return
		}
	case "/inside/":
		if c, err := r.Cookie("who"); err != nil || c.Value != "ada" || full {
			w.Header().Set("Location", "/login/")
			w.WriteHeader(http.StatusFound)
			return
		}
	}
	body, ok := s.pages[r.URL.Path]
	if !ok {
		http.NotFound(w, r)
		return
	}
	if c := s.codes[r.URL.Path]; c != 0 {
		w.WriteHeader(c)
	}
	if strings.HasSuffix(r.URL.Path, "/") {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		body = strings.ReplaceAll(body, "{n}", fmt.Sprint("word", string(rune('a'+n%26)))) // changes with each answer
	}
	_, _ = w.Write([]byte(body))
}

func lines(n int) string {
	var b strings.Builder
	for i := range n {
		fmt.Fprintf(&b, "<p>Line of %s</p>", strings.Repeat(string(rune('a'+i)), 3))
	}
	return b.String()
}

func newShop() *shop {
	head := `<title>Shop</title><link rel="stylesheet" href="/style.css?ver=1"><script src="/shop.js"></script>`
	return &shop{ways: `"stripe","cod"`, codes: map[string]int{}, pages: map[string]string{
		"/":          "<html>" + head + "<h1>Welcome</h1><p>Today: {n}</p>" + lines(10),
		"/contact/":  head + `<form><input name="your-name"><input type="hidden" name="_wpnonce" value="1"><button name="send">Send</button></form>` + lines(3),
		"/cart/":     head + "<p>Your basket</p>" + lines(4),
		"/checkout/": head + `<form><input name="billing_city"><button name="place_order">Pay</button></form>` + lines(4),
		"/inside/":   head + "<p>Dashboard</p>" + lines(4),
		"/style.css": "a{}", "/shop.js": "1",
	}}
}

var asked = Pages{Add: "/?add-to-cart=7", Inside: map[string]string{"who": "ada"}, Pages: []Page{
	{Path: "/", Title: "Home"},
	{Path: "/contact/", Title: "Contact"},
	{Path: "/cart/", Title: "Basket", Kind: KindCart},
	{Path: "/checkout/", Title: "Checkout", Kind: KindPay},
	{Path: "/inside/", Title: "Dashboard", Kind: KindInside},
}}

// TestLook looks at a shop before and after something is changed in it.
func TestLook(t *testing.T) {
	for name, tc := range map[string]struct {
		change func(*shop)
		want   map[string][]Fault // by the page's title
	}{
		"nothing is different": {func(*shop) {}, nil},
		"new words and a new version of a style": {func(s *shop) {
			s.pages["/"] = strings.Replace(s.pages["/"], "ver=1", "ver=2", 1) + "<p>And more</p>"
			s.pages["/contact/"] = strings.Replace(s.pages["/contact/"], "Line of aaa", "Row of aaa", 1)
		}, nil},
		"a page fails":                         {func(s *shop) { s.codes["/contact/"] = 500 }, map[string][]Fault{"Contact": {{What: Fails, Was: 200, Is: 500}}}},
		"the page of the administrators fails": {func(s *shop) { s.codes["/inside/"] = 500 }, map[string][]Fault{"Dashboard": {{What: Fails, Was: 200, Is: 500}}}},
		"nobody gets in any more":              {func(s *shop) { s.pages["/inside/"] = "" }, map[string][]Fault{"Dashboard": {{What: Fails, Was: 200, Names: []string{"the page is empty"}}}}},
		"a plugin welcomes the administrators": {func(s *shop) { s.pages["/inside/"] = "<title>Welcome</title>" }, nil},
		"a page is empty":                      {func(s *shop) { s.pages["/cart/"] = "  " }, map[string][]Fault{"Basket": {{What: Fails, Was: 200, Names: []string{"the page is empty"}}}}},
		"PHP complains": {func(s *shop) {
			s.pages["/"] = "<b>Warning</b>: Undefined variable $x in <b>/home/a/plugin.php</b> on line <b>12</b><br>" + s.pages["/"]
		}, map[string][]Fault{"Home": {{What: Says, Names: []string{"Warning: Undefined variable $x"}}}}},
		"a form is a shortcode again": {
			func(s *shop) {
				s.pages["/contact/"] = strings.Split(s.pages["/contact/"], "<form>")[0] + `<p>[contact-form-7 id="9" title="x"]</p>` + lines(3)
			},
			map[string][]Fault{"Contact": {{What: Raw, Names: []string{"contact-form-7"}}, {What: Fields, Names: []string{"your-name", "send"}, Was: 2}}},
		},
		"nobody can pay by card": {func(s *shop) { s.ways = `"cod"` }, map[string][]Fault{"Checkout": {{What: Pays, Names: []string{"stripe"}, Was: 2, Is: 1}}}},
		"the button to pay is gone": {func(s *shop) {
			s.pages["/checkout/"] = strings.Replace(s.pages["/checkout/"], `<button name="place_order">Pay</button>`, "", 1)
		}, map[string][]Fault{"Checkout": {{What: Fields, Names: []string{"place_order"}, Was: 2, Is: 1}}}},
		"a script is missing": {
			func(s *shop) { s.pages["/"] = strings.Replace(s.pages["/"], "/shop.js", "/shop.min.js", 1) },
			map[string][]Fault{"Home": {{What: Parts, Names: []string{"/shop.min.js"}}}},
		},
		"it has no style any more": {func(s *shop) { s.pages["/"] = "<title>Shop</title><h1>Welcome</h1>" + lines(10) }, map[string][]Fault{"Home": {{What: Parts, Was: 1}}}},
		"most of it is gone": {
			func(s *shop) { s.pages["/"] = strings.Split(s.pages["/"], "<p>Line of ccc")[0] },
			map[string][]Fault{"Home": {{What: Words, Was: 11, Is: 3}}},
		},
		"it has no title":        {func(s *shop) { s.pages["/cart/"] = strings.Replace(s.pages["/cart/"], "<title>Shop</title>", "", 1) }, map[string][]Fault{"Basket": {{What: Titled}}}},
		"the basket stays empty": {func(s *shop) { s.pages["/checkout/"] = "" }, map[string][]Fault{"Checkout": {{What: Fails, Was: 200, Names: []string{"the page is empty"}}}}},
	} {
		t.Run(name, func(t *testing.T) {
			s := newShop()
			srv := httptest.NewServer(s)
			defer srv.Close()
			l := Looker{Addr: strings.TrimPrefix(srv.URL, "http://"), Host: "shop.example", Agent: "check"}
			was := l.Look(t.Context(), asked, false)
			for i, p := range asked.Pages {
				if !was[i].ok() || was[i].To != "" {
					t.Fatalf("%s before: %+v", p.Title, was[i])
				}
			}
			tc.change(s)
			is := l.Look(t.Context(), asked, true)
			got := map[string][]Fault{}
			for i, p := range asked.Pages {
				if f := Worse(p.Kind, was[i], is[i]); len(f) > 0 {
					got[p.Title] = f
				}
			}
			if len(got) != len(tc.want) || len(got) > 0 && !reflect.DeepEqual(got, tc.want) {
				t.Errorf("worse:\n%+v\nwant\n%+v", got, tc.want)
			}
		})
	}
}

// TestInside: where the administrators are, only what does not work counts.
func TestInside(t *testing.T) {
	was := Seen{Status: 200, Lines: []string{"a", "b", "c", "d", "e", "f"}}
	for name, tc := range map[string]struct {
		is   Seen
		want int
	}{
		"news of a plugin":            {Seen{Status: 200, Lines: []string{"x"}}, 0},
		"it leads to a welcome":       {Seen{Status: 200, To: "/wp-admin/admin.php"}, 0},
		"it leads out":                {Seen{Status: 200, To: "/wp-login.php"}, 1},
		"PHP complains":               {Seen{Status: 200, PHP: []string{"Warning: x"}}, 1},
		"it does not work any longer": {Seen{Status: 500}, 1},
	} {
		if got := Worse(KindInside, was, tc.is); len(got) != tc.want {
			t.Errorf("%s: %+v", name, got)
		}
	}
}

// TestBroke counts on a live site only what does not work.
func TestBroke(t *testing.T) {
	fine := Seen{Status: 200, Lines: []string{"a", "b", "c", "d", "e", "f"}, Fields: []string{"send"}}
	for name, tc := range map[string]struct {
		was, is Seen
		want    int
	}{
		"another text":               {fine, Seen{Status: 200}, 0},
		"it fails":                   {fine, Seen{Status: 503}, 1},
		"nobody answers":             {fine, Seen{Problem: "it did not answer"}, 1},
		"it did not work before":     {Seen{Status: 500}, Seen{Problem: "it did not answer"}, 0},
		"a warning of PHP":           {fine, Seen{Status: 200, PHP: []string{"Warning: x"}}, 0},
		"a fault of PHP in its text": {fine, Seen{Status: 200, PHP: []string{"PHP Fatal error: Uncaught Error"}}, 1},
	} {
		if got := Broke(tc.was, tc.is); len(got) != tc.want {
			t.Errorf("%s: %+v, want %d", name, got, tc.want)
		}
	}
}

// TestOneSlowAnswer is no fault, and a page that only works now and then says nothing.
func TestOneSlowAnswer(t *testing.T) {
	good, bad := Seen{Status: 200, Lines: []string{"a"}}, Seen{Status: 502}
	if got := merge(good, bad, true); got.Status != 200 {
		t.Errorf("after: %+v", got)
	}
	if got := merge(bad, good, false); got.Status != 502 {
		t.Errorf("before: %+v", got)
	}
	welcome := Seen{Status: 200, To: "/wp-admin/index.php", Lines: []string{"Welcome"}}
	if got := merge(welcome, good, false); got.To != "" || len(got.Lines) != 1 || got.Lines[0] != "a" {
		t.Errorf("a welcome: %+v", got)
	}
}
