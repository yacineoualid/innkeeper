// SPDX-License-Identifier: AGPL-3.0-only

package billing

import (
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"

	billingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/billing/v1"
	"github.com/yacineoualid/innkeeper/internal/pay/stripe/stripetest"
)

// cardFee is what the made-up Stripe keeps of 11.90 euros.
const cardFee = 43

// paysOnline has a bill paid by card, and returns Stripe's name for the payment.
func (h *harness) paysOnline(customer uuid.UUID, bill *billingv1.InvoiceDetails, number string) string {
	h.t.Helper()
	token, owed := h.token(customer, bill), bill.GetInvoice().GetOwed()
	_, err := h.s.StartPaying(h.stranger(), &billingv1.StartPayingRequest{Token: token, Owed: owed})
	h.ok("begin to pay", err)
	id := h.payment()
	h.ok("pay", h.stripe.Pay(id, number, true))
	h.stripe.Arrive(id)
	if r := h.finish(token); r.GetState() != billingv1.PayState_PAY_STATE_SETTLED {
		h.t.Fatalf("not paid: %v", r)
	}
	return id
}

func (h *harness) giveBacks(customer uuid.UUID) []*billingv1.OnlinePayment {
	h.t.Helper()
	r, err := h.s.ListGiveBacks(h.ctx, &billingv1.ListGiveBacksRequest{CustomerId: customer.String()})
	h.ok("list what can be given back", err)
	return r.GetPayments()
}

func (h *harness) giveBack(customer uuid.UUID, payment string, n int64, key string) (*billingv1.GiveBackResponse, error) {
	return h.s.GiveBack(h.ctx, &billingv1.GiveBackRequest{CustomerId: customer.String(), PaymentId: payment, Amount: units(n, "EUR"), Key: key})
}

// hour lets an hour go by, after which Innkeeper reads the statement again.
func (h *harness) hour() {
	h.t.Helper()
	h.now = h.now.Add(61 * time.Minute)
	h.watch()
}

func (h *harness) money() *billingv1.ReadGatewayMoneyResponse {
	h.t.Helper()
	r, err := h.s.ReadGatewayMoney(h.ctx, &billingv1.ReadGatewayMoneyRequest{})
	h.ok("read what Stripe has", err)
	return r
}

// same sees that the books and Stripe say the same.
func (h *harness) same(when string) {
	h.t.Helper()
	m := h.money()
	if m.GetWaiting() != 0 || len(m.GetBalances()) != 1 || m.GetBalances()[0].GetHas().GetUnits() != m.GetBalances()[0].GetBooks().GetUnits() {
		h.t.Errorf("%s: %v wait, and the balances are %v", when, m.GetWaiting(), m.GetBalances())
	}
	h.exec(`SELECT 1 / (CASE WHEN count(*) = 0 THEN 1 ELSE 0 END) FROM (SELECT currency FROM ledger_entries GROUP BY currency HAVING sum(amount) <> 0) x`)
}

