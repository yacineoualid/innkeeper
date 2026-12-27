// SPDX-License-Identifier: AGPL-3.0-only

package sales

import (
	"strings"
	"testing"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"

	salesv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/sales/v1"
)

// speaks has bills come in a language: that is the host's usual one.
func (h *harness) speaks(language string) {
	h.t.Helper()
	h.exec(`INSERT INTO billing_settings (seller_id, due_days, footer, language, time_zone, updated_at) SELECT id, 14, '', $1, '', now() FROM sellers
		ON CONFLICT (seller_id) DO UPDATE SET language = excluded.language`, language)
}

func (h *harness) sells() {
	h.t.Helper()
	_, err := h.s.SaveSeller(h.ctx, &salesv1.SaveSellerRequest{Seller: seller()})
	h.ok("save the seller", err)
}

// TestProductInTwoLanguages: what a product is called in another language is kept, changed and
// taken away with it.
func TestProductInTwoLanguages(t *testing.T) {
	h := newHarness(t)
	h.sells()
	german := &salesv1.ProductWords{Language: "de", Name: "Kleines Hosting", Description: "Für eine Website."}
	in := h.hosting("Small hosting", salesv1.Shelf_SHELF_PREPARING)
	in.Details.Words = []*salesv1.ProductWords{german}
	made, err := h.s.CreateProduct(h.ctx, in)
	h.ok("make a product", err)
	p := made.GetProduct()
	if w := p.GetWords(); p.GetLanguage() != "en" || len(w) != 1 || w[0].GetLanguage() != "de" || w[0].GetName() != "Kleines Hosting" || w[0].GetDescription() != "Für eine Website." {
		t.Errorf("it is in %s, and has %v", p.GetLanguage(), w)
	}
	if d := h.audited("sales.product_created"); d["name_de"] != "Kleines Hosting" {
		t.Errorf("the audit log has %v", d)
	}
	for words, w := range map[string][]*salesv1.ProductWords{
		"English and German for now":    {{Language: "fr", Name: "Petit"}},
		"enter the name in German":      {{Language: "de"}},
		"two texts in the same":         {german, german},
		"described in English already":  {{Language: "en", Name: "Small"}},
		"more than 80 characters":       {{Language: "de", Name: strings.Repeat("ü", 81)}},
		"the description in German has": {{Language: "de", Name: "Klein", Description: strings.Repeat("ü", 2001)}},
	} {
		in.Details.Words = w
		_, err := h.s.UpdateProduct(h.ctx, &salesv1.UpdateProductRequest{Id: p.GetId(), Details: in.GetDetails()})
		h.code(words, err, connect.CodeInvalidArgument, words)
	}

	// The host writes bills in German from now on. What was written in English stays that.
	h.speaks("de")
	in.Details.Words = []*salesv1.ProductWords{{Language: "de", Name: "Klein"}}
	changed, err := h.s.UpdateProduct(h.ctx, &salesv1.UpdateProductRequest{Id: p.GetId(), Details: in.GetDetails()})
	h.ok("change it", err)
	if c := changed.GetProduct(); c.GetLanguage() != "en" || c.GetWords()[0].GetName() != "Klein" || c.GetWords()[0].GetDescription() != "" {
		t.Errorf("after the change it has %v", c)
	}
	in = h.hosting("Groß", salesv1.Shelf_SHELF_PREPARING)
	made, err = h.s.CreateProduct(h.ctx, in)
	h.ok("make another one", err)
	if made.GetProduct().GetLanguage() != "de" {
		t.Errorf("the new one is in %s", made.GetProduct().GetLanguage())
	}
}

