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
	"github.com/yacineoualid/innkeeper/internal/store"
)

// reselling makes a product with a plan for resellers, for so many customers, whose largest project has one
// site. ownBrand lets them have a name of their own.
func (h *harness) reselling(name string, customers int, price int64, ownBrand bool) (product, at uuid.UUID) {
	h.t.Helper()
	largest := h.one(`WITH was AS (SELECT id FROM plans WHERE name = 'Largest'), made AS (INSERT INTO plans (name, created_at, updated_at) SELECT 'Largest', now(), now() WHERE NOT EXISTS (SELECT 1 FROM was) RETURNING id),
		l AS (INSERT INTO plan_limits (plan_id, kind, most) SELECT id, 'disk_space', 10737418240 FROM made) SELECT id FROM was UNION ALL SELECT id FROM made`)
	plan := h.one(`INSERT INTO reseller_plans (name, description, most_customers, promise_more, largest_id, own_brand, created_at, updated_at) VALUES ($1, '', $2, false, $3, $4, now(), now()) RETURNING id`, name, customers, largest, ownBrand)
	product = h.one(`INSERT INTO products (seller_id, kind, name, shelf, reseller_plan_id, created_at, updated_at) VALUES ((SELECT seller_id FROM brands WHERE host IS NULL), 'reselling', $1, 'on_sale', $2, now(), now()) RETURNING id`, name, plan)
	at = h.one(`INSERT INTO product_prices (product_id, currency, period, amount, setup, tax_included, created_at) VALUES ($1, 'EUR', 'month', $2, 0, true, now()) RETURNING id`, product, price)
	return product, at
}

// below makes a customer of a reseller's, with a project.
func (h *harness) below(name string, reseller uuid.UUID) (project uuid.UUID) {
	h.t.Helper()
	customer := h.one(`INSERT INTO organizations (name, kind, reseller_id, created_at) VALUES ($1, 'customer', $2, now()) RETURNING id`, name, reseller)
	return h.one(`INSERT INTO hosting_accounts (name, node_id, cpu_percent, memory_bytes, processes, disk_bytes, created_at, updated_at, customer_id)
		VALUES ($1, (SELECT id FROM nodes), 100, 1073741824, 100, 1073741824, now(), now(), $2) RETURNING id`, strings.ToLower(name), customer)
}

// stops are the kinds of what stops a reseller, "free" for nothing, and "none" for somebody who is none.
func (h *harness) stops(reseller uuid.UUID) string {
	h.t.Helper()
	if _, err := h.st.Queries().GetReseller(h.t.Context(), reseller); store.IsNotFound(err) {
		return "none"
	}
	rows, err := h.st.Queries().ListResellerStops(h.t.Context(), reseller)
	h.ok("read what stops a reseller", err)
	var out []string
	for _, r := range rows {
		out = append(out, r.Kind)
	}
	if len(out) == 0 {
		return "free"
	}
	return strings.Join(out, " ")
}

// resells is Anna, who is a reseller for €23.80 a month with a customer, whose first bill is due on 18 January.
// besides gives her something more on that bill.
func resells(t *testing.T, besides func(h *harness)) (h *harness, project uuid.UUID, bill *billingv1.Invoice) {
	t.Helper()
	h = newHarness(t)
	h.relay = true
	h.address(h.anna, "en")
	h.automatic(14)
	_, err := h.s.SaveLateRules(h.ctx, &billingv1.SaveLateRulesRequest{Rules: &billingv1.LateRules{On: true, FirstLetterDays: 3, SuspendDays: 14, EndDays: 45}})
	h.ok("turn letters on", err)
	product, price := h.reselling("Reseller 10", 10, 2380, true)
	h.give(h.anna, product, price, "")
	if got := h.stops(h.anna); got != "free" {
		t.Fatalf("with the product, she is %s", got)
	}
	project = h.below("Berta", h.anna)
	if besides != nil {
		besides(h)
	}
	h.run()
	h.post()
	return h, project, h.bills(h.anna)[0].GetInvoice()
}

