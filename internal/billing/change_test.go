// SPDX-License-Identifier: AGPL-3.0-only

package billing

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yacineoualid/innkeeper/internal/store/storetest"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"

	billingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/billing/v1"
	planv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/plan/v1"
	salesv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/sales/v1"
)

func (h *harness) changes(ctx context.Context, customer uuid.UUID, sub string, price uuid.UUID, atOnce bool) (*billingv1.ChangeSubscriptionResponse, error) {
	return h.s.ChangeSubscription(ctx, &billingv1.ChangeSubscriptionRequest{CustomerId: customer.String(), SubscriptionId: sub, PriceId: price.String(), AtOnce: atOnce})
}

func (h *harness) choices(ctx context.Context, customer uuid.UUID, sub string) map[string]*billingv1.Choice {
	h.t.Helper()
	res, err := h.s.ListChoices(ctx, &billingv1.ListChoicesRequest{CustomerId: customer.String(), SubscriptionId: sub})
	h.ok("list the choices", err)
	out := map[string]*billingv1.Choice{}
	for _, c := range res.GetChoices() {
		out[c.GetProductName()+" "+strings.ToLower(strings.TrimPrefix(c.GetPrice().GetPeriod().String(), "PERIOD_"))] = c
	}
	return out
}

// newest is the bill with the highest number: several may come at the same moment.
func (h *harness) newest(customer uuid.UUID) (out *billingv1.InvoiceDetails) {
	h.t.Helper()
	for _, b := range h.bills(customer) {
		if i := b.GetInvoice(); i.GetKind() == billingv1.InvoiceKind_INVOICE_KIND_INVOICE && (out == nil || i.GetNumber() > out.GetInvoice().GetNumber()) {
			out = b
		}
	}
	return out
}

// price adds one to a product.
func (h *harness) price(product uuid.UUID, period string, units int64) uuid.UUID {
	h.t.Helper()
	return h.one(`INSERT INTO product_prices (product_id, currency, period, amount, setup, tax_included, created_at) VALUES ($1, 'EUR', $2, $3, 0, true, now()) RETURNING id`, product, period, units)
}

// living is what a customer has now: products, in the order in which they began.
func (h *harness) living(customer uuid.UUID) (out []string, ids []string) {
	h.t.Helper()
	res, err := h.sales.ListSubscriptions(h.ctx, &salesv1.ListSubscriptionsRequest{CustomerId: customer.String()})
	h.ok("list what they have", err)
	for _, s := range res.GetSubscriptions() {
		if s.GetEndedAt() == nil {
			out, ids = append([]string{s.GetProductName()}, out...), append([]string{s.GetId()}, ids...)
		}
	}
	return out, ids
}