func TestGiveBack(t *testing.T) {
	h, bill, _ := online(t)
	h.paysOnline(h.anna, bill, goodCard)
	all := h.giveBacks(h.anna)
	if len(all) != 1 || all[0].GetLeft().GetUnits() != 1190 || all[0].GetWay().GetLast4() != "4242" || all[0].GetInvoiceNumber() != bill.GetInvoice().GetNumber() {
		t.Fatalf("what can be given back: %v", all)
	}
	id, key := all[0].GetId(), uuid.NewString()
	_, err := h.giveBack(h.anna, id, 500, key)
	h.code("without credit", err, connect.CodeFailedPrecondition, "0.00 EUR of credit")
	_, err = h.credit(h.anna, bill.GetInvoice().GetId(), &billingv1.CreditLine{Line: 1, Amount: eur(700)})
	h.ok("take a part of the bill back", err)
	_, err = h.giveBack(h.anna, id, 1200, key)
	h.code("more than was paid", err, connect.CodeFailedPrecondition, "only 11.90 EUR is left")
	other := h.customer("Bert")
	_, err = h.giveBack(other, id, 100, key)
	h.code("of somebody else", err, connect.CodeNotFound, "no such payment")

	fault := stripetest.Fault{Call: "POST /v1/refunds", After: true, Status: 500}
	h.stripe.Fail(fault, fault, fault)
	r, err := h.giveBack(h.anna, id, 500, key)
	h.ok("give a part back", err)
	if _, _, credit, _ := h.account(h.anna); !r.GetLater() || credit != 200 {
		t.Errorf("without an answer: %v, %d of credit", r, credit)
	}
	if _, err := h.giveBack(h.anna, id, 500, key); err != nil || len(h.stripe.Refunds()) != 1 {
		t.Errorf("sent twice: %v, %v", h.stripe.Refunds(), err)
	}
	h.watch()
	if len(h.stripe.Refunds()) != 1 || h.has("gateway") != 1190-500 || h.giveBacks(h.anna)[0].GetLeft().GetUnits() != 690 {
		t.Errorf("given back: %v, %d at Stripe", h.stripe.Refunds(), h.has("gateway"))
	}
	h.hour()
	h.same("after giving back")

	// The bank does not take it. It is their credit again.
	h.stripe.FailRefund(h.stripe.Refunds()[0])
	h.watch()
	h.watch()
	if _, _, credit, moved := h.account(h.anna); credit != 700 || h.has("gateway") != 1190-cardFee || len(h.told) != 1 || !strings.Contains(moved[0].GetNote(), "expired or canceled card") {
		t.Errorf("it came back: %d of credit, %d at Stripe, told %v, %v", credit, h.has("gateway"), h.told, moved[0])
	}
	h.hour()
	h.same("after it came back")

	// Stripe does not do it: then nothing moved.
	h.stripe.Dispute(h.payment(), 1190, "fraudulent", true)
	_, err = h.giveBack(h.anna, id, 100, uuid.NewString())
	h.code("Stripe refuses", err, connect.CodeFailedPrecondition, "nothing was given back")
	if _, _, credit, _ := h.account(h.anna); credit != 700 {
		t.Errorf("%d of credit after Stripe refused", credit)
	}
}

func TestRefundAtStripe(t *testing.T) {
	h, bill, _ := online(t)
	id := h.paysOnline(h.anna, bill, goodCard)
	h.watch()
	h.ok("give back at Stripe", h.stripe.RefundThere(id, 400))
	h.watch()
	h.watch()
	owed, _, credit, _ := h.account(h.anna)
	if owed != 0 || credit != -400 || h.has("gateway") != 1190-400 || len(h.told) != 1 || h.told[0] != "Money was given back without a credit note" {
		t.Errorf("owed %d, credit %d, at Stripe %d, told %v", owed, credit, h.has("gateway"), h.told)
	}
	h.hour()
	h.same("after a refund at Stripe")
}

