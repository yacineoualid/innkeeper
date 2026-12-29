// SPDX-License-Identifier: AGPL-3.0-only

package billing

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"

	billingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/billing/v1"
	"github.com/yacineoualid/innkeeper/internal/pay/stripe/stripetest"
)

const (
	alwaysAsks  = "4000002760003184"
	brokeLater  = "4000000000000341"
	expiredSoon = "4000000000000069"
)

func (h *harness) way(customer uuid.UUID) *billingv1.ReadWayResponse {
	h.t.Helper()
	r, err := h.s.ReadWay(h.ctx, &billingv1.ReadWayRequest{CustomerId: customer.String()})
	h.ok("read a way to pay", err)
	return r
}

// keepLink is the end of an address at which a way to pay can be kept.
func (h *harness) keepLink(customer uuid.UUID) string {
	h.t.Helper()
	r, err := h.s.AddWay(h.ctx, &billingv1.AddWayRequest{CustomerId: customer.String()})
	h.ok("ask for a page to keep a way to pay", err)
	return strings.TrimPrefix(r.GetUrl(), "https://panel.example.com/pay/")
}

// keeps has a customer keep a way to pay without a bill.
func (h *harness) keeps(customer uuid.UUID, number string) {
	h.t.Helper()
	token := h.keepLink(customer)
	p := h.page(token)
	r, err := h.s.StartPaying(h.stranger(), &billingv1.StartPayingRequest{Token: token, Keep: true, KeepText: p.GetKeepText()})
	h.ok("begin to keep it", err)
	all := h.stripe.Setups()
	setup := all[len(all)-1]
	if !strings.HasPrefix(r.GetForBrowser(), setup) {
		h.t.Fatalf("the browser gets %q", r.GetForBrowser())
	}
	h.ok("keep it", h.stripe.SetUp(setup, number, true))
	if f := h.finish(token); f.GetState() != billingv1.PayState_PAY_STATE_SETTLED {
		h.t.Fatalf("after keeping it: %v", f)
	}
}

// due has a bill for a customer that is due in so many days.
func (h *harness) due(customer uuid.UUID, price int64) *billingv1.InvoiceDetails {
	h.t.Helper()
	return h.bill(customer, line("Hosting", price))
}

func (h *harness) takeAll() {
	h.t.Helper()
	h.ok("take what is due", h.s.each(h.t.Context(), h.s.takeDue))
}

func TestPaidByItself(t *testing.T) {
	h := newHarness(t)
	_, err := h.connect(stripetest.RealPublic, stripetest.RealKey)
	h.ok("connect Stripe", err)
	h.automatic(14)
	if r := h.way(h.anna); r.GetWay() != nil || !r.GetOffered() || !r.GetAutomatic() {
		t.Errorf("before: %v", r)
	}
	h.keeps(h.anna, goodCard)
	r := h.way(h.anna)
	if w := r.GetWay(); w.GetKind() != "card" || w.GetBrand() != "visa" || w.GetLast4() != "4242" || w.GetEndsMonth() != 12 || !strings.HasPrefix(w.GetAgreedText(), "I allow Ada Hosting GmbH to take") {
		t.Errorf("what is kept: %v", w)
	}
	h.lastLetter("Your invoices are now paid by themselves", "Visa card ending in 4242")

	bill := h.due(h.anna, 1190)
	d := h.read(h.anna, bill.GetInvoice().GetId())
	due := d.GetInvoice().GetDueOn().AsTime()
	if !d.GetTakenOn().AsTime().Equal(due) || d.GetWay().GetLast4() != "4242" {
		t.Errorf("the bill says %v, %v", d.GetTakenOn(), d.GetWay())
	}
	// Nothing is taken before the day, nor in the night.
	h.now = time.Date(due.Year(), due.Month(), due.Day(), 20, 0, 0, 0, time.UTC).AddDate(0, 0, -1)
	h.takeAll()
	h.now = time.Date(due.Year(), due.Month(), due.Day(), 6, 0, 0, 0, time.UTC) // seven in Berlin
	h.takeAll()
	if len(h.stripe.Payments()) != 0 {
		t.Fatal("it was taken too early")
	}
	h.now = h.now.Add(time.Hour)
	h.takeAll()
	h.takeAll()
	if h.owes(h.anna) != 0 || h.has("gateway") != 1190 || len(h.stripe.Payments()) != 1 {
		t.Errorf("owed %d, at Stripe %d", h.owes(h.anna), h.has("gateway"))
	}
	h.lastLetter("Paid: invoice "+bill.GetInvoice().GetNumber(), "€11.90", "Visa card ending in 4242")
	if try := h.read(h.anna, bill.GetInvoice().GetId()).GetTries()[0]; !try.GetByItself() || try.GetState() != billingv1.PayTryState_PAY_TRY_STATE_PAID {
		t.Errorf("what the staff see: %v", try)
	}

	// They stop it. Stripe forgets it, too, and the next bill is not taken.
	_, err = h.s.RemoveWay(h.ctx, &billingv1.RemoveWayRequest{CustomerId: h.anna.String()})
	h.ok("remove it", err)
	if len(h.stripe.Ways()) != 0 || h.way(h.anna).GetWay() != nil {
		t.Error("it is still kept")
	}
	_, err = h.s.RemoveWay(h.ctx, &billingv1.RemoveWayRequest{CustomerId: h.anna.String()})
	h.code("remove it twice", err, connect.CodeFailedPrecondition, "no way to pay is kept")
	h.due(h.anna, 500)
	h.now = h.now.AddDate(0, 0, 20)
	h.takeAll()
	if h.owes(h.anna) != 500 {
		t.Error("it was taken without a way to pay")
	}
}

