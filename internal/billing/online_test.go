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

// Numbers with which somebody pays, as Stripe has them for tests.
const (
	goodCard   = "4242424242424242"
	emptyCard  = "4000000000009995"
	stolenCard = "4000000000009987"
	asksCard   = "4000002500003155"
	goodDebit  = "DE89370400440532013000"
	badDebit   = "DE62370400440532013001"
)

// online connects Stripe, and returns a bill of Anna's over 11.90 € with its link.
func online(t *testing.T) (h *harness, bill *billingv1.InvoiceDetails, token string) {
	t.Helper()
	h = newHarness(t)
	_, err := h.connect(stripetest.RealPublic, stripetest.RealKey)
	h.ok("connect Stripe", err)
	bill = h.bill(h.anna, line("Hosting", 1190))
	return h, bill, h.token(h.anna, bill)
}

func (h *harness) token(customer uuid.UUID, bill *billingv1.InvoiceDetails) string {
	h.t.Helper()
	url := h.read(customer, bill.GetInvoice().GetId()).GetPayUrl()
	token, ok := strings.CutPrefix(url, "https://panel.example.com/pay/")
	if !ok {
		h.t.Fatalf("the bill cannot be paid: %q", url)
	}
	return token
}

// stranger is somebody who is not signed in, as on the page for paying.
func (h *harness) stranger() context.Context { return h.t.Context() }

func (h *harness) page(token string) *billingv1.ReadPayPageResponse {
	h.t.Helper()
	p, err := h.s.ReadPayPage(h.stranger(), &billingv1.ReadPayPageRequest{Token: token})
	h.ok("read the page for paying", err)
	return p
}

func (h *harness) start(token string, n int64) (*billingv1.StartPayingResponse, error) {
	return h.s.StartPaying(h.stranger(), &billingv1.StartPayingRequest{Token: token, Owed: units(n, "EUR")})
}

func (h *harness) finish(token string) *billingv1.FinishPayingResponse {
	h.t.Helper()
	r, err := h.s.FinishPaying(h.stranger(), &billingv1.FinishPayingRequest{Token: token})
	h.ok("finish paying", err)
	return r
}

// payment is the one that Stripe made last.
func (h *harness) payment() string {
	h.t.Helper()
	all := h.stripe.Payments()
	if len(all) == 0 {
		h.t.Fatal("Stripe has no payment")
	}
	return all[len(all)-1]
}

func (h *harness) watch() {
	h.t.Helper()
	h.ok("ask what is new", h.s.watch(h.t.Context()))
}

// has is what an account of the ledger has.
func (h *harness) has(account string) int64 {
	h.t.Helper()
	return h.number(`SELECT coalesce(sum(amount), 0) FROM ledger_entries WHERE account = $1`, account)
}

// booked is what customers paid online, before the service keeps its fee.
func (h *harness) booked() int64 {
	h.t.Helper()
	return h.number(`SELECT coalesce(sum(e.amount), 0) FROM ledger_entries e JOIN ledger_movements m ON m.id = e.movement_id WHERE e.account = 'gateway' AND m.kind = 'received'`)
}