func TestDisputedPayments(t *testing.T) {
	h, bill, _ := online(t)
	h.automatic(14)
	h.keeps(h.anna, goodCard)
	id := h.paysOnline(h.anna, bill, goodCard)
	h.watch()

	// The bank asks at first. Nothing moves.
	d := h.stripe.Dispute(id, 1190, "fraudulent", true)
	h.watch()
	if h.owes(h.anna) != 0 || h.way(h.anna).GetWay() == nil || len(h.told) != 1 || h.told[0] != "A bank asks about a payment" {
		t.Errorf("the bank only asks: %v", h.told)
	}
	h.stripe.Escalate(d)
	h.watch()
	h.watch()
	if h.owes(h.anna) != 1190 || h.has("gateway") != 0 || len(h.told) != 2 || h.told[1] != "A payment was taken back" {
		t.Errorf("taken back: %d owed, %d at Stripe, told %v", h.owes(h.anna), h.has("gateway"), h.told)
	}
	if h.way(h.anna).GetWay() != nil {
		t.Error("their card would be charged again by itself")
	}
	m := h.money().GetDisputes()
	if len(m) != 1 || m[0].GetState() != billingv1.DisputeState_DISPUTE_STATE_OPEN || m[0].GetCustomerName() != "Annas Bakery" || m[0].GetInvoiceNumber() != bill.GetInvoice().GetNumber() || m[0].GetAnswerBy() == nil {
		t.Errorf("the list: %v", m)
	}
	// They keep another card later. The bill that they took back is not taken from it.
	h.keeps(h.anna, goodCard)
	h.now = h.now.AddDate(0, 0, 20)
	h.takeAll()
	if h.owes(h.anna) != 1190 {
		t.Error("a bill was taken by itself that somebody took back")
	}
	h.hour()
	h.same("while it is taken back")

	h.stripe.CloseDispute(d, true)
	h.watch()
	h.watch()
	if h.owes(h.anna) != 0 || len(h.told) != 3 || h.told[2] != "You won: a payment came back" || h.money().GetDisputes()[0].GetState() != billingv1.DisputeState_DISPUTE_STATE_WON {
		t.Errorf("won: %d owed, told %v", h.owes(h.anna), h.told)
	}
	h.hour()
	h.same("after it was won")

	// A debit can be taken back without a reason, and nobody can answer. What of it is credit
	// goes first.
	debit := h.bill(h.anna, line("More", 800))
	id = h.paysOnline(h.anna, debit, goodDebit)
	_, err := h.credit(h.anna, debit.GetInvoice().GetId(), &billingv1.CreditLine{Line: 1, Amount: eur(300)})
	h.ok("take a part of it back", err)
	h.stripe.Dispute(id, 800, "debit_not_authorized", false)
	h.watch()
	if owed, _, credit, _ := h.account(h.anna); owed != 500 || credit != 0 || h.told[len(h.told)-1] != "A payment was taken back" {
		t.Errorf("a debit is taken back: %d owed, %d of credit, told %v", owed, credit, h.told)
	}
	h.hour()
	h.same("after a debit was taken back")
}