func TestBankRefusesLater(t *testing.T) {
	for _, tt := range []struct {
		number, words string
		asks          bool
	}{
		{brokeLater, "not enough money", false},
		{expiredSoon, "does not pay with it any more", false},
		{alwaysAsks, "wants to see you", true},
	} {
		h := newHarness(t)
		_, err := h.connect(stripetest.RealPublic, stripetest.RealKey)
		h.ok("connect Stripe", err)
		h.automatic(14)
		h.keeps(h.anna, tt.number)
		bill := h.due(h.anna, 1190)
		h.now = h.now.AddDate(0, 0, 20)
		h.takeAll()
		letters := len(h.wrote)
		h.lastLetter("Invoice "+bill.GetInvoice().GetNumber()+" could not be paid", tt.words, "https://panel.example.com/pay/")
		h.takeAll() // once is enough: when to try again is for later
		h.watch()
		if len(h.wrote) != letters || h.owes(h.anna) != 1190 || len(h.stripe.Payments()) != 1 {
			t.Errorf("%s: tried again: %v", tt.number, h.stripe.Payments())
		}
		// The link in the email leads to the same payment, which they can make now.
		token := h.token(h.anna, bill)
		p := h.page(token)
		if (p.GetAsks() != nil) != tt.asks || tt.asks && p.GetAsks().GetLast4() != tt.number[12:] || p.GetAsks().GetAgreedText() != "" {
			t.Errorf("%s: the page asks about %v", tt.number, p.GetAsks())
		}
		s, err := h.s.StartPaying(h.stranger(), &billingv1.StartPayingRequest{Token: token, Owed: units(1190, "EUR"), Confirm: true})
		if tt.asks {
			h.ok("confirm it", err)
			if s.GetWayId() != h.stripe.Ways()[0] {
				t.Errorf("they confirm %q", s.GetWayId())
			}
		} else {
			h.code("confirm what nobody asked about", err, connect.CodeFailedPrecondition, "another sum")
		}
		_, err = h.start(token, 1190)
		h.ok("begin to pay", err)
		h.ok("pay", h.stripe.Pay(h.payment(), goodCard, true))
		if r := h.finish(token); r.GetState() != billingv1.PayState_PAY_STATE_SETTLED || len(h.stripe.Payments()) != 1 {
			t.Errorf("%s: paid: %v", tt.number, r)
		}
	}
}

