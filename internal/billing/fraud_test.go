// SPDX-License-Identifier: AGPL-3.0-only

package billing

import (
	"strings"
	"testing"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"

	billingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/billing/v1"
	"github.com/yacineoualid/innkeeper/internal/hosting/suspend"
	"github.com/yacineoualid/innkeeper/internal/pay/stripe/stripetest"
)

// newcomer is a customer who is new and paid a first bill of €11.90 by card, with hosting for a
// project, and Stripe's name for the payment.
func newcomer(t *testing.T) (h *harness, project uuid.UUID, payment string) {
	t.Helper()
	h = newHarness(t)
	_, err := h.connect(stripetest.RealPublic, stripetest.RealKey)
	h.ok("connect Stripe", err)
	h.relay = true
	h.address(h.anna, "en")
	h.exec(`UPDATE organizations SET new_until = $1 WHERE id = $2`, h.now.Add(suspend.NewFor/2), h.anna)
	h.automatic(14)
	product, price := h.product("hosting", "Small", "month", 1190, 0)
	project = h.project("shop", h.anna, h.give(h.anna, product, price, ""))
	h.run()
	h.keeps(h.anna, goodCard)
	payment = h.paysOnline(h.anna, h.bills(h.anna)[0], goodCard)
	h.watch()
	h.told, h.wrote = nil, nil
	return h, project, payment
}

func (h *harness) warnings() []*billingv1.FraudWarning {
	h.t.Helper()
	r, err := h.s.ListFraudWarnings(h.ctx, &billingv1.ListFraudWarningsRequest{CustomerId: h.anna.String()})
	h.ok("list the warnings", err)
	return r.GetWarnings()
}

func (h *harness) goesOn(customer uuid.UUID) error {
	_, err := h.s.LetWarnedGoOn(h.ctx, &billingv1.LetWarnedGoOnRequest{CustomerId: customer.String()})
	return err
}

// TestWarnedNewcomer: whoever is new is suspended at once when a bank warns, and goes on if the
// staff say that all is well (ADR-0052, decision 13).
func TestWarnedNewcomer(t *testing.T) {
	h, project, payment := newcomer(t)
	h.stripe.Warn(payment, "made_with_stolen_card")
	h.watch()
	h.watch()
	if h.why(project) != "fraud" || h.way(h.anna).GetWay() != nil {
		t.Errorf("suspended for %q, and pays with %v", h.why(project), h.way(h.anna).GetWay())
	}
	if len(h.told) != 1 || h.told[0] != "A stolen card? Annas Bakery is suspended" || len(h.wrote) != 1 {
		t.Errorf("told %v, wrote %v", h.told, h.wrote)
	}
	h.lastLetter("We have suspended your hosting for now", "€11.90", h.bills(h.anna)[0].GetInvoice().GetNumber(), "automatically", "If you made this payment")
	w := h.warnings()
	if len(w) != 1 || !w[0].GetStopped() || w[0].GetTaken() || w[0].GetReason() != "made_with_stolen_card" || w[0].GetPaymentId() != payment || w[0].GetCustomerName() != "Annas Bakery" || w[0].GetAmount().GetUnits() != 1190 || w[0].GetDecision() != 0 {
		t.Errorf("the list: %v", w)
	}
	if n := h.number(`SELECT count(*) FROM organizations WHERE id = $1 AND new_until = $2`, h.anna, h.now.Add(suspend.NewFor)); n != 1 {
		t.Error("they do not stay new for longer")
	}
	// No bill comes while it is so.
	bills := len(h.bills(h.anna))
	h.now = h.now.AddDate(0, 0, 25)
	h.run()
	if n := len(h.bills(h.anna)); n != bills {
		t.Errorf("%d bills came while they were suspended", n-bills)
	}

	h.wrote = nil
	h.ok("let them go on", h.goesOn(h.anna))
	if h.why(project) != "" {
		t.Errorf("still suspended for %q", h.why(project))
	}
	h.lastLetter("Your hosting goes on", "all is well")
	if w := h.warnings(); len(w) != 1 || w[0].GetDecision() != billingv1.FraudDecision_FRAUD_DECISION_LET_GO || w[0].GetDecidedBy() != "Ada" || w[0].GetDecidedAt() == nil {
		t.Errorf("the list: %v", w)
	}
	h.run()
	if n := len(h.bills(h.anna)); n != bills+1 {
		t.Errorf("%d bills came once they went on", n-bills)
	}
	h.code("once more", h.goesOn(h.anna), connect.CodeFailedPrecondition, "nothing of this customer's waits")
	h.code("nobody", h.goesOn(uuid.New()), connect.CodeNotFound, "")
	_, err := h.s.EndWarned(h.ctx, &billingv1.EndWarnedRequest{CustomerId: h.anna.String()})
	h.code("end what goes on", err, connect.CodeFailedPrecondition, "nothing of this customer's waits")

	// The same warning says nothing new, and money that the bank takes does.
	h.told = nil
	h.stripe.Warn(payment, "misc")
	h.watch()
	if h.why(project) != "" || len(h.told) != 0 {
		t.Errorf("a second warning about the same payment: %q, told %v", h.why(project), h.told)
	}
	h.stripe.Dispute(payment, 1190, "fraudulent", false)
	h.watch()
	h.watch()
	if h.why(project) != "fraud" || len(h.told) != 1 || h.told[0] != "A payment was taken back, and Annas Bakery is suspended" {
		t.Errorf("taken back for fraud: %q, told %v", h.why(project), h.told)
	}
	h.lastLetter("The bank has taken the money back from us.")
	if w := h.warnings(); len(w) != 1 || !w[0].GetTaken() || w[0].GetDecision() != 0 {
		t.Errorf("the list: %v", w)
	}
	h.hour()
	h.same("after all of it")
}

