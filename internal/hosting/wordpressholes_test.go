// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	"github.com/yacineoualid/innkeeper/internal/holes"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// holesTest is a shop, a list of known holes, and the emails that are written.
type holesTest struct {
	*triesTest
	list *holes.List
	news []string
}

func hole(cve string, who holes.Who, what holes.What, points int, fixed string) holes.Hole {
	return holes.Hole{CVE: cve, Who: who, What: what, Points: points, In: []holes.Range{{Fixed: fixed}}}
}

func newHolesTest(t *testing.T) *holesTest {
	t.Helper()
	h := &holesTest{triesTest: newTriesTest(t)}
	h.list = &holes.List{
		Format: holes.Format, Made: h.now.Add(-time.Hour), Core: holes.Core{Safe: []string{"7.2", "7.1.5"}, Holes: []holes.Hole{hole("2026-1", holes.Writer, holes.Scripts, 54, "7.1.2")}},
		Plugins: map[string]holes.Entry{
			"woocommerce": {Newest: "11.4", Holes: []holes.Hole{hole("2026-10", holes.Anyone, holes.Database, 75, "11.3"), hole("2026-11", holes.Admin, holes.Takes, 72, "11.3")}},
			"forms":       {Newest: "2.5", Holes: []holes.Hole{hole("2026-20", holes.Account, holes.Rights, 88, "9"), hole("2026-21", holes.Login, holes.Scripts, 64, "2.5")}},
		},
		Titles: map[string][]holes.Hole{"slides pro": {hole("2026-30", holes.Anyone, holes.Runs, 98, "7")}},
	}
	h.svc.cfg.Holes = func(context.Context) (*holes.List, error) { return h.list, nil }
	h.svc.cfg.PanelURL = "https://panel.example"
	h.svc.cfg.News = func(_ context.Context, _ pgx.Tx, _ *db.Queries, _ *uuid.UUID, subject, text string) (bool, error) {
		h.news = append(h.news, subject+"\n"+text)
		return true, nil
	}
	return h
}

// night has the server report what it found in the files.
func (h *holesTest) night(items ...*agentv1.PublishedItem) {
	h.t.Helper()
	b, err := proto.Marshal(&agentv1.FileCheckReport{LookedAt: timestamppb.New(h.now), Items: items})
	if err != nil {
		h.t.Fatal(err)
	}
	h.exec("UPDATE node_objects SET report = $1, status_at = $2 WHERE kind = 'account'", b, h.now)
	h.turn()
}

// turn does what the control plane does each minute.
func (h *holesTest) turn() {
	h.t.Helper()
	h.news = nil
	for _, step := range []func(context.Context) error{h.svc.takeReports, h.svc.compareAll, h.svc.tellOfHoles} {
		if err := step(bg); err != nil {
			h.t.Fatal(err)
		}
	}
}

func item(kind agentv1.PublishedKind, slug, title, version, newest string) *agentv1.PublishedItem {
	return &agentv1.PublishedItem{Kind: kind, Root: "sites/shop/public", Slug: slug, Title: title, Version: version, Newest: newest, Compared: newest != ""}
}

const (
	aCore   = agentv1.PublishedKind_PUBLISHED_KIND_WORDPRESS
	aPlugin = agentv1.PublishedKind_PUBLISHED_KIND_PLUGIN
	aTheme  = agentv1.PublishedKind_PUBLISHED_KIND_THEME
)

// parts is what is kept of the shop, one line for each part with holes: its grade, its holes, and whether an update closes them.
func (h *holesTest) parts() string {
	h.t.Helper()
	rows, err := h.st.Queries().WordPressParts(bg, uuid.MustParse(h.shop.GetId()))
	if err != nil {
		h.t.Fatal(err)
	}
	var out []string
	for _, r := range rows {
		if r.Grade == 0 {
			continue
		}
		var all []string
		for _, x := range holesOf(r.Holes) {
			all = append(all, fmt.Sprintf("%s:%d", x.CVE, x.Grade))
		}
		s := fmt.Sprintf("%s %s %d %s", r.Kind+"/"+r.Folder, r.Version, r.Grade, strings.Join(all, ","))
		if r.UpdateCloses {
			s += " closes"
		}
		out = append(out, s)
	}
	return strings.Join(out, "; ")
}