func TestBiggerPlanAtOnce(t *testing.T) {
	h := newHarness(t) // it is 4 January 2027
	h.automatic(14)
	small, smallMonth := h.product("hosting", "Small", "month", 1000, 0)
	large, largeMonth := h.product("hosting", "Large", "month", 3000, 500)
	h.price(large, "year", 30000)
	h.exec(`UPDATE plan_limits SET most = 5 WHERE kind = 'sites' AND plan_id = (SELECT id FROM plans WHERE name = 'Large')`)
	first := h.give(h.anna, small, smallMonth, "")
	project := h.project("bakery", h.anna, first)
	extra, extraMonth := h.product("extra", "More room", "month", 310, 0)
	h.give(h.anna, extra, extraMonth, project.String())
	h.run()
	h.pay(h.anna, 1310, "")
	h.now = ymd(2027, 1, 24).Add(10 * time.Hour) // eleven days of 31 are left, with this one

	anna := h.owner("Anna Example")
	c := h.choices(anna, h.anna, first)
	m := c["Large month"]
	if m == nil || !m.GetAtOnce() || m.GetFrom().AsTime() != ymd(2027, 1, 24) || m.GetPays().GetUnits() != 3000 || m.GetBill().GetUnits() != 1065 || m.GetComesBack().GetUnits() != 355 || len(m.GetTooMuch()) != 0 {
		t.Errorf("the bigger one is %v", m)
	}
	if i := slices.IndexFunc(m.GetLimits(), func(l *planv1.Limit) bool { return l.GetKind() == planv1.LimitKind_LIMIT_KIND_SITES }); i < 0 || m.GetLimits()[i].GetMost() != 5 {
		t.Errorf("with it, there may be %v", m.GetLimits())
	}
	if y := c["Large year"]; !y.GetAtOnce() || y.GetBill().GetUnits() != 30000 {
		t.Errorf("for a year it is %v", y)
	}
	if len(c) != 2 {
		t.Errorf("the choices are %v", c)
	}
	res, err := h.changes(anna, h.anna, first, largeMonth, false)
	h.ok("take the bigger one", err)
	if res.GetInvoiceNumber() != "INV-2027-0002" || res.GetFrom().AsTime() != ymd(2027, 1, 24) {
		t.Errorf("the answer is %v", res)
	}
	// No fee at the beginning, and until the day on which the old one would have renewed.
	h.want("the new bill", h.newest(h.anna), "Large (bakery) 2027-01-24 to 2027-02-03 10.65 EUR")
	credit := h.credits(h.anna)
	h.want("the credit note", credit[0], "Small (bakery) 2027-01-04 to 2027-02-03 2.98 EUR")
	if n := h.owes(h.anna); n != 1065-355 {
		t.Errorf("they owe %d", n)
	}
	h.lastLetter("Your contract has changed: Large", "Since 24 January 2027 you have Large, in the place of Small (bakery).", "The bill for the new one is INV-2027-0002.", "credit note")
	names, ids := h.living(h.anna)
	if strings.Join(names, ", ") != "More room, Large" {
		t.Errorf("they have %v", names)
	}
	if h.number(`SELECT count(*) FROM hosting_accounts a JOIN plans p ON p.id = a.plan_id WHERE a.id = $1 AND p.name = 'Large' AND a.subscription_id = $2 AND a.suspended_at IS NULL`, project, ids[1]) != 1 {
		t.Error("the project does not have the plan")
	}
	// Both renew on the same day as before, on one bill.
	h.run()
	h.want("the next one", h.newest(h.anna), "Large (bakery) 2027-02-04 to 2027-03-03 30.00 EUR", "More room (bakery) 2027-02-04 to 2027-03-03 3.10 EUR")

	// What it may not become.
	for _, tc := range []struct {
		name  string
		price uuid.UUID
		once  bool
		want  string
		code  connect.Code
	}{
		{"the same", largeMonth, false, "at this price already", connect.CodeFailedPrecondition},
		{"an extra", extraMonth, false, "cannot be chosen", connect.CodeFailedPrecondition},
		{"nothing", uuid.New(), false, "cannot be chosen", connect.CodeFailedPrecondition},
		{"at once, by a customer", smallMonth, true, "only the staff", connect.CodeInvalidArgument},
	} {
		_, err := h.changes(anna, h.anna, ids[1], tc.price, tc.once)
		h.code(tc.name, err, tc.code, tc.want)
	}
	h.exec(`UPDATE products SET shelf = 'on_request' WHERE id = $1`, small)
	_, err = h.changes(anna, h.anna, ids[1], smallMonth, false)
	h.code("what is not on sale", err, connect.CodeFailedPrecondition, "cannot be chosen")
	if len(h.choices(h.ctx, h.anna, ids[1])) != 2 {
		t.Error("the staff cannot choose what is on request")
	}
}

// TestBiggerPlanWithNextPeriodBilled: the new one is billed for the same days as the old one
// was, on one bill.
func TestBiggerPlanWithNextPeriodBilled(t *testing.T) {
	h := newHarness(t)
	h.automatic(14)
	small, smallMonth := h.product("hosting", "Small", "month", 1000, 0)
	_, largeMonth := h.product("hosting", "Large", "month", 3000, 0)
	first := h.give(h.anna, small, smallMonth, "")
	h.run()
	h.now = ymd(2027, 1, 25).Add(10 * time.Hour)
	h.run()
	c := h.choices(h.ctx, h.anna, first)["Large month"]
	if c.GetBill().GetUnits() != 968+3000 || c.GetComesBack().GetUnits() != 322+1000 {
		t.Errorf("the choice is %v", c)
	}
	_, err := h.changes(h.ctx, h.anna, first, largeMonth, false)
	h.ok("take the bigger one", err)
	h.want("the bill", h.newest(h.anna), "Large 2027-01-25 to 2027-02-03 9.68 EUR", "Large 2027-02-04 to 2027-03-03 30.00 EUR")
	h.run()
	if n := h.owes(h.anna); n != 678+968+3000 {
		t.Errorf("they owe %d", n)
	}
	h.now = ymd(2027, 2, 18).Add(10 * time.Hour)
	h.run()
	h.want("the next one", h.newest(h.anna), "Large 2027-03-04 to 2027-04-03 30.00 EUR")
}