func TestResellerPaysLate(t *testing.T) {
	h, project, bill := resells(t, nil)
	h.until("2027-01-21")
	m := h.mailed("bills@bakery.example", "Reminder: invoice "+bill.GetNumber(), "If it is still not paid on 4 February 2027, you can change nothing as a reseller any more, until it is. What your customers have goes on.", "all goes on by itself")
	if strings.Contains(m.Text, "suspend") {
		t.Errorf("it speaks of projects: %s", m.Text)
	}
	if got := h.late(h.anna)[0]; dayAt(got.GetSuspendOn()) != "2027-02-04" || len(got.GetProjects()) != 0 || !got.GetReseller() {
		t.Errorf("after the first letter: %v", got)
	}
	h.until("2027-02-04")
	if got := h.stops(h.anna); got != "unpaid" {
		t.Fatalf("on the day, she is %s", got)
	}
	if h.why(project) != "" {
		t.Error("what her customer has stands still")
	}
	h.mailed("bills@bakery.example", "You are stopped as a reseller, as invoice "+bill.GetNumber()+" is not paid", "you see all of your customers, and can add and change nothing", "What they have goes on.", "Please transfer €23.80:")
	if r := h.text(`SELECT reason FROM reseller_stops WHERE reseller_id = $1`, h.anna); r != "Invoice "+bill.GetNumber()+" is not paid. It goes on by itself as soon as it is." {
		t.Errorf("she reads %q", r)
	}
	// No bill comes for the time after, and she gets no larger plan.
	bills := len(h.bills(h.anna))
	h.whole(20)
	if got := len(h.bills(h.anna)); got != bills {
		t.Errorf("%d bills came while she was stopped", got-bills)
	}
	_, bigger := h.reselling("Reseller 50", 50, 4760, true)
	_, err := h.changes(h.owner("Anna"), h.anna, h.subscription(h.anna).GetId(), bigger, false)
	h.code("order something bigger", err, connect.CodeFailedPrecondition, "Pay it first")

	n := len(h.sent)
	h.pay(h.anna, 2380, bill.GetId())
	if got := h.stops(h.anna); got != "free" {
		t.Errorf("it is paid, and she is %s", got)
	}
	h.post()
	if m := h.sent[n]; m.Subject != "You can look after your customers again" || !strings.Contains(m.Text, "Invoice "+bill.GetNumber()+" does not stop you as a reseller any more.") {
		t.Errorf("after the payment: %s\n%s", m.Subject, m.Text)
	}
}

// TestResellerWithProject: the bill is for a project of their own, too.
func TestResellerWithProject(t *testing.T) {
	var own uuid.UUID
	h, below, bill := resells(t, func(h *harness) {
		product, price := h.product("hosting", "Small", "month", 1190, 0)
		own = h.project("shop", h.anna, h.give(h.anna, product, price, ""))
	})
	h.until("2027-01-21")
	h.mailed("bills@bakery.example", "Reminder", "we will suspend your project shop. That means", "you can change nothing as a reseller any more, until it is")
	h.until("2027-02-04")
	if h.stops(h.anna) != "unpaid" || h.why(own) != "unpaid" || h.why(below) != "" {
		t.Errorf("she is %s, her project is suspended for %q, and her customer's for %q", h.stops(h.anna), h.why(own), h.why(below))
	}
	h.mailed("bills@bakery.example", "Suspended, as invoice", "So we have suspended your project shop.", "you can change nothing as a reseller any more")
	h.pay(h.anna, 3570, bill.GetId())
	n := len(h.sent)
	h.post()
	if m := h.sent[n]; m.Subject != "It goes on: shop" || !strings.Contains(m.Text, "no longer keeps your project shop suspended") || !strings.Contains(m.Text, "does not stop you as a reseller any more") {
		t.Errorf("after the payment: %s\n%s", m.Subject, m.Text)
	}
	if h.stops(h.anna) != "free" || h.why(own) != "" {
		t.Errorf("she is %s, and her project is suspended for %q", h.stops(h.anna), h.why(own))
	}
}

func TestResellerNeverPays(t *testing.T) {
	h, project, bill := resells(t, nil)
	h.until("2027-03-14")
	h.mailed("bills@bakery.example", "Your contract ends, as invoice "+bill.GetNumber()+" is not paid", "your contract as a reseller ends on that day. Then we decide who looks after your customers.")
	if strings.Contains(h.sent[len(h.sent)-1].Text, "take your data along") {
		t.Error("it speaks of data that is not hers")
	}
	h.until("2027-04-01")
	if got := h.stops(h.anna); got != "ended" {
		t.Fatalf("after two months, she is %s", got)
	}
	if h.why(project) != "" {
		t.Error("what her customer has stands still")
	}
	if n := h.text(`SELECT count(*)::text FROM subscriptions WHERE customer_id = $1 AND ended_at IS NULL`, h.anna); n != "0" {
		t.Error("the contract goes on")
	}
	if !slices.Contains(h.told, "Innkeeper: Annas Bakery is no reseller any more, and still has a customer") {
		t.Errorf("the staff hear %q", h.told)
	}
	if got := h.wrote[len(h.wrote)-1]; !strings.Contains(got, "ended on") || !strings.Contains(got, "You are no reseller any more. If you still have customers, what they have goes on for now") {
		t.Errorf("she hears %s", got)
	}
	// With the money, she is no reseller again: the contract has ended.
	h.pay(h.anna, 2380, bill.GetId())
	if got := h.stops(h.anna); got != "ended" {
		t.Errorf("once it is paid, she is %s", got)
	}
}