func TestPayOnline(t *testing.T) {
	h, bill, token := online(t)
	p := h.page(token)
	if p.GetState() != billingv1.PayState_PAY_STATE_OPEN || p.GetHost() != "Ada Hosting GmbH" || p.GetNumber() != bill.GetInvoice().GetNumber() || p.GetOwed().GetUnits() != 1190 || p.GetTrial() ||
		p.GetCheckout().GetKey() != stripetest.RealPublic || p.GetCheckout().GetAmount() != 1190 || p.GetCheckout().GetCurrency() != "eur" || !strings.HasSuffix(p.GetCheckout().GetScript(), "/endive/stripe.js") {
		t.Fatalf("the page: %v", p)
	}
	_, err := h.start(token, 1000)
	h.code("another sum than the page has", err, connect.CodeFailedPrecondition, "another sum")
	one, err := h.start(token, 1190)
	h.ok("begin to pay", err)
	two, err := h.start(token, 1190)
	h.ok("begin in a second window", err)
	if one.GetForBrowser() == "" || one.GetForBrowser() != two.GetForBrowser() || len(h.stripe.Payments()) != 1 {
		t.Errorf("two windows have two payments: %v", h.stripe.Payments())
	}

	// The bank refuses, and then the customer takes another card.
	if err := h.stripe.Pay(h.payment(), emptyCard, true); err == nil {
		t.Fatal("paid with nothing")
	}
	if r := h.finish(token); r.GetState() != billingv1.PayState_PAY_STATE_OPEN {
		t.Errorf("after a refusal: %v", r)
	}
	tries := h.read(h.anna, bill.GetInvoice().GetId()).GetTries()
	if len(tries) != 1 || tries[0].GetState() != billingv1.PayTryState_PAY_TRY_STATE_OPEN || tries[0].GetRefusal() == "" || tries[0].GetWayLast4() != "9995" {
		t.Errorf("what the staff see: %v", tries)
	}
	h.now = h.now.Add(time.Minute)
	h.ok("pay", h.stripe.Pay(h.payment(), goodCard, true))
	if r := h.finish(token); r.GetState() != billingv1.PayState_PAY_STATE_SETTLED {
		t.Errorf("after paying: %v", r)
	}

	owed, _, credit, moved := h.account(h.anna)
	if owed != 0 || credit != 0 || h.has("gateway") != 1190 || h.has("bank") != 0 {
		t.Errorf("owed %d, credit %d, at Stripe %d", owed, credit, h.has("gateway"))
	}
	i := slices.IndexFunc(moved, func(m *billingv1.Movement) bool { return m.GetKind() == billingv1.MovementKind_MOVEMENT_KIND_RECEIVED })
	if i < 0 || moved[i].GetMethod() != billingv1.PaymentMethod_PAYMENT_METHOD_ONLINE || moved[i].GetNote() != "visa 4242, "+h.payment() || !moved[i].GetAt().AsTime().Equal(h.now.Truncate(time.Second)) {
		t.Errorf("what the account says: %v", moved)
	}
	if n := h.number(`SELECT count(*) FROM audit_events WHERE action = 'billing.payment_recorded' AND details->>'payment' = $1`, h.payment()); n != 1 {
		t.Errorf("%d entries in the audit log", n)
	}
	// Nobody pays it again, and it is booked once, however often somebody asks.
	if p := h.page(token); p.GetState() != billingv1.PayState_PAY_STATE_SETTLED || p.GetCheckout() != nil {
		t.Errorf("the page afterwards: %v", p)
	}
	_, err = h.start(token, 1190)
	h.code("pay it again", err, connect.CodeFailedPrecondition, "another sum")
	h.finish(token)
	h.watch()
	h.watch()
	if h.booked() != 1190 {
		t.Errorf("booked again: %d", h.booked())
	}
	if url := h.read(h.anna, bill.GetInvoice().GetId()).GetPayUrl(); url != "" {
		t.Errorf("it can still be paid at %s", url)
	}
	_, err = h.s.TakeBackPayment(h.ctx, &billingv1.TakeBackPaymentRequest{CustomerId: h.anna.String(), MovementId: moved[i].GetId(), Why: "a mistake"})
	h.code("take it back by hand", err, connect.CodeFailedPrecondition, "through the payment service")
	h.exec(`SELECT 1 / (CASE WHEN sum(amount) = 0 THEN 1 ELSE 0 END) FROM ledger_entries`)
}

