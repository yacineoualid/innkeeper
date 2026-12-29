// SPDX-License-Identifier: AGPL-3.0-only

package ledger

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/yacineoualid/innkeeper/internal/money"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
	"github.com/yacineoualid/innkeeper/internal/store/storetest"
)

var now = time.Date(2027, 1, 4, 10, 0, 0, 0, time.UTC)

func euros(t *testing.T, units int64) money.Amount {
	t.Helper()
	a, err := money.New(units, "EUR")
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func one(t *testing.T, st *store.Store, sql string, args ...any) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	if err := st.Pool().QueryRow(t.Context(), sql, args...).Scan(&id); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return id
}

func TestCheck(t *testing.T) {
	invoice := uuid.New()
	good := func() Movement {
		return Movement{Key: "issue:1", Kind: Issued, Seller: uuid.New(), At: now, Entries: []Entry{
			{Receivable, &invoice, euros(t, 500)}, {Income, nil, euros(t, -420)}, {Tax, nil, euros(t, -80)},
		}}
	}
	if err := good().check(); err != nil {
		t.Fatal(err)
	}
	dollars, err := money.New(-80, "USD")
	if err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*Movement){
		"a cent is missing":      func(m *Movement) { m.Entries[2].Amount = euros(t, -79) },
		"another currency":       func(m *Movement) { m.Entries[2].Amount = dollars },
		"one side":               func(m *Movement) { m.Entries = m.Entries[:1] },
		"no sides":               func(m *Movement) { m.Entries = nil },
		"a side that is nothing": func(m *Movement) { m.Entries = append(m.Entries, Entry{Bank, nil, euros(t, 0)}) },
		"owed for no invoice":    func(m *Movement) { m.Entries[0].Invoice = nil },
		"income for an invoice":  func(m *Movement) { m.Entries[1].Invoice = &invoice },
		"no key":                 func(m *Movement) { m.Key = "" },
		"no time":                func(m *Movement) { m.At = time.Time{} },
		"no seller":              func(m *Movement) { m.Seller = uuid.Nil },
	} {
		m := good()
		change(&m)
		if err := m.check(); err == nil {
			t.Errorf("%s: nobody minds", name)
		}
	}
}

func TestPost(t *testing.T) {
	st := storetest.New(t)
	customer := one(t, st, `INSERT INTO organizations (name, kind) VALUES ('Annas Bakery', 'customer') RETURNING id`)
	seller := one(t, st, `SELECT seller_id FROM brands WHERE host IS NULL`)
	received := Movement{Key: "payment:1", Kind: Received, Seller: seller, Customer: customer, At: now, Entries: []Entry{Debit(Bank, euros(t, 500)), {Credit, nil, euros(t, -500)}}}
	for i, want := range []error{nil, ErrDone} {
		if err := st.Tx(t.Context(), func(q *db.Queries) error { return Post(t.Context(), q, received, now) }); !errors.Is(err, want) || err != nil && want == nil {
			t.Fatalf("time %d: %v", i+1, err)
		}
	}
	credit, err := st.Queries().CreditOfCustomer(t.Context(), db.CreditOfCustomerParams{SellerID: seller, CustomerID: customer})
	if err != nil || len(credit) != 1 || credit[0].Credit != 500 || credit[0].Currency != "EUR" {
		t.Errorf("they have %v, %v", credit, err)
	}
	totals, err := st.Queries().LedgerTotals(t.Context(), seller)
	if err != nil || len(totals) != 2 || totals[0].Total+totals[1].Total != 0 {
		t.Errorf("all together: %v, %v", totals, err)
	}
}

func inTx(ctx context.Context, st *store.Store, statements ...string) error {
	tx, err := st.Pool().Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	for _, s := range statements {
		if _, err := tx.Exec(ctx, s); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

const (
	aMovement = `INSERT INTO ledger_movements (seller_id, key, kind, happened_at, created_at) VALUES ((SELECT seller_id FROM brands WHERE host IS NULL), 'payment:1', 'received', now(), now())`
	sides     = `INSERT INTO ledger_entries (movement_id, account, currency, amount) SELECT id, a.account, a.currency, a.amount FROM ledger_movements, (VALUES `
)

// TestDatabaseRefuses: whoever goes past this package is stopped by the database.
func TestDatabaseRefuses(t *testing.T) {
	st := storetest.New(t)
	for name, tc := range map[string]struct {
		words      string
		statements []string
	}{
		"a movement without sides": {"two sides", []string{aMovement}},
		"one side":                 {"two sides", []string{aMovement, sides + `('bank', 'EUR', 5)) AS a (account, currency, amount)`}},
		"a cent too much":          {"not zero together", []string{aMovement, sides + `('bank', 'EUR', 5), ('credit', 'EUR', -4)) AS a (account, currency, amount)`}},
		"two currencies":           {"not zero together", []string{aMovement, sides + `('bank', 'EUR', 5), ('credit', 'USD', -5)) AS a (account, currency, amount)`}},
	} {
		if err := inTx(t.Context(), st, tc.statements...); err == nil || !strings.Contains(err.Error(), tc.words) {
			t.Errorf("%s: %v", name, err)
		}
	}
	good := sides + `('bank', 'EUR', 5), ('credit', 'EUR', -5)) AS a (account, currency, amount)`
	if err := inTx(t.Context(), st, aMovement, good); err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{
		good, // more sides, although they balance
		`UPDATE ledger_entries SET amount = amount * 2`,
		`UPDATE ledger_entries SET account = 'cash' WHERE account = 'bank'`,
		`UPDATE ledger_movements SET happened_at = now() - interval '1 year'`,
		`DELETE FROM ledger_entries`,
		`DELETE FROM ledger_movements`,
		`TRUNCATE ledger_entries`,
		`TRUNCATE ledger_movements CASCADE`,
	} {
		if err := inTx(t.Context(), st, s); err == nil || !strings.Contains(err.Error(), "the ledger only grows") {
			t.Errorf("%.60s: %v", s, err)
		}
	}
}

// TestCustomerGoes: the movements of a customer who is gone stay, without their name.
func TestCustomerGoes(t *testing.T) {
	st := storetest.New(t)
	customer := one(t, st, `INSERT INTO organizations (name, kind) VALUES ('Annas Bakery', 'customer') RETURNING id`)
	m := Movement{Key: "payment:1", Kind: Received, Seller: one(t, st, `SELECT seller_id FROM brands WHERE host IS NULL`), Customer: customer, At: now, Entries: []Entry{Debit(Bank, euros(t, 500)), {Credit, nil, euros(t, -500)}}}
	if err := st.Tx(t.Context(), func(q *db.Queries) error { return Post(t.Context(), q, m, now) }); err != nil {
		t.Fatal(err)
	}
	if err := inTx(t.Context(), st, `DELETE FROM organizations WHERE kind = 'customer'`); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := st.Pool().QueryRow(t.Context(), `SELECT count(*) FROM ledger_entries e JOIN ledger_movements m ON m.id = e.movement_id WHERE e.customer_id IS NULL AND m.customer_id IS NULL`).Scan(&n); err != nil || n != 2 {
		t.Errorf("%d sides are left, %v", n, err)
	}
	if err := inTx(t.Context(), st, `INSERT INTO organizations (id, name, kind) VALUES ('00000000-0000-0000-0000-0000000000aa', 'Bert', 'customer')`,
		`UPDATE ledger_entries SET customer_id = '00000000-0000-0000-0000-0000000000aa'`); err == nil {
		t.Error("the money became somebody else's")
	}
}
