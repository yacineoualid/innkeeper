// SPDX-License-Identifier: AGPL-3.0-only

package sellers_test

import (
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/yacineoualid/innkeeper/internal/store/storetest"
)

// TestDatabaseRefusesTwoSellers: whatever forgets to ask whose something is, the database does not mix two of
// them.
func TestDatabaseRefusesTwoSellers(t *testing.T) {
	st := storetest.New(t)
	one := func(sql string, args ...any) (id uuid.UUID) {
		t.Helper()
		if err := st.Pool().QueryRow(t.Context(), sql, args...).Scan(&id); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
		return id
	}
	type firm struct{ seller, brand, customer, product, price, bill, service, movement uuid.UUID }
	make := func(name string, seller, brand uuid.UUID) firm {
		f := firm{seller: seller, brand: brand}
		f.customer = one(`INSERT INTO organizations (name, kind, brand_id) VALUES ($1, 'customer', $2) RETURNING id`, name, brand)
		f.product = one(`INSERT INTO products (seller_id, kind, name, shelf, created_at, updated_at) VALUES ($1, 'other', 'Work', 'on_sale', now(), now()) RETURNING id`, seller)
		f.price = one(`INSERT INTO product_prices (product_id, currency, period, amount, setup, tax_included, created_at) VALUES ($1, 'EUR', 'month', 500, 0, true, now()) RETURNING id`, f.product)
		f.bill = one(`INSERT INTO invoices (seller_id, customer_id, kind, currency, net, tax, gross, language, created_at, updated_at) VALUES ($1, $2, 'invoice', 'EUR', 420, 80, 500, 'en', now(), now()) RETURNING id`, seller, f.customer)
		f.service = one(`INSERT INTO payment_services (id, seller_id, service, account_id, account_name, country, real, public_key, key_sealed, key_hint, missing, checked_at, connected_at)
			VALUES (gen_random_uuid(), $1, 'stripe', $2, 'x', 'DE', true, 'pk', 'x', 'x', '{}', now(), now()) RETURNING id`, seller, "acct_"+name)
		f.movement = one(`WITH m AS (INSERT INTO ledger_movements (seller_id, key, kind, customer_id, happened_at, created_at) VALUES ($1, 'the same', 'issued', $2, now(), now()) RETURNING id),
			e AS (INSERT INTO ledger_entries (movement_id, account, currency, amount, customer_id, invoice_id) SELECT m.id, a.account, 'EUR', a.amount, $2, CASE a.account WHEN 'receivable' THEN $3::uuid END FROM m, (VALUES ('receivable', 500), ('income', -500)) AS a (account, amount))
			SELECT id FROM m`, seller, f.customer, f.bill)
		return f
	}
	red := make("Red", one(`UPDATE sellers SET (legal_name, address_lines, city, country, currency) = ROW('Red', '{x}', 'Berlin', 'DE', 'EUR') RETURNING id`), one(`SELECT id FROM brands`))
	blueSeller := one(`INSERT INTO sellers (legal_name, address_lines, city, country, currency, created_at, updated_at) VALUES ('Blue', '{x}', 'Leeds', 'GB', 'EUR', now(), now()) RETURNING id`)
	blue := make("Blue", blueSeller, one(`INSERT INTO brands (seller_id, name, host, created_at, updated_at) VALUES ($1, 'Blue', 'panel.blue.example', now(), now()) RETURNING id`, blueSeller))

	const (
		subscription = `INSERT INTO subscriptions (customer_id, product_id, price_id, started_at) VALUES ($1, $2, $3, now())`
		order        = `INSERT INTO orders (seller_id, number, customer_id, again, product_id, price_id, buyer, language, currency, gross, facts, agreed, real, created_at, looked_at) VALUES ($1, 'A-1', gen_random_uuid(), false, $2, $3, '{}', 'en', 'EUR', 500, '{}', '[]', true, now(), now())`
		bill         = `INSERT INTO invoices (seller_id, customer_id, kind, currency, net, tax, gross, language, created_at, updated_at) VALUES ($1, $2, 'invoice', 'EUR', 420, 80, 500, 'en', now(), now())`
		note         = `INSERT INTO invoices (seller_id, customer_id, corrects_id, kind, currency, net, tax, gross, language, created_at, updated_at) VALUES ($1, $2, $3, 'credit_note', 'EUR', 420, 80, 500, 'en', now(), now())`
		attempt      = `INSERT INTO payment_attempts (service_id, customer_id, invoice_id, currency, amount, real, state, created_at, looked_at) VALUES ($1, $2, $3, 'EUR', 500, true, 'new', now(), now())`
		payment      = `WITH m AS (INSERT INTO ledger_movements (seller_id, key, kind, customer_id, happened_at, created_at) VALUES ($1, 'paid', 'applied', $2, now(), now()) RETURNING id)
			INSERT INTO ledger_entries (movement_id, account, currency, amount, customer_id, invoice_id) SELECT m.id, a.account, 'EUR', a.amount, $2, CASE a.account WHEN 'receivable' THEN $3::uuid END FROM m, (VALUES ('credit', 500), ('receivable', -500)) AS a (account, amount)`
	)
	for _, tc := range []struct {
		what string
		sql  string
		// good is of one of them, and bad of both.
		good, bad []any
	}{
		{"a contract", subscription, []any{blue.customer, blue.product, blue.price}, []any{blue.customer, red.product, red.price}},
		{"an order", order, []any{blue.seller, blue.product, blue.price}, []any{blue.seller, red.product, red.price}},
		{"a bill", bill, []any{blue.seller, blue.customer}, []any{red.seller, blue.customer}},
		{"a credit note", note, []any{blue.seller, blue.customer, blue.bill}, []any{red.seller, blue.customer, blue.bill}},
		{"a payment by card", attempt, []any{blue.service, blue.customer, blue.bill}, []any{red.service, blue.customer, blue.bill}},
		{"money for a bill", payment, []any{blue.seller, blue.customer, blue.bill}, []any{red.seller, blue.customer, blue.bill}},
	} {
		if _, err := st.Pool().Exec(t.Context(), tc.sql, tc.bad...); err == nil || !strings.Contains(err.Error(), "of one seller with something of another") {
			t.Errorf("%s of two: %v", tc.what, err)
		}
		if _, err := st.Pool().Exec(t.Context(), tc.sql, tc.good...); err != nil {
			t.Errorf("%s of one: %v", tc.what, err)
		}
	}
	// What somebody had before they went to another firm is taken back by the one that sold it.
	if _, err := st.Pool().Exec(t.Context(), `UPDATE organizations SET brand_id = $1 WHERE id = $2`, red.brand, blue.customer); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Pool().Exec(t.Context(), note, blue.seller, blue.customer, blue.bill); err != nil {
		t.Errorf("a credit note for what they had before: %v", err)
	}
	if _, err := st.Pool().Exec(t.Context(), bill, blue.seller, blue.customer); err == nil {
		t.Error("the firm that they left writes them another bill")
	}
}