func (h *holesTest) is(want string) {
	h.t.Helper()
	if got := h.parts(); got != want {
		h.t.Errorf("holes: %s\nwant   %s", got, want)
	}
}

// told checks the emails of a turn: each has all of its words, in this order.
func (h *holesTest) told(mails ...[]string) {
	h.t.Helper()
	if len(h.news) != len(mails) {
		h.t.Fatalf("%d emails, want %d: %q", len(h.news), len(mails), h.news)
	}
	for i, words := range mails {
		rest := h.news[i]
		for _, w := range words {
			_, after, ok := strings.Cut(rest, w)
			if !ok {
				h.t.Errorf("%q is not in, or not in this order:\n%s", w, h.news[i])
				break
			}
			rest = after
		}
	}
}

func TestHoles(t *testing.T) {
	h := newHolesTest(t)
	h.turn()
	h.is("")
	h.told()

	// The night finds an old shop.
	h.night(
		item(aCore, "", "", "7.1.1", "7.2"), item(aPlugin, "woocommerce", "WooCommerce", "11.1", "11.4"), item(aPlugin, "forms", "Forms", "2.4", "2.5"),
		item(aPlugin, "slides-pro", "Slides Pro", "6.0", ""), item(aTheme, "meadow", "Meadow", "1", "1"),
	)
	const before = "core/ 7.1.1 2 2026-1:2 closes; plugin/forms 2.4 3 2026-20:3,2026-21:2; plugin/slides-pro 6.0 3 2026-30:3; plugin/woocommerce 11.1 3 2026-10:3,2026-11:1 closes"
	h.is(before)
	h.told([]string{
		"3 holes that anybody can use on shop", "shop (alice)\nForms 2.4: Whoever has an account, such as a customer, can do what only others may. There is one more.\nNo update is there yet",
		"Slides Pro 6.0: Anybody can run programs of their own in the site.\nNo update", "WooCommerce 11.1: Anybody can read the database. There is one more.\nVersion 11.4 closes it.\nhttps://panel.example/panel/projects/",
		"/sites/shop\n",
	})
	// Nobody hears twice of the same one.
	h.turn()
	h.told()
	h.now = h.now.Add(24 * time.Hour)
	h.night(item(aCore, "", "", "7.1.1", "7.2"), item(aPlugin, "woocommerce", "WooCommerce", "11.1", "11.4"), item(aPlugin, "forms", "Forms", "2.4", "2.5"), item(aPlugin, "slides-pro", "Slides Pro", "6.0", ""))
	h.is(before)
	h.told()

	// A new list has one more in Forms, and a version that closes all.
	h.list = &holes.List{Format: holes.Format, Made: h.now, Core: h.list.Core, Titles: h.list.Titles, Plugins: map[string]holes.Entry{
		"woocommerce": h.list.Plugins["woocommerce"],
		"forms":       {Newest: "2.5", Holes: []holes.Hole{hole("2026-22", holes.Anyone, holes.Files, 91, "2.5"), hole("2026-20", holes.Account, holes.Rights, 88, "2.5"), hole("2026-21", holes.Login, holes.Scripts, 64, "2.5")}},
	}}
	h.turn()
	h.is("core/ 7.1.1 2 2026-1:2 closes; plugin/forms 2.4 3 2026-22:3,2026-20:3,2026-21:2 closes; plugin/slides-pro 6.0 3 2026-30:3; plugin/woocommerce 11.1 3 2026-10:3,2026-11:1 closes")
	h.told([]string{"A hole that anybody can use: Forms on shop\n", "Forms 2.4: Anybody can get at its files. There are 2 more.\nVersion 2.5 closes it."})

	// Somebody looks at the site, which was updated. Slides Pro is turned off: nearly all of its holes are closed by that.
	h.now = h.now.Add(time.Hour)
	on := func(name, title, version, newer string) *agentv1.WordPressExtension {
		return &agentv1.WordPressExtension{Name: name, Title: title, Version: version, NewVersion: newer, Active: true}
	}
	off := on("slides-pro", "Slides Pro", "6.0", "")
	off.Active = false
	h.has = &agentv1.ReadWordPressResponse{Version: "7.1.1", NewVersion: "7.2", Home: "https://shop.example", Plugins: []*agentv1.WordPressExtension{on("woocommerce", "WooCommerce", "11.4", ""), on("forms", "Forms", "2.5", ""), off}}
	r, err := h.wp.ReadWordPress(h.owner, &hostingv1.ReadWordPressRequest{SiteId: h.shop.GetId()})
	if err != nil {
		t.Fatal(err)
	}
	h.is("core/ 7.1.1 2 2026-1:2 closes; plugin/slides-pro 6.0 1 2026-30:1")
	w := r.GetWordpress()
	if x := w.GetHoles(); !w.GetHolesKnownAt().AsTime().Equal(h.list.Made) || x.GetGrade() != hostingv1.WordPressHoleGrade_WORD_PRESS_HOLE_GRADE_SOON || !x.GetUpdateCloses() || len(x.GetHoles()) != 1 || x.GetHoles()[0].GetCve() != "CVE-2026-1" ||
		x.GetHoles()[0].GetWho() != hostingv1.WordPressHoleUser_WORD_PRESS_HOLE_USER_WRITER || x.GetHoles()[0].GetWhat() != hostingv1.WordPressHoleUse_WORD_PRESS_HOLE_USE_SCRIPTS || x.GetHoles()[0].GetPoints() != 5.4 {
		t.Errorf("WordPress itself: %v", w)
	}
	if w.GetPlugins()[0].GetHoles() != nil || w.GetPlugins()[2].GetHoles().GetGrade() != hostingv1.WordPressHoleGrade_WORD_PRESS_HOLE_GRADE_BETTER {
		t.Errorf("its plugins: %v", w.GetPlugins())
	}
	// What a server reported before that changes nothing, and that Slides Pro is off is known in the next night, too.
	h.exec("UPDATE node_objects SET status_at = $1 WHERE kind = 'account'", h.now)
	h.turn()
	h.is("core/ 7.1.1 2 2026-1:2 closes; plugin/slides-pro 6.0 1 2026-30:1")
	h.now = h.now.Add(12 * time.Hour)
	taken := item(aPlugin, "forms", "Forms", "2.5", "")
	taken.Gone = true
	h.night(item(aCore, "", "", "7.1.1", "7.2"), item(aPlugin, "slides-pro", "Slides Pro", "6.0", ""), taken)
	h.is("core/ 7.1.1 2 2026-1:2 closes; plugin/slides-pro 6.0 1 2026-30:1")
	h.told()
	// That WordPress.org has taken Forms away is known since that night, and said on the page.
	if r, err = h.wp.ReadWordPress(h.owner, &hostingv1.ReadWordPressRequest{SiteId: h.shop.GetId()}); err != nil {
		t.Fatal(err)
	}
	if all := r.GetWordpress().GetPlugins(); !all[1].GetGone() || all[2].GetGone() || all[0].GetGone() {
		t.Errorf("what is gone: %v", all)
	}

	// After two weeks, a weekly email tells of what not everybody can use.
	h.now = h.now.Add(15 * 24 * time.Hour)
	weekly := []string{"Open for more than two weeks: a hole in WordPress on shop\n", "WordPress 7.1.1: Whoever may write in the site can put scripts into its pages.\nVersion 7.2 closes it."}
	h.turn()
	h.told(weekly)
	h.now = h.now.Add(6 * 24 * time.Hour)
	h.turn()
	h.told()
	h.now = h.now.Add(2 * 24 * time.Hour)
	h.turn()
	h.told(weekly)

	// It is gone, and so is all that was known of it.
	h.now = h.now.Add(time.Hour)
	h.night()
	h.is("")
	if n := h.count("SELECT count(*) FROM wordpress_sites"); n != 0 {
		t.Errorf("%d WordPresses are left", n)
	}
}