func TestKeepWhilePayingABill(t *testing.T) {
	h, _, token := online(t)
	h.automatic(14)
	text := h.page(token).GetKeepText()
	if text == "" {
		t.Fatal("nothing can be kept")
	}
	_, err := h.s.StartPaying(h.stranger(), &billingv1.StartPayingRequest{Token: token, Owed: units(1190, "EUR"), Keep: true, KeepText: "I agree to nothing"})
	h.code("other words", err, connect.CodeFailedPrecondition, "words")
	// They set the tick after they had begun without it.
	_, err = h.start(token, 1190)
	h.ok("begin to pay", err)
	_, err = h.s.StartPaying(h.stranger(), &billingv1.StartPayingRequest{Token: token, Owed: units(1190, "EUR"), Keep: true, KeepText: text})
	h.ok("begin with the tick", err)
	h.ok("pay", h.stripe.Pay(h.payment(), "IDEAL", true))
	h.finish(token)
	if w := h.way(h.anna).GetWay(); w.GetKind() != "sepa_debit" || w.GetLast4() != "5264" || w.GetAgreedText() != text {
		t.Errorf("what is kept: %v", w)
	}
	// Another one takes its place, and Stripe forgets the first.
	h.keeps(h.anna, goodCard)
	h.watch()
	if len(h.stripe.Ways()) != 1 || h.way(h.anna).GetWay().GetLast4() != "4242" {
		t.Errorf("kept: %v, %v", h.stripe.Ways(), h.way(h.anna).GetWay())
	}
	// With a tick that was taken away again, nothing is kept.
	other := h.customer("Bert")
	bill := h.due(other, 1190)
	token = h.token(other, bill)
	_, err = h.s.StartPaying(h.stranger(), &billingv1.StartPayingRequest{Token: token, Owed: units(1190, "EUR"), Keep: true, KeepText: text})
	h.ok("begin with the tick", err)
	_, err = h.start(token, 1190)
	h.ok("begin without it", err)
	h.ok("pay", h.stripe.Pay(h.payment(), goodCard, true))
	h.finish(token)
	if h.way(other).GetWay() != nil || len(h.stripe.Ways()) != 1 {
		t.Error("something is kept without a tick")
	}
}

func TestPayWithWay(t *testing.T) {
	h, bill, _ := online(t)
	id := bill.GetInvoice().GetId()
	with := func(customer uuid.UUID, id string) (billingv1.WayResult, error) {
		r, err := h.s.PayWithWay(h.ctx, &billingv1.PayWithWayRequest{CustomerId: customer.String(), InvoiceId: id})
		return r.GetResult(), err
	}
	_, err := with(h.anna, id)
	h.code("without one", err, connect.CodeFailedPrecondition, "no way to pay is kept")
	h.keeps(h.anna, brokeLater)
	if r, err := with(h.anna, id); err != nil || r != billingv1.WayResult_WAY_RESULT_REFUSED {
		t.Errorf("refused: %v, %v", r, err)
	}
	if r, err := with(h.anna, id); err != nil || r != billingv1.WayResult_WAY_RESULT_REFUSED || len(h.stripe.Payments()) != 2 {
		t.Errorf("refused again: %v, %v", r, err)
	}
	h.keeps(h.anna, alwaysAsks)
	if r, err := with(h.anna, id); err != nil || r != billingv1.WayResult_WAY_RESULT_ASKED {
		t.Errorf("asked: %v, %v", r, err)
	}
	h.keeps(h.anna, goodCard)
	fault := stripetest.Fault{Call: "POST /v1/payment_intents/*/confirm", After: true, Status: 500}
	h.stripe.Fail(fault, fault, fault)
	if r, err := with(h.anna, id); err != nil || r != billingv1.WayResult_WAY_RESULT_LATER || h.has("gateway") != 0 {
		t.Errorf("no answer: %v, %v", r, err)
	}
	n := len(h.stripe.Payments())
	h.takeAll() // it goes on where it was
	if h.owes(h.anna) != 0 || h.has("gateway") != 1190 || len(h.stripe.Payments()) != n {
		t.Errorf("owed %d after the answer, with %d payments", h.owes(h.anna), len(h.stripe.Payments()))
	}
	_, err = with(h.anna, id)
	h.code("pay it again", err, connect.CodeFailedPrecondition, "nothing is owed")
	other := h.customer("Bert")
	_, err = with(other, id)
	h.code("somebody else's bill", err, connect.CodeNotFound, "no such bill")
	h.keeps(other, goodDebit)
	_, err = with(other, id)
	h.code("somebody else's bill, with a way", err, connect.CodeNotFound, "no such bill")
	slow := h.due(other, 700)
	if r, err := with(other, slow.GetInvoice().GetId()); err != nil || r != billingv1.WayResult_WAY_RESULT_MOVING {
		t.Errorf("a debit: %v, %v", r, err)
	}
	_, err = with(other, slow.GetInvoice().GetId())
	h.code("while it is on its way", err, connect.CodeFailedPrecondition, "on its way")
}

