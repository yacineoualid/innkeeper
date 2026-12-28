// SPDX-License-Identifier: AGPL-3.0-only

package billing

import (
	"context"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yacineoualid/innkeeper/internal/store/storetest"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	billingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/billing/v1"
	salesv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/sales/v1"
	"github.com/yacineoualid/innkeeper/internal/auth"
)

// owner is the context of a customer's owner.
func (h *harness) owner(name string) context.Context {
	h.t.Helper()
	id := h.one(`INSERT INTO users (email, name, webauthn_handle) VALUES ($1, $2, $3) RETURNING id`, name+"@example.com", name, []byte(name))
	return auth.WithPrincipal(h.t.Context(), &auth.Principal{UserID: id, SessionID: uuid.New(), Name: name})
}

func (h *harness) wouldEnd(customer uuid.UUID, sub string) *billingv1.ReadEndingResponse {
	h.t.Helper()
	res, err := h.s.ReadEnding(h.ctx, &billingv1.ReadEndingRequest{CustomerId: customer.String(), SubscriptionId: sub})
	h.ok("read when it ends", err)
	return res
}

func (h *harness) leaves(ctx context.Context, customer uuid.UUID, sub string) time.Time {
	h.t.Helper()
	res, err := h.s.PlanEnding(ctx, &billingv1.PlanEndingRequest{CustomerId: customer.String(), SubscriptionId: sub})
	h.ok("end it", err)
	return res.GetEndsOn().AsTime()
}

// lastLetter is what a customer got last. It must have all of the words.
func (h *harness) lastLetter(words ...string) {
	h.t.Helper()
	if len(h.wrote) == 0 {
		h.t.Fatal("nobody wrote to them")
	}
	got := h.wrote[len(h.wrote)-1]
	for _, w := range words {
		if !strings.Contains(got, w) {
			h.t.Errorf("without %q, the email says\n%s", w, got)
		}
	}
}

func (h *harness) credits(customer uuid.UUID) (out []*billingv1.InvoiceDetails) {
	for _, b := range h.bills(customer) {
		if b.GetInvoice().GetKind() == billingv1.InvoiceKind_INVOICE_KIND_CREDIT_NOTE {
			out = append(out, b)
		}
	}
	return out
}

// owes is what a customer owes now; below zero if the host owes them.
func (h *harness) owes(customer uuid.UUID) int64 {
	return h.number(`SELECT coalesce(sum(amount), 0) FROM ledger_entries WHERE customer_id = $1 AND account IN ('receivable', 'credit')`, customer)
}

