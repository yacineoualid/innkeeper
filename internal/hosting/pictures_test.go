// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	"github.com/yacineoualid/innkeeper/internal/access"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

const (
	door   = hostingv1.SitePicture_SITE_PICTURE_DOOR
	itself = hostingv1.SitePicture_SITE_PICTURE_PAGE
	shared = hostingv1.SitePicture_SITE_PICTURE_SHARED
	icon   = hostingv1.SitePicture_SITE_PICTURE_ICON
	letter = hostingv1.SitePicture_SITE_PICTURE_LETTER
)

func TestPictureOf(t *testing.T) {
	changed := time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)
	looked, before := changed.Add(time.Minute), changed.Add(-time.Minute)
	all := db.SiteFacesRow{Name: "shop", Watched: true, UpdatedAt: changed, LookedAt: &looked, Page: "https://a.example/de/", Framed: true, Image: "https://a.example/og.jpg", Icon: "https://a.example/i.png", Color: "#2f6276"}
	for _, c := range []struct {
		what    string
		change  func(f *db.SiteFacesRow)
		kind    hostingv1.SitePicture
		address string
	}{
		{"the site itself", nil, itself, "https://a.example/de/"},
		{"it does not let itself be framed", func(f *db.SiteFacesRow) { f.Framed = false }, shared, "https://a.example/og.jpg"},
		{"and names no picture", func(f *db.SiteFacesRow) { f.Framed, f.Image = false, "" }, icon, "https://a.example/i.png"},
		{"and has no icon", func(f *db.SiteFacesRow) { f.Framed, f.Image, f.Icon = false, "", "" }, letter, ""},
		{"it was changed since: it may ask for a password", func(f *db.SiteFacesRow) { f.LookedAt = &before }, shared, "https://a.example/og.jpg"},
		{"its page is at a name that it no longer has", func(f *db.SiteFacesRow) { f.Page, f.Image = "https://old.example/", "https://old.example/og.jpg" }, icon, "https://a.example/i.png"},
		{"over plain HTTP", func(f *db.SiteFacesRow) { f.Page, f.Image, f.Icon = "http://a.example/", "http://a.example/og.jpg", "" }, letter, ""},
		{"it is closed", func(f *db.SiteFacesRow) { f.Locked = true }, door, ""},
		{"its project is switched off", func(f *db.SiteFacesRow) { f.SuspendedAt = &changed }, door, ""},
		{"it does not work", func(f *db.SiteFacesRow) { f.Problem = "it answered 500" }, door, ""},
		{"nobody has seen it yet", func(f *db.SiteFacesRow) { f.LookedAt = nil }, door, ""},
		{"nobody is to look after it", func(f *db.SiteFacesRow) { f.Watched, f.Problem = false, "it answered 500" }, itself, "https://a.example/de/"},
		{"nor ever did", func(f *db.SiteFacesRow) { *f = db.SiteFacesRow{Name: "shop", Color: f.Color} }, letter, ""},
	} {
		f := all
		if c.change != nil {
			c.change(&f)
		}
		if p := pictureOf(f, []string{"a.example", "shop-tulips.preview.example"}); p.kind != c.kind || p.address != c.address || p.color != "#2f6276" {
			t.Errorf("%s: %+v", c.what, p)
		}
	}
	for _, c := range colors {
		if whiteOn(c) < 4.5 {
			t.Errorf("white on %s has a contrast of %.2f", c, whiteOn(c))
		}
	}
	for color, own := range map[string]bool{"#c4314b": true, "#ffffff": false, "#ffe066": false, "": false, "#000000": true} {
		if got := colorOf(db.SiteFacesRow{Name: "shop", Color: color}); (got == color) != own {
			t.Errorf("the colour %q became %q", color, got)
		}
	}
}

