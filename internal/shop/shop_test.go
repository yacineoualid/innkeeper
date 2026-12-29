// SPDX-License-Identifier: AGPL-3.0-only

package shop

import (
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"

	salesv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/sales/v1"
	shopv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/shop/v1"
	"github.com/yacineoualid/innkeeper/internal/access"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/sales"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
	"github.com/yacineoualid/innkeeper/internal/store/storetest"
)

type harness struct {
	t     *testing.T
	st    *store.Store
	s     *Service
	sales *sales.Service
	now   time.Time
	ctx   context.Context

	relay, place bool
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	h := &harness{t: t, st: storetest.New(t), now: time.Date(2027, 1, 4, 10, 0, 0, 0, time.UTC)}
	clock := func() time.Time { return h.now }
	log := slog.New(slog.DiscardHandler)
	h.sales = sales.New(h.st, sales.Config{Now: clock, Access: access.New(h.st, nil), PublicURL: "https://panel.example.com"}, log)
	h.s = New(h.st, Config{
		Now: clock, PublicURL: "https://panel.example.com",
		Emails:   func(context.Context, *db.Queries) (bool, error) { return h.relay, nil },
		HasPlace: func(context.Context, *db.Queries) (bool, error) { return h.place, nil },
	}, log)
	h.exec(`UPDATE installation SET profile = 'commercial_shared', setup_finished_at = now()`)
	id := h.one(`INSERT INTO users (email, name, webauthn_handle) VALUES ('ada@example.com', 'Ada', 'a') RETURNING id`)
	h.ctx = auth.WithPrincipal(t.Context(), &auth.Principal{UserID: id, SessionID: uuid.New(), Name: "Ada", Role: auth.RoleBilling})
	return h
}

func (h *harness) exec(sql string, args ...any) {
	h.t.Helper()
	if _, err := h.st.Pool().Exec(h.t.Context(), sql, args...); err != nil {
		h.t.Fatalf("%s: %v", sql, err)
	}
}

func (h *harness) one(sql string, args ...any) uuid.UUID {
	h.t.Helper()
	var id uuid.UUID
	if err := h.st.Pool().QueryRow(h.t.Context(), sql, args...).Scan(&id); err != nil {
		h.t.Fatalf("%s: %v", sql, err)
	}
	return id
}

func (h *harness) ok(what string, err error) {
	h.t.Helper()
	if err != nil {
		h.t.Fatalf("%s: %v", what, err)
	}
}

// missing is what the shop still needs, by what it is. What is only advice begins with "(".
func (h *harness) missing() (map[string]string, bool) {
	h.t.Helper()
	res, err := h.s.ReadShop(h.ctx, &shopv1.ReadShopRequest{})
	h.ok("read the shop", err)
	out := map[string]string{}
	for _, n := range res.GetNeeds() {
		if n.GetMet() != (n.GetMissing() == "") {
			h.t.Errorf("%v is there: %v, and yet: %q", n.GetKind(), n.GetMet(), n.GetMissing())
		}
		if n.GetMet() {
			continue
		}
		words := n.GetMissing()
		if n.GetAdvice() {
			words = "(" + words + ")"
		}
		out[strings.ToLower(strings.TrimPrefix(n.GetKind().String(), "NEED_KIND_"))] = words
	}
	return out, res.GetReady()
}

// want compares what is missing.
func (h *harness) want(when string, want map[string]string, wantReady bool) {
	h.t.Helper()
	got, ready := h.missing()
	for kind, words := range want {
		if got[kind] != words {
			h.t.Errorf("%s: of %s it says %q, want %q", when, kind, got[kind], words)
		}
	}
	for kind, words := range got {
		if _, ok := want[kind]; !ok {
			h.t.Errorf("%s: it misses %s: %q", when, kind, words)
		}
	}
	if ready != wantReady {
		h.t.Errorf("%s: ready: %v", when, ready)
	}
}

func (h *harness) sells(country string, change func(*salesv1.Seller)) {
	h.t.Helper()
	seller := &salesv1.Seller{
		LegalName: "Ada Hosting", Address: &salesv1.PostalAddress{Lines: []string{"Musterstraße 1"}, Postcode: "10115", City: "Berlin", Country: country},
		Currency: "EUR", Email: "hello@example.com", Phone: "+49 30 123456", Bank: &salesv1.BankAccount{Number: "DE89370400440532013000"},
	}
	if change != nil {
		change(seller)
	}
	_, err := h.sales.SaveSeller(h.ctx, &salesv1.SaveSellerRequest{Seller: seller})
	h.ok("save the seller", err)
}

