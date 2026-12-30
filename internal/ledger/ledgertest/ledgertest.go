// SPDX-License-Identifier: AGPL-3.0-only

// Package ledgertest looks whether a ledger and the bills in it agree, for tests that let a lot
// happen by chance.
package ledgertest

import (
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

// none are questions to which the answer is nothing, whatever happened.
var none = map[string]string{ //nolint:gosec // questions about money, and no secrets
	"all sides are zero together, in each currency": `SELECT count(*) FROM (SELECT currency FROM ledger_entries GROUP BY currency HAVING sum(amount) <> 0) x`,
	"the income is that of the bills": `SELECT coalesce((SELECT sum(amount) FROM ledger_entries WHERE account = 'income'), 0)
		+ coalesce((SELECT sum(CASE kind WHEN 'invoice' THEN net WHEN 'credit_note' THEN -net ELSE 0 END) FROM invoices WHERE number IS NOT NULL), 0)`,
	"the tax is that of the bills": `SELECT coalesce((SELECT sum(amount) FROM ledger_entries WHERE account = 'tax'), 0)
		+ coalesce((SELECT sum(CASE kind WHEN 'invoice' THEN tax WHEN 'credit_note' THEN -tax ELSE 0 END) FROM invoices WHERE number IS NOT NULL), 0)`,
	"no bill is paid twice":           `SELECT count(*) FROM (SELECT invoice_id FROM ledger_entries WHERE invoice_id IS NOT NULL GROUP BY invoice_id HAVING sum(amount) < 0) x`,
	"no bill is owed more than it is": `SELECT count(*) FROM (SELECT e.invoice_id FROM ledger_entries e JOIN invoices i ON i.id = e.invoice_id GROUP BY e.invoice_id, i.gross HAVING sum(e.amount) > i.gross) x`,
	"nobody has credit beside an open bill": `SELECT count(*) FROM (SELECT e.customer_id FROM ledger_entries e JOIN ledger_movements m ON m.id = e.movement_id GROUP BY e.customer_id, m.seller_id
		HAVING sum(amount) FILTER (WHERE account = 'credit') < 0 AND sum(amount) FILTER (WHERE account = 'receivable') > 0) x`,
	"no more is taken back than was billed": `SELECT count(*) FROM (SELECT i.id FROM invoices i JOIN invoices n ON n.corrects_id = i.id GROUP BY i.id HAVING sum(n.net) > i.net OR sum(n.tax) > i.tax) x`,
	"openings are what was open, and nothing else": `SELECT count(*) FROM ledger_entries e JOIN ledger_movements m ON m.id = e.movement_id LEFT JOIN invoices i ON i.id = e.invoice_id
		WHERE m.undoes_id IS NULL AND (e.account = 'opening') <> (m.kind = 'opening') AND e.account NOT IN ('receivable', 'credit') OR m.undoes_id IS NULL AND e.account = 'receivable' AND (m.kind = 'issued' AND i.kind <> 'invoice' OR m.kind = 'opening' AND i.kind <> 'opening')`,
	"the lines are the net": `SELECT count(*) FROM (SELECT i.id FROM invoices i JOIN invoice_lines l ON l.invoice_id = i.id GROUP BY i.id HAVING sum(l.net) <> i.net) x`,
	"the taxes are the tax": `SELECT count(*) FROM (SELECT i.id FROM invoices i JOIN invoice_taxes x ON x.invoice_id = i.id GROUP BY i.id HAVING sum(x.tax) <> i.tax OR sum(x.net) <> i.net) x`,
}

// Check fails the test if something in the ledger does not add up.
func Check(t *testing.T, pool *pgxpool.Pool, when string) {
	t.Helper()
	None(t, pool, when, none)
}

// None asks questions to which the answer has to be nothing.
func None(t *testing.T, pool *pgxpool.Pool, when string, questions map[string]string) {
	t.Helper()
	for what, sql := range questions {
		var n int64
		if err := pool.QueryRow(t.Context(), sql).Scan(&n); err != nil {
			t.Fatalf("%s: %s: %v", when, what, err)
		}
		if n != 0 {
			t.Fatalf("%s: %s: off by %d", when, what, n)
		}
	}
}
