// SPDX-License-Identifier: AGPL-3.0-only

package billing

import (
	"math/rand/v2"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	billingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/billing/v1"
	salesv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/sales/v1"
)

// product makes one with a price in euros, with 19% in it.
func (h *harness) product(kind, name, period string, price, setup int64) (product, at uuid.UUID) {
	h.t.Helper()
	plan := "NULL"
	if kind == "hosting" {
		h.exec(`WITH p AS (INSERT INTO plans (name, created_at, updated_at) VALUES ($1, now(), now()) RETURNING id)
			INSERT INTO plan_limits (plan_id, kind, most) SELECT p.id, l.kind, l.most FROM p, (VALUES ('cpu', 100), ('memory', 1073741824), ('processes', 100), ('disk_space', 10737418240), ('sites', 1), ('ssh', 0)) l (kind, most)`, name)
		plan = `(SELECT id FROM plans WHERE name = '` + name + `')`
	}
	product = h.one(`INSERT INTO products (seller_id, kind, name, shelf, plan_id, created_at, updated_at) VALUES ((SELECT seller_id FROM brands WHERE host IS NULL), $1, $2, 'on_sale', `+plan+`, now(), now()) RETURNING id`, kind, name)
	at = h.one(`INSERT INTO product_prices (product_id, currency, period, amount, setup, tax_included, created_at) VALUES ($1, 'EUR', $2, $3, $4, true, now()) RETURNING id`, product, period, price, setup)
	return product, at
}

func (h *harness) automatic(lead uint32) {
	h.t.Helper()
	_, err := h.s.SetAutomaticBilling(h.ctx, &billingv1.SetAutomaticBillingRequest{Automatic: true, LeadDays: lead})
	h.ok("turn it on", err)
}

func (h *harness) give(customer, product, price uuid.UUID, project string) string {
	h.t.Helper()
	res, err := h.sales.StartSubscription(h.ctx, &salesv1.StartSubscriptionRequest{CustomerId: customer.String(), ProductId: product.String(), PriceId: price.String(), ProjectId: project})
	h.ok("give a product", err)
	return res.GetSubscription().GetId()
}

// project makes the one of a place.
func (h *harness) project(name string, customer uuid.UUID, place string) uuid.UUID {
	h.t.Helper()
	return h.one(`INSERT INTO hosting_accounts (name, node_id, cpu_percent, memory_bytes, processes, created_at, updated_at, customer_id, subscription_id, plan_id)
		SELECT $1, (SELECT id FROM nodes), 100, 1073741824, 100, now(), now(), $2, s.id, p.plan_id FROM subscriptions s JOIN products p ON p.id = s.product_id WHERE s.id = $3 RETURNING id`, name, customer, place)
}

func (h *harness) run() {
	h.t.Helper()
	h.ok("bill what is due", h.s.each(h.ctx, h.s.renewAll))
}

// bills are a customer's, the oldest first, with their lines.
func (h *harness) bills(customer uuid.UUID) []*billingv1.InvoiceDetails {
	h.t.Helper()
	res, err := h.s.ListInvoices(h.ctx, &billingv1.ListInvoicesRequest{CustomerId: customer.String()})
	h.ok("list bills", err)
	var out []*billingv1.InvoiceDetails
	for i := len(res.GetInvoices()) - 1; i >= 0; i-- {
		out = append(out, h.read(customer, res.GetInvoices()[i].GetId()))
	}
	return out
}

func says(l *billingv1.InvoiceLine) string {
	out := l.GetDescription()
	if l.GetFrom() != nil {
		out += " " + l.GetFrom().AsTime().Format(time.DateOnly) + " to " + l.GetTo().AsTime().Format(time.DateOnly)
	}
	return out + " " + amount(l.GetPrice().GetUnits(), l.GetPrice().GetCurrency()).String()
}

func (h *harness) want(what string, d *billingv1.InvoiceDetails, lines ...string) {
	h.t.Helper()
	var got []string
	for _, l := range d.GetLines() {
		got = append(got, says(l))
	}
	if strings.Join(got, "\n") != strings.Join(lines, "\n") {
		h.t.Errorf("%s: it has\n%s\nwant\n%s", what, strings.Join(got, "\n"), strings.Join(lines, "\n"))
	}
}

