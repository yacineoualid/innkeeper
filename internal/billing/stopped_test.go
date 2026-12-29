// SPDX-License-Identifier: AGPL-3.0-only

package billing

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/timestamppb"

	billingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/billing/v1"
	salesv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/sales/v1"
	"github.com/yacineoualid/innkeeper/internal/hosting/suspend"
	"github.com/yacineoualid/innkeeper/internal/pay/stripe/stripetest"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// whole lets so many days pass, with bills that come, letters and all else. The staff say each
// morning that all transfers are booked.
func (h *harness) whole(n int) {
	h.t.Helper()
	for range n {
		h.now = h.now.AddDate(0, 0, 1)
		_, err := h.s.SayTransfersBooked(h.ctx, &billingv1.SayTransfersBookedRequest{})
		h.ok("say that all is booked", err)
		h.run()
		h.day()
		h.ok("remove what has ended", h.s.each(h.ctx, h.s.removeEnded))
	}
}

// until lets days pass until one, such as "2027-02-04".
func (h *harness) until(day string) {
	h.t.Helper()
	for h.now.Format(time.DateOnly) < day {
		h.whole(1)
	}
}

// why is for what a project is suspended, by the kinds of reasons.
func (h *harness) why(project uuid.UUID) string {
	h.t.Helper()
	rows, err := h.st.Queries().ListSuspensions(h.t.Context(), []uuid.UUID{project})
	h.ok("read why it is suspended", err)
	var kinds []string
	for _, r := range rows {
		kinds = append(kinds, r.Suspension.Kind)
	}
	a, err := h.st.Queries().GetHostingAccount(h.t.Context(), project)
	h.ok("read a project", err)
	if (a.SuspendedAt != nil) != (len(rows) > 0) {
		h.t.Errorf("the project is suspended since %v, for %v", a.SuspendedAt, kinds)
	}
	return strings.Join(kinds, " ")
}

// shop is a customer with hosting for €11.90 a month and its project, whose first bill is due
// on 18 January. Letters are on.
func shop(t *testing.T) (h *harness, project uuid.UUID, bill *billingv1.Invoice) {
	t.Helper()
	h = newHarness(t)
	h.relay = true
	h.address(h.anna, "en")
	h.automatic(14)
	_, err := h.s.SaveLateRules(h.ctx, &billingv1.SaveLateRulesRequest{Rules: &billingv1.LateRules{On: true, FirstLetterDays: 3, SuspendDays: 14, EndDays: 45}})
	h.ok("turn letters on", err)
	product, price := h.product("hosting", "Small", "month", 1190, 0)
	project = h.project("shop", h.anna, h.give(h.anna, product, price, ""))
	h.run()
	h.post()
	return h, project, h.bills(h.anna)[0].GetInvoice()
}