func TestAnotherResellerPlan(t *testing.T) {
	h := newHarness(t)
	h.automatic(7)
	small, price := h.reselling("Reseller 2", 2, 2380, false)
	sub := h.give(h.anna, small, price, "")
	h.run()
	plan := func() string {
		return h.text(`SELECT p.name FROM resellers r JOIN reseller_plans p ON p.id = r.plan_id WHERE r.organization_id = $1`, h.anna)
	}
	_, much := h.reselling("Reseller 50", 50, 4760, true)
	_, one := h.reselling("Reseller 1", 1, 1190, false)
	anna := h.owner("Anna")
	h.exec(`INSERT INTO memberships (user_id, organization_id, role, created_at) SELECT id, $1, 'owner', now() FROM users WHERE name = 'Anna' ON CONFLICT DO NOTHING`, h.anna)
	h.below("Berta", h.anna)
	big := h.below("Carla", h.anna)

	all := h.choices(anna, h.anna, sub)
	if len(all) != 2 || !all["Reseller 50 month"].GetAtOnce() || len(all["Reseller 50 month"].GetTooMuch()) != 0 || !slices.Equal(all["Reseller 1 month"].GetTooMuch(), []string{"2 customers, and the plan has 1"}) {
		t.Fatalf("the choices: %v", all)
	}
	_, err := h.changes(anna, h.anna, sub, one, false)
	h.code("a plan that is too small", err, connect.CodeFailedPrecondition, "your customers have more than Reseller 1 allows: 2 customers, and the plan has 1. Make room first")
	_, err = h.changes(anna, h.anna, sub, much, false)
	h.ok("take a larger plan", err)
	if got := plan(); got != "Reseller 50" || h.stops(h.anna) != "free" {
		t.Errorf("she has the plan %s, and is %s", got, h.stops(h.anna))
	}

	// With a name of her own, and a project that is larger than allowed.
	h.exec(`INSERT INTO brands (seller_id, host, name, reseller_id, created_at, updated_at) VALUES ((SELECT seller_id FROM brands WHERE host IS NULL), 'panel.anna.example', 'Anna', $1, now(), now())`, h.anna)
	h.exec(`INSERT INTO project_limits (account_id, kind, most) SELECT $1, 'sites', 3`, big)
	h.exec(`INSERT INTO plan_limits (plan_id, kind, most) SELECT id, 'sites', 1 FROM plans WHERE name = 'Largest'`)
	for _, name := range []string{"one", "two"} {
		h.exec(`INSERT INTO sites (account_id, name, kind, created_at, updated_at) VALUES ($1, $2, 'static', now(), now())`, big, name)
	}
	sub = h.subscription(h.anna).GetId()
	if got := h.choices(anna, h.anna, sub)["Reseller 2 month"].GetTooMuch(); !slices.Equal(got, []string{"a name of their own, and the plan has none", "the project carla: 2 sites, and the plan has 1"}) {
		t.Errorf("what is too much: %q", got)
	}

	// The end, on a day: the page says how many customers there are.
	if got := h.wouldEnd(h.anna, sub); !got.GetReseller() || got.GetResellerCustomers() != 2 || got.GetProjectName() != "" {
		t.Errorf("before the end: %v", got)
	}
	h.now = h.now.Add(time.Hour)
	h.leaves(anna, h.anna, sub)
	if got := h.wrote[len(h.wrote)-1]; !strings.Contains(got, "After that, you are no reseller any more. If you still have customers then, what they have goes on for now") {
		t.Errorf("she hears %s", got)
	}
}

// TestStolenCardOfReseller: whoever is new is stopped at once, and what they set up for others with it.
func TestStolenCardOfReseller(t *testing.T) {
	h := newHarness(t)
	h.relay = true
	_, err := h.connect(stripetest.RealPublic, stripetest.RealKey)
	h.ok("connect Stripe", err)
	h.automatic(14)
	product, price := h.reselling("Reseller 10", 10, 2380, true)
	h.give(h.anna, product, price, "")
	below := h.below("Berta", h.anna)
	h.exec(`UPDATE organizations SET new_until = $2 WHERE id = $1`, h.anna, h.now.AddDate(0, 0, 30))
	h.address(h.anna, "en")
	h.run()
	h.keeps(h.anna, goodCard)
	h.stripe.Warn(h.paysOnline(h.anna, h.bills(h.anna)[0], goodCard), "made_with_stolen_card")
	h.watch()
	h.watch()
	if h.stops(h.anna) != "fraud" || h.why(below) != "above" {
		t.Fatalf("she is %s, and her customer's project is suspended for %q", h.stops(h.anna), h.why(below))
	}
	h.ok("let her go on", h.goesOn(h.anna))
	if h.stops(h.anna) != "free" || h.why(below) != "" {
		t.Errorf("she is %s, and her customer's project is suspended for %q", h.stops(h.anna), h.why(below))
	}
}
