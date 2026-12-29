// SPDX-License-Identifier: AGPL-3.0-only

package billing

import (
	"errors"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	billingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/billing/v1"
	salesv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/sales/v1"
	"github.com/yacineoualid/innkeeper/internal/mailer"
	"github.com/yacineoualid/innkeeper/internal/pay/stripe/stripetest"
)

// post sends the emails that wait. Those that the relay does not take stay.
func (h *harness) post() {
	h.t.Helper()
	all := h.asked
	h.asked = nil
	for _, e := range all {
		if err := h.s.deliver(h.ctx, e); err != nil {
			if h.refuse == nil {
				h.t.Fatalf("send an email: %v", err)
			}
			h.asked = append(h.asked, e)
		}
	}
}

// days lets so many days pass, with all that happens on each of them.
func (h *harness) days(n int) {
	h.t.Helper()
	for range n {
		h.now = h.now.AddDate(0, 0, 1)
		h.day()
	}
}

func (h *harness) day() {
	h.t.Helper()
	h.takeAll()
	h.ok("write about what is late", h.s.each(h.ctx, h.s.remindLate))
	h.post()
}

func (h *harness) letters(on bool) {
	h.t.Helper()
	_, err := h.s.SaveLateRules(h.ctx, &billingv1.SaveLateRulesRequest{Rules: &billingv1.LateRules{On: on, FirstLetterDays: 3}})
	h.ok("turn letters on or off", err)
}

func (h *harness) late(customer uuid.UUID) []*billingv1.LateBill {
	h.t.Helper()
	r, err := h.s.ListLate(h.ctx, &billingv1.ListLateRequest{CustomerId: customer.String()})
	h.ok("list what is late", err)
	return r.GetBills()
}

// subjects are those of the emails since a number of them.
func (h *harness) subjects(since int) string {
	var all []string
	for _, m := range h.sent[since:] {
		all = append(all, m.Subject)
	}
	return strings.Join(all, " | ")
}

func (h *harness) address(customer uuid.UUID, language string) {
	h.t.Helper()
	h.exec(`UPDATE buyers SET email = 'bills@bakery.example', language = $2 WHERE customer_id = $1`, customer, language)
}

func dayAt(t *timestamppb.Timestamp) string {
	if t == nil {
		return ""
	}
	return t.AsTime().Format(time.DateOnly)
}

