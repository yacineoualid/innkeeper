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
	h.night(item(aCore, "", "", "7.1.1", "7.2"), item(aPlugin, "slides-pro", "Slides Pro", "6.0", ""))
	h.is("core/ 7.1.1 2 2026-1:2 closes; plugin/slides-pro 6.0 1 2026-30:1")
	h.told()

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