func TestLinksForPaying(t *testing.T) {
	h, bill, token := online(t)
	for name, token := range map[string]string{
		"nothing": "", "a word": "hello", "one that is made up": strings.Repeat("0", 32), "too long": token + "0", "in capitals": strings.ToUpper(token) + "F",
	} {
		_, err := h.s.ReadPayPage(h.stranger(), &billingv1.ReadPayPageRequest{Token: token})
		h.code(name, err, connect.CodeNotFound, "no bill")
		_, err = h.s.StartPaying(h.stranger(), &billingv1.StartPayingRequest{Token: token, Owed: units(1190, "EUR")})
		h.code(name, err, connect.CodeNotFound, "no bill")
		_, err = h.s.FinishPaying(h.stranger(), &billingv1.FinishPayingRequest{Token: token})
		h.code(name, err, connect.CodeNotFound, "no bill")
	}
	// A customer sees the address, and not what was tried.
	_, err := h.start(token, 1190)
	h.ok("begin to pay", err)
	own, err := h.s.ReadInvoice(h.owner("Anna"), &billingv1.ReadInvoiceRequest{CustomerId: h.anna.String(), InvoiceId: bill.GetInvoice().GetId()})
	h.ok("read one's own bill", err)
	if own.GetDetails().GetPayUrl() == "" || len(own.GetDetails().GetTries()) != 0 {
		t.Errorf("the customer sees %v", own.GetDetails())
	}
	// Another bill has another address, and a credit note has none.
	other := h.bill(h.anna, line("More", 1190))
	if h.token(h.anna, other) == token {
		t.Error("two bills have one address")
	}
	_, err = h.credit(h.anna, other.GetInvoice().GetId())
	h.ok("take a bill back", err)
	if n := h.number(`SELECT count(*) FROM pay_links l JOIN invoices i ON i.id = l.invoice_id WHERE i.kind <> 'invoice'`); n != 0 {
		t.Error("a credit note can be paid")
	}
	// Too little for Stripe: then it is paid by transfer.
	small := h.bill(h.anna, line("A little", 20))
	if url := h.read(h.anna, small.GetInvoice().GetId()).GetPayUrl(); url != "" {
		t.Errorf("0.20 € can be paid at %s", url)
	}
	// Without Stripe, the link says so.
	_, err = h.s.DisconnectGateway(h.ctx, &billingv1.DisconnectGatewayRequest{})
	h.ok("disconnect Stripe", err)
	if p := h.page(token); p.GetState() != billingv1.PayState_PAY_STATE_CLOSED || p.GetCheckout() != nil {
		t.Errorf("without Stripe: %v", p)
	}
	_, err = h.start(token, 1190)
	h.code("pay without Stripe", err, connect.CodeFailedPrecondition, "cannot be paid here now")
	if h.number(`SELECT count(*) FROM payment_attempts WHERE state = 'cancelled'`) != 1 {
		t.Error("the open payment was not ended")
	}
}

func TestAnswersThatAreLost(t *testing.T) {
	h, _, token := online(t)
	lost := stripetest.Fault{Call: "POST /v1/payment_intents", After: true, Status: 502}
	h.stripe.Fail(lost, lost, lost)
	_, err := h.start(token, 1190)
	h.code("no answer", err, connect.CodeUnavailable, "Try again")
	if _, err := h.start(token, 1190); err != nil || len(h.stripe.Payments()) != 1 {
		t.Errorf("another payment after a lost answer: %v, %v", h.stripe.Payments(), err)
	}
	// The customer pays, and the browser is gone before it says so.
	h.ok("pay", h.stripe.Pay(h.payment(), goodCard, true))
	h.stripe.Fail(stripetest.Fault{Call: "GET /v1/events", Status: 500}, stripetest.Fault{Call: "GET /v1/events", Status: 503}, stripetest.Fault{Call: "GET /v1/events", Status: 429})
	if err := h.s.watch(t.Context()); err == nil {
		t.Error("no error without an answer")
	}
	if h.has("gateway") != 0 {
		t.Error("booked without an answer")
	}
	// One look fails. The news comes again until all of it is booked.
	h.stripe.Fail(stripetest.Fault{Call: "GET /v1/payment_intents/*", Status: 400})
	if err := h.s.watch(t.Context()); err == nil {
		t.Error("no error when a look failed")
	}
	h.watch()
	if owed, _, _, _ := h.account(h.anna); owed != 0 || h.has("gateway") != 1190 {
		t.Errorf("owed %d, at Stripe %d", owed, h.has("gateway"))
	}
}