func TestLetters(t *testing.T) {
	h := newHarness(t)
	h.relay = true
	h.address(h.anna, "en")
	_, err := h.sales.SaveSeller(h.ctx, &salesv1.SaveSellerRequest{Seller: &salesv1.Seller{
		LegalName: "Ada Hosting GmbH", Address: &salesv1.PostalAddress{Lines: []string{"Musterstraße 1"}, Postcode: "10115", City: "Berlin", Country: "DE"}, Email: "ada@hosting.example",
		TaxNumber: "DE123456789", Currency: "EUR", Bank: &salesv1.BankAccount{Number: "DE89370400440532013000"},
	}})
	h.ok("save the seller", err)
	h.letters(true)
	bill := h.due(h.anna, 1190).GetInvoice() // on 4 January, due on the 18th
	h.post()
	before := len(h.sent)
	h.days(14)
	if got := h.late(h.anna); len(got) != 0 || len(h.sent) != before {
		t.Fatalf("on the last day: %v, %s", got, h.subjects(before))
	}
	h.days(2) // the 20th
	if got := h.late(h.anna); len(got) != 1 || got[0].GetNext() != billingv1.LateStep_LATE_STEP_FIRST_LETTER || dayAt(got[0].GetNextOn()) != "2027-01-21" || got[0].GetOwed().GetUnits() != 1190 || len(h.sent) != before {
		t.Fatalf("two days late: %v", got)
	}
	h.days(1)
	if len(h.sent) != before+1 {
		t.Fatalf("the first letter: %s", h.subjects(before))
	}
	m := h.mailed("bills@bakery.example", "Reminder: invoice "+bill.GetNumber()+" is not paid yet", "of 4 January 2027 was to be paid by 18 January 2027, and €11.90 are still open", "Please transfer €11.90:", "DE89 3704 0044 0532 0130 00",
		"our emails have crossed", "Answer this email", "Ada Hosting GmbH")
	if len(m.Files) != 1 || m.Files[0].Name != bill.GetNumber()+".pdf" || m.ReplyTo != "ada@hosting.example" {
		t.Errorf("with %v, to %s", len(m.Files), m.ReplyTo)
	}
	h.day() // once more on that day
	h.days(6)
	if len(h.sent) != before+1 {
		t.Fatalf("six days later: %s", h.subjects(before))
	}
	h.days(1) // the 28th
	h.mailed("bills@bakery.example", "Second reminder: invoice "+bill.GetNumber(), "We wrote to you about")
	h.days(7)
	h.mailed("bills@bakery.example", "Last reminder: invoice "+bill.GetNumber())
	if len(h.told) != 0 {
		t.Errorf("the staff heard %v", h.told)
	}
	got := h.late(h.anna)[0]
	if l := got.GetLetters(); len(l) != 3 || dayAt(l[0].GetSentOn()) != "2027-01-21" || dayAt(l[1].GetSentOn()) != "2027-01-28" || dayAt(l[2].GetSentOn()) != "2027-02-04" || got.GetNext() != billingv1.LateStep_LATE_STEP_UNSPECIFIED || got.GetNextOn() != nil {
		t.Errorf("after the last letter: %v", got)
	}
	h.days(20)
	if len(h.sent) != before+3 || len(h.told) != 1 || h.told[0] != "Innkeeper: bills that are not paid" {
		t.Errorf("weeks later: %s, %v", h.subjects(before), h.told)
	}
	// The staff see all of them on the bill's page.
	var kinds []billingv1.LateStep
	for _, e := range h.read(h.anna, bill.GetId()).GetEmails() {
		kinds = append(kinds, e.GetLetter())
	}
	if len(kinds) != 4 || kinds[0] != billingv1.LateStep_LATE_STEP_LAST_LETTER || kinds[3] != billingv1.LateStep_LATE_STEP_UNSPECIFIED {
		t.Errorf("the emails: %v", kinds)
	}
	h.pay(h.anna, 1190, bill.GetId())
	h.days(5)
	if len(h.late(h.anna)) != 0 || len(h.sent) != before+3 {
		t.Error("it is paid, and still late")
	}
}

func TestLettersInGerman(t *testing.T) {
	h := newHarness(t)
	h.relay = true
	h.address(h.anna, "de")
	h.letters(true)
	_, err := h.connect(stripetest.RealPublic, stripetest.RealKey)
	h.ok("connect Stripe", err)
	h.due(h.anna, 1190)
	for range 4 {
		h.days(8)
	}
	all := h.sent[len(h.sent)-3:]
	for i, words := range [][]string{
		{"Erinnerung: Die Rechnung INV-2027-0001 ist noch offen", "die Rechnung INV-2027-0001 vom 4. Januar 2027 war bis zum 18. Januar 2027 zu bezahlen, und 11,90 € sind noch offen", "Hier können Sie mit Karte und auf anderen Wegen bezahlen: https://panel.example.com/pay/", "Oder überweisen Sie 11,90 €:"},
		{"Zweite Mahnung: Rechnung INV-2027-0001"},
		{"Letzte Mahnung: Rechnung INV-2027-0001"},
	} {
		for _, w := range words {
			if !strings.Contains(all[i].Subject+"\n"+all[i].Text, w) {
				t.Errorf("without %q, letter %d says\n%s\n%s", w, i+1, all[i].Subject, all[i].Text)
			}
		}
		// The seller has no address: nobody reads an answer.
		if strings.Contains(all[i].Text, "Antworten Sie") {
			t.Error("it asks for an answer that nobody reads")
		}
	}
}

