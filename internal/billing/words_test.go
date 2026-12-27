// SPDX-License-Identifier: AGPL-3.0-only

package billing

import (
	"strings"
	"testing"

	"github.com/google/uuid"

	billingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/billing/v1"
)

// TestBillsHaveTheCustomersWords: what somebody has is called on the bill, in emails and in
// what they choose from as they know it, and not as the host does.
func TestBillsHaveTheCustomersWords(t *testing.T) {
	h := newHarness(t)
	h.relay = true
	hosting, monthly := h.product("hosting", "Small", "month", 651, 0)
	bigger, _ := h.product("hosting", "Big", "month", 1300, 0)
	for id, name := range map[uuid.UUID]string{hosting: "Kleines Hosting", bigger: "Großes Hosting"} {
		h.exec(`INSERT INTO product_words (product_id, language, name) VALUES ($1, 'de', $2)`, id, name)
	}
	h.exec(`UPDATE buyers SET language = 'de' WHERE customer_id = $1`, h.anna)
	h.ownedBy(h.anna, "anna@example.com")
	bert := h.customer("Bert")
	h.automatic(14)
	sub := h.give(h.anna, hosting, monthly, "")
	h.give(bert, hosting, monthly, "")
	h.run()
	h.want("a customer who reads German", h.bills(h.anna)[0], "Kleines Hosting 2027-01-04 to 2027-02-03 6.51 EUR")
	h.want("one who said nothing", h.bills(bert)[0], "Small 2027-01-04 to 2027-02-03 6.51 EUR")

	choices := h.choices(h.ctx, h.anna, sub)
	if len(choices) != 1 || choices["Großes Hosting month"] == nil {
		t.Errorf("they can choose from %v", choices)
	}
	for customer, name := range map[uuid.UUID]string{h.anna: "Kleines Hosting", bert: "Small"} {
		res, err := h.s.ReadRenewals(h.ctx, &billingv1.ReadRenewalsRequest{CustomerId: customer.String()})
		h.ok("read what will be billed", err)
		if len(res.GetComing()) == 0 || !strings.Contains(res.GetComing()[0].GetLines()[0].GetDescription(), name) {
			t.Errorf("%s will be billed %v", name, res.GetComing())
		}
	}
}

// TestCancelWithEitherName: who writes what they mean can use the name on their bill, or that
// of the host.
func TestCancelWithEitherName(t *testing.T) {
	for _, words := range []string{"mein Kleines Hosting", "the small one"} {
		h := newHarness(t)
		hosting, monthly := h.product("hosting", "Small", "month", 651, 0)
		other, otherMonthly := h.product("hosting", "Other", "month", 651, 0)
		h.exec(`INSERT INTO product_words (product_id, language, name) VALUES ($1, 'de', 'Kleines Hosting')`, hosting)
		h.exec(`UPDATE buyers SET language = 'de' WHERE customer_id = $1`, h.anna)
		h.ownedBy(h.anna, "anna@example.com")
		h.automatic(14)
		want := h.give(h.anna, hosting, monthly, "")
		h.give(h.anna, other, otherMonthly, "")
		h.run()
		h.cancels(&billingv1.CancelRequest{Email: "anna@example.com", Name: "Anna", Contract: words})
		var ends []uuid.UUID
		rows, err := h.st.Pool().Query(t.Context(), `SELECT id FROM subscriptions WHERE ends_on IS NOT NULL`)
		h.ok("read what ends", err)
		for rows.Next() {
			var id uuid.UUID
			h.ok("read one", rows.Scan(&id))
			ends = append(ends, id)
		}
		if len(ends) != 1 || ends[0].String() != want {
			t.Errorf("%q: %v end, want %s", words, ends, want)
		}
	}
}