func TestSlowPayments(t *testing.T) {
	h, bill, token := online(t)
	_, err := h.start(token, 1190)
	h.ok("begin to pay", err)
	h.ok("pay by debit", h.stripe.Pay(h.payment(), goodDebit, true))
	if r := h.finish(token); r.GetState() != billingv1.PayState_PAY_STATE_MOVING {
		t.Errorf("on its way: %v", r)
	}
	since := h.now
	h.now = h.now.AddDate(0, 0, 2)
	h.watch()
	d := h.read(h.anna, bill.GetInvoice().GetId())
	if !d.GetInvoice().GetMovingSince().AsTime().Equal(since) || d.GetPayUrl() != "" || d.GetInvoice().GetOwed().GetUnits() != 1190 || h.has("gateway") != 0 {
		t.Errorf("on its way: %v", d.GetInvoice())
	}
	if p := h.page(token); p.GetState() != billingv1.PayState_PAY_STATE_MOVING || !p.GetMovingSince().AsTime().Equal(since) {
		t.Errorf("the page: %v", p)
	}
	_, err = h.start(token, 1190)
	h.code("pay it once more", err, connect.CodeFailedPrecondition, "on its way")
	h.stripe.Arrive(h.payment())
	h.watch()
	if d := h.read(h.anna, bill.GetInvoice().GetId()); d.GetInvoice().GetMovingSince() != nil || d.GetInvoice().GetOwed().GetUnits() != 0 {
		t.Errorf("it arrived: %v", d.GetInvoice())
	}

	// Another one is refused after days, and the bill can be paid again.
	bill = h.bill(h.anna, line("More", 1190))
	token = h.token(h.anna, bill)
	_, err = h.start(token, 1190)
	h.ok("begin to pay", err)
	h.ok("pay by debit", h.stripe.Pay(h.payment(), badDebit, true))
	h.watch()
	h.stripe.Arrive(h.payment())
	h.watch()
	if d := h.read(h.anna, bill.GetInvoice().GetId()); d.GetInvoice().GetMovingSince() != nil || d.GetPayUrl() == "" || d.GetTries()[0].GetRefusal() == "" {
		t.Errorf("it was refused: %v", d)
	}
}

func TestPaidInAnotherWay(t *testing.T) {
	h, bill, token := online(t)
	_, err := h.start(token, 1190)
	h.ok("begin to pay", err)
	h.pay(h.anna, 1190, bill.GetInvoice().GetId())
	h.watch()
	if err := h.stripe.Pay(h.payment(), goodCard, true); err == nil {
		t.Error("a bill that was paid by transfer can still be paid by card")
	}

	// Here, the customer was faster than Innkeeper. The money is theirs.
	bill = h.bill(h.anna, line("More", 1190))
	token = h.token(h.anna, bill)
	_, err = h.start(token, 1190)
	h.ok("begin to pay", err)
	h.pay(h.anna, 1190, bill.GetInvoice().GetId())
	h.ok("pay", h.stripe.Pay(h.payment(), goodCard, true))
	h.watch()
	if owed, _, credit, _ := h.account(h.anna); owed != 0 || credit != 1190 || h.has("gateway") != 1190 {
		t.Errorf("paid twice: owed %d, credit %d", owed, credit)
	}
}