func TestLettersThatDoNotGoOut(t *testing.T) {
	h := newHarness(t)
	_, err := h.s.SaveLateRules(h.ctx, &billingv1.SaveLateRulesRequest{Rules: &billingv1.LateRules{On: true, FirstLetterDays: 3}})
	h.code("without a relay", err, connect.CodeFailedPrecondition, "letters need an email relay")
	h.relay = true
	for _, n := range []uint32{0, 61} {
		_, err := h.s.SaveLateRules(h.ctx, &billingv1.SaveLateRulesRequest{Rules: &billingv1.LateRules{On: true, FirstLetterDays: n}})
		h.code("too many or too few days", err, connect.CodeInvalidArgument, "1 to 60 days")
	}
	// It was late long before letters were turned on, and counts from that day.
	bill := h.due(h.anna, 1190).GetInvoice()
	h.post()
	h.now = h.now.AddDate(0, 0, 100)
	h.days(3)
	if got := h.late(h.anna); len(got) != 1 || len(got[0].GetLetters()) != 0 || dayAt(got[0].GetNextOn()) != "2027-04-20" || len(h.sent) != 0 {
		t.Fatalf("before they are on: %v, %v", got, h.sent)
	}
	h.letters(true)
	h.days(2)
	h.letters(true) // saving it again changes nothing
	if len(h.told) != 0 {
		t.Fatalf("too early: %v", h.told)
	}
	// Nobody can be written to. The staff hear of that, once.
	h.days(3)
	if len(h.told) != 1 || h.late(h.anna)[0].GetProblem() == "" || len(h.sent) != 0 {
		t.Errorf("nobody to write to: %v, %v", h.told, h.late(h.anna))
	}
	h.address(h.anna, "en")
	// The relay does not take it for some days. It is asked for again on each, and goes out once.
	h.refuse = &mailer.Error{Reason: "The relay is asleep"}
	h.days(3)
	if got := h.late(h.anna)[0]; got.GetProblem() != "The relay is asleep" || len(got.GetLetters()) != 0 || len(h.asked) != 1 {
		t.Errorf("while the relay is down: %v, with %d emails", got, len(h.asked))
	}
	h.refuse = nil
	h.now = h.now.Add(time.Hour)
	h.post()
	if len(h.sent) != 1 || !strings.HasPrefix(h.sent[0].Subject, "Reminder") {
		t.Fatalf("when it is back: %s", h.subjects(0))
	}
	// The next one counts from the day on which it went out.
	h.days(6)
	if len(h.sent) != 1 {
		t.Errorf("six days later: %s", h.subjects(0))
	}
	// They pay while the second letter is on its way.
	h.refuse = errors.New("no answer")
	h.days(1)
	h.pay(h.anna, 1190, bill.GetId())
	h.refuse = nil
	h.post()
	if len(h.sent) != 1 {
		t.Errorf("after they paid: %s", h.subjects(0))
	}
	h.letters(false)
	h.due(h.anna, 500)
	h.post()
	n := len(h.sent)
	h.days(40)
	if len(h.sent) != n {
		t.Errorf("they are off: %s", h.subjects(n))
	}
}

func TestMoreTime(t *testing.T) {
	h := newHarness(t)
	h.relay = true
	h.address(h.anna, "en")
	h.letters(true)
	bill := h.due(h.anna, 1190).GetInvoice()
	h.post()
	h.days(17) // the first letter, on 21 January
	n := len(h.sent)
	until := func(day, why string) error {
		r := &billingv1.GiveMoreTimeRequest{CustomerId: h.anna.String(), InvoiceId: bill.GetId(), Why: why}
		if day != "" {
			d, _ := time.Parse(time.DateOnly, day)
			r.Until = timestamppb.New(d)
		}
		_, err := h.s.GiveMoreTime(h.ctx, r)
		return err
	}
	h.code("a day that is over", until("2027-01-20", ""), connect.CodeInvalidArgument, "from today on")
	h.code("ten years", until("2037-01-20", ""), connect.CodeInvalidArgument, "within a year")
	h.ok("give more time", until("2027-02-28", "Paid next month"))
	if got := h.late(h.anna)[0]; got.GetWait() != billingv1.LateWait_LATE_WAIT_MORE_TIME || dayAt(got.GetMoreUntil()) != "2027-02-28" || got.GetMoreWhy() != "Paid next month" || got.GetNext() != 0 {
		t.Errorf("with more time: %v", got)
	}
	_, err := h.s.RemindNow(h.ctx, &billingv1.RemindNowRequest{CustomerId: h.anna.String(), InvoiceId: bill.GetId()})
	h.code("remind them while they have time", err, connect.CodeFailedPrecondition, "more time")
	h.days(40) // until 2 March
	if len(h.sent) != n {
		t.Errorf("while they had time: %s", h.subjects(n))
	}
	h.days(1)
	h.mailed("bills@bakery.example", "Reminder: invoice") // it begins anew
	h.ok("take it back", until("", ""))
	if got := h.late(h.anna)[0]; got.GetMoreUntil() != nil || got.GetWait() != 0 {
		t.Errorf("taken back: %v", got)
	}
	h.pay(h.anna, 1190, bill.GetId())
	h.code("a bill that is paid", until("2027-05-01", ""), connect.CodeFailedPrecondition, "nothing is owed")
	bert := h.customer("Bert")
	_, err = h.s.GiveMoreTime(h.ctx, &billingv1.GiveMoreTimeRequest{CustomerId: bert.String(), InvoiceId: bill.GetId()})
	h.code("somebody else's", err, connect.CodeNotFound, "no such bill")
}

