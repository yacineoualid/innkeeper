// SPDX-License-Identifier: AGPL-3.0-only

package corecmd

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	optionsv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/options/v1"
	"github.com/yacineoualid/innkeeper/internal/auth"
)

// The tests here go through every method about sales (ADR-0069): it says whose sales it is about, and what it
// answers is of that firm alone.

// about reports whether a method is about what somebody sells.
func (m method) sells() bool {
	return m.rule.Permission == auth.PermSalesRead || m.rule.Permission == auth.PermSalesManage
}

// ofNobody are the methods about sales that name no firm, and why.
var ofNobody = map[string]string{
	"ListSellers": "all firms",
}

// ofFirst are services about what only the first firm does.
var ofFirst = map[string]string{"innkeeper.domain.v1": "only the first one sells domains"}

func TestSalesNameAFirm(t *testing.T) {
	seen, names := 0, map[string]bool{}
	for _, m := range contract() {
		if !m.sells() {
			continue
		}
		seen++
		why := ofNobody[m.name()] + ofFirst[string(m.desc.ParentFile().Package())]
		if ofNobody[m.name()] != "" {
			names[m.name()] = true
		}
		if got := auth.NamesSeller(m.desc); got == (why != "") && !strings.HasPrefix(string(m.desc.ParentFile().Package()), "innkeeper.domain.") {
			t.Errorf("%s names a firm: %v, and why not: %q", m.desc.FullName(), got, why)
		}
	}
	if seen < 80 || len(names) != len(ofNobody) {
		t.Errorf("%d methods are about sales, and %v name no firm", seen, names)
	}
}

