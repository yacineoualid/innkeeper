// SPDX-License-Identifier: AGPL-3.0-only

package shop

import (
	"strings"
	"testing"
	"time"

	"github.com/yacineoualid/innkeeper/internal/store/storetest"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"

	billingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/billing/v1"
	salesv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/sales/v1"
	shopv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/shop/v1"
	"github.com/yacineoualid/innkeeper/internal/mailer"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// bought is an order that is paid, with its site, some days ago.
func (h *openShop) bought(price, language, number string, buyer *salesv1.Buyer, days int) (token string) {
	h.t.Helper()
	token = h.withSite(price, language, buyer)
	h.pays(token, number)
	h.finish(token)
	h.state(token, orderAccepted)
	h.ok("make the site", h.s.MakeSites(h.t.Context()))
	h.pass(days)
	h.mails()
	return token
}

// withSite orders something whose site begins empty.
func (h *openShop) withSite(price, language string, buyer *salesv1.Buyer) (token string) {
	h.t.Helper()
	p := order(h.ask(price, "", language, buyer))
	p.Begins = empty
	res, err := h.s.PlaceOrder(h.stranger(), p)
	h.ok("order", err)
	return res.GetToken()
}

func (h *openShop) pass(days int) { h.now = h.now.AddDate(0, 0, days) }

// look goes on with the withdrawals, as the loop does.
func (h *openShop) look() {
	h.t.Helper()
	h.ok("look at the withdrawals", h.billing.LookAtWithdrawals(h.t.Context()))
}

// mails sends what billing has to write, and returns it.
func (h *openShop) mails() []mailer.Email {
	h.t.Helper()
	h.mu.Lock()
	due := h.jobs
	h.jobs, h.sent = nil, nil
	h.mu.Unlock()
	for _, e := range due {
		if strings.HasPrefix(e.Type, "billing.withdrawal") || e.Type == "billing.letter" {
			h.ok("send "+e.Type, h.billing.Subscribers()[0].Handle(h.t.Context(), e))
		}
	}
	return h.sent
}

func (h *openShop) says(m mailer.Email, to string, words ...string) {
	h.t.Helper()
	if m.To != to {
		h.t.Errorf("%q went to %s", m.Subject, m.To)
	}
	for _, w := range words {
		if !strings.Contains(m.Subject+"\n"+m.Text, w) {
			h.t.Errorf("without %q, it says\n%s\n%s", w, m.Subject, m.Text)
		}
	}
}

func (h *openShop) withdraws(contract, email string) *billingv1.WithdrawResponse {
	h.t.Helper()
	res, err := h.billing.Withdraw(h.stranger(), &billingv1.WithdrawRequest{Name: "Anna Müller", Contract: contract, Email: email, Language: "de"})
	h.ok("withdraw", err)
	h.look()
	return res
}

func (h *openShop) rights(token string) *billingv1.ListRightsResponse {
	h.t.Helper()
	res, err := h.billing.ListRights(h.ctx, &billingv1.ListRightsRequest{CustomerId: h.row(token).CustomerID.String()})
	h.ok("list from what they can withdraw", err)
	return res
}

func carl() *salesv1.Buyer {
	b := anna()
	b.Name, b.Email = "Carl", "carl@example.com"
	return b
}

// withdrawal is the newest one.
func (h *openShop) withdrawal() db.Withdrawal {
	h.t.Helper()
	w, err := h.st.Queries().GetWithdrawal(h.t.Context(), h.one(`SELECT id FROM withdrawals ORDER BY received_at DESC, id LIMIT 1`))
	h.ok("read a withdrawal", err)
	return w
}

func (h *openShop) lives(token string) bool {
	h.t.Helper()
	return h.count(`SELECT count(*) FROM subscriptions WHERE customer_id = $1 AND ended_at IS NULL`, h.row(token).CustomerID) > 0
}

func (h *openShop) credit(token string) int64 {
	h.t.Helper()
	return -h.count(`SELECT coalesce(sum(amount), 0)::bigint FROM ledger_entries WHERE customer_id = $1 AND account = 'credit'`, h.row(token).CustomerID)
}

func (h *openShop) todo() []*billingv1.Withdrawal {
	h.t.Helper()
	res, err := h.billing.ListWithdrawals(h.ctx, &billingv1.ListWithdrawalsRequest{})
	h.ok("list what waits for the staff", err)
	return res.GetWithdrawals()
}

func (h *harness) sellerEmail() (email string) {
	h.t.Helper()
	h.ok("read the seller", h.st.Pool().QueryRow(h.t.Context(), `SELECT email FROM sellers`).Scan(&email))
	return email
}

// TestWithdraw: somebody who does not sign in withdraws on the seventh day. The project stops a
// day later, and the money goes back, but for six days.
func TestWithdraw(t *testing.T) {
	h := newShop(t)
	withHost(h)
	token := h.bought(h.small, "de", goodCard, anna(), 6) // from Monday, 4 January, to Sunday, the 10th
	project := h.one(`SELECT id FROM hosting_accounts WHERE customer_id = $1`, h.row(token).CustomerID)
	suspended := func() string {
		var why string
		h.ok("read the project", h.st.Pool().QueryRow(t.Context(), `SELECT suspended_for FROM hosting_accounts WHERE id = $1`, project).Scan(&why))
		return why
	}
	r := h.rights(token)
	if len(r.GetRights()) != 1 || r.GetRights()[0].GetUntil().AsTime() != time.Date(2027, 1, 18, 0, 0, 0, 0, time.UTC) || r.GetRights()[0].GetProjectName() != "project1" || r.GetRights()[0].GetRenewal() {
		t.Fatalf("they can withdraw from %v", r)
	}
	// €9.00 of the beginning, and 25 of 31 days of €6.50. The cent is that of the tax, which is
	// worked out from the net.
	const back, kept = 1425, 125
	if x := r.GetRights()[0]; x.GetBack().GetUnits() != back || x.GetKept().GetUnits() != kept {
		t.Errorf("%v comes back, and %v does not", x.GetBack(), x.GetKept())
	}

	res := h.withdraws("mein Kleines Hosting", "Anna@example.com")
	for _, want := range []string{"Ihr Widerruf ist bei Ada Hosting eingegangen, am 10. Januar 2027, 11:00:00 Uhr.", "Hiermit widerrufe ich diesen Vertrag.", "Name: Anna Müller", "Vertrag: mein Kleines Hosting", "Eingangsbestätigung an: Anna@example.com"} {
		if !strings.Contains(res.GetText(), want) {
			t.Errorf("without %q, the page says\n%s", want, res.GetText())
		}
	}
	sent := h.mails()
	if len(sent) != 2 {
		t.Fatalf("sent %v", sent)
	}
	h.says(sent[0], "Anna@example.com", "Ihr Widerruf bei Ada Hosting", res.GetText(), "an die Adresse, die wir zu dem Vertrag haben")
	if strings.Contains(sent[0].Text, "project1") || strings.Contains(sent[0].Text, "€") {
		t.Errorf("whoever only knows an address learns of the contract:\n%s", sent[0].Text)
	}
	h.says(sent[1], "anna@example.com", "Ein Widerruf Ihres Vertrags ist eingegangen: Kleines Hosting (project1)", "Der angegebene Name ist Anna Müller.", "Am 11. Januar 2027, 11:00 Uhr wird das Projekt project1 gesperrt", "Sie bekommen 14,25 € zurück.", "https://panel.example.com/panel/products")
	if r := h.rights(token); !h.lives(token) || suspended() != "" || len(r.GetRights()) != 0 || len(r.GetWaiting()) != 1 || r.GetWaiting()[0].GetName() != "Anna Müller" {
		t.Errorf("after an hour: %v", r)
	}

	h.now = h.now.Add(23 * time.Hour)
	h.look()
	if !h.lives(token) {
		t.Error("it stopped too early")
	}
	h.now = h.now.Add(2 * time.Hour)
	h.look()
	if h.lives(token) || suspended() != "Der Vertrag für dieses Projekt wurde am 10. Januar 2027 widerrufen." {
		t.Errorf("a day later, it is suspended for %q", suspended())
	}
	sent = h.mails()
	if len(sent) != 1 {
		t.Fatalf("sent %v", sent)
	}
	h.says(sent[0], "anna@example.com", "Ihr Widerruf ist erledigt: Kleines Hosting (project1)", "am 10. Januar 2027 widerrufen", "Das Projekt project1 ist jetzt gesperrt. Seine Daten sind noch da, und Sie können sie mitnehmen", "Sie bekommen 14,25 € zurück. Das Geld geht an visa 4242.", "1,25 € von dem, was Sie bezahlt haben, sind für die 6 Tage")
	if refunds := h.stripe.Refunds(); len(refunds) != 1 || h.count(`SELECT sum(amount) FROM gateway_refunds WHERE state = 'done'`) != back || h.credit(token) != 0 || h.owed(token) != 0 {
		t.Errorf("Stripe gave back %v, and they have %d of credit and owe %d", refunds, h.credit(token), h.owed(token))
	}
	if n := h.count(`SELECT gross FROM invoices WHERE corrects_id = $1`, h.row(token).InvoiceID); n != back {
		t.Errorf("the credit note is about %d", n)
	}
	if w := h.withdrawal(); w.State != "done" || w.Back != back || w.Sent != back || w.ConfirmedAt == nil {
		t.Errorf("in the end: %+v", w)
	}
	h.look()
	if len(h.stripe.Refunds()) != 1 || len(h.mails()) != 0 || len(h.todo()) != 0 || len(h.told) != 0 {
		t.Errorf("it goes on: %v, %v", h.stripe.Refunds(), h.told)
	}
}

// TestWithdrawAfterARestore: as long as nobody has looked at the numbers of the bills, nothing is
// carried out.
func TestWithdrawAfterARestore(t *testing.T) {
	h := newShop(t)
	withHost(h)
	token := h.bought(h.small, "en", goodCard, anna(), 1)
	h.withdraws("small hosting", "anna@example.com")
	h.exec(`UPDATE billing_settings SET automatic = false, restored_from = now()`)
	h.pass(5)
	h.look()
	if !h.lives(token) || len(h.stripe.Refunds()) != 0 || h.withdrawal().State != "waits" {
		t.Error("it is carried out")
	}
	_, err := h.billing.SetAutomaticBilling(h.ctx, &billingv1.SetAutomaticBillingRequest{Automatic: true, LeadDays: 7})
	h.ok("turn bills on again", err)
	h.look()
	// The day on which it came in counts: one day of 31 is €0.21.
	if h.lives(token) || h.withdrawal().Sent != 1529 {
		t.Errorf("once they are on again: %+v", h.withdrawal())
	}
}

// TestNotTheirWithdrawal: an owner says that it was not them, and all goes on.
func TestNotTheirWithdrawal(t *testing.T) {
	h := newShop(t)
	withHost(h)
	token := h.bought(h.small, "en", goodCard, anna(), 1)
	h.withdraws("small hosting", "anna@example.com")
	customer := h.row(token).CustomerID
	id := h.rights(token).GetWaiting()[0].GetId()
	_, err := h.billing.RefuseWithdrawal(h.ctx, &billingv1.RefuseWithdrawalRequest{CustomerId: uuid.NewString(), Id: id})
	h.code("somebody else's customer", err, connect.CodeNotFound, "")
	_, err = h.billing.RefuseWithdrawal(h.ctx, &billingv1.RefuseWithdrawalRequest{CustomerId: customer.String(), Id: id})
	h.ok("say that it was not them", err)
	h.pass(2)
	h.look()
	if !h.lives(token) || len(h.stripe.Refunds()) != 0 {
		t.Error("it stopped all the same")
	}
	if len(h.told) != 1 || !strings.Contains(h.told[0], "a withdrawal was not Anna Müller's") {
		t.Errorf("the staff heard %v", h.told)
	}
	todo := h.todo()
	if len(todo) != 1 || !todo[0].GetRefused() || todo[0].GetCustomerId() != customer.String() {
		t.Errorf("the staff see %v", todo)
	}
	_, err = h.billing.CloseWithdrawal(h.ctx, &billingv1.CloseWithdrawalRequest{Id: id})
	h.ok("close it", err)
	if len(h.todo()) != 0 || len(h.rights(token).GetRights()) != 1 {
		t.Error("they cannot withdraw any more, or the staff still see it")
	}
	_, err = h.billing.CloseWithdrawal(h.ctx, &billingv1.CloseWithdrawalRequest{Id: id})
	h.code("a second time", err, connect.CodeNotFound, "")
}

// TestWhichContract: the number of the order says which one, or a name of it; otherwise the staff
// look. Whoever sends it twice withdraws once.
func TestWhichContract(t *testing.T) {
	h := newShop(t)
	withHost(h)
	first := h.bought(h.small, "de", goodCard, anna(), 0)
	second := h.bought(h.yearly, "de", goodCard, anna(), 1)
	is := func(what, state string) {
		t.Helper()
		if w := h.withdrawal(); w.State != state {
			t.Errorf("%s: it is %s, want %s", what, w.State, state)
		}
		h.now = h.now.Add(time.Minute)
	}
	h.withdraws("mein Vertrag", "anna@example.com")
	is("two of them", "open")
	h.withdraws("Kleines Hosting", "anna@example.com")
	is("both have that name", "open")
	h.withdraws("project2", "anna@example.com")
	is("a project", "waits")
	if w := h.withdrawal(); w.CustomerID == nil || *w.CustomerID != h.row(second).CustomerID {
		t.Error("it is about the other one")
	}
	h.withdraws("noch einmal: project2", "anna@example.com")
	is("the same again", "closed")
	h.withdraws("Bestellung "+strings.ToLower(h.row(first).Number), "somebody@else.example")
	is("the number, from another address", "waits")
	h.withdraws("Bestellung 2222-2222", "nobody@example.com")
	is("a number that nobody has", "open")
	if len(h.told) != 3 || !strings.Contains(h.told[0], "a withdrawal needs you") || len(h.todo()) != 3 {
		t.Errorf("the staff heard %v, and see %d", h.told, len(h.todo()))
	}
	// Each gets a receipt, whatever comes of it.
	receipts := 0
	for _, m := range h.mails() {
		if strings.HasPrefix(m.Subject, "Ihr Widerruf bei") {
			receipts++
		}
	}
	if receipts != 6 {
		t.Errorf("%d receipts, want 6", receipts)
	}
	// A number says more than all else: neither one of two, nor what they have if it is another one.
	h.withdraws("Bestellungen "+h.row(first).Number+" und "+h.row(second).Number, "carl@example.com")
	is("two numbers", "open")
	third := h.places(h.small, "", "de", carl()).GetToken()
	h.pays(third, goodCard)
	h.finish(third)
	h.withdraws("Bestellung 2222-2222", "carl@example.com")
	is("a number that is not theirs", "open")
	h.withdraws("meine Bestellung", "carl@example.com")
	is("the only one", "waits")
	for name, r := range map[string]*billingv1.WithdrawRequest{
		"without a name":     {Contract: "x", Email: "anna@example.com"},
		"without a contract": {Name: "Anna", Email: "anna@example.com"},
		"without an address": {Name: "Anna", Contract: "x", Email: "anna"},
	} {
		_, err := h.billing.Withdraw(h.stranger(), r)
		h.code(name, err, connect.CodeInvalidArgument, "")
	}
}

// TestWithdrawInThePanel: whoever is signed in needs no day in between.
func TestWithdrawInThePanel(t *testing.T) {
	h := newShop(t)
	withHost(h)
	token := h.bought(h.small, "en", goodCard, anna(), 0)
	h.withdraws("small hosting", "anna@example.com") // also on the page, before
	h.mails()
	o := h.row(token)
	res, err := h.billing.WithdrawFrom(h.ctx, &billingv1.WithdrawFromRequest{CustomerId: o.CustomerID.String(), SubscriptionId: o.SubscriptionID.String()})
	h.ok("withdraw", err)
	// On the first day, they have had nothing.
	if res.GetBack().GetUnits() != 1550 || h.lives(token) || len(h.stripe.Refunds()) != 1 || h.credit(token) != 0 {
		t.Errorf("%v comes back, refunds %v", res.GetBack(), h.stripe.Refunds())
	}
	sent := h.mails()
	if len(sent) != 2 {
		t.Fatalf("sent %v", sent)
	}
	h.says(sent[1], "anna@example.com", "Your withdrawal is done: Small hosting (project1)", "You get €15.50 back. It goes to visa 4242.")
	h.says(sent[0], "ada@example.com", "Your withdrawal at Ada Hosting", "Contract: Small hosting (project1), "+o.Number)
	if strings.Contains(sent[1].Text, "of what you paid is for") {
		t.Errorf("it says that they pay for something:\n%s", sent[1].Text)
	}
	_, err = h.billing.WithdrawFrom(h.ctx, &billingv1.WithdrawFromRequest{CustomerId: o.CustomerID.String(), SubscriptionId: o.SubscriptionID.String()})
	h.code("a second time", err, connect.CodeNotFound, "")
	h.pass(2)
	h.look()
	if len(h.stripe.Refunds()) != 1 || len(h.mails()) != 0 {
		t.Error("the one from the page is carried out, too")
	}
}

func TestWhoCanWithdraw(t *testing.T) {
	h := newShop(t)
	withHost(h)
	can := func(token string) bool { return len(h.rights(token).GetRights()) > 0 }
	firm := anna()
	firm.Firm, firm.Name = true, "Annas Bakery GmbH"
	if can(h.bought(h.small, "en", goodCard, firm, 0)) {
		t.Error("a firm can withdraw")
	}
	carol := anna()
	carol.Name, carol.Address = "Carol", &salesv1.PostalAddress{Lines: []string{"1 Main Street"}, Postcode: "10001", City: "New York", Region: "NY", Country: "CH"}
	if can(h.bought(h.small, "en", goodCard, carol, 0)) {
		t.Error("somebody in Switzerland can withdraw")
	}
	monday := h.bought(h.small, "en", goodCard, anna(), 14)
	if !can(monday) {
		t.Error("on the 14th day, nobody can")
	}
	h.pass(1)
	if can(monday) {
		t.Error("on the 15th day, somebody can")
	}
	o := h.row(monday)
	_, err := h.billing.WithdrawFrom(h.ctx, &billingv1.WithdrawFromRequest{CustomerId: o.CustomerID.String(), SubscriptionId: o.SubscriptionID.String()})
	h.code("too late", err, connect.CodeFailedPrecondition, "within 14 days")
	h.withdraws("small hosting", "anna@example.com")
	if w := h.withdrawal(); w.State != "open" {
		t.Errorf("too late, on the page: %s", w.State)
	}
	// One that ends on a Saturday goes on to the Monday. 19 January is a Tuesday.
	h.pass(4)
	saturday := h.bought(h.small, "en", goodCard, anna(), 16)
	if !can(saturday) {
		t.Error("the weekend counts")
	}
	h.pass(1)
	if can(saturday) {
		t.Error("so does the Tuesday")
	}
	// What was sent in time counts, although it is carried out a day later.
	late := h.bought(h.small, "en", goodCard, anna(), 14)
	h.withdraws(h.row(late).Number, "anna@example.com")
	h.pass(2)
	h.look()
	if h.lives(late) {
		t.Error("the last day does not count")
	}
}

// TestAllBack: nobody pays for days for which they did not ask, or if the host does not want that.
func TestAllBack(t *testing.T) {
	h := newShop(t)
	withHost(h)
	token := h.bought(h.small, "en", goodCard, anna(), 6)
	h.exec(`UPDATE orders SET agreed = '[]'`)
	if x := h.rights(token).GetRights()[0]; x.GetBack().GetUnits() != 1550 || x.GetKept() != nil {
		t.Errorf("without the tick, %v comes back, and %v does not", x.GetBack(), x.GetKept())
	}
	h.exec(`UPDATE orders SET agreed = '[{"kind": "CONSENT_KIND_BEGIN", "text": "x"}]'`)
	if x := h.rights(token).GetRights()[0]; x.GetBack().GetUnits() != 1425 {
		t.Errorf("with it, %v comes back", x.GetBack())
	}
	_, err := h.billing.SaveEndingRules(h.ctx, &billingv1.SaveEndingRulesRequest{LeaveEarly: true, AllBack: true})
	h.ok("give all back", err)
	if x := h.rights(token).GetRights()[0]; x.GetBack().GetUnits() != 1550 || x.GetKept() != nil {
		t.Errorf("if the host wants it, %v comes back, and %v does not", x.GetBack(), x.GetKept())
	}
}

// TestWithdrawBeforeATransfer: nothing has begun, so nothing is owed, and nothing comes back.
func TestWithdrawBeforeATransfer(t *testing.T) {
	h := newShop(t)
	host := withHost(h)
	placed := h.begins("en", withWordPress, "", func(p *shopv1.PlaceOrderRequest) { p.Transfer, p.KeepText = true, "" })
	token := placed.GetToken()
	h.pass(3)
	h.withdraws(h.row(token).Number, "anna@example.com")
	h.mails()
	h.pass(2)
	h.look()
	h.state(token, orderLapsed)
	if h.lives(token) || h.owed(token) != 0 || h.credit(token) != 0 || len(host.made) != 0 || len(h.told) != 0 {
		t.Errorf("they owe %d, and have %d of credit", h.owed(token), h.credit(token))
	}
	sent := h.mails()
	if len(sent) != 1 {
		t.Fatalf("sent %v", sent)
	}
	h.says(sent[0], "anna@example.com", "It is over.", "You owe nothing more for it.")
	if w := h.withdrawal(); w.State != "done" || w.Back != 0 {
		t.Errorf("in the end: %+v", w)
	}
	storetest.Happened(t, h.st, "customer.created subscription.started bill.issued order.accepted credit_note.issued bill.settled order.lapsed subscription.ended")
}

// TestWithdrawAfterATransfer: Innkeeper cannot send a transfer, so the staff do.
func TestWithdrawAfterATransfer(t *testing.T) {
	h := newShop(t)
	withHost(h)
	token := h.begins("en", withWordPress, "", func(p *shopv1.PlaceOrderRequest) { p.Transfer, p.KeepText = true, "" }).GetToken()
	o := h.row(token)
	_, err := h.billing.RecordPayment(h.ctx, &billingv1.RecordPaymentRequest{CustomerId: o.CustomerID.String(), Amount: euros(1550), Method: billingv1.PaymentMethod_PAYMENT_METHOD_TRANSFER, InvoiceId: o.InvoiceID.String(), Key: uuid.NewString()})
	h.ok("book the transfer", err)
	h.ok("look after the orders", h.s.Tend(t.Context()))
	h.mails()
	o = h.row(token)
	_, err = h.billing.WithdrawFrom(h.ctx, &billingv1.WithdrawFromRequest{CustomerId: o.CustomerID.String(), SubscriptionId: o.SubscriptionID.String()})
	h.ok("withdraw", err)
	h.says(h.mails()[1], "anna@example.com", "You get €15.50 back. We send it to you with a transfer, by 18 January 2027 at the latest.")
	if len(h.told) != 1 || !strings.Contains(h.told[0], "send 15.50 EUR back to Anna Müller") {
		t.Errorf("the staff heard %v", h.told)
	}
	todo := h.todo()
	if len(todo) != 1 || !todo[0].GetCarriedOut() || todo[0].GetToSend().GetUnits() != 1550 || todo[0].GetMoneyBy().AsTime() != time.Date(2027, 1, 18, 0, 0, 0, 0, time.UTC) {
		t.Fatalf("the staff see %v", todo)
	}
	h.look()
	if len(h.told) != 1 {
		t.Error("they hear of it twice")
	}
	_, err = h.billing.CloseWithdrawal(h.ctx, &billingv1.CloseWithdrawalRequest{Id: todo[0].GetId()})
	h.ok("send it", err)
	if len(h.todo()) != 0 {
		t.Error("it still waits")
	}
}

// TestWithdrawFromADebit: money that is still on its way goes back once it is here, and what never
// comes does not.
func TestWithdrawFromADebit(t *testing.T) {
	for number, want := range map[string]int64{goodDebit: 1550, badDebit: 0} {
		h := newShop(t)
		withHost(h)
		token := h.withSite(h.small, "en", anna())
		h.pays(token, number)
		h.finish(token)
		h.ok("make the site", h.s.MakeSites(t.Context()))
		h.mails()
		o := h.row(token)
		res, err := h.billing.WithdrawFrom(h.ctx, &billingv1.WithdrawFromRequest{CustomerId: o.CustomerID.String(), SubscriptionId: o.SubscriptionID.String()})
		h.ok("withdraw", err)
		if res.GetBack().GetUnits() != 1550 || h.lives(token) || len(h.stripe.Refunds()) != 0 {
			t.Errorf("%s: %v comes back, refunds %v", number, res.GetBack(), h.stripe.Refunds())
		}
		h.says(h.mails()[1], "anna@example.com", "You get €15.50 back. Your own payment is still on its way to us.")
		h.pass(1)
		h.look()
		if len(h.told) != 0 || h.withdrawal().Sent != 0 {
			t.Errorf("%s: too early: %v", number, h.told)
		}
		h.stripe.Arrive(*o.PaymentID)
		h.news()
		h.look()
		if w := h.withdrawal(); w.Sent != want || w.Back != want || w.ToSend || h.credit(token) != 0 || h.owed(token) != 0 || (len(h.stripe.Refunds()) == 1) != (want > 0) {
			t.Errorf("%s: in the end %+v, with %d of credit, and %d owed", number, w, h.credit(token), h.owed(token))
		}
	}
}

// TestWithdrawnInTime: the staff say what somebody meant, some days later. The day on which it
// came in counts, for whether they may and for what they pay.
func TestWithdrawnInTime(t *testing.T) {
	h := newShop(t)
	withHost(h)
	first := h.bought(h.small, "en", goodCard, anna(), 0)
	second := h.bought(h.small, "en", goodCard, anna(), 14)
	h.withdraws("my contract", "anna@example.com")
	h.mails()
	h.pass(10)
	o := h.row(second)
	customer := o.CustomerID.String()
	if len(h.rights(second).GetRights()) != 0 {
		t.Fatal("they can withdraw after 24 days")
	}
	// Both orders have the address, so nobody can say whose it is.
	todo := h.todo()
	if len(todo) != 1 || todo[0].GetCustomerId() != "" {
		t.Fatalf("the staff see %v", todo)
	}
	id := todo[0].GetId()
	of := &billingv1.WithdrawFromRequest{CustomerId: customer, SubscriptionId: o.SubscriptionID.String(), WithdrawalId: id}
	_, err := h.billing.WithdrawFrom(h.ctx, of)
	h.code("one that is nobody's", err, connect.CodeNotFound, "")
	h.exec(`UPDATE withdrawals SET customer_id = $1`, o.CustomerID)
	res, err := h.billing.ListRights(h.ctx, &billingv1.ListRightsRequest{CustomerId: customer, WithdrawalId: id})
	h.ok("list what they mean", err)
	// All but fourteen of 31 days of €6.50, as on the day on which it came in.
	if len(res.GetRights()) != 1 || res.GetRights()[0].GetBack().GetUnits() != 1257 {
		t.Fatalf("they can have meant %v", res.GetRights())
	}
	_, err = h.billing.ListRights(h.ctx, &billingv1.ListRightsRequest{CustomerId: h.row(first).CustomerID.String(), WithdrawalId: id})
	h.code("another customer", err, connect.CodeNotFound, "")
	done, err := h.billing.WithdrawFrom(h.ctx, of)
	h.ok("carry it out", err)
	if done.GetBack().GetUnits() != 1257 || h.lives(second) || !h.lives(first) || len(h.stripe.Refunds()) != 1 || len(h.todo()) != 0 {
		t.Errorf("%v comes back, and the staff see %v", done.GetBack(), h.todo())
	}
	// It is the one from the page, with the receipt that it has.
	if sent := h.mails(); len(sent) != 1 || !strings.HasPrefix(sent[0].Subject, "Your withdrawal is done") || h.count(`SELECT count(*) FROM withdrawals`) != 1 {
		t.Errorf("sent %v", sent)
	}
}

// TestRefusedAtTheLastMoment: an owner says that it was not them while it is being carried out.
func TestRefusedAtTheLastMoment(t *testing.T) {
	h := newShop(t)
	withHost(h)
	token := h.bought(h.small, "en", goodCard, anna(), 1)
	h.withdraws("small hosting", "anna@example.com")
	h.pass(2)
	tx, err := h.st.Pool().Begin(t.Context())
	h.ok("begin", err)
	defer func() { _ = tx.Rollback(t.Context()) }()
	if _, err := tx.Exec(t.Context(), `SELECT 1 FROM organizations WHERE id = $1 FOR UPDATE`, h.row(token).CustomerID); err != nil {
		t.Fatal(err)
	}
	looked := make(chan error, 1)
	go func() { looked <- h.billing.LookAtWithdrawals(t.Context()) }()
	for h.count(`SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'`) == 0 {
		select {
		case err := <-looked:
			t.Fatalf("it did not wait: %v", err)
		case <-time.After(5 * time.Millisecond):
		}
	}
	if _, err := tx.Exec(t.Context(), `UPDATE withdrawals SET state = 'refused'`); err != nil {
		t.Fatal(err)
	}
	h.ok("say that it was not them", tx.Commit(t.Context()))
	h.ok("look at the withdrawals", <-looked)
	if !h.lives(token) || len(h.stripe.Refunds()) != 0 {
		t.Error("it is carried out all the same")
	}
}

func TestWithdrawalPage(t *testing.T) {
	h := newShop(t)
	page := func() *billingv1.ReadWithdrawalPageResponse {
		t.Helper()
		res, err := h.billing.ReadWithdrawalPage(h.stranger(), &billingv1.ReadWithdrawalPageRequest{})
		h.ok("read the page", err)
		return res
	}
	if p := page(); !p.GetOffered() || p.GetHost() != "Ada Hosting" || p.GetLanguage() != "de" {
		t.Errorf("in Germany: %v", p)
	}
	// The shop says so at the foot of its pages, also once it is closed.
	for _, open := range []bool{true, false} {
		h.set(open, false)
		front, err := h.s.ReadShopfront(h.stranger(), &shopv1.ReadShopfrontRequest{})
		h.ok("open the shop", err)
		if front.GetOpen() != open || !front.GetFoot().GetWithdraw() || front.GetFoot().GetStatusUrl() != "https://status.example.com/" {
			t.Errorf("the shop says %v", front)
		}
	}
	// Whoever has a question writes to the seller, or to the support once that has a mailbox.
	h.set(true, false)
	for i, want := range []string{h.sellerEmail(), "help@ada.example"} {
		if i == 1 {
			h.exec(`INSERT INTO support_mailboxes (address, topic, host, port, username, password_sealed, trial, visited_at, created_at) VALUES ('bills@ada.example', 'billing', 'h', 995, 'u', '', '', now(), now()), ('help@ada.example', 'other', 'h', 995, 'u', '', '', now(), now())`)
		}
		front, err := h.s.ReadShopfront(h.stranger(), &shopv1.ReadShopfrontRequest{})
		h.ok("open the shop", err)
		if want == "" || front.GetFoot().GetHelpEmail() != want {
			t.Errorf("questions go to %q, want %q", front.GetFoot().GetHelpEmail(), want)
		}
	}
	h.exec(`UPDATE sellers SET country = 'US'`)
	if !page().GetOffered() {
		t.Error("a host in the USA who tells people how to withdraw has no page for it")
	}
	h.exec(`UPDATE terms SET retired_at = now() WHERE role = 'withdrawal'`)
	if page().GetOffered() {
		t.Error("a host in the USA has the page without need")
	}
	_, err := h.billing.Withdraw(h.stranger(), &billingv1.WithdrawRequest{Name: "Anna", Contract: "x", Email: "anna@example.com"})
	h.code("without a page", err, connect.CodeFailedPrecondition, "")
	// Nobody floods it.
	h.exec(`UPDATE sellers SET country = 'DE'`)
	for range 5 {
		_, err = h.billing.Withdraw(h.stranger(), &billingv1.WithdrawRequest{Name: "Anna", Contract: "x", Email: "anna@example.com"})
		h.ok("withdraw", err)
	}
	_, err = h.billing.Withdraw(h.stranger(), &billingv1.WithdrawRequest{Name: "Anna", Contract: "x", Email: "ANNA@example.com"})
	h.code("a sixth on one day", err, connect.CodeResourceExhausted, "")
}