func TestCustomerEnds(t *testing.T) {
	h := newHarness(t) // it is 4 January 2027
	hosting, monthly := h.product("hosting", "Small", "month", 1000, 0)
	extra, more := h.product("extra", "More room", "month", 200, 0)
	work, once := h.product("other", "An hour", "once", 5000, 0)
	h.automatic(14)
	place := h.give(h.anna, hosting, monthly, "")
	project := h.project("bakery", h.anna, place)
	room := h.give(h.anna, extra, more, project.String())
	hour := h.give(h.anna, work, once, "")
	h.run()
	h.now = ymd(2027, 1, 25).Add(10 * time.Hour)
	h.run() // the bill for February is there
	if n := h.owes(h.anna); n != 5000+4*600 {
		t.Fatalf("they owe %d", n)
	}
	anna := h.owner("Anna Example")

	e := h.wouldEnd(h.anna, place)
	if e.GetEndsOn().AsTime() != ymd(2027, 2, 3) || e.GetRule() != billingv1.EndingRule_ENDING_RULE_PERIOD || e.GetProjectName() != "bakery" || len(e.GetExtras()) != 1 || e.GetComesBack().GetUnits() != 1200 {
		t.Errorf("it would end so: %v", e)
	}
	_, err := h.s.PlanEnding(anna, &billingv1.PlanEndingRequest{CustomerId: h.anna.String(), SubscriptionId: hour})
	h.code("end what was paid once", err, connect.CodeFailedPrecondition, "paid once")
	_, err = h.s.PlanEnding(anna, &billingv1.PlanEndingRequest{CustomerId: h.anna.String(), SubscriptionId: uuid.NewString()})
	h.code("end what is not there", err, connect.CodeNotFound, "or it ended")

	if on := h.leaves(anna, h.anna, place); on != ymd(2027, 2, 3) {
		t.Errorf("it ends on %s", on)
	}
	h.lastLetter("Your contract ends on 3 February 2027: Small (bakery)", "ended by Anna Example on 25 January 2027, 11:00", "bakery is suspended", "More room", "billed €12.00 for the time after", "/panel/products")
	c := h.credits(h.anna)
	if len(c) != 1 {
		t.Fatalf("%d credit notes", len(c))
	}
	h.want("the credit note", c[0], "Small (bakery) 2027-02-04 to 2027-03-03 8.40 EUR", "More room (bakery) 2027-02-04 to 2027-03-03 1.68 EUR")
	if n := h.owes(h.anna); n != 5000+1200 {
		t.Errorf("then they owe %d", n)
	}
	_, err = h.s.PlanEnding(anna, &billingv1.PlanEndingRequest{CustomerId: h.anna.String(), SubscriptionId: place})
	h.code("end it twice", err, connect.CodeFailedPrecondition, "ends on 2027-02-03 already")
	_, err = h.s.TakeBackEnding(anna, &billingv1.TakeBackEndingRequest{CustomerId: h.anna.String(), SubscriptionId: room})
	h.code("keep the extra alone", err, connect.CodeFailedPrecondition, "ends with the hosting")
	list, err := h.s.ListEndings(h.ctx, &billingv1.ListEndingsRequest{})
	h.ok("list what ends", err)
	if l := list.GetEndings(); len(l) != 2 || !list.GetLeaveEarly() || l[0].GetSaidBy() != "Anna Example" || !l[0].GetByCustomer() {
		t.Errorf("the staff see %v", list)
	}

	// It was a mistake. February is billed again.
	h.run()
	if n := len(h.bills(h.anna)); n != 3 {
		t.Errorf("while it ends, there are %d papers", n)
	}
	_, err = h.s.TakeBackEnding(anna, &billingv1.TakeBackEndingRequest{CustomerId: h.anna.String(), SubscriptionId: place})
	h.ok("take it back", err)
	h.lastLetter("Your contract goes on: Small (bakery)", "3 February 2027 was taken back")
	h.run()
	if n := h.owes(h.anna); n != 5000+4*600 {
		t.Errorf("with February again, they owe %d", n)
	}
	_, err = h.s.TakeBackEnding(anna, &billingv1.TakeBackEndingRequest{CustomerId: h.anna.String(), SubscriptionId: place})
	h.code("take it back twice", err, connect.CodeFailedPrecondition, "does not end")

	// She cannot do that for ever: it fills the books.
	h.exec(`UPDATE subscriptions SET taken_back = 10 WHERE id = $1`, place)
	h.leaves(anna, h.anna, place)
	_, err = h.s.TakeBackEnding(anna, &billingv1.TakeBackEndingRequest{CustomerId: h.anna.String(), SubscriptionId: place})
	h.code("take it back for ever", err, connect.CodeResourceExhausted, "ask your host")
	h.now = ymd(2027, 2, 3).Add(22 * time.Hour) // in Berlin, it is 23:00
	h.run()
	if h.number(`SELECT count(*) FROM subscriptions WHERE ended_at IS NOT NULL`) != 0 {
		t.Error("it ended before the end of its last day")
	}
	h.now = h.now.Add(70 * time.Minute)
	h.run()
	if n := h.number(`SELECT count(*) FROM subscriptions WHERE ended_at IS NOT NULL`); n != 2 {
		t.Errorf("%d ended", n)
	}
	h.lastLetter("Your contract has ended: Small (bakery)", "ended on 3 February 2027", "bakery is suspended now")
	if h.number(`SELECT count(*) FROM hosting_accounts WHERE suspended_for = 'The contract for this project ended on 3 February 2027.' AND ended_with = $1 AND subscription_id IS NULL`, place) != 1 {
		t.Error("the project is not suspended, or does not say why")
	}
	h.now = ymd(2027, 6, 1)
	h.run()
	if n := h.owes(h.anna); n != 5000+1200 {
		t.Errorf("months later, they owe %d", n)
	}
	storetest.Happened(t, h.st, "customer.created subscription.started project.created subscription.started project.changed subscription.started bill.issued bill.issued subscription.ending subscription.ending credit_note.issued bill.settled subscription.goes_on subscription.goes_on bill.issued subscription.ending subscription.ending credit_note.issued bill.settled project.suspended subscription.ended subscription.ended")
}