// TestHolesWithout is an installation that has no list yet.
func TestHolesWithout(t *testing.T) {
	h := newHolesTest(t)
	l := h.list
	h.list = nil
	h.night(item(aCore, "", "", "7.1.1", "7.2"), item(aPlugin, "woocommerce", "WooCommerce", "11.1", "11.4"))
	h.is("")
	h.told()
	h.has = &agentv1.ReadWordPressResponse{Version: "7.1.1", Plugins: []*agentv1.WordPressExtension{{Name: "woocommerce", Title: "WooCommerce", Version: "11.1", Active: true}}}
	r, err := h.wp.ReadWordPress(h.owner, &hostingv1.ReadWordPressRequest{SiteId: h.shop.GetId()})
	if err != nil || r.GetWordpress().GetHolesKnownAt() != nil || r.GetWordpress().GetHoles() != nil {
		t.Errorf("without a list: %v, %v", err, r)
	}
	// The first one comes.
	h.list = l
	h.turn()
	h.is("core/ 7.1.1 2 2026-1:2; plugin/woocommerce 11.1 3 2026-10:3,2026-11:1")
}

// TestTidy has plugins that say odd things of themselves, which get into emails.
func TestTidy(t *testing.T) {
	got := tidy([]wpPart{
		{kind: partCore, version: "7.2"},
		{kind: partCore, version: "7.1"},
		{kind: partCore, folder: "x"},
		{kind: partPlugin},
		{kind: partPlugin, folder: "a", title: "Nice\r\nBcc: all@example.com\x00 " + strings.Repeat("x", 200), version: "1\n2"},
		{kind: partPlugin, folder: "a"},
		{kind: partTheme, folder: "a"},
		{kind: partPlugin, folder: "b\xff"},
		{kind: partPlugin, folder: strings.Repeat("b", 101)},
	})
	if len(got) != 3 || got[0].version != "7.2" || got[2].kind != partTheme {
		t.Fatalf("%+v", got)
	}
	if p := got[1]; strings.ContainsAny(p.title+p.version, "\r\n\x00") || !strings.HasPrefix(p.title, "Nice Bcc: all@example.com") || len([]rune(p.title)) != maxTitle || p.version != "1 2" {
		t.Errorf("%+v", p)
	}
}