func (h *harness) text(name string, role salesv1.TermsRole, words ...*salesv1.TermsWords) string {
	h.t.Helper()
	res, err := h.sales.CreateTerms(h.ctx, &salesv1.CreateTermsRequest{Name: name, Role: role, Version: &salesv1.NewVersion{Body: "Be kind.", Words: words}})
	h.ok("add "+name, err)
	return res.GetTerms().GetId()
}

func (h *harness) hosting(name, currency string, words ...*salesv1.ProductWords) {
	h.t.Helper()
	plan := h.one(`INSERT INTO plans (name, created_at, updated_at) VALUES ($1, now(), now()) RETURNING id`, name)
	_, err := h.sales.CreateProduct(h.ctx, &salesv1.CreateProductRequest{
		Kind: salesv1.ProductKind_PRODUCT_KIND_HOSTING, Details: &salesv1.ProductDetails{Name: name, Shelf: salesv1.Shelf_SHELF_ON_SALE, PlanId: plan.String(), Words: words},
		Prices: []*salesv1.NewPrice{{Period: salesv1.Period_PERIOD_MONTH, Amount: &salesv1.Money{Units: 500, Currency: currency}, TaxIncluded: true}},
	})
	h.ok("add "+name, err)
}

// TestReadShop goes from an empty installation to one whose shop could open.
func TestReadShop(t *testing.T) {
	h := newHarness(t)
	none := "You have no text for this yet."
	want := map[string]string{
		"seller": "Nobody sells yet.", "taxes": "Say first who sells.", "product": "No hosting is on sale.", "payment": "There is no bank account on your bills, and no payment service.",
		"email": "Innkeeper cannot send emails yet.", "server": "There is no server for sites.",
		"terms": none, "privacy": none, "withdrawal": none, "provider": none, "data": "(" + none + ")", "accessibility": "(" + none + ")",
		"renewals": "You write each bill yourself, also for what renews.", "backups": "(Nothing is backed up: there is no place for it.)",
		"site_addresses": "(Until they have a domain, new sites are at sslip.io, which somebody else runs.)",
	}
	h.want("at first", want, false)

	h.sells("DE", func(s *salesv1.Seller) { s.Email, s.Phone, s.Bank = "", "", nil })
	want["seller"], want["taxes"] = "Customers must know your email address and telephone number.", "Nobody said yet how you stand with the tax office."
	h.want("with a seller whom nobody can reach", want, false)
	h.sells("DE", nil)
	delete(want, "seller")
	delete(want, "payment")
	_, err := h.sales.SaveTaxes(h.ctx, &salesv1.SaveTaxesRequest{Settings: &salesv1.TaxSettings{Status: salesv1.TaxStatus_TAX_STATUS_REGISTERED}})
	h.ok("say how taxes are", err)
	delete(want, "taxes")
	h.want("with who sells, and how they are taxed", want, false)

	h.hosting("Overseas", "USD")
	want["product"], want["languages"] = "Hosting is on sale, but nothing of it has a price in your currency.", "(In one language only: Overseas.)"
	h.want("with a price in dollars", want, false)
	h.hosting("Small", "EUR", &salesv1.ProductWords{Language: "de", Name: "Klein"})
	delete(want, "product")
	h.want("with something to sell", want, false)

	h.exec(`INSERT INTO billing_settings (seller_id, due_days, footer, automatic, updated_at) SELECT id, 14, '', true, now() FROM sellers`)
	delete(want, "renewals")
	h.want("with bills that come by themselves", want, false)

	node := h.one(`INSERT INTO nodes (id, name, roles, enrolled_at, cert_serial, cert_expires_at, facts, last_seen_at) VALUES (gen_random_uuid(), 'n', '{web}', $1, 's', $1, '{}', $1) RETURNING id`, h.now.Add(-time.Hour))
	want["server"] = "No server for sites answers now."
	h.want("with a server that is off", want, false)
	h.exec(`UPDATE nodes SET last_seen_at = $2 WHERE id = $1`, node, h.now)
	h.relay, h.place = true, true
	delete(want, "server")
	delete(want, "email")
	delete(want, "backups")
	h.exec(`INSERT INTO new_sites (seller_id, domain, updated_at) VALUES ((SELECT seller_id FROM brands WHERE host IS NULL), 'sites.example.com', now())`)
	want["site_addresses"] = "(*.sites.example.com does not lead here yet.)"
	h.want("with a server, emails and backups", want, false)
	h.exec(`UPDATE new_sites SET leads_here = true`)
	delete(want, "site_addresses")

	h.text("Terms of service", salesv1.TermsRole_TERMS_ROLE_TERMS)
	h.text("Privacy", salesv1.TermsRole_TERMS_ROLE_PRIVACY, &salesv1.TermsWords{Language: "de", Name: "Datenschutz", Body: "Wir merken uns wenig."})
	h.text("Provider", salesv1.TermsRole_TERMS_ROLE_PROVIDER)
	h.text("House rules", salesv1.TermsRole_TERMS_ROLE_OTHER)
	delete(want, "terms")
	delete(want, "privacy")
	delete(want, "provider")
	want["languages"] = "(In one language only: Overseas, Terms of service, Provider.)"
	h.want("without how to withdraw", want, false)
	id := h.text("Withdrawing", salesv1.TermsRole_TERMS_ROLE_WITHDRAWAL)
	delete(want, "withdrawal")
	want["languages"] = "(In one language only: Overseas, Terms of service, Withdrawing, and 1 more.)"
	h.want("with all that nobody can do without", want, true)

	// One that is retired is not there any more, though it is kept: somebody agreed to it.
	h.exec(`INSERT INTO agreements (version_id, customer_name, user_name, user_email, agreed_at) SELECT id, 'Annas Bakery', 'Anna', 'anna@example.com', now() FROM term_versions WHERE terms_id = $1`, id)
	_, err = h.sales.RetireTerms(h.ctx, &salesv1.RetireTermsRequest{TermsId: id})
	h.ok("retire a text", err)
	want["withdrawal"], want["languages"] = none, "(In one language only: Overseas, Terms of service, Provider.)"
	h.want("after it was retired", want, false)
	h.text("From tomorrow on", salesv1.TermsRole_TERMS_ROLE_WITHDRAWAL)
	h.now = h.now.Add(-time.Minute)
	want["withdrawal"] = "“From tomorrow on” does not hold yet."
	got, _ := h.missing()
	if got["withdrawal"] != want["withdrawal"] {
		t.Errorf("of a text that does not hold yet it says %q", got["withdrawal"])
	}
}

