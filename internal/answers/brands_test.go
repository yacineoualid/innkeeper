// SPDX-License-Identifier: AGPL-3.0-only

package answers

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	answersv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/answers/v1"
	"github.com/yacineoualid/innkeeper/internal/brands"
	"github.com/yacineoualid/innkeeper/internal/hosting/suspend"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// TestForSomeBrands: pages and news are for all, or for the people of the brands that somebody chose
// (ADR-0067, decision 22).
func TestForSomeBrands(t *testing.T) {
	h := newHarness(t)
	brand := func(name, host string) uuid.UUID {
		return h.one(`INSERT INTO brands (seller_id, name, host, created_at, updated_at) VALUES ((SELECT seller_id FROM brands WHERE host IS NULL), $1, $2, now(), now()) RETURNING id`, name, host)
	}
	blue, red := brand("Blue", "panel.blue.example"), brand("Red", "panel.red.example")
	at := map[string]uuid.UUID{"first": brands.First, "blue": blue, "red": red}
	urls := map[string]string{"first": "https://panel.example.com", "blue": "https://panel.blue.example", "red": "https://panel.red.example"}

	page := h.writes("en", "Setting up mail", "How to set up mail.")
	h.writes("en", "Mail at Blue", "How mail is set up at Blue.", func(r *answersv1.SavePageRequest) { r.BrandIds = []string{blue.String()} })
	both := h.writes("en", "Mail at Blue and here", "Another one on mail.", func(r *answersv1.SavePageRequest) {
		r.BrandIds = []string{blue.String(), brands.First.String(), blue.String()}
	})
	for name, want := range map[string]string{"first": "Mail at Blue and here | Setting up mail", "blue": "Mail at Blue | Mail at Blue and here | Setting up mail", "red": "Setting up mail"} {
		ctx := brands.With(h.olga, brands.Brand{ID: at[name], URL: urls[name]})
		sorted := func(titles string) string {
			all := strings.Split(titles, " | ")
			slices.Sort(all)
			return strings.Join(all, " | ")
		}
		if got := sorted(h.finds(ctx, "en", "")); got != want {
			t.Errorf("at %s, there are %q, want %q", name, got, want)
		}
		if got := sorted(h.finds(ctx, "en", "mail")); got != want {
			t.Errorf("at %s, one finds %q, want %q", name, got, want)
		}
		_, err := h.s.ReadHelpPage(ctx, &answersv1.ReadHelpPageRequest{Slug: "mail-at-blue", Language: "en"})
		if name == "blue" {
			h.ok(err)
		} else {
			h.refuses("a page of Blue at "+name, err, connect.CodeNotFound, "")
		}
		pages, err := h.s.FindPages(ctx, "mail", "en", true, 5)
		h.ok(err)
		for _, p := range pages {
			if !strings.HasPrefix(p.Address, urls[name]+"/store/help/") {
				t.Errorf("at %s, a page is at %s", name, p.Address)
			}
		}
	}
	// In its other language, it is for the same.
	w, err := h.s.ReadWrittenPage(h.ben, &answersv1.ReadWrittenPageRequest{Id: both})
	h.ok(err)
	slug := w.GetPage().GetPage().GetSlug()
	german := h.writes("de", "Mail hier", "Mail.", func(r *answersv1.SavePageRequest) { r.Slug, r.BrandIds = slug, []string{red.String()} })
	for _, id := range []string{both, german} {
		if w, err := h.s.ReadWrittenPage(h.ben, &answersv1.ReadWrittenPageRequest{Id: id}); err != nil || !slices.Equal(w.GetPage().GetBrandIds(), []string{red.String()}) {
			t.Errorf("it is for %v, %v", w.GetPage().GetBrandIds(), err)
		}
	}
	_, err = h.s.SavePage(h.ben, &answersv1.SavePageRequest{Id: page, Title: "x", Text: "y", Subject: answersv1.PageSubject_PAGE_SUBJECT_EMAIL, BrandIds: []string{uuid.NewString()}})
	h.refuses("a brand that is none", err, connect.CodeNotFound, "no brand has this ID")
	// Whoever takes the brand away has its pages read by nobody.
	h.exec(`UPDATE brands SET removed_at = now() WHERE id = $1`, red)
	if got := h.finds(h.olga, "en", ""); strings.Contains(got, "and here") {
		t.Errorf("a page of a brand that is gone is shown: %q", got)
	}

	h.saves(h.news("For all"))
	h.saves(h.news("For Blue", func(n *answersv1.WrittenNews) { n.BrandIds = []string{blue.String()} }))
	for name, want := range map[string]string{"first": "For all*", "blue": "For Blue* | For all*"} {
		got := strings.Split(h.reads(brands.With(h.olga, brands.Brand{ID: at[name]}), "en"), " | ")
		slices.Sort(got)
		if strings.Join(got, " | ") != want {
			t.Errorf("at %s, the news are %q, want %q", name, got, want)
		}
	}
	node := h.server("first")
	anna, bernd := h.customer("Anna"), h.customer("Bernd")
	h.exec(`UPDATE organizations SET brand_id = $1 WHERE id = $2`, blue, bernd)
	h.project("a", node, &anna)
	h.project("b", node, &bernd)
	h.saves(h.news("The server of Blue moves", forServer(node), byEmail, func(n *answersv1.WrittenNews) { n.BrandIds = []string{blue.String()} }))
	h.ok(h.s.emailNews(t.Context()))
	if len(h.told[anna]) != 0 || len(h.told[bernd]) != 1 {
		t.Errorf("it went to %v", h.told)
	}
}