// firm adds one of everything that a firm has. Each of its things says its name.
func (h *hotel) firm(name string, seller, brand uuid.UUID) things {
	h.t.Helper()
	customer := h.one(`INSERT INTO organizations (name, kind, brand_id, reseller_id) VALUES ($1, 'customer', $2, (SELECT reseller_id FROM brands WHERE id = $2)) RETURNING id`, name+" customer", brand)
	project := h.one(`INSERT INTO hosting_accounts (name, node_id, cpu_percent, memory_bytes, processes, created_at, updated_at, customer_id)
		VALUES ($1, $2, 100, 1073741824, 100, now(), now(), $3) RETURNING id`, strings.ToLower(name)+"site", h.node, customer)
	product := h.one(`INSERT INTO products (seller_id, kind, name, shelf, created_at, updated_at) VALUES ($1, 'other', $2, 'on_sale', now(), now()) RETURNING id`, seller, name+" product")
	price := func(amount int) uuid.UUID {
		return h.one(`INSERT INTO product_prices (product_id, currency, period, amount, setup, tax_included, created_at) VALUES ($1, 'EUR', $3, $2, 0, true, now()) RETURNING id`,
			product, amount, map[bool]string{true: "month", false: "year"}[amount < 1000])
	}
	first, second := price(500), price(5000)
	bill := h.one(`INSERT INTO invoices (seller_id, customer_id, kind, number, issued_at, issued_on, due_at, due_on, currency, net, tax, gross, language, parties, created_at, updated_at)
		VALUES ($1, $2, 'invoice', $3, now(), current_date, now() + interval '14 days', current_date + 14, 'EUR', 420, 80, 500, 'en', jsonb_build_object('buyer', jsonb_build_object('name', $3::text)), now(), now()) RETURNING id`,
		seller, customer, name+"-1")
	return things{
		optionsv1.Names_NAMES_SELLER: seller.String(), optionsv1.Names_NAMES_CUSTOMER: customer.String(), optionsv1.Names_NAMES_PROJECT: project.String(),
		optionsv1.Names_NAMES_PRODUCT: product.String(), optionsv1.Names_NAMES_PRICE: first.String(), optionsv1.Names_NAMES_INVOICE: bill.String(),
		optionsv1.Names_NAMES_VOUCHER: h.one(`INSERT INTO vouchers (seller_id, code, kind, percent, new_only, note, created_at) VALUES ($1, 'SAVE', 'percent', 5000, true, $2, now()) RETURNING id`, seller, name+" note").String(),
		optionsv1.Names_NAMES_TERMS:   h.one(`INSERT INTO terms (seller_id, name, role, created_at) VALUES ($1, $2, 'other', now()) RETURNING id`, seller, name+" terms").String(),
		optionsv1.Names_NAMES_TAX_RATE: h.one(`INSERT INTO tax_rates (seller_id, country, region, name, rate, firms, holds_from, created_at) VALUES ($1, 'CH', '', $2, 8100, false, '2024-01-01', now()) RETURNING id`,
			seller, name+" tax").String(),
		optionsv1.Names_NAMES_SUBSCRIPTION: h.one(`INSERT INTO subscriptions (customer_id, product_id, price_id, started_at) VALUES ($1, $2, $3, now()) RETURNING id`, customer, product, first).String(),
		optionsv1.Names_NAMES_BANK_ENTRY: h.one(`INSERT INTO bank_entries (seller_id, key, booked_on, currency, amount, payer, payer_account, reference, text, loaded_at)
			VALUES ($1, 'k', current_date, 'EUR', 100, $2, '', '', '', now()) RETURNING id`, seller, name+" payer").String(),
		optionsv1.Names_NAMES_ORDER: h.one(`INSERT INTO orders (seller_id, brand_id, number, customer_id, again, product_id, price_id, buyer, language, currency, gross, facts, agreed, real, state, created_at, looked_at, ended_at)
			VALUES ($1, $2, $3, gen_random_uuid(), false, $4, $5, jsonb_build_object('name', $3::text), 'en', 'EUR', 500, '{}', '[]', true, 'dropped', now(), now(), now()) RETURNING id`, seller, brand, name+"-A1", product, first).String(),
		optionsv1.Names_NAMES_CANCELLATION: h.one(`INSERT INTO cancellations (seller_id, brand_id, received_at, extraordinary, reason, name, identity, contract, email, language, state)
			VALUES ($1, $2, now(), false, '', $3, '', 'hosting', 'x@customers.example', 'en', 'open') RETURNING id`, seller, brand, name+" cancels").String(),
		optionsv1.Names_NAMES_WITHDRAWAL: h.one(`INSERT INTO withdrawals (seller_id, brand_id, received_at, how, name, contract, email, language, state)
			VALUES ($1, $2, now(), 'page', $3, 'hosting', 'x@customers.example', 'en', 'open') RETURNING id`, seller, brand, name+" withdraws").String(),
		optionsv1.Names_NAMES_PRICE_CHANGE: h.one(`INSERT INTO price_changes (from_price_id, to_price_id, starts_on, created_at) VALUES ($1, $2, current_date + 60, now()) RETURNING id`, first, second).String(),
		optionsv1.Names_NAMES_MOVEMENT: h.one(`WITH m AS (INSERT INTO ledger_movements (seller_id, kind, customer_id, happened_at, created_at, note, key) VALUES ($1, 'received', $2, now(), now(), $3, $3) RETURNING id),
			e AS (INSERT INTO ledger_entries (movement_id, account, currency, amount) SELECT m.id, x.account, 'EUR', x.amount FROM m, (VALUES ('bank', 100), ('cash', -100)) x (account, amount)) SELECT id FROM m`,
			seller, customer, name+" payment").String(),
		optionsv1.Names_NAMES_UNWELCOME: h.one(`INSERT INTO unwelcome (seller_id, kind, value, reason, created_at) VALUES ($1, 'email', 'x@bad.example', $2, now()) RETURNING id`, seller, name+" reason").String(),
	}
}

// twoFirms adds a second firm, as the staff do it, and one of everything of each.
func twoFirms(t *testing.T) (h *hotel, red, blue things) {
	t.Helper()
	h, _, _, _ = newHotel(t)
	h.exec(`UPDATE installation SET profile = 'commercial_shared'`)
	h.one(`UPDATE sellers SET (legal_name, address_lines, city, country, currency) = ROW('Red GmbH', '{Weg 1}', 'Berlin', 'DE', 'EUR') RETURNING id`)
	brand := h.one(`INSERT INTO brands (seller_id, name, host, email, created_at, updated_at) VALUES ((SELECT id FROM sellers), 'Blue Hosting', 'panel.blue.example', '', now(), now()) RETURNING id`)
	first := h.one(`SELECT id FROM brands WHERE host IS NULL`)
	var added struct{ Seller struct{ ID string } }
	h.as("olive", "AddSeller", map[string]any{
		"brandId": brand.String(), "seller": map[string]any{"legalName": "Blue Ltd", "currency": "EUR", "address": map[string]any{"lines": []string{"Quay 2"}, "city": "Dublin", "country": "IE"}},
	}, &added)
	seller, err := uuid.Parse(added.Seller.ID)
	if err != nil {
		t.Fatal(err)
	}
	return h, h.firm("Red", h.one(`SELECT seller_id FROM brands WHERE host IS NULL`), first), h.firm("Blue", seller, brand)
}