func TestServePicture(t *testing.T) {
	h := newHarness(t)
	h.svc.cfg.Access = access.New(h.st, nil)
	node := h.addNode("web-1", time.Second, "web")
	customer := h.customer("Annas Tulips")
	a := h.mustCreate("tulips", node.String())
	h.exec("UPDATE hosting_accounts SET customer_id = $2 WHERE id = $1", a.GetId(), customer)
	created, err := siteHandler{h.svc}.CreateSite(h.owner, &hostingv1.CreateSiteRequest{ProjectId: a.GetId(), Name: "shop", Domain: "tulips.example", Kind: hostingv1.SiteKind_SITE_KIND_STATIC})
	if err != nil {
		t.Fatal(err)
	}
	id := uuid.MustParse(created.GetSite().GetId())
	if created.GetSite().GetPicture() != door || created.GetSite().GetColor() == "" {
		t.Errorf("a new site: %v", created.GetSite())
	}
	get := func(p *auth.Principal, site string) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "https://panel.test/picture/"+site, nil)
		if p != nil {
			r = r.WithContext(auth.WithPrincipal(r.Context(), p))
		}
		r.SetPathValue("site", site)
		w := httptest.NewRecorder()
		h.svc.servePicture(w, r)
		return w
	}
	anna, stranger := h.person("Anna", customer), h.person("Stranger", h.customer("Others"))
	of := func(ctx context.Context) *auth.Principal {
		p, _ := auth.PrincipalFrom(ctx)
		return p
	}
	h.exec("INSERT INTO site_faces (site_id, looked_at, page, framed, image, icon, color, wordpress) VALUES ($1, $2, 'https://tulips.example/\"><script>', true, '', '', '#c4314b', false)", id, h.now.Add(time.Hour))

	w := get(of(anna), id.String())
	policy := w.Header().Get("Content-Security-Policy")
	body := w.Body.String()
	if w.Code != http.StatusOK || !strings.Contains(policy, "default-src 'none'") || !strings.Contains(policy, "frame-src https://tulips.example") || !strings.Contains(policy, "frame-ancestors 'self'") ||
		strings.Contains(policy, "img-src") || w.Header().Get("X-Frame-Options") != "SAMEORIGIN" || w.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("%d, %v", w.Code, w.Header())
	}
	if !strings.Contains(body, `sandbox=""`) || !strings.Contains(body, `referrerpolicy="no-referrer"`) || strings.Contains(body, "<script") || strings.Contains(body, "ZgotmplZ") || !strings.Contains(body, "background:#c4314b") {
		t.Errorf("the page:\n%s", body)
	}
	if again := get(of(anna), id.String()); again.Header().Get("Content-Security-Policy") == policy {
		t.Error("the same nonce twice")
	}
	h.exec("UPDATE site_faces SET framed = false, icon = 'https://tulips.example/i.png' WHERE site_id = $1", id)
	if w := get(of(anna), id.String()); !strings.Contains(w.Header().Get("Content-Security-Policy"), "img-src https://tulips.example") || strings.Contains(w.Body.String(), "<iframe") {
		t.Errorf("an icon: %v\n%s", w.Header(), w.Body)
	}
	h.exec("UPDATE site_faces SET icon = '' WHERE site_id = $1", id)
	if w := get(of(anna), id.String()); !strings.Contains(w.Body.String(), `<div class="mid">S</div>`) || strings.Contains(w.Header().Get("Content-Security-Policy"), "-src https") {
		t.Errorf("a letter: %v\n%s", w.Header(), w.Body)
	}
	for who, w := range map[string]*httptest.ResponseRecorder{
		"nobody": get(nil, id.String()), "a stranger": get(of(stranger), id.String()), "no site": get(of(anna), uuid.NewString()), "no ID": get(of(anna), "x"),
	} {
		if w.Code != http.StatusNotFound || strings.Contains(w.Body.String(), "tulips") {
			t.Errorf("%s: %d %s", who, w.Code, w.Body)
		}
	}
}