func TestLeftOut(t *testing.T) {
	h := newHarness(t)
	h.relay = true
	h.address(h.anna, "en")
	h.letters(true)
	bill := h.due(h.anna, 1190).GetInvoice()
	h.post()
	_, err := h.s.LeaveOut(h.ctx, &billingv1.LeaveOutRequest{CustomerId: h.anna.String(), Why: "They pay twice a year"})
	h.ok("leave them out", err)
	n := len(h.sent)
	h.days(60)
	r, err := h.s.ListLate(h.ctx, &billingv1.ListLateRequest{})
	h.ok("list", err)
	if len(h.sent) != n || len(h.told) != 0 || r.GetBills()[0].GetWait() != billingv1.LateWait_LATE_WAIT_LEFT_OUT || len(r.GetLeftOut()) != 1 || r.GetLeftOut()[0].GetWhy() != "They pay twice a year" {
		t.Errorf("left out: %v, %s", r, h.subjects(n))
	}
	_, err = h.s.LeaveOut(h.ctx, &billingv1.LeaveOutRequest{CustomerId: h.anna.String()})
	h.ok("take that back", err)
	remind := func() error {
		_, err := h.s.RemindNow(h.ctx, &billingv1.RemindNowRequest{CustomerId: h.anna.String(), InvoiceId: bill.GetId()})
		return err
	}
	h.ok("remind them now", remind())
	h.post()
	h.mailed("bills@bakery.example", "Reminder: invoice")
	h.code("twice on one day", remind(), connect.CodeFailedPrecondition, "written to about this bill today")
	h.day()
	if len(h.sent) != n+1 {
		t.Errorf("two on one day: %s", h.subjects(n))
	}
	young := h.due(h.anna, 700).GetInvoice()
	_, err = h.s.RemindNow(h.ctx, &billingv1.RemindNowRequest{CustomerId: h.anna.String(), InvoiceId: young.GetId()})
	h.code("a bill that is not due", err, connect.CodeFailedPrecondition, "is not late")
}

// refusals are the emails about money that was not taken.
func (h *harness) refusals() (n int) {
	for _, w := range h.wrote {
		if strings.Contains(w, "could not be paid") {
			n++
		}
	}
	return n
}

func TestTriedAgain(t *testing.T) {
	h := newHarness(t)
	h.relay = true
	h.address(h.anna, "en")
	_, err := h.connect(stripetest.RealPublic, stripetest.RealKey)
	h.ok("connect Stripe", err)
	h.automatic(14)
	h.letters(true)
	h.keeps(h.anna, brokeLater)
	bill := h.due(h.anna, 1190)
	h.post()
	n := len(h.sent)
	h.days(14) // the 18th: refused
	h.lastLetter("could not be paid", "we will try once more on 21 January 2027")
	if got := h.read(h.anna, bill.GetInvoice().GetId()); dayAt(got.GetTakenOn()) != "2027-01-21" {
		t.Errorf("the bill says %v", got.GetTakenOn())
	}
	h.days(2)
	if got := h.late(h.anna)[0]; got.GetTries() != 1 || dayAt(got.GetTryOn()) != "2027-01-21" || got.GetRefusal() == "" || len(h.stripe.Payments()) != 1 {
		t.Errorf("after the first try: %v", got)
	}
	h.days(1) // the 21st: refused again, and the first letter says so
	h.mailed("bills@bakery.example", "Reminder: invoice", "On 25 January 2027, we will try once more to take it from your Visa card ending in 0341", "Pay it by card and in other ways here: https://panel.example.com/pay/")
	if h.refusals() != 1 || len(h.stripe.Payments()) != 2 {
		t.Errorf("%d emails about %d tries", h.refusals(), len(h.stripe.Payments()))
	}
	h.days(4) // the 25th
	h.days(5) // the 30th: the fourth try, and the last
	if got := h.late(h.anna)[0]; got.GetTries() != 4 || got.GetTryOn() != nil || h.refusals() != 1 {
		t.Errorf("after the last try: %v", got)
	}
	h.days(30)
	if len(h.stripe.Payments()) != 4 || len(h.sent) != n+3 {
		t.Errorf("%d tries, and %s", len(h.stripe.Payments()), h.subjects(n))
	}
	// They keep another card, and agree that what is late is taken.
	token := h.keepLink(h.anna)
	if text := h.page(token).GetKeepText(); !strings.HasSuffix(text, "What is late already is taken now: €11.90 for invoice "+bill.GetInvoice().GetNumber()+".") {
		t.Errorf("they agree to %q", text)
	}
	h.keeps(h.anna, goodCard)
	if h.owes(h.anna) != 0 || h.has("gateway") != 1190 {
		t.Errorf("with a new card, %d are owed", h.owes(h.anna))
	}
	h.lastLetter("Paid: invoice", "Visa card ending in 4242")
}