// as calls a method as somebody, and reads its answer.
func (h *hotel) as(who, name string, body any, out any) answer {
	h.t.Helper()
	b, err := json.Marshal(body)
	if err != nil {
		h.t.Fatal(err)
	}
	all := contract()
	i := slices.IndexFunc(all, func(m method) bool { return m.name() == name })
	if i < 0 {
		h.t.Fatalf("there is no method %s", name)
	}
	a := h.call(who, all[i], b)
	if out == nil {
		return a
	}
	if a.code != "" {
		h.t.Fatalf("%s: %s: %s", name, a.code, a.message)
	}
	if err := json.Unmarshal([]byte(a.body), out); err != nil {
		h.t.Fatal(err)
	}
	return a
}

// TestSalesOfAFirm calls each method about sales with the things of one firm of two: nothing in its answer is
// of the other one, and with things of both, it does nothing.
func TestSalesOfAFirm(t *testing.T) {
	h, red, blue := twoFirms(t)
	const two = "that is about two firms that sell here: each has its own customers, products and bills"
	read, mixed := 0, map[optionsv1.Names]bool{}
	for _, m := range contract() {
		if !m.sells() || ofNobody[m.name()] != "" || ofFirst[string(m.desc.ParentFile().Package())] != "" {
			continue
		}
		// Things of one firm, and one of the other: whichever it is.
		ones := slices.DeleteFunc(slices.Compact(slices.Sorted(slices.Values(m.names))), func(n optionsv1.Names) bool { return n < optionsv1.Names_NAMES_SELLER })
		for _, n := range ones {
			if len(ones) < 2 {
				continue
			}
			both := maps.Clone(blue)
			both[n] = red[n]
			if a := h.call("olive", m, request(t, m, both)); a.code != "invalid_argument" || a.message != two {
				t.Errorf("%s with %s of another firm = %+v", m.name(), n, a)
			}
			mixed[n] = true
		}
		if m.rule.Permission != auth.PermSalesRead {
			continue
		}
		// What answers to a request that names nothing is about the first firm. There has to be a way to ask it
		// about another one.
		needs := h.call("olive", m, []byte("{}")).code != ""
		if !needs && !slices.Contains(ones, optionsv1.Names_NAMES_SELLER) {
			t.Errorf("%s answers without anything that says for whom, and nobody can ask it for another firm", m.name())
		}
		for _, x := range []struct {
			name, other string
			of          things
		}{{"Blue", "Red", blue}, {"Red", "Blue", red}} {
			// With all that it can name, and with the firm alone.
			ways := []things{x.of}
			if !needs {
				ways = append(ways, things{optionsv1.Names_NAMES_SELLER: x.of[optionsv1.Names_NAMES_SELLER]})
			}
			for _, w := range ways {
				a := h.call("olive", m, request(t, m, w))
				if a.code != "" && a.code != "failed_precondition" && a.code != "invalid_argument" && (a.code != "not_found" || m.name() != "ReadAnyPaper") {
					t.Errorf("%s for %s = %+v", m.name(), x.name, a)
				}
				if strings.Contains(a.body, x.other) {
					t.Errorf("%s for %s tells of %s: %s", m.name(), x.name, x.other, a.body)
				}
				if strings.Contains(a.body, x.name) {
					read++
				}
			}
		}
	}
	if read < 40 || len(mixed) < 4 {
		t.Errorf("%d answers told of the firm that was asked for, and %d kinds of things were mixed", read, len(mixed))
	}

	// A thing of each kind says whose it is, and one that nobody has says nothing.
	acc := h.all.access
	for n, id := range blue {
		of, err := acc.SellersOf(t.Context(), n, []uuid.UUID{uuid.MustParse(id), uuid.New()})
		if err != nil || len(of) != 1 || of[0].ID.String() != blue[optionsv1.Names_NAMES_SELLER] {
			t.Errorf("%s is of %v, %v", n, of, err)
		}
	}
	// A firm that nobody knows is not the first one.
	if a := h.as("olive", "ListProducts", map[string]any{"sellerId": uuid.NewString()}, nil); a.code != "not_found" {
		t.Errorf("the products of a firm that nobody knows = %+v", a)
	}
}