func TestAnotherSumMeanwhile(t *testing.T) {
	h, _, _ := online(t)
	bill := h.bill(h.anna, line("One", 1190), line("Two", 1190))
	token := h.token(h.anna, bill)
	_, err := h.start(token, 2380)
	h.ok("begin to pay", err)
	first := h.payment()
	_, err = h.credit(h.anna, bill.GetInvoice().GetId(), &billingv1.CreditLine{Line: 1, Amount: units(1000, "EUR")})
	h.ok("take a part of it back", err)
	_, err = h.start(token, 2380)
	h.code("the sum of before", err, connect.CodeFailedPrecondition, "another sum")
	owed := h.page(token).GetOwed().GetUnits()
	_, err = h.start(token, owed)
	h.ok("begin with the new sum", err)
	if err := h.stripe.Pay(first, goodCard, true); err == nil || h.payment() == first {
		t.Error("the payment over the sum of before can still be made")
	}
	h.ok("pay", h.stripe.Pay(h.payment(), goodCard, true))
	if r := h.finish(token); r.GetState() != billingv1.PayState_PAY_STATE_SETTLED {
		t.Errorf("paid: %v", r)
	}
}

func TestOddPayments(t *testing.T) {
	for _, tt := range []struct {
		name string
		odd  func(h *harness, id string)
	}{
		{"less came", func(h *harness, id string) { h.stripe.Change(id, 1190, 1, "eur", nil) }},
		{"less was asked for", func(h *harness, id string) { h.stripe.Change(id, 50, 50, "eur", nil) }},
		{"another currency", func(h *harness, id string) { h.stripe.Change(id, 1190, 1190, "jpy", nil) }},
		{"for another bill", func(h *harness, id string) {
			h.stripe.Change(id, 1190, 1190, "eur", map[string]string{"innkeeper_invoice": uuid.NewString()})
		}},
		{"of another customer", func(h *harness, id string) {
			h.stripe.Change(id, 1190, 1190, "eur", map[string]string{"innkeeper_customer": uuid.NewString()})
		}},
		{"of nobody", func(h *harness, id string) {
			h.stripe.Change(id, 1190, 1190, "eur", map[string]string{"innkeeper_attempt": "hello"})
		}},
	} {
		h, bill, token := online(t)
		_, err := h.start(token, 1190)
		h.ok("begin to pay", err)
		h.ok("pay", h.stripe.Pay(h.payment(), goodCard, true))
		tt.odd(h, h.payment())
		h.finish(token)
		if h.has("gateway") != 0 {
			t.Errorf("%s: it was booked", tt.name)
		}
		if len(h.told) != 1 || h.told[0] != "A payment that Innkeeper did not book" {
			t.Errorf("%s: the staff heard %v", tt.name, h.told)
		}
		r, err := h.s.ReadGateway(h.ctx, &billingv1.ReadGatewayRequest{})
		if err != nil || len(r.GetOdd()) != 1 || r.GetOdd()[0].GetPaymentId() != h.payment() || r.GetOdd()[0].GetProblem() == "" || r.GetOdd()[0].GetInvoiceNumber() != bill.GetInvoice().GetNumber() {
			t.Errorf("%s: the list has %v, %v", tt.name, r.GetOdd(), err)
		}
		h.watch() // once is enough
		if len(h.told) != 1 {
			t.Errorf("%s: told again", tt.name)
		}
	}
}

func TestTryItOut(t *testing.T) {
	h := newHarness(t)
	_, err := h.connect(stripetest.TrialPublic, stripetest.TrialKey)
	h.ok("connect Stripe", err)
	bert := h.customer("Bert")
	anna, own := h.bill(h.anna, line("Hosting", 1190)), h.bill(bert, line("Hosting", 1190))
	if h.read(h.anna, anna.GetInvoice().GetId()).GetPayUrl() != "" {
		t.Error("somebody sees it before the host said who")
	}
	_, err = h.s.SetTrialCustomer(h.ctx, &billingv1.SetTrialCustomerRequest{CustomerId: bert.String()})
	h.ok("say who tries it", err)
	if h.read(h.anna, anna.GetInvoice().GetId()).GetPayUrl() != "" {
		t.Error("another customer sees it")
	}
	token := h.token(bert, own)
	if !h.page(token).GetTrial() {
		t.Error("the page does not say that it is a trial")
	}
	_, err = h.start(token, 1190)
	h.ok("begin to pay", err)
	h.ok("pay", h.stripe.Pay(h.payment(), goodCard, true))
	if r := h.finish(token); !r.GetTrialPaid() || r.GetState() != billingv1.PayState_PAY_STATE_OPEN {
		t.Errorf("paid for trying out: %v", r)
	}
	if h.has("gateway") != 0 || h.owes(bert) != 1190 {
		t.Error("money that is none is in the books")
	}
	if tries := h.read(bert, own.GetInvoice().GetId()).GetTries(); len(tries) != 1 || !tries[0].GetTrial() || tries[0].GetState() != billingv1.PayTryState_PAY_TRY_STATE_PAID {
		t.Errorf("what the staff see: %v", tries)
	}
	_, err = h.start(token, 1190)
	h.ok("try it again", err)
}