// TestOnlyWhatTheyAgreedTo has a debit fail while somebody keeps another card: the words named
// one late bill, and that one is taken.
func TestOnlyWhatTheyAgreedTo(t *testing.T) {
	h, slow, token := online(t)
	h.automatic(14)
	named := h.due(h.anna, 700)
	_, err := h.start(token, 1190)
	h.ok("begin to pay", err)
	debit := h.payment()
	h.ok("pay with a debit", h.stripe.Pay(debit, badDebit, true))
	h.finish(token)
	h.now = h.now.AddDate(0, 0, 20)

	link := h.keepLink(h.anna)
	text := h.page(link).GetKeepText()
	if !strings.Contains(text, named.GetInvoice().GetNumber()) || strings.Contains(text, slow.GetInvoice().GetNumber()) {
		t.Fatalf("they agree to %q", text)
	}
	_, err = h.s.StartPaying(h.stranger(), &billingv1.StartPayingRequest{Token: link, Keep: true, KeepText: text})
	h.ok("begin to keep it", err)
	h.stripe.Arrive(debit) // the bank does not pay it
	h.watch()
	setups := h.stripe.Setups()
	h.ok("keep it", h.stripe.SetUp(setups[len(setups)-1], goodCard, true))
	h.finish(link)
	h.days(3)
	if owed := h.read(h.anna, named.GetInvoice().GetId()).GetInvoice().GetOwed().GetUnits(); owed != 0 {
		t.Errorf("of the bill that was named, %d are owed", owed)
	}
	if owed := h.read(h.anna, slow.GetInvoice().GetId()).GetInvoice().GetOwed().GetUnits(); owed != 1190 {
		t.Errorf("the other one was taken, too: %d are owed", owed)
	}
}

func TestTriedAgainWithoutLetters(t *testing.T) {
	h := newHarness(t)
	_, err := h.connect(stripetest.RealPublic, stripetest.RealKey)
	h.ok("connect Stripe", err)
	h.automatic(14)
	h.keeps(h.anna, brokeLater)
	h.due(h.anna, 1190)
	h.days(25)
	if h.refusals() != 1 || len(h.stripe.Payments()) != 3 {
		t.Errorf("%d emails about %d tries", h.refusals(), len(h.stripe.Payments()))
	}
	h.days(10)
	if h.refusals() != 2 || len(h.stripe.Payments()) != 4 || strings.Contains(h.wrote[len(h.wrote)-1], "once more") {
		t.Errorf("after the last: %d emails about %d tries: %s", h.refusals(), len(h.stripe.Payments()), h.wrote[len(h.wrote)-1])
	}

	// A card that the bank will never take again is not tried again, and neither is a debit.
	for number, words := range map[string]string{expiredSoon: "does not pay with it any more", badDebit: "could not be paid"} {
		h := newHarness(t)
		_, err := h.connect(stripetest.RealPublic, stripetest.RealKey)
		h.ok("connect Stripe", err)
		h.automatic(14)
		h.keeps(h.anna, number)
		h.due(h.anna, 1190)
		h.days(14)
		for _, id := range h.stripe.Payments() {
			h.stripe.Arrive(id)
		}
		h.watch()
		h.days(30)
		if h.refusals() != 1 || len(h.stripe.Payments()) != 1 || !strings.Contains(h.wrote[len(h.wrote)-1], words) || strings.Contains(h.wrote[len(h.wrote)-1], "once more") {
			t.Errorf("%s: %d emails about %d tries: %s", number, h.refusals(), len(h.stripe.Payments()), h.wrote[len(h.wrote)-1])
		}
	}
}