func TestSmallerPlanLater(t *testing.T) {
	h := newHarness(t)
	h.automatic(14)
	_, smallMonth := h.product("hosting", "Small", "month", 1000, 0)
	large, largeMonth := h.product("hosting", "Large", "month", 3000, 0)
	h.exec(`UPDATE plan_limits SET most = 5 WHERE kind = 'sites' AND plan_id = (SELECT id FROM plans WHERE name = 'Large')`)
	first := h.give(h.anna, large, largeMonth, "")
	project := h.project("bakery", h.anna, first)
	h.run()
	h.now = ymd(2027, 1, 25).Add(10 * time.Hour)
	h.run() // February is billed already
	anna := h.owner("Anna Example")
	h.exec(`INSERT INTO sites (account_id, name, kind, created_at, updated_at) VALUES ($1, 'one', 'static', now(), now()), ($1, 'two', 'static', now(), now())`, project)
	c := h.choices(anna, h.anna, first)["Small month"]
	if c.GetAtOnce() || c.GetFrom().AsTime() != ymd(2027, 2, 4) || c.GetBill() != nil || strings.Join(c.GetTooMuch(), ";") != "2 sites, and the plan has 1" {
		t.Errorf("the smaller one is %v", c)
	}
	_, err := h.changes(anna, h.anna, first, smallMonth, false)
	h.code("what does not fit", err, connect.CodeFailedPrecondition, "bakery has more than Small allows: 2 sites, and the plan has 1. Make room first")
	h.exec(`UPDATE sites SET removed_at = now() WHERE name = 'two'`)
	res, err := h.changes(anna, h.anna, first, smallMonth, false)
	h.ok("take the smaller one", err)
	if res.GetInvoiceNumber() != "" || res.GetFrom().AsTime() != ymd(2027, 2, 4) {
		t.Errorf("the answer is %v", res)
	}
	h.lastLetter("Your contract changes on 4 February 2027: Small", "From 4 February 2027 on you have Small, in the place of Large (bakery).", "take it back until then")
	if n := h.owes(h.anna); n != 3000 {
		t.Errorf("with February taken back, they owe %d", n)
	}
	list, err := h.s.ListEndings(h.ctx, &billingv1.ListEndingsRequest{})
	h.ok("list what ends", err)
	if e := list.GetEndings(); len(e) != 1 || e[0].GetBecomes() != "Small" {
		t.Errorf("the staff see %v", e)
	}
	_, err = h.changes(anna, h.anna, first, smallMonth, false)
	h.code("change it twice", err, connect.CodeFailedPrecondition, "let it go on first")

	// She changes her mind, and then once more.
	_, err = h.s.TakeBackEnding(anna, &billingv1.TakeBackEndingRequest{CustomerId: h.anna.String(), SubscriptionId: first})
	h.ok("take it back", err)
	h.run()
	if n := h.owes(h.anna); n != 6000 {
		t.Errorf("with February again, they owe %d", n)
	}
	_, err = h.changes(anna, h.anna, first, smallMonth, false)
	h.ok("take the smaller one", err)

	// The server was off for two days.
	h.now = ymd(2027, 2, 6).Add(10 * time.Hour)
	h.run()
	names, _ := h.living(h.anna)
	if strings.Join(names, ", ") != "Small" {
		t.Errorf("they have %v", names)
	}
	h.want("the first of the new one", h.newest(h.anna), "Small (bakery) 2027-02-04 to 2027-03-03 10.00 EUR")
	if n := h.owes(h.anna); n != 3000+1000 {
		t.Errorf("they owe %d", n)
	}
	h.lastLetter("Your contract has changed: Small")
	if h.number(`SELECT count(*) FROM hosting_accounts a JOIN plans p ON p.id = a.plan_id WHERE a.id = $1 AND p.name = 'Small' AND a.suspended_at IS NULL`, project) != 1 {
		t.Error("the project does not have the plan, or was suspended")
	}
	if h.number(`SELECT count(*) FROM audit_events WHERE action = 'billing.changed' AND actor_user_id IS NULL`) != 1 {
		t.Error("the audit log does not say that Innkeeper did it")
	}
}