func TestManyAtOnce(t *testing.T) {
	h, _, token := online(t)
	var all sync.WaitGroup
	for range 12 {
		all.Go(func() { _, _ = h.start(token, 1190) })
	}
	all.Wait()
	if n := h.number(`SELECT count(*) FROM payment_attempts`); n != 1 || len(h.stripe.Payments()) != 1 {
		t.Fatalf("%d attempts, and %d payments", n, len(h.stripe.Payments()))
	}
	h.ok("pay", h.stripe.Pay(h.payment(), goodCard, true))
	for i := range 12 {
		all.Go(func() {
			if i%2 == 0 {
				_ = h.s.watch(context.WithoutCancel(t.Context()))
				return
			}
			_, _ = h.s.FinishPaying(context.WithoutCancel(t.Context()), &billingv1.FinishPayingRequest{Token: token})
		})
	}
	all.Wait()
	if h.booked() != 1190 || h.owes(h.anna) != 0 {
		t.Errorf("booked %d", h.booked())
	}
}

func TestNewsFromLongAgo(t *testing.T) {
	h, _, token := online(t)
	_, err := h.start(token, 1190)
	h.ok("begin to pay", err)
	h.ok("nearly pay", h.stripe.Pay(h.payment(), asksCard, false))
	h.watch()
	if tries := h.number(`SELECT count(*) FROM payment_attempts WHERE state = 'asked'`); tries != 1 {
		t.Error("the bank's question is not known")
	}
	h.ok("pay", h.stripe.Pay(h.payment(), goodCard, true))
	h.now = h.now.AddDate(0, 0, 40) // the server was off
	h.watch()
	if h.booked() != 1190 {
		t.Error("what happened 40 days ago is not booked")
	}
}

func TestKeyThatIsGone(t *testing.T) {
	h, _, token := online(t)
	_, err := h.start(token, 1190)
	h.ok("begin to pay", err)
	h.ok("pay by debit", h.stripe.Pay(h.payment(), goodDebit, true))
	h.watch()
	h.stripe.Revoke(true)
	for range 2 {
		if err := h.s.watch(t.Context()); err == nil {
			t.Error("no error with a key that is gone")
		}
	}
	if len(h.told) != 1 || h.told[0] != "Nobody can pay by card" {
		t.Errorf("the staff heard %v", h.told)
	}
	other := h.bill(h.anna, line("More", 1190))
	if h.read(h.anna, other.GetInvoice().GetId()).GetPayUrl() != "" {
		t.Error("a bill can be paid with a key that is gone")
	}
	// The host disconnects it, and connects the account again. What was on its way goes on.
	_, err = h.s.DisconnectGateway(h.ctx, &billingv1.DisconnectGatewayRequest{})
	h.ok("disconnect Stripe", err)
	h.watch()
	h.stripe.Revoke(false)
	h.stripe.Arrive(h.payment())
	_, err = h.connect(stripetest.RealPublic, stripetest.RealKey)
	h.ok("connect it again", err)
	h.now = h.now.AddDate(0, 0, 2)
	h.watch()
	if h.booked() != 1190 || h.number(`SELECT count(*) FROM payment_services`) != 1 {
		t.Errorf("booked %d", h.booked())
	}
}