func TestOldBillsAreNotTaken(t *testing.T) {
	h, old, _ := online(t)
	h.automatic(14)
	h.now = h.now.AddDate(0, 0, 30) // it is long overdue
	// They keep a card while they pay another bill. Nobody asked them about the old one.
	another := h.due(h.anna, 500)
	token := h.token(h.anna, another)
	_, err := h.s.StartPaying(h.stranger(), &billingv1.StartPayingRequest{Token: token, Owed: units(500, "EUR"), Keep: true, KeepText: h.page(token).GetKeepText()})
	h.ok("begin to pay", err)
	h.ok("pay", h.stripe.Pay(h.payment(), goodCard, true))
	h.finish(token)
	h.takeAll()
	if h.owes(h.anna) != 1190 || h.read(h.anna, old.GetInvoice().GetId()).GetTakenOn() != nil {
		t.Error("a bill was taken that was due before they agreed")
	}
	// Without bills that come by themselves, nothing is taken by itself.
	h.due(h.anna, 700)
	_, err = h.s.SetAutomaticBilling(h.ctx, &billingv1.SetAutomaticBillingRequest{LeadDays: 14})
	h.ok("turn it off", err)
	h.now = h.now.AddDate(0, 0, 30)
	h.takeAll()
	if h.owes(h.anna) != 1890 {
		t.Error("it was taken though it is off")
	}
	// Somebody is about to pay it: they are left alone for an hour.
	h.automatic(14)
	bill := h.due(h.anna, 300)
	h.now = time.Date(2027, 4, 1, 9, 0, 0, 0, time.UTC)
	token = h.token(h.anna, bill)
	_, err = h.start(token, 300)
	h.ok("begin to pay", err)
	first := h.payment()
	h.takeAll()
	if !slices.Contains(h.stripe.Payments(), first) || h.number(`SELECT count(*) FROM payment_attempts WHERE invoice_id = $1`, bill.GetInvoice().GetId()) != 1 {
		t.Error("the page was taken away from somebody who pays")
	}
	h.now = h.now.Add(2 * time.Hour)
	h.takeAll()
	if h.read(h.anna, bill.GetInvoice().GetId()).GetInvoice().GetOwed().GetUnits() != 0 {
		t.Error("it was not taken two hours later")
	}
	if err := h.stripe.Pay(first, goodCard, true); err == nil {
		t.Error("it can be paid a second time")
	}
}

func TestWaysAreForgotten(t *testing.T) {
	h := newHarness(t)
	_, err := h.connect(stripetest.RealPublic, stripetest.RealKey)
	h.ok("connect Stripe", err)
	h.keeps(h.anna, goodCard)
	way := h.stripe.Ways()[0]
	h.stripe.NewCard(way, "1111", 2035)
	h.watch()
	if w := h.way(h.anna).GetWay(); w.GetLast4() != "1111" || w.GetEndsYear() != 2035 {
		t.Errorf("the bank sent a new card: %v", w)
	}
	h.stripe.Drop(way)
	h.watch()
	if h.way(h.anna).GetWay() != nil {
		t.Error("it is gone at Stripe, and still here")
	}

	// A customer is removed: Stripe forgets them. That they agreed is kept for 14 months.
	bert := h.customer("Bert")
	h.keeps(bert, goodCard)
	h.exec(`DELETE FROM organizations WHERE id = $1`, bert)
	h.watch()
	if len(h.stripe.Ways()) != 0 || h.stripe.Customers() != 1 {
		t.Errorf("Stripe still has %v of %d customers", h.stripe.Ways(), h.stripe.Customers())
	}
	if n := h.number(`SELECT count(*) FROM ways_to_pay WHERE customer_id IS NULL AND agreed_text <> ''`); n != 1 {
		t.Errorf("%d proofs", n)
	}
	h.now = h.now.AddDate(0, 15, 0)
	h.watch()
	if n := h.number(`SELECT count(*) FROM ways_to_pay`); n != 0 {
		t.Errorf("%d proofs after 15 months", n)
	}
}