// TestWhenSomethingEnds: a year's first one binds, and after that consumers have a month.
func TestWhenSomethingEnds(t *testing.T) {
	h := newHarness(t)
	h.automatic(14)
	bert := h.customer("Berts Bikes")
	h.buyer(bert, &salesv1.Buyer{Firm: true})
	year, yearly := h.product("hosting", "Year", "year", 12000, 0)
	three, long := h.product("hosting", "Long", "three_years", 36000, 0)
	begin := h.now
	annas, berts, longs := h.give(h.anna, year, yearly, ""), h.give(bert, year, yearly, ""), h.give(h.anna, three, long, "")
	h.run()
	period, notice := billingv1.EndingRule_ENDING_RULE_PERIOD, billingv1.EndingRule_ENDING_RULE_NOTICE
	for _, tc := range []struct {
		name string
		at   time.Time
		who  uuid.UUID
		sub  string
		on   time.Time
		rule billingv1.EndingRule
		back int64
	}{
		{"in the first year", ymd(2027, 6, 10), h.anna, annas, ymd(2028, 1, 3), period, 0},
		{"at the end of the first year", ymd(2027, 12, 31), h.anna, annas, ymd(2028, 1, 3), period, 12000},
		{"in the second year", ymd(2028, 3, 31), h.anna, annas, ymd(2028, 4, 30), notice, 12000 * 248 / 366},
		{"a firm in the second year", ymd(2028, 3, 31), bert, berts, ymd(2029, 1, 3), period, 0},
		{"in three years after one", ymd(2028, 3, 31), h.anna, longs, ymd(2029, 1, 3), notice, 36000 * 365 / 1096},
		{"in three years after two", ymd(2029, 3, 31), h.anna, longs, ymd(2029, 4, 30), notice, 36000 * 248 / 1096},
		{"near the end of a later year", ymd(2028, 12, 20), h.anna, annas, ymd(2029, 1, 3), period, 12000},
	} {
		h.now = tc.at.Add(10 * time.Hour)
		if h.now.After(begin) {
			h.run()
		}
		e := h.wouldEnd(tc.who, tc.sub)
		if e.GetEndsOn().AsTime() != tc.on || e.GetRule() != tc.rule {
			t.Errorf("%s: until %s by %s", tc.name, e.GetEndsOn().AsTime().Format(time.DateOnly), e.GetRule())
		}
		if d := e.GetComesBack().GetUnits() - tc.back; d < -1 || d > 1 {
			t.Errorf("%s: %d come back, want %d", tc.name, e.GetComesBack().GetUnits(), tc.back)
		}
	}
	_, err := h.s.SaveEndingRules(h.ctx, &billingv1.SaveEndingRulesRequest{})
	h.ok("have all stay to the end", err)
	h.now = ymd(2028, 3, 31)
	if e := h.wouldEnd(h.anna, annas); e.GetEndsOn().AsTime() != ymd(2029, 1, 3) {
		t.Errorf("by the host's rule, it ends on %s", e.GetEndsOn().AsTime())
	}
}