// TestCustomersReadTheirLanguage: a customer sees the names that are on their bills, and the
// host's own words where there are no others.
func TestCustomersReadTheirLanguage(t *testing.T) {
	h := newHarness(t)
	h.sells()
	customer := h.one(`INSERT INTO organizations (name, kind) VALUES ('Annas Bakery', 'customer') RETURNING id`)
	give := func(name string, words ...*salesv1.ProductWords) {
		t.Helper()
		in := h.hosting(name, salesv1.Shelf_SHELF_ON_REQUEST, price(salesv1.Period_PERIOD_MONTH, 500, "EUR"))
		in.Details.Description, in.Details.Words = "For "+name+".", words
		in.Details.PlanId = h.one(`INSERT INTO plans (name, created_at, updated_at) VALUES ($1, now(), now()) RETURNING id`, "Plan "+name).String()
		made, err := h.s.CreateProduct(h.ctx, in)
		h.ok("make "+name, err)
		_, err = h.s.StartSubscription(h.ctx, &salesv1.StartSubscriptionRequest{CustomerId: customer.String(), ProductId: made.GetProduct().GetId(), PriceId: made.GetProduct().GetPrices()[0].GetId()})
		h.ok("give "+name, err)
	}
	give("Small", &salesv1.ProductWords{Language: "de", Name: "Klein", Description: "Für Kleines."})
	give("Middle", &salesv1.ProductWords{Language: "de", Name: "Mittel"})
	give("Big")
	read := func() string {
		t.Helper()
		res, err := h.s.ListSubscriptions(h.ctx, &salesv1.ListSubscriptionsRequest{CustomerId: customer.String()})
		h.ok("list what they have", err)
		all := map[string]string{}
		for _, s := range res.GetSubscriptions() {
			all[s.GetPlanName()] = s.GetProductName() + ": " + s.GetProductDescription()
		}
		return all["Plan Small"] + " " + all["Plan Middle"] + " " + all["Plan Big"]
	}
	english, german := "Small: For Small. Middle: For Middle. Big: For Big.", "Klein: Für Kleines. Mittel: For Middle. Big: For Big."
	if got := read(); got != english {
		t.Errorf("they read %q", got)
	}
	h.speaks("de")
	if got := read(); got != german {
		t.Errorf("a host who writes in German has them read %q", got)
	}
	h.exec(`INSERT INTO buyers (customer_id, firm, name, address_lines, postcode, city, region, country, email, tax_number, number_state, language, created_at, updated_at) VALUES ($1, false, 'Somebody', '{Bread Street 2}', '', 'London', '', 'GB', '', '', 'none', 'en', now(), now())`, customer)
	if got := read(); got != english {
		t.Errorf("a customer who reads English reads %q", got)
	}
}

// TestTermsInTwoLanguages: a version is published in both, and neither changes afterwards.
func TestTermsInTwoLanguages(t *testing.T) {
	h := newHarness(t)
	h.sells()
	german := &salesv1.TermsWords{Language: "de", Name: "AGB", Body: "Sei freundlich."}
	made, err := h.s.CreateTerms(h.ctx, &salesv1.CreateTermsRequest{
		Name: "Terms of service", Role: salesv1.TermsRole_TERMS_ROLE_TERMS, Version: &salesv1.NewVersion{Body: "Be kind.", Words: []*salesv1.TermsWords{german}},
	})
	h.ok("add a text", err)
	terms := made.GetTerms()
	v := terms.GetVersions()[0]
	if terms.GetRole() != salesv1.TermsRole_TERMS_ROLE_TERMS || v.GetLanguage() != "en" || len(v.GetLanguages()) != 1 || v.GetLanguages()[0] != "de" {
		t.Errorf("made %v", terms)
	}
	text, err := h.s.ReadTermsVersion(h.ctx, &salesv1.ReadTermsVersionRequest{VersionId: v.GetId()})
	h.ok("read it", err)
	if w := text.GetWords(); text.GetLanguage() != "en" || text.GetBody() != "Be kind." || len(w) != 1 || w[0].GetName() != "AGB" || w[0].GetBody() != "Sei freundlich." {
		t.Errorf("it says %v", text)
	}
	if _, err := h.st.Pool().Exec(t.Context(), `UPDATE term_words SET body = 'Zahl alles.'`); err == nil || !strings.Contains(err.Error(), "never changes") {
		t.Errorf("the German text was changed: %v", err)
	}
	for words, w := range map[string][]*salesv1.TermsWords{
		"in the other language, too":    {{Language: "de", Name: "AGB"}},
		"enter the name in German":      {{Language: "de", Body: "x"}},
		"two texts in the same":         {german, german},
		"in English, your usual":        {{Language: "en", Name: "Terms", Body: "x"}},
		"English and German for now":    {{Language: "nl", Name: "x", Body: "x"}},
		"the text in German has more t": {{Language: "de", Name: "AGB", Body: strings.Repeat("ü", 200_001)}},
	} {
		_, err := h.s.AddTermsVersion(h.ctx, &salesv1.AddTermsVersionRequest{TermsId: terms.GetId(), Version: &salesv1.NewVersion{Body: "Be kind.", Words: w}})
		h.code(words, err, connect.CodeInvalidArgument, words)
	}
	list, err := h.s.ListTerms(h.ctx, &salesv1.ListTermsRequest{})
	h.ok("list them", err)
	if n := len(list.GetTerms()[0].GetVersions()); n != 1 {
		t.Errorf("a version that was refused is there: %d", n)
	}
}