// TestElsewhere: what the law of the EU wants is advice for a host in the USA.
func TestElsewhere(t *testing.T) {
	for country, must := range map[string]bool{"DE": true, "GB": true, "NO": true, "US": false, "CH": false} {
		h := newHarness(t)
		h.sells(country, func(s *salesv1.Seller) {
			s.Phone, s.Bank = "", nil
			if country == "US" {
				s.Address.Region = "NY"
			}
		})
		got, _ := h.missing()
		for _, kind := range []string{"withdrawal", "provider"} {
			if strings.HasPrefix(got[kind], "(") == must {
				t.Errorf("%s: %s is %q", country, kind, got[kind])
			}
		}
		if (got["seller"] != "") != must {
			t.Errorf("%s: without a telephone number it says %q", country, got["seller"])
		}
	}
}

// TestPaymentService: an account for trying out is not enough, and one that does not answer is
// none.
func TestPaymentService(t *testing.T) {
	h := newHarness(t)
	h.sells("DE", func(s *salesv1.Seller) { s.Bank = nil })
	h.exec(`INSERT INTO payment_services (id, seller_id, service, account_id, account_name, country, real, public_key, key_sealed, key_hint, missing, checked_at, connected_at)
		SELECT gen_random_uuid(), id, 'stripe', 'acct_1', 'Ada', 'DE', false, 'pk', 'x', 'x', '{}', now(), now() FROM sellers`)
	for _, tc := range []struct{ change, want string }{
		{`SELECT 1`, "Only an account for trying out is connected: no money moves with it."},
		{`UPDATE payment_services SET real = true`, ""},
		{`UPDATE payment_services SET problem = 'the key was taken back', problem_since = now()`, "Your payment service does not answer as it should."},
		{`UPDATE payment_services SET key_sealed = NULL, disconnected_at = now()`, "There is no bank account on your bills, and no payment service."},
	} {
		h.exec(tc.change)
		if got, _ := h.missing(); got["payment"] != tc.want {
			t.Errorf("after %s it says %q, want %q", tc.change, got["payment"], tc.want)
		}
	}
}

func TestAddressMissing(t *testing.T) {
	for public, ok := range map[string]bool{
		"https://panel.example.com": true, "https://panel.example.com:8443": true, "https://203.0.113.5:8443": false, "https://[2001:db8::1]": false,
		"https://localhost:8443": false, "http://panel.example.com": false, "": false,
	} {
		if got := addressMissing(public); (got == "") != ok {
			t.Errorf("%q: %q", public, got)
		}
	}
}

func TestClosedWhereNothingIsSold(t *testing.T) {
	h := newHarness(t)
	h.exec(`UPDATE installation SET profile = 'personal_shared'`)
	if _, err := h.s.ReadShop(h.ctx, &shopv1.ReadShopRequest{}); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("it says %v", err)
	}
}