func TestStaffEnd(t *testing.T) {
	h := newHarness(t)
	h.automatic(14)
	hosting, monthly := h.product("hosting", "Small", "month", 3100, 0)
	end := func(sub string, on *time.Time, r *billingv1.EndSubscriptionRequest) error {
		r.CustomerId, r.SubscriptionId = h.anna.String(), sub
		if on != nil {
			r.EndsOn = timestamppb.New(*on)
		}
		_, err := h.s.EndSubscription(h.ctx, r)
		return err
	}
	// Now, with what is left.
	first := h.give(h.anna, hosting, monthly, "")
	h.project("first", h.anna, first)
	h.run()
	h.now = ymd(2027, 1, 13).Add(10 * time.Hour) // its tenth day
	h.ok("end it now", end(first, nil, &billingv1.EndSubscriptionRequest{}))
	h.want("the rest", h.credits(h.anna)[0], "Small (first) 2027-01-04 to 2027-02-03 17.65 EUR") // 21.00 with tax
	if n := h.owes(h.anna); n != 1000 {
		t.Errorf("for ten days, they owe %d", n)
	}
	h.lastLetter("has ended", "Your host ended Small (first) on 13 January 2027.", "billed €21.00 for the time after")
	h.code("end it twice", end(first, nil, &billingv1.EndSubscriptionRequest{}), connect.CodeNotFound, "or it ended")

	// Now, without anything back, and the project stays.
	second := h.give(h.anna, hosting, monthly, "")
	h.project("second", h.anna, second)
	h.run()
	h.ok("end it, and keep both", end(second, nil, &billingv1.EndSubscriptionRequest{KeepMoney: true, KeepProject: true}))
	if n := h.owes(h.anna); n != 1000+3100 {
		t.Errorf("they owe %d", n)
	}
	if h.number(`SELECT count(*) FROM hosting_accounts WHERE name = 'second' AND suspended_at IS NULL AND subscription_id IS NULL AND ended_with IS NULL`) != 1 {
		t.Error("the project did not stay as it was")
	}

	// On a day in a period that nobody billed yet: that one is shorter.
	third := h.give(h.anna, hosting, monthly, "")
	h.run()
	on := ymd(2027, 2, 22) // from 13 February, ten days of 28
	h.ok("end it on a day", end(third, &on, &billingv1.EndSubscriptionRequest{}))
	yesterday := ymd(2027, 1, 12)
	h.code("a day that is over", end(third, &yesterday, &billingv1.EndSubscriptionRequest{}), connect.CodeInvalidArgument, "from today on")
	before := h.owes(h.anna)
	h.now = ymd(2027, 2, 1)
	h.run()
	if n := h.owes(h.anna) - before; n != 3100*10/28 {
		t.Errorf("the last ten days cost %d", n)
	}
	if len(h.credits(h.anna)) != 1 {
		t.Error("something came back")
	}
	h.now = ymd(2027, 3, 1)
	h.run()
	if h.number(`SELECT count(*) FROM subscriptions WHERE ended_at IS NULL`) != 0 {
		t.Error("it did not end")
	}
}

// TestMoneyBackToWhoHasNothing: the staff hear that they owe money.
func TestMoneyBackToWhoHasNothing(t *testing.T) {
	h := newHarness(t)
	h.automatic(0)
	hosting, monthly := h.product("hosting", "Small", "month", 3100, 0)
	sub := h.give(h.anna, hosting, monthly, "")
	h.run()
	h.pay(h.anna, 3100, "")
	h.now = ymd(2027, 1, 13).Add(10 * time.Hour)
	_, err := h.s.EndSubscription(h.ctx, &billingv1.EndSubscriptionRequest{CustomerId: h.anna.String(), SubscriptionId: sub})
	h.ok("end it", err)
	if len(h.told) != 1 || h.told[0] != "Innkeeper: send 21.00 EUR back to Annas Bakery" {
		t.Errorf("the staff hear %q", h.told)
	}
	list, err := h.s.ListEndings(h.ctx, &billingv1.ListEndingsRequest{})
	h.ok("list what is owed", err)
	if m := list.GetMoneyBack(); len(m) != 1 || m[0].GetAmount().GetUnits() != 2100 {
		t.Errorf("the page has %v", m)
	}
}

// TestGermanLetters: a customer who reads German gets them so.
func TestGermanLetters(t *testing.T) {
	h := newHarness(t)
	h.automatic(0)
	h.buyer(h.anna, &salesv1.Buyer{Language: "de"})
	hosting, monthly := h.product("hosting", "Small", "month", 1234560, 0)
	sub := h.give(h.anna, hosting, monthly, "")
	h.project("bakery", h.anna, sub)
	h.run()
	h.leaves(h.owner("Anna Example"), h.anna, sub)
	h.lastLetter("Ihr Vertrag endet am 3. Februar 2027: Small (bakery)", "Gekündigt hat Anna Example am 4. Januar 2027, 11:00 Uhr.", "das Projekt bakery gesperrt", "Ada Hosting GmbH")
	h.now = ymd(2027, 1, 13)
	_, err := h.s.EndSubscription(h.ctx, &billingv1.EndSubscriptionRequest{CustomerId: h.anna.String(), SubscriptionId: sub})
	h.ok("end it now", err)
	h.lastLetter("Ihr Vertrag ist beendet", "Ihr Anbieter hat Small (bakery) zum 13. Januar 2027 beendet.", "wurden Ihnen 8.363,14 € berechnet")
}