// TestStatusOfBrands: each brand has the status page at its own address and under its own name, also if
// there is a copy in a bucket, which has the name of the first (ADR-0067, decision 21).
func TestStatusOfBrands(t *testing.T) {
	h := newHarness(t)
	node := h.server("first")
	blue := h.one(`INSERT INTO brands (seller_id, name, host, created_at, updated_at) VALUES ((SELECT seller_id FROM brands WHERE host IS NULL), 'Blue', 'panel.blue.example', now(), now()) RETURNING id`)
	h.s.cfg.Host = nameByBrand
	h.exec(`INSERT INTO status_settings (shown) VALUES (true) ON CONFLICT (only_one) DO UPDATE SET shown = true`)
	here, there := t.Context(), brands.With(t.Context(), brands.Brand{ID: blue, Name: "Blue", URL: "https://panel.blue.example"})
	for range 2 { // the second time, they are kept
		for name, ctx := range map[string]struct{ has, not string }{"first": {"Ada Hosting", "Blue"}, "blue": {"Blue", "Ada Hosting"}} {
			at := here
			if name == "blue" {
				at = there
			}
			f, shown, err := h.s.servedFiles(at, h.now)
			if err != nil || !shown {
				t.Fatal(shown, err)
			}
			for _, b := range [][]byte{f.html, f.feed} {
				if !strings.Contains(string(b), ctx.has) || strings.Contains(string(b), ctx.not) {
					t.Errorf("the page of %s says\n%s", name, b)
				}
			}
			if name == "blue" && (strings.Contains(string(f.html)+string(f.feed), "panel.example.com") || !strings.Contains(string(f.feed), "https://panel.blue.example/status/")) {
				t.Errorf("the page of Blue leads elsewhere:\n%s", f.feed)
			}
		}
	}
	url := func(what string, ctx map[string]string) {
		t.Helper()
		for name, want := range ctx {
			at := here
			if name == "blue" {
				at = there
			}
			if got, err := StatusURL(at, h.st.Queries(), "https://panel.example.com"); err != nil || got != want {
				t.Errorf("%s: for %s, it is at %q, %v, want %q", what, name, got, err, want)
			}
		}
	}
	url("here", map[string]string{"first": "https://panel.example.com/status/", "blue": "https://panel.blue.example/status/"})
	h.exec(`INSERT INTO status_place (id, endpoint, region, bucket, access_key_id, secret_sealed, address, connected_at, right_at, version, page_at) VALUES (gen_random_uuid(), 'e', 'r', 'b', 'k', 's', 'https://ada.cloud.example/status/', now(), now(), '', now())`)
	url("in a bucket", map[string]string{"first": "https://ada.cloud.example/status/index.html", "blue": "https://panel.blue.example/status/"})

	// So does a letter about planned work.
	anna, bernd := h.customer("Anna"), h.customer("Bernd")
	h.exec(`UPDATE organizations SET brand_id = $1 WHERE id = $2`, blue, bernd)
	h.project("a", node, &anna)
	h.project("b", node, &bernd)
	page := "https://ada.cloud.example/status/index.html"
	letters := []letter{{"en", "Planned work", "How things are: " + page}}
	h.ok(h.s.store.TxPgx(t.Context(), func(tx pgx.Tx, q *db.Queries) error {
		_, err := h.s.tellCustomers(t.Context(), tx, q, []uuid.UUID{node}, []uuid.UUID{}, letters, page)
		return err
	}))
	if !strings.Contains(h.told[anna][0], page) || strings.Contains(h.told[bernd][0], "ada.cloud") || !strings.Contains(h.told[bernd][0], "https://panel.example.com/status/") {
		t.Errorf("they read %v", h.told) // its address becomes that of the brand as the email goes out
	}
}

// nameByBrand is how people know the host at an address.
func nameByBrand(ctx context.Context, q *db.Queries, of uuid.UUID) (suspend.Host, error) {
	s, err := brands.SellerFor(ctx, q, db.Seller{LegalName: "Ada Hosting"}, of)
	return suspend.Host{Name: cmp.Or(s.TradeName, s.LegalName), Language: "en"}, err
}