// TestEndWarned: one click gives the money back and ends all of it.
func TestEndWarned(t *testing.T) {
	h, project, payment := newcomer(t)
	extra := h.bill(h.anna, line("More", 500))
	h.paysOnline(h.anna, extra, goodCard)
	unpaid := h.bill(h.anna, line("Not paid", 700))
	h.pay(h.anna, 300, "") // by transfer, for nothing in particular
	h.stripe.Warn(payment, "unauthorized_use_of_card")
	h.watch()
	h.wrote, h.told = nil, nil
	res, err := h.s.EndWarned(h.ctx, &billingv1.EndWarnedRequest{CustomerId: h.anna.String()})
	h.ok("end it", err)
	if res.GetGivesBack().GetUnits() != 1690 || res.GetLater() || len(h.stripe.Refunds()) != 2 {
		t.Errorf("gives back %v", res)
	}
	h.lastLetter("We have ended your contract", "We give €16.90 back to the card")
	if h.why(project) != "fraud ended" {
		t.Errorf("suspended for %q", h.why(project))
	}
	if n := h.number(`SELECT count(*) FROM subscriptions WHERE customer_id = $1 AND ended_at IS NULL`, h.anna); n != 0 {
		t.Errorf("%d things go on", n)
	}
	for _, b := range h.bills(h.anna) {
		if b.GetInvoice().GetKind() == billingv1.InvoiceKind_INVOICE_KIND_INVOICE && b.GetInvoice().GetOwed().GetUnits() != 0 {
			t.Errorf("they owe %v for %s", b.GetInvoice().GetOwed(), b.GetInvoice().GetNumber())
		}
	}
	// What came by transfer the staff send back themselves.
	if owed, _, credit, _ := h.account(h.anna); owed != 0 || credit != 300 {
		t.Errorf("they owe %d, and have %d", owed, credit)
	}
	if len(h.told) != 1 || !strings.HasPrefix(h.told[0], "Innkeeper: send 3.00 EUR back") {
		t.Errorf("told %v", h.told)
	}
	if len(h.credits(h.anna)) != 3 || h.read(h.anna, unpaid.GetInvoice().GetId()).GetInvoice().GetNumber() == "" {
		t.Errorf("%d credit notes", len(h.credits(h.anna)))
	}
	if w := h.warnings(); len(w) != 1 || w[0].GetDecision() != billingv1.FraudDecision_FRAUD_DECISION_GAVE_BACK {
		t.Errorf("the list: %v", w)
	}
	_, err = h.s.EndWarned(h.ctx, &billingv1.EndWarnedRequest{CustomerId: h.anna.String()})
	h.code("twice", err, connect.CodeFailedPrecondition, "nothing of this customer's waits")
	h.watch()
	h.hour()
	h.same("after all went back")
	h.endedBy("stolen")
}