// TestEndAtRandom makes up contracts and ends each on some day. What was paid for is what
// they had, to the cent for each bill, and nothing comes back twice.
func TestEndAtRandom(t *testing.T) {
	h := newHarness(t)
	r := rand.New(rand.NewPCG(11, 16)) //nolint:gosec // a test
	h.automatic(uint32(r.IntN(30)))
	names := []string{"month", "quarter", "half_year", "year"}
	products := map[string][2]uuid.UUID{}
	prices := map[string]int64{}
	for _, p := range names {
		prices[p] = 99 + r.Int64N(30000)
		a, b := h.product("other", "Thing "+p, p, prices[p], 0)
		products[p] = [2]uuid.UUID{a, b}
	}
	var customers []uuid.UUID
	for i := range 8 {
		customers = append(customers, h.customer("Customer "+string(rune('A'+i))))
	}
	type having struct {
		sub string
		who uuid.UUID
	}
	var living []having
	for range 60 {
		h.now = h.now.AddDate(0, 0, r.IntN(12))
		h.run()
		c := customers[r.IntN(len(customers))]
		p := names[r.IntN(len(names))]
		living = append(living, having{h.give(c, products[p][0], products[p][1], ""), c})
		living = slices.DeleteFunc(living, func(x having) bool {
			sub, who := x.sub, x.who
			switch r.IntN(12) {
			case 0:
				_, err := h.s.PlanEnding(h.ctx, &billingv1.PlanEndingRequest{CustomerId: who.String(), SubscriptionId: sub})
				switch connect.CodeOf(err) {
				case connect.CodeFailedPrecondition: // it ends already
				case connect.CodeNotFound:
					return true // it has ended
				default:
					h.ok("plan", err)
				}
			case 1:
				_, _ = h.s.TakeBackEnding(h.ctx, &billingv1.TakeBackEndingRequest{CustomerId: who.String(), SubscriptionId: sub})
			case 2:
				_, err := h.s.EndSubscription(h.ctx, &billingv1.EndSubscriptionRequest{CustomerId: who.String(), SubscriptionId: sub})
				if connect.CodeOf(err) != connect.CodeNotFound {
					h.ok("end", err)
				}
				return true
			}
			return false
		})
	}
	h.now = h.now.AddDate(2, 0, 0)
	h.run()
	if n := h.number(`SELECT count(*) FROM (SELECT currency FROM ledger_entries GROUP BY currency HAVING sum(amount) <> 0) x`); n != 0 {
		t.Error("the ledger is not even")
	}
	if n := h.number(`SELECT count(*) FROM invoices i WHERE kind = 'invoice' AND gross < (SELECT coalesce(sum(c.gross), 0) FROM invoices c WHERE c.corrects_id = i.id)`); n != 0 {
		t.Errorf("of %d bills, more came back than there was", n)
	}
	// Of what ended, no bill has days left after the last one that did not come back: what a
	// line keeps is its share of the days, with a cent of rounding.
	rows, err := h.st.Pool().Query(t.Context(), `
		SELECT l.net, coalesce((SELECT sum(b.net) FROM invoice_lines b JOIN invoices c ON c.id = b.invoice_id WHERE c.corrects_id = l.invoice_id AND b.credits_line = l.position), 0)::bigint,
			l.period_from, l.period_to, least(s.ends_on, (s.ended_at AT TIME ZONE 'Europe/Berlin')::date)
		FROM invoice_lines l JOIN invoices i ON i.id = l.invoice_id AND i.kind = 'invoice' JOIN subscriptions s ON s.id = l.subscription_id WHERE s.ended_at IS NOT NULL AND l.period_to IS NOT NULL`)
	h.ok("read all lines", err)
	n := 0
	for rows.Next() {
		var net, gone int64
		var from, to, last time.Time
		h.ok("read a line", rows.Scan(&net, &gone, &from, &to, &last))
		total, had := int64(to.Sub(from)/(24*time.Hour))+1, int64(last.Sub(from)/(24*time.Hour))+1
		keeps := net * max(0, min(had, total)) / total
		if d := net - gone - keeps; d < -2 || d > 2 {
			t.Errorf("of %d for %s to %s, %d came back, though it ended on %s", net, from.Format(time.DateOnly), to.Format(time.DateOnly), gone, last.Format(time.DateOnly))
		}
		n++
	}
	h.ok("read all lines", rows.Err())
	t.Logf("%d lines of what ended, %d credit notes", n, h.number(`SELECT count(*) FROM invoices WHERE kind = 'credit_note'`))
}
