// SPDX-License-Identifier: AGPL-3.0-only

package billing

import (
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	billingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/billing/v1"
	"github.com/yacineoualid/innkeeper/internal/pay/stripe/stripetest"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

func (h *harness) takesBack(sub string) *Unmade {
	h.t.Helper()
	var out *Unmade
	h.ok("take it back", h.s.tx(h.ctx, func(tx pgx.Tx, q *db.Queries) (err error) {
		out, err = h.s.TakeBack(h.ctx, tx, q, h.anna, uuid.MustParse(sub), func(language string) string { return "It could not be had (" + language + ")." })
		return err
	}))
	if out != nil {
		h.ok("send the money", h.s.SendUnmade(h.ctx, out.ID))
	}
	return out
}

// TestTakeBack: what could not be had is taken back whole, as if there had been no contract, and
// what was paid with a card goes back to it. The rest of what they have goes on.
func TestTakeBack(t *testing.T) {
	h := newHarness(t)
	h.relay = true
	h.address(h.anna, "en")
	_, err := h.connect(stripetest.RealPublic, stripetest.RealKey)
	h.ok("connect Stripe", err)
	h.automatic(14)
	kept, keptPrice := h.product("other", "Advice", "year", 1000, 0)
	h.give(h.anna, kept, keptPrice, "")
	product, price := h.product("other", ".com", "year", 1690, 500)
	sub := h.give(h.anna, product, price, "")
	h.run()
	if n := h.owes(h.anna); n != 1000+1690+500 {
		t.Fatalf("they owe %d", n)
	}

	// Nobody has paid: the bill is less, and no money moves.
	got := h.takesBack(sub)
	if got == nil || got.Money || h.owes(h.anna) != 1000 {
		t.Errorf("unpaid: %+v, and they owe %d", got, h.owes(h.anna))
	}
	notes := h.credits(h.anna)
	if len(notes) != 1 || notes[0].GetInvoice().GetGross().GetUnits() != 2190 {
		t.Errorf("the credit notes are %v", notes)
	}
	if h.takesBack(sub) != nil {
		t.Error("it is taken back twice")
	}
	if n := h.number(`SELECT count(*) FROM subscriptions WHERE ended_at IS NULL`); n != 1 {
		t.Errorf("%d contracts go on", n)
	}

	// Paid by transfer: the staff have to send it.
	second := h.give(h.anna, product, price, "")
	h.run()
	h.paysAll(h.anna)
	h.told = nil
	if got = h.takesBack(second); got == nil || !got.Money {
		t.Errorf("paid: %+v", got)
	}
	w, err := h.s.ListWithdrawals(h.ctx, &billingv1.ListWithdrawalsRequest{})
	h.ok("list what is to do", err)
	if len(w.GetWithdrawals()) != 1 || w.GetWithdrawals()[0].GetToSend().GetUnits() != 2190 || !w.GetWithdrawals()[0].GetNotToBeHad() || w.GetWithdrawals()[0].GetContract() != ".com" {
		t.Errorf("for the staff: %v", w.GetWithdrawals())
	}
	if len(h.told) != 1 || h.told[0] != "Innkeeper: send 21.90 EUR back to Annas Bakery" {
		t.Errorf("the staff heard %q", h.told)
	}
	_, err = h.s.CloseWithdrawal(h.ctx, &billingv1.CloseWithdrawalRequest{Id: w.GetWithdrawals()[0].GetId()})
	h.ok("send it", err)

	// Paid with a card: it goes back there by itself. The credit of the last one pays no part of it.
	h.exec(`DELETE FROM withdrawals`)
	bert := h.customer("Bert")
	third := h.give(bert, product, price, "")
	h.address(bert, "de")
	h.run()
	h.paysOnline(bert, h.bills(bert)[0], goodCard)
	var made *Unmade
	h.ok("take the third back", h.s.tx(h.ctx, func(tx pgx.Tx, q *db.Queries) (err error) {
		made, err = h.s.TakeBack(h.ctx, tx, q, bert, uuid.MustParse(third), func(language string) string { return language })
		return err
	}))
	h.ok("send the money", h.s.SendUnmade(h.ctx, made.ID))
	all := h.giveBacks(bert)
	if !made.Money || len(all) != 0 || h.owes(bert) != 0 {
		t.Errorf("with a card: %+v, %v", made, all)
	}
	if n := h.number(`SELECT count(*) FROM withdrawals WHERE sent = back AND back = 2190 AND NOT to_send`); n != 1 {
		t.Errorf("%d went back by themselves", n)
	}
	h.endedBy("gone")
}

// TestEndDomain: a domain that has moved away takes the rest of its year along. What was billed for the
// next one comes back, and nothing is billed any more.
func TestEndDomain(t *testing.T) {
	h := newHarness(t)
	h.address(h.anna, "en")
	h.automatic(14)
	product, price := h.product("other", ".com", "year", 1690, 0)
	sub := h.give(h.anna, product, price, "")
	h.run()
	h.now = h.now.AddDate(0, 11, 25) // the bill for the second year is there
	h.run()
	if n := h.owes(h.anna); n != 2*1690 {
		t.Fatalf("they owe %d", n)
	}
	for range 2 { // the second time, nothing happens
		h.ok("end it", h.st.TxPgx(h.ctx, func(tx pgx.Tx, q *db.Queries) error {
			return h.s.EndDomain(h.ctx, tx, q, h.anna, uuid.MustParse(sub), h.now, func(language string) string { return "It moved (" + language + ")." })
		}))
	}
	notes := h.credits(h.anna)
	if h.owes(h.anna) != 1690 || len(notes) != 1 || notes[0].GetInvoice().GetGross().GetUnits() != 1690 || notes[0].GetNote() != "It moved (en)." {
		t.Errorf("they owe %d, and the credit notes are %v", h.owes(h.anna), notes)
	}
	h.now = h.now.AddDate(1, 0, 0)
	h.run()
	if n := h.number(`SELECT count(*) FROM subscriptions WHERE ended_at IS NULL`); n != 0 || h.owes(h.anna) != 1690 {
		t.Errorf("%d contracts go on, and they owe %d", n, h.owes(h.anna))
	}
	h.endedBy("gone")
}

// TestEndDomainOnceRenewed: a year for which a domain was renewed moves along with it, although that has
// not begun.
func TestEndDomainOnceRenewed(t *testing.T) {
	h := newHarness(t)
	_, year := h.product("domain", ".com", "year", 1690, 0)
	h.automatic(14)
	sub := h.domain(h.anna, year, "tulips.com", ymd(2028, 1, 4))
	h.run()
	h.now = h.now.AddDate(0, 11, 5)
	h.run()
	if n := h.owes(h.anna); n != 2*1690 {
		t.Fatalf("they owe %d", n)
	}
	h.ok("end it", h.st.TxPgx(h.ctx, func(tx pgx.Tx, q *db.Queries) error {
		return h.s.EndDomain(h.ctx, tx, q, h.anna, uuid.MustParse(sub), ymd(2028, 11, 4), func(string) string { return "It moved." })
	}))
	if n := len(h.credits(h.anna)); n != 0 || h.owes(h.anna) != 2*1690 {
		t.Errorf("there are %d credit notes, and they owe %d", n, h.owes(h.anna))
	}
}
