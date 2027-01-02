// SPDX-License-Identifier: AGPL-3.0-only

package billing

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	billingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/billing/v1"
	"github.com/yacineoualid/innkeeper/internal/pay/stripe/stripetest"
)

func (h *harness) ahead(customer uuid.UUID) *billingv1.ReadAheadResponse {
	h.t.Helper()
	r, err := h.s.ReadAhead(h.ctx, &billingv1.ReadAheadRequest{CustomerId: customer.String()})
	h.ok("look ahead", err)
	return r
}

// aheadLine says a bill that will come, in a line.
func aheadLine(b *billingv1.BillAhead) string {
	var what []string
	for _, l := range b.GetLines() {
		what = append(what, l.GetDescription())
	}
	return fmt.Sprintf("%s, due %s: %s for %s, taken %v", dayAt(b.GetBillOn()), dayAt(b.GetDueOn()), amount(b.GetGross().GetUnits(), b.GetGross().GetCurrency()), strings.Join(what, " and "), b.GetTaken())
}

// TestBillsAhead: what is foreseen is what comes.
func TestBillsAhead(t *testing.T) {
	h := newHarness(t)
	_, err := h.connect(stripetest.RealPublic, stripetest.RealKey)
	h.ok("connect Stripe", err)
	hosting, monthly := h.product("hosting", "Small", "month", 1190, 0)
	care, yearly := h.product("other", "Care", "year", 12000, 0)
	h.automatic(14)
	h.give(h.anna, hosting, monthly, "")
	h.give(h.anna, care, yearly, "")
	h.keeps(h.anna, goodCard)
	h.run() // the first of both, on 4 January
	// As long as somebody writes the bills by hand, nobody knows when they come.
	_, err = h.s.SetAutomaticBilling(h.ctx, &billingv1.SetAutomaticBillingRequest{LeadDays: 14})
	h.ok("turn it off", err)
	if r := h.ahead(h.anna); len(r.GetBills()) != 0 || len(r.GetLate()) != 0 {
		t.Errorf("without bills that come by themselves: %v", r)
	}
	h.automatic(14)
	r := h.ahead(h.anna).GetBills()
	if len(r) != aheadBills {
		t.Fatalf("%d bills: %v", len(r), r)
	}
	want := []string{
		"2027-01-21, due 2027-02-04: 11.90 EUR for Small, taken true",
		"2027-02-18, due 2027-03-04: 11.90 EUR for Small, taken true",
		"2027-03-21, due 2027-04-04: 11.90 EUR for Small, taken true",
	}
	for i, w := range want {
		if got := aheadLine(r[i]); got != w {
			t.Errorf("bill %d is %s, want %s", i, got, w)
		}
	}
	// And so it comes to be.
	first := r[0]
	h.until("2027-01-21")
	bills := h.bills(h.anna)
	b := bills[len(bills)-1].GetInvoice()
	if dayAt(b.GetIssuedOn()) != dayAt(first.GetBillOn()) || dayAt(b.GetDueOn()) != dayAt(first.GetDueOn()) || b.GetGross().GetUnits() != first.GetGross().GetUnits() {
		t.Errorf("foreseen was %s, and it is %v", aheadLine(first), b)
	}
	// Whoever pays once a year sees it for the whole year.
	berta := h.customer("Bertas Cakes")
	h.give(berta, care, yearly, "")
	h.run()
	if r := h.ahead(berta).GetBills(); len(r) != 1 || !strings.HasPrefix(aheadLine(r[0]), "2028-01-07, due 2028-01-21: 120.00 EUR for Care, taken false") {
		t.Errorf("once a year: %v", r)
	}
	_, err = h.s.ReadAhead(h.ctx, &billingv1.ReadAheadRequest{CustomerId: "x"})
	h.code("nobody", err, connect.CodeNotFound, "")
}