func TestLateAndTheBank(t *testing.T) {
	h, bill, token := online(t)
	h.relay = true
	h.address(h.anna, "en")
	h.letters(true)
	n := len(h.sent)
	_, err := h.start(token, 1190)
	h.ok("begin to pay", err)
	id := h.payment()
	h.ok("pay with a debit", h.stripe.Pay(id, goodDebit, true))
	h.finish(token)
	h.days(20)
	if got := h.late(h.anna); len(got) != 1 || got[0].GetWait() != billingv1.LateWait_LATE_WAIT_MOVING || len(h.sent) != n {
		t.Errorf("while it is on its way: %v, %s", got, h.subjects(n))
	}
	_, err = h.s.RemindNow(h.ctx, &billingv1.RemindNowRequest{CustomerId: h.anna.String(), InvoiceId: bill.GetInvoice().GetId()})
	h.code("remind them", err, connect.CodeFailedPrecondition, "on its way")
	h.stripe.Arrive(id)
	h.watch()
	if got := h.late(h.anna); len(got) != 0 {
		t.Errorf("it is there: %v", got)
	}
	// A debit comes back weeks later. The bill is late as of now.
	h.now = h.now.AddDate(0, 0, 20)
	h.stripe.Dispute(id, 1190, "debit_not_authorized", false)
	h.watch()
	h.days(2)
	if len(h.sent) != n {
		t.Errorf("too early: %s", h.subjects(n))
	}
	h.days(1)
	h.mailed("bills@bakery.example", "Reminder: invoice "+bill.GetInvoice().GetNumber())

	// Of another one, their bank asks the host. Nothing happens until it has decided.
	bill = h.due(h.anna, 700)
	h.post()
	id = h.paysOnline(h.anna, bill, goodCard)
	h.now = h.now.AddDate(0, 0, 30)
	d := h.stripe.Dispute(id, 700, "fraudulent", false)
	h.watch()
	other := func() *billingv1.LateBill {
		for _, l := range h.late(h.anna) {
			if l.GetInvoiceId() == bill.GetInvoice().GetId() {
				return l
			}
		}
		t.Fatal("it is not late")
		return nil
	}
	h.days(10)
	if got := other(); got.GetWait() != billingv1.LateWait_LATE_WAIT_DISPUTED || len(got.GetLetters()) != 0 {
		t.Errorf("while the bank looks at it: %v", got)
	}
	h.stripe.CloseDispute(d, false)
	h.watch()
	want := h.now.AddDate(0, 0, 3).Format(time.DateOnly)
	h.days(2)
	if got := other(); dayAt(got.GetNextOn()) != want || got.GetNext() != billingv1.LateStep_LATE_STEP_FIRST_LETTER {
		t.Errorf("after it was lost, it comes on %s, and not on %s", dayAt(got.GetNextOn()), want)
	}
	h.days(1)
	if got := other(); len(got.GetLetters()) != 1 {
		t.Errorf("three days later: %v", got)
	}
}

func TestCardThatEnds(t *testing.T) {
	h := newHarness(t)
	h.relay = true
	h.address(h.anna, "en")
	_, err := h.connect(stripetest.RealPublic, stripetest.RealKey)
	h.ok("connect Stripe", err)
	h.automatic(14)
	h.keeps(h.anna, goodCard)
	for ends, before := range map[string]bool{"2027-01": false, "2026-12": true} {
		y, m, _ := strings.Cut(ends, "-")
		h.exec(`UPDATE ways_to_pay SET ends_year = $1::text::int, ends_month = $2::text::int`, y, m)
		h.due(h.anna, 1190)
		h.post()
		if got := h.sent[len(h.sent)-1].Text; strings.Contains(got, "this card ends before that day") != before || strings.Contains(got, "You need not do anything") == before || !strings.Contains(got, "on 18 January 2027") {
			t.Errorf("a card until %s: %s", ends, got)
		}
	}
}