func TestSuspendedAndPaid(t *testing.T) {
	h, project, bill := shop(t)
	n := len(h.sent)
	h.until("2027-01-21")
	h.mailed("bills@bakery.example", "Reminder: invoice "+bill.GetNumber(), "If it is still not paid on 4 February 2027, we will suspend your project shop.", "Nothing is deleted, and mail that comes in is kept.", "all goes on by itself")
	if got := h.late(h.anna)[0]; dayAt(got.GetSuspendOn()) != "2027-02-04" || !slices.Equal(got.GetProjects(), []string{"shop"}) || got.GetSmall() {
		t.Errorf("after the first letter: %v", got)
	}
	h.until("2027-02-03")
	h.mailed("bills@bakery.example", "Last reminder: invoice", "on 4 February 2027")
	if h.why(project) != "" {
		t.Fatal("it is suspended too early")
	}
	h.until("2027-02-04")
	if h.why(project) != "unpaid" {
		t.Fatal("it is not suspended")
	}
	h.mailed("bills@bakery.example", "Suspended, as invoice "+bill.GetNumber()+" is not paid", "So we have suspended your project shop.", "Please transfer €11.90:")
	if r := h.text(`SELECT suspended_for FROM hosting_accounts WHERE id = $1`, project); r != "Invoice "+bill.GetNumber()+" is not paid. The project goes on by itself as soon as it is." {
		t.Errorf("its people read %q", r)
	}
	if got := h.late(h.anna)[0]; dayAt(got.GetSuspendedOn()) != "2027-02-04" || got.GetSuspendOn() != nil || got.GetNext() != billingv1.LateStep_LATE_STEP_ENDS_LETTER {
		t.Errorf("while it is suspended: %v", got)
	}
	// No bill comes for the time after, and they cannot order more.
	bills := len(h.bills(h.anna))
	h.whole(30)
	if got := len(h.bills(h.anna)); got != bills {
		t.Errorf("%d bills came while it was suspended", got-bills)
	}
	owner, sub := h.owner("Anna"), h.subscription(h.anna).GetId()
	_, bigger := h.product("hosting", "Large", "month", 2380, 0)
	_, err := h.changes(owner, h.anna, sub, bigger, false)
	h.code("order something bigger", err, connect.CodeFailedPrecondition, "Pay it first")

	// They pay the first bill. The second one is late by now, too, and nobody has written about
	// it while all stood still. So it goes on, and the letters about that one begin.
	h.pay(h.anna, 1190, bill.GetId())
	if h.why(project) != "" {
		t.Error("it is paid, and still suspended")
	}
	h.post()
	h.mailed("bills@bakery.example", "It goes on: shop", "Invoice "+bill.GetNumber()+" no longer keeps your project shop suspended")
	h.run()
	if got := len(h.bills(h.anna)); got <= bills {
		t.Error("no bill came for the next period")
	}
	h.whole(1)
	h.mailed("bills@bakery.example", "Reminder: invoice INV-2027-0002 is not paid yet", "we will suspend your project shop")
	if got := h.subjects(n); strings.Count(got, "Suspended") != 1 || strings.Count(got, "It goes on") != 1 {
		t.Errorf("the emails: %s", got)
	}
}

// TestSeveralReasons has a project suspended for spam and for a bill.
func TestSeveralReasons(t *testing.T) {
	h, project, bill := shop(t)
	h.until("2027-02-01")
	set := func(kind suspend.Kind, reason string) {
		t.Helper()
		h.ok("suspend it by hand", h.st.TxPgx(t.Context(), func(_ pgx.Tx, q *db.Queries) error {
			_, err := suspend.Set(t.Context(), q, project, kind, reason, nil, nil, h.now)
			return err
		}))
	}
	set(suspend.Staff, "It sends spam")
	h.until("2027-02-05")
	if got := h.why(project); got != "staff unpaid" {
		t.Fatalf("suspended for %q", got)
	}
	n := len(h.sent)
	h.pay(h.anna, 1190, bill.GetId())
	h.post()
	if got := h.why(project); got != "staff" || len(h.sent) != n {
		t.Errorf("after they paid: %q, %s", got, h.subjects(n))
	}
	set(suspend.Staff, "")
	if h.why(project) != "" {
		t.Error("it does not go on")
	}
}

func TestOnlyWhatIsNotPaid(t *testing.T) {
	h, project, bill := shop(t)
	h.whole(5)
	product, price := h.product("hosting", "Medium", "month", 2000, 0)
	other := h.project("blog", h.anna, h.give(h.anna, product, price, ""))
	extra, more := h.product("extra", "Backup", "month", 300, 0)
	h.give(h.anna, extra, more, project.String())
	h.run()
	for _, b := range h.bills(h.anna) {
		if b.GetInvoice().GetId() != bill.GetId() {
			h.pay(h.anna, b.GetInvoice().GetOwed().GetUnits(), b.GetInvoice().GetId())
		}
	}
	work := h.due(h.anna, 6000).GetInvoice() // an hour of work, which is for no project
	h.until("2027-02-05")
	if h.why(project) != "unpaid" || h.why(other) != "" {
		t.Errorf("shop is suspended for %q, and blog for %q", h.why(project), h.why(other))
	}
	h.whole(60)
	if h.why(other) != "" && !strings.Contains(h.subjects(0), "Suspended, as invoice") {
		t.Error("blog is suspended")
	}
	for _, l := range h.late(h.anna) {
		if l.GetInvoiceId() == work.GetId() && (len(l.GetProjects()) != 0 || l.GetSuspendedOn() != nil || len(l.GetLetters()) != 3) {
			t.Errorf("the bill for work: %v", l)
		}
	}
	// The bill is taken back in full: nothing is owed for the project any more.
	_, err := h.credit(h.anna, bill.GetId())
	h.ok("take the bill back", err)
	for _, l := range h.late(h.anna) {
		if slices.Contains(l.GetProjects(), "shop") && l.GetSuspendedOn() != nil {
			return // another bill keeps it
		}
	}
	if h.why(project) != "" {
		t.Errorf("shop is suspended for %q", h.why(project))
	}
}