func TestStatementInTheBooks(t *testing.T) {
	h := newHarness(t)
	h.stripe.Elsewhere(10_000) // the host sold something before
	h.now = h.now.Add(time.Hour)
	_, err := h.connect(stripetest.RealPublic, stripetest.RealKey)
	h.ok("connect Stripe", err)
	h.watch()
	if before := h.has("gateway"); before != 10_000-175 || h.has("elsewhere") != -before {
		t.Errorf("what was there before: %d, and %d elsewhere", before, h.has("elsewhere"))
	}
	h.same("at the beginning")

	first := h.bill(h.anna, line("Hosting", 1190))
	h.paysOnline(h.anna, first, goodCard)
	h.paysOnline(h.anna, h.bill(h.anna, line("Hosting", 2000)), goodDebit)
	h.stripe.Elsewhere(500)
	h.stripe.Charge(99)
	h.hour()
	if h.money().GetWaiting() != 1 { // nobody knows yet what the other thing is
		t.Errorf("%d wait", h.money().GetWaiting())
	}
	h.now = h.now.AddDate(0, 0, 1)
	h.hour()
	h.same("with fees")
	if fees := h.has("fees"); fees != cardFee+55+33+99 {
		t.Errorf("fees of %d", fees)
	}

	// A payout, taken apart.
	id, n := h.stripe.Payout()
	h.hour()
	h.same("after a payout")
	p := h.money().GetPayouts()
	if h.has("bank") != n || h.has("gateway") != 0 || len(p) != 1 || p[0].GetPayoutId() != id || p[0].GetAmount().GetUnits() != n || p[0].GetPartsKnown() || p[0].GetInBank() {
		t.Errorf("paid out %d: bank %d, Stripe %d, %v", n, h.has("bank"), h.has("gateway"), p)
	}
	h.stripe.Reconcile(id)
	h.watch()
	if h.money().GetPayouts()[0].GetPartsKnown() {
		t.Error("the statement is read more than once an hour")
	}
	_, err = h.s.AskGateway(h.ctx, &billingv1.AskGatewayRequest{})
	h.ok("ask Stripe now", err)
	p = h.money().GetPayouts()
	// What was there before it was connected is not among the entries, and the sum is right all
	// the same.
	if o := p[0]; !o.GetPartsKnown() || !o.GetFits() || o.GetPayments().GetUnits() != 3190 || o.GetFees().GetUnits() != -230 || o.GetElsewhere().GetUnits() != 500 || o.GetRefunds().GetUnits() != 0 {
		t.Errorf("made of: %v", o)
	}

	// The bank's file has it.
	arrives := p[0].GetArrivesOn().AsTime()
	h.load([]byte("Datum;Name;Text;Betrag\n"+arrives.Format("02.01.2006")+";STRIPE;STRIPE PAYOUT;"+comma(n)+"\n"+arrives.Format("02.01.2006")+";Somebody;Hello;12,00\n"), &billingv1.BankColumns{Date: 1, Payer: 2, Text: 3, Amount: 4})
	e := h.entries()["STRIPE"]
	if e.GetMatch() != billingv1.BankMatch_BANK_MATCH_PAYOUT || !e.GetCertain() || e.GetPayoutId() != id || e.GetCustomerId() != "" {
		t.Fatalf("the bank's entry: %v", e)
	}
	bank := h.has("bank")
	r, err := h.s.BookBankEntries(h.ctx, &billingv1.BookBankEntriesRequest{Bookings: []*billingv1.BankBooking{
		{EntryId: e.GetId(), PayoutId: id}, {EntryId: h.entries()["Somebody"].GetId(), PayoutId: id},
	}})
	if err != nil || r.GetBooked() != 1 || len(r.GetProblems()) != 1 || h.has("bank") != bank || !h.money().GetPayouts()[0].GetInBank() {
		t.Errorf("booked: %v, %v, and the bank has %d", r, err, h.has("bank"))
	}
	if _, there := h.entries()["STRIPE"]; there {
		t.Error("it is still on the list")
	}

	// Another payout does not arrive.
	h.paysOnline(h.anna, h.bill(h.anna, line("Hosting", 1190)), goodCard)
	h.hour()
	id, n = h.stripe.Payout()
	h.hour()
	h.stripe.FailPayout(id)
	h.hour()
	h.same("after a payout that failed")
	if p := h.money().GetPayouts(); h.has("bank") != bank || h.has("gateway") != n || !slices.ContainsFunc(p, func(o *billingv1.GatewayPayout) bool { return o.GetPayoutId() == id && o.GetFailed() }) {
		t.Errorf("it failed: bank %d, Stripe %d, %v", h.has("bank"), h.has("gateway"), p)
	}
}

func comma(n int64) string {
	text := amount(n, "EUR").String()
	return strings.TrimSuffix(strings.Replace(text, ".", ",", 1), " EUR")
}

func TestStatementInAnotherCurrency(t *testing.T) {
	h := newHarness(t)
	h.bank = rates(h.now.Format(time.DateOnly), "USD", "1.25")
	_, err := h.connect(stripetest.RealPublic, stripetest.RealKey)
	h.ok("connect Stripe", err)
	res, err := h.s.SaveDraft(h.ctx, &billingv1.SaveDraftRequest{CustomerId: h.anna.String(), Lines: []*billingv1.InvoiceLine{{Description: "Hosting", Quantity: 1, Price: units(2000, "USD"), TaxIncluded: true}}})
	h.ok("make a draft in dollars", err)
	i, err := h.s.IssueInvoice(h.ctx, &billingv1.IssueInvoiceRequest{CustomerId: h.anna.String(), InvoiceId: res.GetDetails().GetInvoice().GetId()})
	h.ok("issue it", err)
	h.paysOnline(h.anna, i.GetDetails(), goodCard)
	h.hour()
	h.hour()
	in := func(account, currency string) int64 {
		return h.number(`SELECT coalesce(sum(amount), 0) FROM ledger_entries WHERE account = $1 AND currency = $2`, account, currency)
	}
	if in("gateway", "USD") != 0 || in("gateway", "EUR") != 1800-55 || in("exchange", "USD") != 2000 || in("exchange", "EUR") != -1800 || in("fees", "EUR") != 55 {
		t.Errorf("Stripe has %d USD and %d EUR; exchanged %d USD and %d EUR", in("gateway", "USD"), in("gateway", "EUR"), in("exchange", "USD"), in("exchange", "EUR"))
	}
	if m := h.money(); len(m.GetBalances()) != 2 || m.GetBalances()[0].GetHas().GetUnits() != m.GetBalances()[0].GetBooks().GetUnits() {
		t.Errorf("the balances: %v", m.GetBalances())
	}
}

