// SPDX-License-Identifier: AGPL-3.0-only

package billing

import (
	"strings"
	"testing"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"

	"github.com/yacineoualid/innkeeper/internal/pay/stripe/stripetest"
	"github.com/yacineoualid/innkeeper/internal/sales/form"
)

// TestBringWay: a card that another program has saved at the same Stripe is the customer's here, if Stripe says so.
func TestBringWay(t *testing.T) {
	h := newHarness(t)
	seller := h.one(`SELECT seller_id FROM brands WHERE host IS NULL`)
	by := form.Caller{User: h.staff()}
	bring := func(customer uuid.UUID, b BroughtCard) (uuid.UUID, CameWay, error) {
		return h.s.BringWay(h.ctx, seller, customer, b, by, "WHMCS")
	}
	_, _, err := bring(h.anna, BroughtCard{Payer: "cus_1"})
	h.code("without Stripe", err, connect.CodeFailedPrecondition, "no payment service is connected")
	_, err = h.connect(stripetest.RealPublic, stripetest.RealKey)
	h.ok("connect Stripe", err)

	payer, cards := h.stripe.Existing(true, goodCard, "4000000000009235")
	h.stripe.NewCard(cards[0], "4242", 2026) // it runs out at the end of the year before
	if _, came, err := bring(h.anna, BroughtCard{Payer: payer, Way: cards[0]}); came != WayGone || err != nil {
		t.Errorf("a card that has run out: %s, %v", came, err)
	}
	if _, came, err := bring(h.anna, BroughtCard{Payer: "cus_none", Way: cards[1]}); came != WayGone || err != nil {
		t.Errorf("a customer whom Stripe does not know: %s, %v", came, err)
	}
	other, theirs := h.stripe.Existing(true, goodCard, goodCard)
	h.stripe.NewCard(theirs[1], "4242", h.now.Year()+5) // the same digits, and another card
	if _, came, err := bring(h.anna, BroughtCard{Payer: payer, Way: theirs[0], Last4: "9999"}); came != WayGone || err != nil {
		t.Errorf("somebody else's card: %s, %v", came, err)
	}
	_, trial := h.stripe.Existing(false, goodCard)
	if _, came, err := bring(h.anna, BroughtCard{Payer: payer, Way: trial[0]}); came != WayGone || err != nil {
		t.Errorf("a card for trying out: %s, %v", came, err)
	}

	sent := len(h.sent)
	id, came, err := bring(h.anna, BroughtCard{Payer: payer, Way: cards[1]})
	h.ok("bring a card", err)
	w := h.way(h.anna).GetWay()
	if came != WayKept || w.GetLast4() != "9235" || w.GetKind() != "card" || len(h.sent) != sent {
		t.Errorf("it is %s: %v, and there were %d emails", came, w, len(h.sent)-sent)
	}
	if n := h.number(`SELECT count(*) FROM ways_to_pay WHERE id = $1 AND way_id = $2 AND agreed_on = '2027-01-04' AND agreed_text LIKE 'They agreed to this with % before they came here from WHMCS%'`, id, cards[1]); n != 1 {
		t.Error("what they agreed to is not written down")
	}
	if _, came, err := bring(h.anna, BroughtCard{Payer: payer, Way: cards[1]}); came != WayThere || err != nil {
		t.Errorf("once more: %s, %v", came, err)
	}
	// Two customers here cannot be the same one there.
	bert := h.customer("Bert")
	h.exec(`INSERT INTO payers (service_id, customer_id, payer_id) SELECT id, $1, 'cus_ours' FROM payment_services`, bert)
	if _, came, err := bring(bert, BroughtCard{Payer: payer, Way: cards[1]}); came != WayTaken || err != nil {
		t.Errorf("for somebody else: %s, %v", came, err)
	}
	if h.text(`SELECT string_agg(payer_id, ' ') FROM payers WHERE customer_id = $1`, bert) != "cus_ours" {
		t.Error("somebody else is that customer, too")
	}
	// Stripe has copied one from another account: it has another name, and is known by what stands on it. Bert was a customer of ours there
	// already, for whom nothing is kept: Stripe forgets that one.
	id, came, err = bring(bert, BroughtCard{Payer: other, Way: "pm_from_before", Last4: "4242", Month: 12, Year: h.now.Year() + 3})
	h.ok("bring one that was copied", err)
	if came != WayKept || h.way(bert).GetWay().GetEndsYear() != uint32(h.now.Year()+3) || //nolint:gosec // a year
		h.number(`SELECT count(*) FROM payers WHERE payer_id = 'cus_ours' AND customer_id IS NULL`) != 1 {
		t.Errorf("it is %s", came)
	}

	// A bill from today on is paid with it.
	h.bill(bert, line("Hosting", 500))
	// And taken away again, Stripe keeps it.
	h.ok("leave it", h.s.LeaveWay(h.ctx, h.st.Queries(), bert, id))
	h.watch()
	if h.way(bert).GetWay() != nil || h.number(`SELECT count(*) FROM payers WHERE customer_id = $1`, bert) != 0 || !strings.Contains(strings.Join(h.stripe.Ways(), " "), theirs[0]) {
		t.Errorf("after that, Stripe has %v", h.stripe.Ways())
	}

	// A key that may not read them.
	h.stripe.Lack("payment_method_read")
	_, _, err = bring(bert, BroughtCard{Payer: other, Way: theirs[0]})
	h.code("without the right", err, connect.CodeFailedPrecondition, "may not read what customers pay with")
}