// TestFirmsOfAHost: who sells at which brand.
func TestFirmsOfAHost(t *testing.T) {
	h, red, blue := twoFirms(t)
	var all struct {
		Sellers []struct {
			ID, Name string
			First    bool
			Brands   []struct{ Name, URL string }
		}
	}
	h.as("olive", "ListSellers", struct{}{}, &all)
	if s := all.Sellers; len(s) != 2 || !s[0].First || s[0].Name != "Red GmbH" || s[1].First || s[1].Name != "Blue Ltd" || len(s[1].Brands) != 1 || s[1].Brands[0].URL != "https://panel.blue.example" {
		t.Errorf("who sells = %+v", all)
	}
	brand := h.one(`SELECT id FROM brands WHERE host = 'panel.blue.example'`).String()
	give := func(brand, seller string) answer {
		return h.as("olive", "GiveBrand", map[string]any{"brandId": brand, "sellerId": seller}, nil)
	}
	customer := blue[optionsv1.Names_NAMES_CUSTOMER]
	// Somebody there has a product.
	if a := give(brand, red[optionsv1.Names_NAMES_SELLER]); a.code != "failed_precondition" || !strings.Contains(a.message, "Blue customer still has a product") {
		t.Errorf("give a brand with a product to another firm = %+v", a)
	}
	if a := h.as("olive", "GiveCustomer", map[string]any{"customerId": customer, "brandId": h.one(`SELECT id FROM brands WHERE host IS NULL`)}, nil); a.code != "failed_precondition" || !strings.Contains(a.message, "Blue customer still has a product") {
		t.Errorf("have a customer with a product go to another firm = %+v", a)
	}
	h.exec(`UPDATE subscriptions SET ended_at = now() WHERE customer_id = $1`, customer)
	// The first firm sells at the first brand, and support has no say in it.
	if a := give(h.one(`SELECT id FROM brands WHERE host IS NULL`).String(), blue[optionsv1.Names_NAMES_SELLER]); a.code != "failed_precondition" {
		t.Errorf("give the first brand away = %+v", a)
	}
	if a := h.as("sue", "GiveBrand", map[string]any{"brandId": brand, "sellerId": red[optionsv1.Names_NAMES_SELLER]}, nil); a.code != "permission_denied" {
		t.Errorf("give a brand away as support = %+v", a)
	}
	if a := give(brand, red[optionsv1.Names_NAMES_SELLER]); a.code != "" {
		t.Fatalf("give a brand to another firm = %+v", a)
	}
	all.Sellers = nil
	h.as("olive", "ListSellers", struct{}{}, &all)
	if s := all.Sellers; len(s) != 2 || len(s[0].Brands) != 2 || len(s[1].Brands) != 0 {
		t.Errorf("who sells = %+v", all)
	}
	// What they had before stays with the firm that sold it, and they can still read it.
	var bills struct {
		Invoices []struct{ Number, SellerName string }
	}
	h.as("olive", "ListInvoices", map[string]any{"customerId": customer}, &bills)
	if b := bills.Invoices; len(b) != 1 || b[0].Number != "Blue-1" || b[0].SellerName != "Blue Ltd" {
		t.Errorf("their bills = %+v", bills)
	}
	var customers struct {
		Customers []struct{ ID, SellerID string }
	}
	h.as("olive", "ListCustomers", struct{}{}, &customers)
	for _, c := range customers.Customers {
		if c.SellerID != red[optionsv1.Names_NAMES_SELLER] {
			t.Errorf("%s buys from %s", c.ID, c.SellerID)
		}
	}
	// Two firms of one name could not be told apart.
	seller := map[string]any{"legalName": "Red GmbH", "currency": "EUR", "address": map[string]any{"lines": []string{"Quay 2"}, "city": "Dublin", "country": "IE"}}
	if a := h.as("olive", "AddSeller", map[string]any{"brandId": brand, "seller": seller}, nil); a.code != "already_exists" {
		t.Errorf("add another firm of the same name = %+v", a)
	}
}