func TestLinksForKeeping(t *testing.T) {
	h := newHarness(t)
	_, err := h.s.AddWay(h.ctx, &billingv1.AddWayRequest{CustomerId: h.anna.String()})
	h.code("without Stripe", err, connect.CodeFailedPrecondition, "can be kept")
	_, err = h.connect(stripetest.RealPublic, stripetest.RealKey)
	h.ok("connect Stripe", err)
	token := h.keepLink(h.anna)
	p := h.page(token)
	if !p.GetKeeping() || p.GetState() != billingv1.PayState_PAY_STATE_OPEN || p.GetNumber() != "" || p.GetOwed() != nil || p.GetCheckout().GetCurrency() != "eur" || p.GetCheckout().GetAmount() != 0 {
		t.Errorf("the page: %v", p)
	}
	_, err = h.s.StartPaying(h.stranger(), &billingv1.StartPayingRequest{Token: token})
	h.code("without agreeing", err, connect.CodeFailedPrecondition, "words")
	if f := h.finish(token); f.GetState() != billingv1.PayState_PAY_STATE_OPEN {
		t.Errorf("finished without a start: %v", f)
	}
	one, err := h.s.StartPaying(h.stranger(), &billingv1.StartPayingRequest{Token: token, Keep: true, KeepText: p.GetKeepText()})
	h.ok("begin", err)
	two, err := h.s.StartPaying(h.stranger(), &billingv1.StartPayingRequest{Token: token, Keep: true, KeepText: p.GetKeepText()})
	h.ok("begin again", err)
	if one.GetForBrowser() != two.GetForBrowser() {
		t.Error("two windows keep two ways")
	}
	// The browser never comes back. Innkeeper asks after a while.
	all := h.stripe.Setups()
	h.ok("keep it", h.stripe.SetUp(all[len(all)-1], goodCard, true))
	h.now = h.now.Add(11 * time.Minute)
	h.watch()
	if h.way(h.anna).GetWay() == nil {
		t.Error("it is not kept")
	}
	if p := h.page(token); p.GetState() != billingv1.PayState_PAY_STATE_SETTLED {
		t.Errorf("the page afterwards: %v", p)
	}
	_, err = h.s.StartPaying(h.stranger(), &billingv1.StartPayingRequest{Token: token, Keep: true, KeepText: p.GetKeepText()})
	h.code("use it twice", err, connect.CodeFailedPrecondition, "can be kept")
	old := h.keepLink(h.anna)
	h.now = h.now.AddDate(0, 0, 8)
	_, err = h.s.ReadPayPage(h.stranger(), &billingv1.ReadPayPageRequest{Token: old})
	h.code("after a week", err, connect.CodeNotFound, "no bill")
}

func TestOrderedAndPaidAtOnce(t *testing.T) {
	h := newHarness(t)
	_, err := h.connect(stripetest.RealPublic, stripetest.RealKey)
	h.ok("connect Stripe", err)
	h.automatic(14)
	h.keeps(h.anna, goodCard)
	small, price := h.product("hosting", "Small", "month", 1000, 0)
	_, more := h.product("hosting", "Large", "month", 3000, 0)
	sub := h.give(h.anna, small, price, "")
	h.project("bakery", h.anna, sub)
	h.run()
	h.pay(h.anna, h.owes(h.anna), "")
	r, err := h.changes(h.owner("Anna"), h.anna, sub, more, false)
	h.ok("order a bigger plan", err)
	if r.GetInvoiceNumber() == "" {
		t.Fatal("there is no bill for it")
	}
	owed := h.owes(h.anna)
	if owed <= 0 {
		t.Fatal("nothing is to be paid for it")
	}
	h.now = time.Date(h.now.Year(), h.now.Month(), h.now.Day(), 23, 0, 0, 0, time.UTC) // also at night
	var all sync.WaitGroup
	for range 8 {
		all.Go(func() { _ = h.s.each(context.WithoutCancel(t.Context()), h.s.takeDue) })
	}
	all.Wait()
	if h.owes(h.anna) != 0 || h.has("gateway") != owed || len(h.stripe.Payments()) != 1 {
		t.Errorf("owed %d, at Stripe %d of %d, with %d payments", h.owes(h.anna), h.has("gateway"), owed, len(h.stripe.Payments()))
	}
}