// TestTermsRoles: there is one text of each kind, and any number of others.
func TestTermsRoles(t *testing.T) {
	h := newHarness(t)
	h.sells()
	add := func(name string, role salesv1.TermsRole) (*salesv1.Terms, error) {
		res, err := h.s.CreateTerms(h.ctx, &salesv1.CreateTermsRequest{Name: name, Role: role, Version: &salesv1.NewVersion{Body: "x"}})
		return res.GetTerms(), err
	}
	terms, err := add("Terms", salesv1.TermsRole_TERMS_ROLE_TERMS)
	h.ok("add the terms", err)
	_, err = add("Terms, again", salesv1.TermsRole_TERMS_ROLE_TERMS)
	h.code("a second text for the same", err, connect.CodeAlreadyExists, "you have a text for that, “Terms”")
	house, err := add("House rules", salesv1.TermsRole_TERMS_ROLE_UNSPECIFIED)
	h.ok("add another one", err)
	if house.GetRole() != salesv1.TermsRole_TERMS_ROLE_OTHER {
		t.Errorf("it is %v", house.GetRole())
	}
	_, err = add("More rules", salesv1.TermsRole_TERMS_ROLE_OTHER)
	h.ok("add one more", err)

	set := func(t *salesv1.Terms, role salesv1.TermsRole) error {
		_, err := h.s.SetTermsRole(h.ctx, &salesv1.SetTermsRoleRequest{TermsId: t.GetId(), Role: role})
		return err
	}
	h.code("two of a kind", set(house, salesv1.TermsRole_TERMS_ROLE_TERMS), connect.CodeAlreadyExists, "you have a text for that")
	h.code("something unknown", set(house, 99), connect.CodeInvalidArgument, "say what the text is")
	h.ok("say again what it is", set(terms, salesv1.TermsRole_TERMS_ROLE_TERMS))
	before := h.events()
	h.ok("say what another one is", set(house, salesv1.TermsRole_TERMS_ROLE_DATA))
	if d := h.audited("sales.terms_role_set"); h.events() != before+1 || d["name"] != "House rules" || d["role"] != "data" {
		t.Errorf("the audit log has %v", d)
	}
	// Somebody agreed to them, so they are kept.
	h.exec(`INSERT INTO agreements (version_id, customer_name, user_name, user_email, agreed_at) SELECT id, 'Annas Bakery', 'Anna', 'anna@example.com', now() FROM term_versions WHERE terms_id = $1`, terms.GetId())
	_, err = h.s.RetireTerms(h.ctx, &salesv1.RetireTermsRequest{TermsId: terms.GetId()})
	h.ok("retire the terms", err)
	_, err = add("New terms", salesv1.TermsRole_TERMS_ROLE_TERMS)
	h.ok("add new ones in their place", err)
	h.code("of what is gone", set(terms, salesv1.TermsRole_TERMS_ROLE_OTHER), connect.CodeNotFound, "no such text")
}

// TestDraftTerms: Innkeeper has the text of the law for withdrawing, and none for the rest.
func TestDraftTerms(t *testing.T) {
	h := newHarness(t)
	draft := func(role salesv1.TermsRole) ([]*salesv1.TermsWords, error) {
		res, err := h.s.DraftTerms(h.ctx, &salesv1.DraftTermsRequest{Role: role})
		return res.GetWords(), err
	}
	_, err := draft(salesv1.TermsRole_TERMS_ROLE_WITHDRAWAL)
	h.code("without a seller", err, connect.CodeFailedPrecondition, "say first who sells")
	h.sells()
	_, err = draft(salesv1.TermsRole_TERMS_ROLE_TERMS)
	h.code("terms of service", err, connect.CodeNotFound, "it has to fit your business")
	for _, usual := range []string{"en", "de"} {
		h.speaks(usual)
		all, err := draft(salesv1.TermsRole_TERMS_ROLE_WITHDRAWAL)
		h.ok("draft how to withdraw", err)
		if len(all) != 2 || all[0].GetLanguage() != usual {
			t.Fatalf("with %s there are %v", usual, all)
		}
		for _, w := range all {
			country := map[string]string{"en": "Germany", "de": "Deutschland"}[w.GetLanguage()]
			if !strings.Contains(w.GetBody(), "(Ada Hosting GmbH, Musterstraße 1, 10115 Berlin, "+country+", +49 30 1234567, bills@example.com)") || !strings.Contains(w.GetBody(), "https://panel.example.com/withdraw") {
				t.Errorf("in %s it says %s", w.GetLanguage(), w.GetBody())
			}
		}
		// It can be published as it is.
		_, err = h.s.CreateTerms(h.ctx, &salesv1.CreateTermsRequest{Name: "How to withdraw " + uuid.NewString(), Version: &salesv1.NewVersion{Body: all[0].GetBody(), Words: all[1:]}})
		h.ok("publish it", err)
	}
}