// reads is what the server says of the shop, in which WooCommerce has a hole that anybody can use and Forms one that not everybody can.
func (h *holesTest) reads(woo string) {
	part := func(name, title, version, newer string) *agentv1.WordPressExtension {
		if version == newer {
			newer = ""
		}
		return &agentv1.WordPressExtension{Name: name, Title: title, Version: version, NewVersion: newer, Active: true}
	}
	h.has = &agentv1.ReadWordPressResponse{Version: "7.1.1", NewVersion: "7.2", Plugins: []*agentv1.WordPressExtension{part("woocommerce", "WooCommerce", woo, "11.4"), part("small", "Small", "1", "2")}}
}

// minute does what the control plane does in a minute: with the tries, too.
func (h *holesTest) minute() {
	h.t.Helper()
	h.now = h.now.Add(time.Minute)
	h.turn()
	for _, step := range []func(context.Context) error{h.svc.takeTurns, h.svc.closeHoles, h.svc.tellOfClosed} {
		if err := step(bg); err != nil {
			h.t.Fatal(err)
		}
	}
	h.on()
}

// TestCloseHoles has a hole closed within the hour, for a site whose people want that, and for all if the host does.
func TestCloseHoles(t *testing.T) {
	h := newHolesTest(t)
	h.list.Plugins = map[string]holes.Entry{"woocommerce": h.list.Plugins["woocommerce"]}
	h.reads("11.1")
	old := item(aPlugin, "woocommerce", "WooCommerce", "11.1", "11.4")
	h.night(item(aCore, "", "", "7.1.1", "7.2"), old)
	if len(h.news) != 1 {
		t.Fatalf("emails: %q", h.news)
	}
	// Nobody wants that: nothing happens.
	h.minute()
	if h.last() != nil {
		t.Fatalf("a try nobody wanted: %v", h.last())
	}
	care := func(c *hostingv1.WordPressCare) *hostingv1.WordPressCare {
		if c != nil {
			if _, err := h.wp.SetWordPressCare(h.owner, &hostingv1.SetWordPressCareRequest{SiteId: h.shop.GetId(), Care: c}); err != nil {
				t.Fatal(err)
			}
		}
		r, err := h.wp.ReadWordPressTry(h.owner, &hostingv1.ReadWordPressTryRequest{SiteId: h.shop.GetId()})
		if err != nil {
			t.Fatal(err)
		}
		return r.GetCare()
	}
	if c := care(&hostingv1.WordPressCare{ClosesHoles: true}); !c.GetClosesHoles() || c.GetClosesEverywhere() || c.GetAtNight() {
		t.Errorf("care: %v", c)
	}
	h.minute()
	l := h.last()
	if l.GetState() != hostingv1.WordPressTryState_WORD_PRESS_TRY_STATE_COPYING || l.GetAtNight() || l.GetAskedBy() != "" {
		t.Fatalf("the try: %v", l)
	}
	h.copied()
	h.on()
	// Nothing but what has the hole.
	if u := h.started[0].GetTry().GetUpdate(); u.GetCore() || u.GetTranslations() || strings.Join(u.GetPlugins(), " ") != "woocommerce" {
		t.Errorf("tried: %v", u)
	}
	h.ends(h.started[0].GetSite(), agentv1.WordPressJob_STATE_SUCCEEDED, "", good("plugin", "woocommerce", "WooCommerce", "11.4"))
	h.on()
	h.ends("shop", agentv1.WordPressJob_STATE_SUCCEEDED, "")
	h.reads("11.4")
	h.on()
	h.is("core/ 7.1.1 2 2026-1:2 closes")
	h.minute()
	h.told([]string{"Closed by itself: a hole that anybody could use on shop\n", "nothing was worse", "shop (alice)\nUpdated: WooCommerce 1 to 11.4\nhttps://panel.example/"})
	h.minute()
	h.told()

	// The next one makes the checkout worse. It is not tried again and again, and people hear that the hole is open.
	h.list = &holes.List{Format: holes.Format, Made: h.now, Core: h.list.Core, Plugins: map[string]holes.Entry{"woocommerce": {Newest: "11.5", Holes: []holes.Hole{hole("2026-50", holes.Anyone, holes.Runs, 98, "11.5")}}}}
	h.reads("11.4")
	h.has.Plugins[0].NewVersion = "11.5"
	h.now = h.now.Add(2 * time.Hour)
	h.night(item(aPlugin, "woocommerce", "WooCommerce", "11.4", "11.5"))
	h.told() // for now: it is to be closed
	h.minute()
	h.copied()
	h.on()
	h.ends(h.started[len(h.started)-1].GetSite(), agentv1.WordPressJob_STATE_SUCCEEDED, "", worse("woocommerce", "WooCommerce", "11.5"))
	h.on()
	h.minute()
	h.told([]string{"Still open: a hole that anybody can use on shop\n", "turn the plugin off", "Not made: WooCommerce 11.5. With it, the page Checkout answers with the error 500."})
	tries := h.count("SELECT count(*) FROM wordpress_tries")
	h.now = h.now.Add(90 * time.Minute)
	h.minute()
	if n := h.count("SELECT count(*) FROM wordpress_tries"); n != tries {
		t.Errorf("%d tries, and there were %d", n, tries)
	}
	h.now = h.now.Add(time.Hour)
	h.minute()
	h.told([]string{"A hole that anybody can use: WooCommerce on shop\n"})

	// The host has it done for all.
	care(&hostingv1.WordPressCare{})
	if _, err := h.wp.SetClosingHoles(h.owner, &hostingv1.SetClosingHolesRequest{ClosesEverywhere: true}); err != nil {
		t.Fatal(err)
	}
	if c := care(nil); c.GetClosesHoles() || !c.GetClosesEverywhere() {
		t.Errorf("care: %v", c)
	}
	h.has.Plugins[0].NewVersion = "11.5.1"
	h.now = h.now.Add(time.Hour)
	h.minute()
	if n := h.count("SELECT count(*) FROM wordpress_tries"); n != tries+1 {
		t.Errorf("%d tries, and there were %d", n, tries)
	}
	k, err := h.wp.GetKnownHoles(h.owner, &hostingv1.GetKnownHolesRequest{})
	if err != nil || !k.GetClosesEverywhere() || k.GetMadeAt() != nil || k.GetOld() {
		t.Errorf("the list: %v, %v", err, k)
	}
}