func TestSmallSums(t *testing.T) {
	h, project, bill := shop(t)
	rules := &billingv1.LateRules{On: true, FirstLetterDays: 3, SuspendDays: 14, Least: []*salesv1.Money{eur(2000)}}
	_, err := h.s.SaveLateRules(h.ctx, &billingv1.SaveLateRulesRequest{Rules: rules})
	h.ok("set the least sum", err)
	for days, words := range map[uint32]string{6: "7 to 90 days", 91: "7 to 90 days"} {
		_, err := h.s.SaveLateRules(h.ctx, &billingv1.SaveLateRulesRequest{Rules: &billingv1.LateRules{FirstLetterDays: 3, SuspendDays: days}})
		h.code("other days", err, connect.CodeInvalidArgument, words)
	}
	_, err = h.s.SaveLateRules(h.ctx, &billingv1.SaveLateRulesRequest{Rules: &billingv1.LateRules{FirstLetterDays: 3, Least: []*salesv1.Money{eur(-1)}}})
	h.code("below zero", err, connect.CodeInvalidArgument, "below zero")
	h.until("2027-01-21")
	if m := h.mailed("bills@bakery.example", "Reminder"); strings.Contains(m.Text, "suspend") {
		t.Errorf("it is about a small sum: %s", m.Text)
	}
	if r, err := h.s.ListLate(h.ctx, &billingv1.ListLateRequest{}); err != nil || !r.GetBills()[0].GetSmall() || len(r.GetRules().GetLeast()) != 1 || r.GetRules().GetLeast()[0].GetUnits() != 2000 {
		t.Errorf("%v, %v", r, err)
	}
	h.until("2027-02-06")
	if h.why(project) != "" {
		t.Fatal("suspended for a small sum")
	}
	// The second bill is late since 5 February. Together, it is not small any more. The next
	// letter about the first bill says the day, a week ahead.
	h.until("2027-02-11")
	var said string
	for _, l := range h.late(h.anna) {
		if l.GetInvoiceId() == bill.GetId() {
			said = dayAt(l.GetSuspendOn())
		}
	}
	if said != "2027-02-18" {
		t.Errorf("it is suspended on %q", said)
	}
	h.until("2027-02-17")
	if h.why(project) != "" {
		t.Error("too early")
	}
	h.until("2027-02-18")
	if h.why(project) != "unpaid" {
		t.Error("it is not suspended")
	}
}

func TestOldBooks(t *testing.T) {
	h, project, bill := shop(t)
	h.until("2027-01-29") // Friday
	for range 6 {         // nobody says anything about transfers any more
		h.now = h.now.AddDate(0, 0, 1)
		h.run()
		h.day()
	}
	if got := h.late(h.anna)[0]; h.why(project) != "" || got.GetWait() != billingv1.LateWait_LATE_WAIT_OLD_BOOKS || got.GetNext() != billingv1.LateStep_LATE_STEP_SUSPENDED {
		t.Fatalf("on %s, with old books: %q, %v", h.now, h.why(project), got)
	}
	if n := len(h.told); h.told[n-1] != "Innkeeper: nobody is suspended, as the books may be old" {
		t.Errorf("the staff heard %q", h.told)
	}
	n := len(h.told)
	h.days(3)
	if len(h.told) != n {
		t.Errorf("they hear it each day: %q", h.told[n:])
	}
	// The bank's file comes, with a transfer of just that sum. Nobody has said whose it is.
	h.now = time.Date(2027, 2, 9, 10, 0, 0, 0, time.UTC) // Tuesday
	h.exec(`INSERT INTO bank_entries (seller_id, key, booked_on, currency, amount, payer, payer_account, reference, text, loaded_at) SELECT id, 'k', '2027-02-08', 'EUR', 1190, 'Anna', '', '', '', now() FROM sellers`)
	_, err := h.s.SayTransfersBooked(h.ctx, &billingv1.SayTransfersBookedRequest{})
	h.code("with a transfer that waits", err, connect.CodeFailedPrecondition, "whose they are")
	h.exec(`UPDATE billing_settings SET transfers_to = '2027-02-08'`)
	h.day()
	if got := h.late(h.anna)[0]; h.why(project) != "" || got.GetWait() != billingv1.LateWait_LATE_WAIT_TRANSFER {
		t.Errorf("with a transfer of that sum: %q, %v", h.why(project), got)
	}
	h.exec(`UPDATE bank_entries SET state = 'other', payer = '', payer_account = '', reference = '', text = ''`)
	h.now = h.now.Add(7 * time.Hour) // in the evening
	h.day()
	if h.why(project) != "" {
		t.Error("suspended in the evening")
	}
	h.now = h.now.Add(-6 * time.Hour)
	h.day()
	if h.why(project) != "unpaid" {
		t.Error("it is not suspended")
	}
	h.pay(h.anna, 1190, bill.GetId())
	if h.why(project) != "" {
		t.Error("it does not go on")
	}
}