func TestLastError(t *testing.T) {
	since := time.Date(2026, 12, 30, 7, 30, 0, 0, time.UTC)
	const (
		head  = `[Wed Dec 30 07:30:01.123456 2026] [proxy_fcgi:error] [pid 71:tid 9] [client 203.0.113.9:51234] AH01071: Got error 'PHP message: `
		parse = head + `PHP Parse error:  syntax error, unexpected token "}" in /home/tulips/sites/shop/public/wp-content/themes/tulips/functions.php on line 41', referer: https://a.example/`
	)
	for _, c := range []struct {
		what  string
		lines []string
		want  siteError
	}{
		{"a fault in a file", []string{"[old] something", parse, `[Wed Dec 30 07:30:02 2026] [core:notice] AH00094: Command line`}, siteError{`PHP Parse error: syntax error, unexpected token "}" in sites/shop/public/wp-content/themes/tulips/functions.php on line 41`, "sites/shop/public/wp-content/themes/tulips/functions.php", 41}},
		{
			"with a trace",
			[]string{head + `PHP Fatal error:  Uncaught Error: Call to undefined function wc() in /home/tulips/sites/shop/public/a.php:12\nStack trace:\n#0 /home/tulips/sites/shop/public/b.php(3): x()\n#1 {main}\n  thrown in /home/tulips/sites/shop/public/a.php on line 12'`},
			siteError{"PHP Fatal error: Uncaught Error: Call to undefined function wc() in sites/shop/public/a.php on line 12", "sites/shop/public/a.php", 12},
		},
		{"outside of the project", []string{head + `PHP Fatal error:  Allowed memory size of 134217728 bytes exhausted (tried to allocate 20480 bytes) in /usr/share/php/x.php on line 7'`}, siteError{"PHP Fatal error: Allowed memory size of 134217728 bytes exhausted (tried to allocate 20480 bytes) in /usr/share/php/x.php on line 7", "", 7}},
		{"a way out of the project", []string{head + `PHP Fatal error:  x in /home/tulips/../other/a.php on line 7'`}, siteError{"PHP Fatal error: x in /home/tulips/../other/a.php on line 7", "", 7}},
		{"only a warning", []string{head + `PHP Warning:  Undefined variable $a in /home/tulips/a.php on line 7'`}, siteError{}},
		{"from the day before", []string{strings.Replace(parse, "Wed Dec 30 07", "Tue Dec 29 11", 1)}, siteError{}},
		{"from a server in New York", []string{strings.Replace(parse, "Wed Dec 30 07", "Wed Dec 30 02", 1)}, siteError{`PHP Parse error: syntax error, unexpected token "}" in sites/shop/public/wp-content/themes/tulips/functions.php on line 41`, "sites/shop/public/wp-content/themes/tulips/functions.php", 41}},
		{"nothing", nil, siteError{}},
	} {
		got, ok := lastError(c.lines, "tulips", since)
		if got != c.want || ok != (c.want != siteError{}) {
			t.Errorf("%s: %+v", c.what, got)
		}
		if strings.Contains(got.says, "203.0.113.9") {
			t.Errorf("%s: it says who visited", c.what)
		}
	}
}

func TestExplainSite(t *testing.T) {
	h := newHarness(t)
	node := h.addNode("web-1", 0, "web")
	a := h.mustCreate("tulips", node.String())
	created, err := siteHandler{h.svc}.CreateSite(h.owner, &hostingv1.CreateSiteRequest{ProjectId: a.GetId(), Name: "shop", Kind: hostingv1.SiteKind_SITE_KIND_PHP})
	if err != nil {
		t.Fatal(err)
	}
	id := created.GetSite().GetId()
	explain := func() *hostingv1.ExplainSiteResponse {
		t.Helper()
		out, err := siteHandler{h.svc}.ExplainSite(h.owner, &hostingv1.ExplainSiteRequest{SiteId: id})
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	if e := explain(); e.GetProblem() != "" || e.GetSince() != nil {
		t.Errorf("a site of which nothing is known: %v", e)
	}
	h.exec("INSERT INTO site_checks (site_id, checked_at, good, bad, problem, took_ms) VALUES ($1, $2, 0, 3, 'it answered 500 (Internal Server Error)', 5)", id, h.now)
	h.exec("INSERT INTO alerts (kind, subject, node_id, site_id, summary, grave, began_at) VALUES ('site', 'a.example', $1, $2, 'x', true, $3)", node, id, h.now.Add(-time.Hour))
	// Its server is away: what is known here is said all the same.
	if e := explain(); e.GetProblem() != "it answered 500 (Internal Server Error)" || !e.GetSince().AsTime().Equal(h.now.Add(-time.Hour)) || e.GetSays() != "" {
		t.Errorf("one that does not work: %v", e)
	}
	if _, err := (siteHandler{h.svc}).ExplainSite(h.owner, &hostingv1.ExplainSiteRequest{SiteId: uuid.NewString()}); err == nil {
		t.Error("a site that is not there was explained")
	}
}