// TestEndWarnedTaken: what the bank has taken already is not given back twice.
func TestEndWarnedTaken(t *testing.T) {
	h, project, payment := newcomer(t)
	h.stripe.Dispute(payment, 1190, "fraudulent", false)
	h.watch()
	if h.why(project) != "fraud" || h.owes(h.anna) != 1190 {
		t.Fatalf("suspended for %q, and owes %d", h.why(project), h.owes(h.anna))
	}
	h.wrote = nil
	res, err := h.s.EndWarned(h.ctx, &billingv1.EndWarnedRequest{CustomerId: h.anna.String()})
	h.ok("end it", err)
	if res.GetGivesBack() != nil || h.owes(h.anna) != 0 || len(h.giveBacks(h.anna)) != 0 {
		t.Errorf("gives back %v, and they owe %d", res.GetGivesBack(), h.owes(h.anna))
	}
	h.lastLetter("We have ended your contract")
	if strings.Contains(h.wrote[len(h.wrote)-1], "back to the card") {
		t.Errorf("they read that money comes back: %s", h.wrote)
	}
	h.hour()
	h.same("after it was taken and ended")
}

// TestWarnedAndKnown: of a customer whom the host knows, the staff only hear, and so they do
// after a backup was put back, when old warnings come again.
func TestWarnedAndKnown(t *testing.T) {
	for what, change := range map[string]string{
		"known":           `UPDATE organizations SET new_until = NULL WHERE new_until IS NOT NULL`,
		"after a restore": `UPDATE billing_settings SET restored_from = now()`,
	} {
		h, project, payment := newcomer(t)
		h.exec(change)
		h.stripe.Warn(payment, "misc")
		h.watch()
		if h.why(project) != "" || h.way(h.anna).GetWay() == nil || len(h.wrote) != 0 || len(h.told) != 1 || h.told[0] != "A bank warns of a payment by Annas Bakery" {
			t.Errorf("%s: suspended for %q, told %v, wrote %v", what, h.why(project), h.told, h.wrote)
		}
		if w := h.warnings(); len(w) != 1 || w[0].GetStopped() {
			t.Errorf("%s: the list %v", what, w)
		}
		_, err := h.s.EndWarned(h.ctx, &billingv1.EndWarnedRequest{CustomerId: h.anna.String()})
		h.code(what, err, connect.CodeFailedPrecondition, "nothing of this customer's waits")
		h.ok("say that all is well", h.goesOn(h.anna))
		if len(h.wrote) != 0 {
			t.Errorf("%s: they hear that they go on, and never stood still: %v", what, h.wrote)
		}
	}
}

// TestWarnedElsewhere: the host sells something else with the same account.
func TestWarnedElsewhere(t *testing.T) {
	h, project, _ := newcomer(t)
	h.stripe.Warn(h.stripe.Foreign(5000), "misc")
	h.watch()
	if h.why(project) != "" || len(h.told) != 0 || len(h.warnings()) != 0 {
		t.Errorf("suspended for %q, told %v", h.why(project), h.told)
	}
}
