// SPDX-License-Identifier: AGPL-3.0-only

package storetest

import (
	"strings"
	"testing"

	"github.com/yacineoualid/innkeeper/internal/store"
)

// Happened checks what programs of others are told of a test: the kinds, in their order. And it checks
// that what they name is there, or was.
func Happened(t testing.TB, st *store.Store, want string) {
	t.Helper()
	rows, err := st.Pool().Query(t.Context(), `SELECT h.kind,
		CASE split_part(h.kind, '.', 1)
			WHEN 'customer' THEN h.subject_id = h.customer_id
			WHEN 'project' THEN h.subject_id = h.project_id
			WHEN 'site' THEN EXISTS (SELECT 1 FROM sites x WHERE x.id = h.subject_id AND x.account_id = h.project_id)
			WHEN 'order' THEN EXISTS (SELECT 1 FROM orders x WHERE x.id = h.subject_id)
			WHEN 'subscription' THEN EXISTS (SELECT 1 FROM subscriptions x WHERE x.id = h.subject_id AND x.customer_id = h.customer_id)
			WHEN 'bill' THEN EXISTS (SELECT 1 FROM invoices x WHERE x.id = h.subject_id AND x.kind = 'invoice')
			WHEN 'credit_note' THEN EXISTS (SELECT 1 FROM invoices x WHERE x.id = h.subject_id AND x.kind = 'credit_note')
			WHEN 'payment' THEN EXISTS (SELECT 1 FROM ledger_movements x WHERE x.id = h.subject_id AND x.kind IN ('received', 'taken_back'))
			WHEN 'refund' THEN EXISTS (SELECT 1 FROM ledger_movements x WHERE x.id = h.subject_id AND x.kind = 'refunded')
			WHEN 'domain' THEN EXISTS (SELECT 1 FROM domains x WHERE x.id = h.subject_id AND x.customer_id = h.customer_id)
			WHEN 'ticket' THEN EXISTS (SELECT 1 FROM tickets x WHERE x.id = h.subject_id) OR EXISTS (SELECT 1 FROM happenings g WHERE g.subject_id = h.subject_id AND g.kind = 'ticket.removed')
			WHEN 'backup' THEN EXISTS (SELECT 1 FROM backups x WHERE x.id = h.subject_id AND x.account_id IS NOT DISTINCT FROM h.project_id)
			WHEN 'alert' THEN EXISTS (SELECT 1 FROM alerts x WHERE x.id = h.subject_id AND x.account_id IS NOT DISTINCT FROM h.project_id)
			ELSE false
		END
		AND (h.project_id IS NULL OR EXISTS (SELECT 1 FROM hosting_accounts a WHERE a.id = h.project_id))
		AND (h.customer_id IS NULL OR EXISTS (SELECT 1 FROM organizations o WHERE o.id = h.customer_id) OR EXISTS (SELECT 1 FROM happenings g WHERE g.subject_id = h.customer_id AND g.kind = 'customer.removed'))
		FROM happenings h ORDER BY h.seq`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var got []string
	for rows.Next() {
		var kind string
		var there bool
		if err := rows.Scan(&kind, &there); err != nil {
			t.Fatal(err)
		}
		if !there {
			t.Errorf("%s is about something that is not there", kind)
		}
		got = append(got, kind)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(got, " "); got != want {
		t.Errorf("programs hear of\n%s\nwant\n%s", got, want)
	}
}