func TestStripeIsSilent(t *testing.T) {
	h, project, _ := shop(t)
	_, err := h.connect(stripetest.RealPublic, stripetest.RealKey)
	h.ok("connect Stripe", err)
	h.until("2027-02-02")
	h.watch()
	h.whole(2)
	if got := h.late(h.anna)[0]; h.why(project) != "" || got.GetWait() != billingv1.LateWait_LATE_WAIT_NO_ANSWER {
		t.Fatalf("two days without an answer: %q, %v", h.why(project), got)
	}
	h.watch()
	h.day()
	if h.why(project) != "unpaid" {
		t.Error("it is not suspended")
	}
}

// TestDebitThatFails has a project go on while a debit is on its way, and stand still again once
// the bank does not pay it.
func TestDebitThatFails(t *testing.T) {
	h, project, bill := shop(t)
	_, err := h.connect(stripetest.RealPublic, stripetest.RealKey)
	h.ok("connect Stripe", err)
	for h.now.Format(time.DateOnly) < "2027-02-08" { // Monday
		h.watch()
		h.whole(1)
	}
	if h.why(project) != "unpaid" {
		t.Fatal("it is not suspended")
	}
	token := h.token(h.anna, h.read(h.anna, bill.GetId()))
	_, err = h.start(token, 1190)
	h.ok("begin to pay", err)
	id := h.payment()
	h.ok("pay with a debit", h.stripe.Pay(id, badDebit, true))
	h.finish(token)
	if h.why(project) != "" {
		t.Error("the money is on its way, and it is still suspended")
	}
	h.watch()
	h.whole(2)
	h.stripe.Arrive(id)
	h.watch()
	letters := len(h.late(h.anna)[0].GetLetters())
	h.whole(1) // Thursday
	if h.why(project) != "unpaid" || len(h.late(h.anna)[0].GetLetters()) != letters {
		t.Errorf("the bank did not pay, and it is suspended for %q", h.why(project))
	}
	// Once more, and then only the money itself counts.
	debit := func(account, meanwhile string) string {
		t.Helper()
		_, err := h.start(token, 1190)
		h.ok("begin to pay again", err)
		id := h.payment()
		h.ok("pay with a debit again", h.stripe.Pay(id, account, true))
		h.finish(token)
		if h.why(project) != meanwhile {
			t.Errorf("while the money is on its way, it is suspended for %q", h.why(project))
		}
		h.watch()
		h.whole(4)
		return id
	}
	h.stripe.Arrive(debit(badDebit, ""))
	h.watch()
	h.whole(4)
	if h.why(project) != "unpaid" {
		t.Fatal("after the second one it is not suspended")
	}
	id = debit(goodDebit, "unpaid")
	if got := h.late(h.anna)[0]; got.GetWait() != billingv1.LateWait_LATE_WAIT_MOVING || got.GetSuspendedOn() == nil {
		t.Errorf("while the third one is on its way: %v", got)
	}
	h.stripe.Arrive(id)
	h.watch()
	if h.why(project) != "" {
		t.Error("the money is there, and it is still suspended")
	}
}