// TestAheadOfALateBill: on each day, whoever owes reads on which day it stands still and ends, and so it happens.
func TestAheadOfALateBill(t *testing.T) {
	h, project, bill := shop(t)
	if r := h.ahead(h.anna); len(r.GetLate()) != 0 || len(r.GetBills()) == 0 {
		t.Errorf("before it is late: %v", r)
	}
	foreseen := map[string]string{} // by the day on which it was read
	var steps string                // all that was to come, as the staff read it on the first day
	staff := func() (string, *billingv1.LateBill) {
		t.Helper()
		l := h.late(h.anna)[0]
		var out []string
		for _, a := range l.GetAhead() {
			out = append(out, strings.ToLower(strings.TrimPrefix(a.GetStep().String(), "LATE_STEP_"))+" "+dayAt(a.GetOn()))
		}
		return strings.Join(out, ", "), l
	}
	note := func() *billingv1.BillBehind {
		t.Helper()
		late := h.ahead(h.anna).GetLate()
		if len(late) == 0 || late[0].GetInvoiceId() != bill.GetId() {
			t.Fatalf("on %s, late are %v", h.now.Format(time.DateOnly), late)
		}
		return late[0]
	}
	until := func(day string, stopped bool) {
		t.Helper()
		for h.now.Format(time.DateOnly) < day {
			b := note()
			foreseen[h.now.Format(time.DateOnly)] = dayAt(b.GetStopsOn()) + " " + dayAt(b.GetEndsOn())
			if (b.GetStoppedOn() != nil) != stopped {
				t.Errorf("on %s: %v", h.now.Format(time.DateOnly), b)
			}
			// What is left of it for the staff, and the customer reads no other day.
			left, l := staff()
			if steps == "" {
				steps = left
			}
			if !strings.HasSuffix(steps, left) || dayAt(l.GetAhead()[0].GetOn()) != dayAt(l.GetNextOn()) || l.GetAhead()[0].GetStep() != l.GetNext() {
				t.Errorf("on %s the staff read %q and %v, and on the first day %q", h.now.Format(time.DateOnly), left, l, steps)
			}
			h.whole(1)
		}
	}
	h.until("2027-01-19") // due on the 18th
	b := note()
	if b.GetNumber() != bill.GetNumber() || b.GetOwed().GetUnits() != 1190 || dayAt(b.GetDueOn()) != "2027-01-18" || b.GetWaits() != billingv1.Behind_BEHIND_UNSPECIFIED || len(b.GetProjects()) != 1 || b.GetProjects()[0] != "shop" || b.GetRefused() {
		t.Errorf("on the first day: %v", b)
	}
	until("2027-02-04", false)
	if h.why(project) != "unpaid" {
		t.Fatal("it is not suspended on that day")
	}
	b = note()
	if dayAt(b.GetStoppedOn()) != "2027-02-04" || b.GetStopsOn() != nil {
		t.Errorf("once it stands still: %v", b)
	}
	ends := dayAt(b.GetEndsOn())
	until(ends, true)
	if b := note(); dayAt(b.GetEndedOn()) != ends || b.GetEndsOn() != nil {
		t.Errorf("on %s, when it was to end: %v", ends, b)
	}
	if want := "first_letter 2027-01-21, second_letter 2027-01-28, last_letter 2027-02-03, suspended 2027-02-04, ends_letter 2027-03-14, ended " + ends; steps != want {
		t.Errorf("the staff read %s, want %s", steps, want)
	}
	if left, _ := staff(); left != "" {
		t.Errorf("and after that %s", left)
	}
	for day, said := range foreseen {
		want := "2027-02-04 " + ends
		if day >= "2027-02-04" {
			want = " " + ends
		}
		if said != want {
			t.Errorf("on %s they read %q, and it was %q", day, said, want)
		}
	}
}

// TestAheadSaysWhatIsTheirs: what waits is said as far as it is about them, and nothing of what the staff do.
func TestAheadSaysWhatIsTheirs(t *testing.T) {
	h, _, bill := shop(t)
	h.until("2027-01-22")
	late := func() *billingv1.BillBehind { return h.ahead(h.anna).GetLate()[0] }
	if b := late(); dayAt(b.GetStopsOn()) != "2027-02-04" || b.GetEndsOn() == nil {
		t.Fatalf("after the first letter: %v", b)
	}
	_, err := h.s.GiveMoreTime(h.ctx, &billingv1.GiveMoreTimeRequest{CustomerId: h.anna.String(), InvoiceId: bill.GetId(), Until: timestamppb.New(time.Date(2027, 2, 10, 0, 0, 0, 0, time.UTC)), Why: "She is in hospital"})
	h.ok("give more time", err)
	if b := late(); b.GetWaits() != billingv1.Behind_BEHIND_MORE_TIME || dayAt(b.GetMoreUntil()) != "2027-02-10" || b.GetStopsOn() != nil || b.GetEndsOn() != nil || strings.Contains(b.String(), "hospital") {
		t.Errorf("with more time: %v", b)
	}
	// The staff read what comes after that.
	if a := h.late(h.anna)[0].GetAhead(); len(a) != 6 || dayAt(a[0].GetOn()) != "2027-02-13" || a[3].GetStep() != billingv1.LateStep_LATE_STEP_SUSPENDED || dayAt(a[3].GetOn()) != "2027-03-01" {
		t.Errorf("with more time, the staff read %v", a)
	}
	_, err = h.s.GiveMoreTime(h.ctx, &billingv1.GiveMoreTimeRequest{CustomerId: h.anna.String(), InvoiceId: bill.GetId()})
	h.ok("take it back", err)
	_, err = h.s.LeaveOut(h.ctx, &billingv1.LeaveOutRequest{CustomerId: h.anna.String(), Why: "A friend"})
	h.ok("leave her out", err)
	if b := late(); b.GetWaits() != billingv1.Behind_BEHIND_UNSPECIFIED || b.GetStopsOn() != nil || strings.Contains(b.String(), "friend") {
		t.Errorf("left out: %v", b)
	}
	_, err = h.s.LeaveOut(h.ctx, &billingv1.LeaveOutRequest{CustomerId: h.anna.String()})
	h.ok("take that back", err)
	// Without letters, nothing happens by itself.
	h.letters(false)
	if b := late(); b.GetStopsOn() != nil || b.GetEndsOn() != nil {
		t.Errorf("without letters: %v", b)
	}
}