// TestManyWordPresses has one list of all sites, and updates them one after the other.
func TestManyWordPresses(t *testing.T) {
	h := newHolesTest(t)
	h.reads("11.1")
	blog, err := siteHandler{h.svc}.CreateSite(h.owner, &hostingv1.CreateSiteRequest{ProjectId: h.project, Name: "blog", Domain: "blog.example", Kind: hostingv1.SiteKind_SITE_KIND_PHP})
	if err != nil {
		t.Fatal(err)
	}
	small := item(aCore, "", "", "7.2", "7.2")
	small.Root = "sites/blog/public"
	forms := item(aPlugin, "contact-forms", "Contact Forms", "3.0", "3.1")
	forms.Root = "sites/blog/public"
	h.night(small, forms, item(aCore, "", "", "7.1.1", "7.2"), item(aPlugin, "woocommerce", "WooCommerce", "11.1", "11.4"), item(aPlugin, "slides-pro", "Slides Pro", "8", ""))
	list := func(search string) []*hostingv1.WordPressSite {
		t.Helper()
		r, err := h.wp.ListWordPresses(h.owner, &hostingv1.ListWordPressesRequest{Search: search})
		if err != nil || int(r.GetTotal()) != len(r.GetSites()) {
			t.Fatal(err, r)
		}
		return r.GetSites()
	}
	all := list("")
	if len(all) != 2 || all[0].GetSite() != "shop" || all[0].GetUpdates() != 2 || all[0].GetVersion() != "7.1.1" || all[0].GetGrade() != hostingv1.WordPressHoleGrade_WORD_PRESS_HOLE_GRADE_NOW || !all[0].GetCanChange() ||
		len(all[0].GetParts()) != 2 || all[0].GetParts()[0].GetTitle() != "WooCommerce" || all[0].GetParts()[0].GetHoles().GetHoles()[0].GetCve() != "CVE-2026-10" || all[1].GetSite() != "blog" || len(all[1].GetParts()) != 0 || all[1].GetUpdates() != 1 {
		t.Errorf("all: %v", all)
	}
	// Who has it, and in which version?
	if got := list(" CONTACT "); len(got) != 1 || got[0].GetSite() != "blog" || len(got[0].GetParts()) != 1 || got[0].GetParts()[0].GetVersion() != "3.0" || got[0].GetParts()[0].GetNewVersion() != "3.1" {
		t.Errorf("contact: %v", got)
	}
	if got := list("slides"); len(got) != 1 || len(got[0].GetParts()) != 3 {
		t.Errorf("slides: %v", got)
	}
	if got := list("nobody has this%"); len(got) != 0 {
		t.Errorf("nobody: %v", got)
	}

	// One click for both: the second one waits for its turn.
	if _, err := h.wp.UpdateWordPresses(h.owner, &hostingv1.UpdateWordPressesRequest{SiteIds: []string{h.shop.GetId(), blog.GetSite().GetId()}}); err != nil {
		t.Fatal(err)
	}
	h.minute()
	all = list("")
	if a, b := all[0], all[1]; a.GetUpdating() == b.GetUpdating() || a.GetWaits() == b.GetWaits() || a.GetWaits() == a.GetUpdating() {
		t.Errorf("one goes, and one waits: %v", all)
	}
	h.minute()
	if n := h.count("SELECT count(*) FROM wordpress_tries"); n != 1 {
		t.Errorf("%d go at once", n)
	}
	waits := all[0].GetSiteId()
	if !all[0].GetWaits() {
		waits = all[1].GetSiteId()
	}
	if r, err := h.wp.ReadWordPressTry(h.owner, &hostingv1.ReadWordPressTryRequest{SiteId: waits}); err != nil || !r.GetWaits() || r.GetLast() != nil {
		t.Errorf("the one that waits: %v, %v", err, r)
	}
	if _, err := h.wp.StopWordPressTry(h.owner, &hostingv1.StopWordPressTryRequest{SiteId: waits}); err != nil {
		t.Fatal(err)
	}
	if n := h.count("SELECT count(*) FROM sites WHERE try_wanted_at IS NOT NULL"); n != 0 {
		t.Errorf("%d still wait", n)
	}
	if _, err := h.wp.UpdateWordPresses(h.owner, &hostingv1.UpdateWordPressesRequest{}); err == nil {
		t.Error("nothing was chosen, and something is done")
	}
}