// TestDebitOfACustomer: whoever has been a customer for a while gets letters and two weeks if the
// bank does not pay a debit. Only what somebody new ordered with one stands still at once.
func TestDebitOfACustomer(t *testing.T) {
	h, project, bill := shop(t)
	_, err := h.connect(stripetest.RealPublic, stripetest.RealKey)
	h.ok("connect Stripe", err)
	_, err = h.start(h.token(h.anna, h.read(h.anna, bill.GetId())), 1190)
	h.ok("begin to pay", err)
	id := h.payment()
	h.ok("pay with a debit", h.stripe.Pay(id, badDebit, true))
	h.watch()
	h.whole(4)
	h.stripe.Arrive(id)
	h.watch()
	if i := h.read(h.anna, bill.GetId()).GetInvoice(); i.GetOwed().GetUnits() != 1190 || i.GetMovingSince() != nil || h.why(project) != "" {
		t.Errorf("the bank did not pay the bill, and the project is suspended for %q", h.why(project))
	}
}

// TestDebitsThatBounce has somebody pay again and again with a debit that the bank does not
// pay: twice that lets the project go on, and never after that.
func TestDebitsThatBounce(t *testing.T) {
	h, project, bill := shop(t)
	_, err := h.connect(stripetest.RealPublic, stripetest.RealKey)
	h.ok("connect Stripe", err)
	token := h.token(h.anna, h.read(h.anna, bill.GetId()))
	ran := 0
	for week := range 20 {
		_, err := h.start(token, 1190)
		h.ok("begin to pay", err)
		h.ok("pay with a debit", h.stripe.Pay(h.payment(), badDebit, true))
		h.finish(token)
		for range 7 {
			h.watch()
			h.whole(1)
			if week >= 12 && h.why(project) != "unpaid" {
				ran++
			}
		}
		h.stripe.Arrive(h.payment())
		h.watch()
	}
	if ran > 0 {
		t.Errorf("debits that bounce kept it running on %d of the last 56 days", ran)
	}
}

func TestStaffLetItGoOn(t *testing.T) {
	h, project, bill := shop(t)
	h.until("2027-02-08")
	_, err := h.s.GiveMoreTime(h.ctx, &billingv1.GiveMoreTimeRequest{CustomerId: h.anna.String(), InvoiceId: bill.GetId(), Until: timestamppb.New(time.Date(2027, 2, 15, 0, 0, 0, 0, time.UTC))})
	h.ok("give more time", err)
	if h.why(project) != "" {
		t.Fatal("with more time, it is still suspended")
	}
	h.until("2027-02-17")
	if h.why(project) != "" {
		t.Error("two days after that, nobody has written to them yet")
	}
	h.until("2027-03-04") // the first letter on the 18th says 4 March
	if h.why(project) != "unpaid" {
		t.Error("it is not suspended again")
	}
	_, err = h.s.LeaveOut(h.ctx, &billingv1.LeaveOutRequest{CustomerId: h.anna.String(), Why: "Friends"})
	h.ok("leave them out", err)
	if h.why(project) != "" {
		t.Error("left out, and still suspended")
	}
	_, err = h.s.LeaveOut(h.ctx, &billingv1.LeaveOutRequest{CustomerId: h.anna.String()})
	h.ok("take that back", err)
	h.whole(2)
	if h.why(project) != "" {
		t.Error("suspended without a letter")
	}
	// Another customer has the project now.
	h.until("2027-03-25")
	if h.why(project) != "unpaid" {
		t.Fatal("it is not suspended a third time")
	}
	h.exec(`UPDATE hosting_accounts SET customer_id = $2, subscription_id = NULL WHERE id = $1`, project, h.customer("Bert"))
	h.whole(1)
	if h.why(project) != "" {
		t.Error("it is suspended for somebody else's bill")
	}
}

func TestWeekAhead(t *testing.T) {
	h, _, _ := shop(t)
	h.until("2027-01-31") // Sunday
	if slices.Contains(h.told, "Innkeeper: what will be suspended, ended or removed this week") {
		t.Fatalf("too early: %q", h.told)
	}
	h.whole(3)
	n := 0
	for _, w := range h.told {
		if w == "Innkeeper: what will be suspended, ended or removed this week" {
			n++
		}
	}
	if n != 1 {
		t.Errorf("the staff heard %q", h.told)
	}
}

// TestAllGoThroughTx keeps somebody from adding a transaction that pays a bill and forgets the
// project.
func TestAllGoThroughTx(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if f == "stopped.go" || strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(b), "s.store.Tx") {
			t.Errorf("%s begins a transaction of its own: use s.tx, which lets go on what was paid for", f)
		}
	}
}