func TestAnotherPeriod(t *testing.T) {
	h := newHarness(t)
	h.automatic(0)
	small, month := h.product("hosting", "Small", "month", 1000, 0)
	year := h.price(small, "year", 9600)
	_, largeMonth := h.product("hosting", "Large", "month", 3000, 0)
	first := h.give(h.anna, small, month, "")
	h.run()
	h.now = ymd(2027, 1, 20).Add(10 * time.Hour)
	c := h.choices(h.ctx, h.anna, first)["Small year"]
	if c.GetAtOnce() || c.GetFrom().AsTime() != ymd(2027, 2, 4) {
		t.Errorf("a year is %v", c)
	}
	_, err := h.changes(h.ctx, h.anna, first, year, false)
	h.ok("take a year", err)
	h.now = ymd(2027, 2, 4).Add(10 * time.Hour)
	h.run()
	h.want("the year", h.newest(h.anna), "Small 2027-02-04 to 2028-02-03 96.00 EUR")

	// The contract began in January 2027. So in the second year, a month's notice is enough,
	// although this year is the first of its kind.
	h.now = ymd(2028, 1, 10).Add(10 * time.Hour)
	_, ids := h.living(h.anna)
	if e := h.wouldEnd(h.anna, ids[0]); e.GetEndsOn().AsTime() != ymd(2028, 2, 3) {
		t.Errorf("it would end on %s", e.GetEndsOn().AsTime())
	}
	h.now = ymd(2028, 3, 10).Add(10 * time.Hour)
	h.run()
	if e := h.wouldEnd(h.anna, ids[0]); e.GetEndsOn().AsTime() != ymd(2028, 4, 10) || e.GetRule() != billingv1.EndingRule_ENDING_RULE_NOTICE {
		t.Errorf("then it would end on %s", e.GetEndsOn().AsTime())
	}

	// By the month, 30 euros are more than 8. The period begins anew, and the rest of the
	// year comes back.
	res, err := h.changes(h.ctx, h.anna, ids[0], largeMonth, false)
	h.ok("take the bigger one", err)
	h.want("the bigger one", h.newest(h.anna), "Large 2028-03-10 to 2028-04-09 30.00 EUR")
	if res.GetInvoiceNumber() == "" || len(h.credits(h.anna)) != 1 {
		t.Errorf("the answer is %v", res)
	}

	// The staff have something smaller begin at once.
	_, ids = h.living(h.anna)
	h.now = h.now.AddDate(0, 0, 5)
	_, err = h.changes(h.ctx, h.anna, ids[0], month, true)
	h.ok("take the smaller one at once", err)
	h.want("the smaller one", h.newest(h.anna), "Small 2028-03-15 to 2028-04-09 8.39 EUR") // 26 of 31 days
	storetest.Happened(t, h.st, "customer.created subscription.started bill.issued subscription.changed bill.issued bill.issued credit_note.issued subscription.changed bill.issued credit_note.issued subscription.changed bill.issued")
}

// TestChangeWithoutBills: where nobody said until when something is paid, only the plan
// changes.
func TestChangeWithoutBills(t *testing.T) {
	h := newHarness(t)
	small, smallMonth := h.product("hosting", "Small", "month", 1000, 0)
	_, largeMonth := h.product("hosting", "Large", "month", 3000, 0)
	first := h.give(h.anna, small, smallMonth, "")
	res, err := h.changes(h.ctx, h.anna, first, largeMonth, false)
	h.ok("take the bigger one", err)
	if res.GetInvoiceNumber() != "" || len(h.bills(h.anna)) != 0 || h.number(`SELECT count(*) FROM subscriptions WHERE ended_at IS NULL AND billed_to IS NULL AND NOT fresh`) != 1 {
		t.Errorf("the answer is %v", res)
	}

	// Without billing details, there is no bill, and so no change.
	h.automatic(0)
	bert := h.one(`INSERT INTO organizations (name, kind) VALUES ('Berts Bikes', 'customer') RETURNING id`)
	his := h.give(bert, small, smallMonth, "")
	h.exec(`UPDATE subscriptions SET billed_to = '2027-02-03', anchor = 4, fresh = false WHERE id = $1`, his)
	_, err = h.changes(h.ctx, bert, his, largeMonth, false)
	h.code("without billing details", err, connect.CodeFailedPrecondition, "billing details")
	names, _ := h.living(bert)
	if strings.Join(names, ", ") != "Small" {
		t.Errorf("he has %v", names)
	}
}