func TestRenews(t *testing.T) {
	h := newHarness(t) // it is 4 January 2027
	hosting, monthly := h.product("hosting", "Small", "month", 1000, 500)
	h.automatic(14)
	sub := h.give(h.anna, hosting, monthly, "")
	h.run()
	all := h.bills(h.anna)
	if len(all) != 1 {
		t.Fatalf("%d bills came", len(all))
	}
	h.want("the first", all[0], "Small, fee at the beginning 5.00 EUR", "Small 2027-01-04 to 2027-02-03 10.00 EUR")
	if due := all[0].GetInvoice().GetDueOn().AsTime(); due != ymd(2027, 1, 18) {
		t.Errorf("it is due on %s", due)
	}
	h.run()
	h.now = ymd(2027, 1, 20).Add(10 * time.Hour) // 15 days before the next one
	h.run()
	if n := len(h.bills(h.anna)); n != 1 {
		t.Errorf("before its time, there are %d", n)
	}
	h.now = h.now.AddDate(0, 0, 1)
	var wg sync.WaitGroup
	for range 4 { // whoever presses the button while the clock runs
		wg.Go(func() {
			if _, err := h.s.BillNow(h.ctx, &billingv1.BillNowRequest{CustomerId: h.anna.String()}); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	all = h.bills(h.anna)
	if len(all) != 2 {
		t.Fatalf("then there are %d", len(all))
	}
	h.want("the second", all[1], "Small 2027-02-04 to 2027-03-03 10.00 EUR")
	if due := all[1].GetInvoice().GetDueOn().AsTime(); due != ymd(2027, 2, 4) {
		t.Errorf("the second is due on %s", due)
	}
	if n := h.number(`SELECT count(*) FROM audit_events WHERE action = 'billing.invoice_issued' AND actor_user_id IS NULL AND details->>'by' = 'itself'`); n != 2 {
		t.Errorf("the audit log has %d that came by themselves", n)
	}

	// The server was off for months: one bill has all of them.
	h.now = ymd(2027, 5, 10).Add(10 * time.Hour)
	h.run()
	all = h.bills(h.anna)
	h.want("after a long time", all[2], "Small 2027-03-04 to 2027-04-03 10.00 EUR", "Small 2027-04-04 to 2027-05-03 10.00 EUR", "Small 2027-05-04 to 2027-06-03 10.00 EUR")

	// What ended is not billed any more.
	_, err := h.s.EndSubscription(h.ctx, &billingv1.EndSubscriptionRequest{CustomerId: h.anna.String(), SubscriptionId: sub, KeepMoney: true})
	h.ok("end it", err)
	h.now = ymd(2027, 8, 1)
	h.run()
	if n := len(h.bills(h.anna)); n != 3 {
		t.Errorf("after the end, there are %d", n)
	}
}

// TestExtrasRenewWithTheirProject: what comes later is billed until the project's hosting
// renews, by days.
func TestExtrasRenewWithTheirProject(t *testing.T) {
	h := newHarness(t)
	hosting, yearly := h.product("hosting", "Small", "year", 12000, 0)
	extra, monthly := h.product("extra", "More room", "month", 310, 0)
	work, once := h.product("other", "An hour", "once", 5000, 0)
	free, zero := h.product("other", "A present", "month", 0, 0)
	h.automatic(0)
	place := h.give(h.anna, hosting, yearly, "")
	project := h.project("bakery", h.anna, place)
	h.run()
	h.now = ymd(2027, 3, 20).Add(10 * time.Hour)
	h.give(h.anna, extra, monthly, project.String())
	h.give(h.anna, work, once, "")
	h.give(h.anna, free, zero, "")
	h.run()
	all := h.bills(h.anna)
	// From 20 March to 3 April are 15 of 31 days.
	h.want("all that is new", all[1], "More room (bakery) 2027-03-20 to 2027-04-03 1.50 EUR", "An hour 50.00 EUR")
	h.now = ymd(2027, 4, 4).Add(time.Hour)
	h.run()
	all = h.bills(h.anna)
	h.want("on the day of the hosting", all[2], "More room (bakery) 2027-04-04 to 2027-05-03 3.10 EUR")
	h.now = ymd(2028, 1, 4).Add(time.Hour)
	h.run()
	all = h.bills(h.anna)
	last := all[len(all)-1]
	if l := last.GetLines(); says(l[0]) != "Small (bakery) 2028-01-04 to 2029-01-03 120.00 EUR" || says(l[len(l)-1]) != "More room (bakery) 2028-01-04 to 2028-02-03 3.10 EUR" {
		t.Errorf("a year later, both are on one bill: %v", l)
	}
}

func TestWhatCannotBeBilled(t *testing.T) {
	h := newHarness(t)
	h.relay = true
	hosting, monthly := h.product("hosting", "Small", "month", 1000, 0)
	h.automatic(14)
	bert := h.one(`INSERT INTO organizations (name, kind) VALUES ('Berts Bikes', 'customer') RETURNING id`)
	h.give(bert, hosting, monthly, "")
	h.give(h.anna, hosting, monthly, "")
	h.run()
	h.run()
	if len(h.bills(bert)) != 0 || len(h.bills(h.anna)) != 1 {
		t.Error("one who cannot be billed keeps the others from it, or is billed")
	}
	if len(h.told) != 1 || !strings.Contains(h.told[0], "could not be billed") {
		t.Errorf("the staff hear %v", h.told)
	}
	res, err := h.s.ReadRenewals(h.ctx, &billingv1.ReadRenewalsRequest{})
	h.ok("read what comes", err)
	if p := res.GetProblems(); len(p) != 1 || p[0].GetCustomerName() != "Berts Bikes" || !strings.Contains(p[0].GetProblem(), "billing details") {
		t.Errorf("the problems are %v", p)
	}
	_, err = h.s.BillNow(h.ctx, &billingv1.BillNowRequest{CustomerId: bert.String()})
	h.code("bill him all the same", err, connect.CodeFailedPrecondition, "billing details")
	h.buyer(bert, &salesv1.Buyer{})
	now, err := h.s.BillNow(h.ctx, &billingv1.BillNowRequest{CustomerId: bert.String()})
	h.ok("then", err)
	if now.GetInvoiceNumber() == "" || h.number(`SELECT count(*) FROM billing_problems`) != 0 {
		t.Errorf("it is %v", now)
	}
	// It is one without a gap.
	h.want("his first", h.bills(bert)[0], "Small 2027-01-04 to 2027-02-03 10.00 EUR")
}

func TestBilledTo(t *testing.T) {
	h := newHarness(t)
	hosting, monthly := h.product("hosting", "Small", "month", 1000, 500)
	h.now = ymd(2026, 11, 20).Add(10 * time.Hour)
	sub := h.give(h.anna, hosting, monthly, "")
	h.exec(`UPDATE subscriptions SET started_at = $1`, h.now)
	h.now = ymd(2027, 1, 4).Add(10 * time.Hour)
	h.run() // it is off
	h.automatic(14)
	h.run()
	if len(h.bills(h.anna)) != 0 {
		t.Error("what nobody said the time of was billed")
	}
	read := func() *billingv1.ReadRenewalsResponse {
		res, err := h.s.ReadRenewals(h.ctx, &billingv1.ReadRenewalsRequest{CustomerId: h.anna.String()})
		h.ok("read what comes", err)
		return res
	}
	if u := read().GetUndated(); len(u) != 1 || u[0].GetGuess().AsTime() != ymd(2027, 1, 19) || u[0].GetDescription() != "Small" {
		t.Errorf("without a day are %v", u)
	}
	set := func(on time.Time) error {
		_, err := h.s.SetBilledTo(h.ctx, &billingv1.SetBilledToRequest{SubscriptionId: sub, BilledTo: timestamppb.New(on)})
		return err
	}
	h.ok("say it", set(ymd(2027, 1, 25)))
	if c := read(); len(c.GetUndated()) != 0 || len(c.GetComing()) != 1 || c.GetComing()[0].GetBillOn().AsTime() != ymd(2027, 1, 12) || c.GetComing()[0].GetGross().GetUnits() != 1000 {
		t.Errorf("what comes is %v", c)
	}
	if read().GetComing()[0].GetDue() {
		t.Error("it is due before its day")
	}
	h.now = ymd(2027, 1, 11).Add(23*time.Hour + 30*time.Minute) // in Berlin, it is the 12th
	if !read().GetComing()[0].GetDue() {
		t.Error("it is not due on its day")
	}
	h.run()
	h.want("the first that comes by itself", h.bills(h.anna)[0], "Small 2027-01-26 to 2027-02-25 10.00 EUR")
	h.code("bill it twice", set(ymd(2027, 1, 25)), connect.CodeFailedPrecondition, "INV-2027-0001 is for a time until 2027-02-25")
	for _, bad := range []time.Time{ymd(2025, 1, 1), ymd(2040, 1, 1)} {
		h.code("a day that is none", set(bad), connect.CodeInvalidArgument, "the last day that is paid")
	}
	// Taken back, it can be billed again.
	_, err := h.s.CreditInvoice(h.ctx, &billingv1.CreditInvoiceRequest{CustomerId: h.anna.String(), InvoiceId: h.bills(h.anna)[0].GetInvoice().GetId(), Reason: "Another day"})
	h.ok("take it back", err)
	h.ok("say it anew", set(ymd(2027, 1, 31)))

	// A bill by hand counts, too.
	l := line("February to April", 3000)
	l.SubscriptionId, l.From, l.To = sub, timestamppb.New(ymd(2027, 2, 1)), timestamppb.New(ymd(2027, 4, 30))
	h.bill(h.anna, l)
	h.now = ymd(2027, 4, 16).Add(10 * time.Hour)
	h.run()
	h.now = ymd(2027, 4, 17).Add(10 * time.Hour)
	h.run()
	all := h.bills(h.anna)
	h.want("after the one by hand", all[len(all)-1], "Small 2027-05-01 to 2027-05-31 10.00 EUR")
}

// TestNoDayTwice makes up customers, and lets two years go by with odd steps. Each day of all
// that they have is billed once.
func TestNoDayTwice(t *testing.T) {
	h := newHarness(t)
	r := rand.New(rand.NewPCG(4, 8)) //nolint:gosec // a test
	h.automatic(uint32(r.IntN(30)))
	periods := []string{"month", "quarter", "half_year", "year"}
	var hostings, extras [][2]uuid.UUID
	for _, p := range periods {
		a, b := h.product("hosting", "Hosting "+p, p, 1200, 0)
		hostings = append(hostings, [2]uuid.UUID{a, b})
		a, b = h.product("extra", "Extra "+p, p, 700, 0)
		extras = append(extras, [2]uuid.UUID{a, b})
	}
	var projects []uuid.UUID
	for step := 0; h.now.Before(ymd(2028, 12, 1)); step++ {
		if len(projects) < 6 {
			p := hostings[r.IntN(len(hostings))]
			place := h.give(h.anna, p[0], p[1], "")
			projects = append(projects, h.project("p"+string(rune('a'+len(projects))), h.anna, place))
		} else if r.IntN(3) == 0 && step < 40 {
			p := extras[r.IntN(len(extras))]
			h.give(h.anna, p[0], p[1], projects[r.IntN(len(projects))].String())
		}
		h.run()
		h.now = h.now.AddDate(0, 0, 1+r.IntN(25))
	}
	h.run()
	if n := h.number(`SELECT count(*) FROM invoice_lines a JOIN invoice_lines b ON a.subscription_id = b.subscription_id AND (a.invoice_id, a.position) < (b.invoice_id, b.position)
		WHERE a.period_from <= b.period_to AND b.period_from <= a.period_to`); n != 0 {
		t.Errorf("%d times, a day was billed twice", n)
	}
	if n := h.number(`SELECT count(*) FROM (SELECT s.id FROM subscriptions s JOIN invoice_lines l ON l.subscription_id = s.id GROUP BY s.id
		HAVING sum(l.period_to - l.period_from + 1) <> max(l.period_to) - min(l.period_from) + 1 OR max(l.period_to) <> s.billed_to) x`); n != 0 {
		t.Errorf("of %d subscriptions, some days were never billed", n)
	}
	// Each extra renews on a day on which its hosting could.
	if n := h.number(`SELECT count(*) FROM subscriptions e JOIN hosting_accounts a ON a.id = e.account_id JOIN subscriptions s ON s.id = a.subscription_id WHERE e.anchor <> s.anchor`); n != 0 {
		t.Errorf("%d extras renew on another day than their hosting", n)
	}
	if n := h.number(`SELECT count(*) FROM subscriptions WHERE billed_to < $1::date`, h.now); n != 0 {
		t.Errorf("%d subscriptions are behind", n)
	}
	t.Logf("%d bills with %d lines", h.number(`SELECT count(*) FROM invoices`), h.number(`SELECT count(*) FROM invoice_lines`))
}