func TestAnnounced(t *testing.T) {
	h := newHarness(t)
	h.stripe.AppleRefuses("The domain cannot be reached")
	_, err := h.connect(stripetest.RealPublic, stripetest.RealKey)
	h.ok("connect Stripe", err)
	read := func() *billingv1.Gateway {
		t.Helper()
		r, err := h.s.ReadGateway(h.ctx, &billingv1.ReadGatewayRequest{})
		h.ok("read the account", err)
		return r.GetGateway()
	}
	if !slices.Equal(h.stripe.Hosts(), []string{"panel.example.com"}) || !slices.Equal(read().GetNotShown(), []string{"Apple Pay: The domain cannot be reached"}) {
		t.Errorf("Stripe knows %v, and the page says %q", h.stripe.Hosts(), read().GetNotShown())
	}
	h.stripe.AppleRefuses("")
	_, err = h.s.CheckGateway(h.ctx, &billingv1.CheckGatewayRequest{})
	h.ok("check the key", err)
	if len(read().GetNotShown()) != 0 {
		t.Errorf("still not shown: %q", read().GetNotShown())
	}
	for url, want := range map[string]string{"https://panel.example.com": "panel.example.com", "https://192.0.2.1:8443": "", "https://localhost:8443": "", "http://panel.example.com": "", "https://p.example.org:8443/": "p.example.org"} {
		h.s.cfg.PublicURL = url
		if got := h.s.payHost(); got != want {
			t.Errorf("the page for paying of %s is on %q, not %q", url, got, want)
		}
	}
}

// TestNobodyHeard is about what happens while the server is off for longer than Stripe keeps its
// news.
func TestNobodyHeard(t *testing.T) {
	h, bill, _ := online(t)
	id := h.paysOnline(h.anna, bill, goodCard)
	second := h.paysOnline(h.anna, h.bill(h.anna, line("Hosting", 2000)), goodCard)
	h.watch()
	h.ok("give back at Stripe", h.stripe.RefundThere(id, 400))
	d := h.stripe.Dispute(second, 2000, "fraudulent", false)
	h.now = h.now.AddDate(0, 0, 40)
	h.watch()
	owed, _, credit, _ := h.account(h.anna)
	if owed != 2000 || credit != -400 || h.has("elsewhere") != 0 || len(h.told) != 2 {
		t.Errorf("owed %d, credit %d, elsewhere %d, told %v", owed, credit, h.has("elsewhere"), h.told)
	}
	h.same("after a long time")
	h.stripe.CloseDispute(d, true)
	h.hour()
	h.same("after it was won")
}

func TestDebitOnItsWay(t *testing.T) {
	h, _, token := online(t)
	_, err := h.start(token, 1190)
	h.ok("begin to pay", err)
	h.ok("pay by debit", h.stripe.Pay(h.payment(), goodDebit, true))
	h.finish(token)
	h.exec(`INSERT INTO gateway_entries (service_id, entry_id, kind, currency, amount, fee, source, happened_at)
		SELECT service_id, 'txn_early', 'payment', 'EUR', 1190, 0, 'ch_early', $1 FROM payment_attempts`, h.now)
	h.exec(`UPDATE payment_attempts SET charge_id = 'ch_early'`)
	h.now = h.now.AddDate(0, 0, 6)
	h.watch()
	if h.money().GetWaiting() != 1 || h.has("elsewhere") != 0 {
		t.Errorf("a debit that takes a week is not from Innkeeper: %d wait, %d elsewhere", h.money().GetWaiting(), h.has("elsewhere"))
	}
}
