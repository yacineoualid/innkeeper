// SPDX-License-Identifier: AGPL-3.0-only

package shop

import (
	"strings"
	"testing"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"

	billingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/billing/v1"
	resellerv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/reseller/v1"
	salesv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/sales/v1"
	shopv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/shop/v1"
	"github.com/yacineoualid/innkeeper/internal/brands"
	"github.com/yacineoualid/innkeeper/internal/ledger/ledgertest"
	"github.com/yacineoualid/innkeeper/internal/mailer"
)

// asks asks at the firm's address what something costs, as somebody whom nobody knows.
func (f *firm) asks(price string) error {
	_, err := f.s.Quote(brands.With(f.t.Context(), f.at), &shopv1.QuoteRequest{PriceId: price, Language: "en"})
	return err
}

// goBy is some days in which nothing happens but what Innkeeper does by itself.
func (f *firm) goBy(days int) {
	f.t.Helper()
	for range days {
		f.pass(1)
		_, err := f.billing.SayTransfersBooked(f.ctx, &billingv1.SayTransfersBookedRequest{})
		f.ok("say that all is booked", err)
		_, err = f.billing.AskGateway(f.ctx, &billingv1.AskGatewayRequest{})
		f.ok("ask Stripe what is new", err)
		f.ok("look after the orders", f.s.Tend(f.t.Context()))
		f.ok("bill all", f.billing.Round(f.t.Context()))
		f.delivers()
	}
}

// offers is how much the front of the shop shows.
func (f *firm) offers() (open bool, goods int) {
	f.t.Helper()
	res, err := f.s.ReadShopfront(brands.With(f.t.Context(), f.at), &shopv1.ReadShopfrontRequest{})
	f.ok("look at the shop", err)
	return res.GetOpen(), len(res.GetGoods())
}

// TestResellerHasRoom: a reseller sells no more projects than the host lets them have, and nobody pays for one
// that cannot be made (ADR-0069, decision 15).
func TestResellerHasRoom(t *testing.T) {
	h := newServices(t)
	h.valid = true
	host := withHost(h)
	one, two := red(), resold(blue())
	one.settles(h, true)
	two.settles(h, false)
	h.exec(`INSERT INTO plan_limits (plan_id, kind, most) SELECT id, 'disk_space', 10737418240 FROM plans WHERE name = 'Blue'`)
	most := func(customers, projects, gib any) {
		h.exec(`UPDATE reseller_plans SET most_customers = $1, most_projects = $2, disk_bytes = $3::bigint * 1073741824`, customers, projects, gib)
	}
	_, all := two.offers()

	// Two projects, and the second is ordered before the first is made.
	most(nil, 2, nil)
	two.comes("Anna", two.small, "", goodCard)
	two.comes("Bert", two.small, "", goodCard)
	if h.count(`SELECT count(*) FROM hosting_accounts`) != 0 {
		t.Fatal("projects are there already")
	}
	if _, n := two.offers(); n != all-1 {
		t.Errorf("with two sold, the shop shows %d of %d things", n, all)
	}
	h.code("ask for a third", two.asks(two.small), connect.CodeFailedPrecondition, "sold out at the moment")
	_, err := h.s.QuoteAgain(two.guests["Anna"].ctx, &shopv1.QuoteAgainRequest{CustomerId: two.guests["Anna"].id, PriceId: two.small})
	h.code("ask for a third as a customer", err, connect.CodeFailedPrecondition, "sold out at the moment")
	_, err = h.sales.StartSubscription(two.ctx, &salesv1.StartSubscriptionRequest{CustomerId: two.guests["Anna"].id, ProductId: two.product, PriceId: two.small})
	h.code("sell a third by hand", err, connect.CodeResourceExhausted, "at most 2 projects")
	shop, err := h.s.ReadShop(two.ctx, &shopv1.ReadShopRequest{})
	h.ok("read what the shop needs", err)
	said := ""
	for _, n := range shop.GetNeeds() {
		if n.GetKind() == shopv1.NeedKind_NEED_KIND_PRODUCT {
			said = n.GetMissing()
		}
	}
	if !strings.Contains(said, "no room for what is on sale") || shop.GetReady() {
		t.Errorf("the reseller reads %q", said)
	}
	// Both are made, also if the host has taken places away meanwhile.
	most(nil, 1, nil)
	h.pass(1)
	h.ok("make the sites", h.s.MakeSites(t.Context()))
	if len(host.made) != 2 {
		t.Errorf("%d of 2 projects are made", len(host.made))
	}
	// So many customers, and so much disk space: what is sold by hand counts, too.
	most(2, nil, nil)
	h.code("a third customer", two.asks(two.small), connect.CodeFailedPrecondition, "sold out")
	_, err = h.s.QuoteAgain(two.guests["Anna"].ctx, &shopv1.QuoteAgainRequest{CustomerId: two.guests["Anna"].id, PriceId: two.small})
	h.ok("another project for one who is there", err)
	most(nil, nil, 25)
	h.ok("something that fits", two.asks(two.small))
	most(nil, nil, 11)
	h.code("more disk space than is left", two.asks(two.small), connect.CodeFailedPrecondition, "sold out")
	// A customer cannot take a larger one than there is room for, and with room they can.
	large := h.one(`INSERT INTO plans (name, reseller_id, created_at, updated_at) VALUES ('Blue large', $1, now(), now()) RETURNING id`, two.reseller)
	h.exec(`INSERT INTO plan_limits (plan_id, kind, most) VALUES ($1, 'disk_space', 21474836480)`, large)
	made, err := h.sales.CreateProduct(two.ctx, &salesv1.CreateProductRequest{
		Kind: salesv1.ProductKind_PRODUCT_KIND_HOSTING, Details: &salesv1.ProductDetails{Name: "Large hosting", Shelf: salesv1.Shelf_SHELF_ON_SALE, PlanId: large.String()},
		Prices: []*salesv1.NewPrice{{Period: salesv1.Period_PERIOD_MONTH, Amount: euros(two.month * 2), TaxIncluded: true}},
	})
	h.ok("make a larger product", err)
	anna := two.guests["Anna"]
	grow := func() error {
		_, err := h.billing.ChangeSubscription(anna.ctx, &billingv1.ChangeSubscriptionRequest{CustomerId: anna.id, SubscriptionId: two.contract("Anna"), PriceId: made.GetProduct().GetPrices()[0].GetId()})
		return err
	}
	most(nil, nil, 20) // the two projects of this test have 1 GiB each
	h.code("a larger plan than there is room for", grow(), connect.CodeResourceExhausted, "your host has no room for this at the moment")
	most(nil, nil, 21)
	h.ok("a larger plan", grow())
	// The host has no such limits.
	h.ok("ask the host", one.asks(one.small))
}

// TestResellerIsStopped: then nobody orders anything new, and what runs, runs on (ADR-0069, decision 18).
func TestResellerIsStopped(t *testing.T) {
	h := newServices(t)
	h.valid = true
	withHost(h)
	one, two := red(), resold(blue())
	one.settles(h, true)
	two.settles(h, false)
	two.comes("Anna", two.small, "", goodCard)
	anna := two.guests["Anna"]
	bills := func() int64 {
		return h.count(`SELECT count(*) FROM invoices WHERE customer_id = $1`, uuid.MustParse(anna.id))
	}
	had := bills()
	// One that is under way when the host says no is refused, and the money goes back.
	settings := &shopv1.ShopSettings{Open: true, WaitForDebits: true, Looks: shopv1.ShopLooks_SHOP_LOOKS_ALL}
	_, err := h.s.SetShop(two.ctx, &shopv1.SetShopRequest{Settings: settings})
	h.ok("look at all orders", err)
	waits := two.orders("Cleo", two.small, "", goodCard)
	h.state(waits, orderReview)

	for name, c := range map[string]struct{ stop, goOn, words string }{
		"stopped by the staff":     {`INSERT INTO reseller_stops (reseller_id, kind, at, reason) SELECT reseller_id, 'staff', now(), 'Wait.' FROM sellers WHERE reseller_id IS NOT NULL`, `DELETE FROM reseller_stops`, "your host has stopped this for now"},
		"not in the plan any more": {`UPDATE reseller_plans SET sells = false`, `UPDATE reseller_plans SET sells = true`, "not in what you may have"},
	} {
		h.exec(c.stop)
		if open, _ := two.offers(); open {
			t.Errorf("%s: the shop is open", name)
		}
		h.code(name+": order", two.asks(two.small), connect.CodeFailedPrecondition, "this shop is closed")
		list, err := h.s.ListGoods(anna.ctx, &shopv1.ListGoodsRequest{CustomerId: anna.id})
		if h.ok("list the goods for a customer", err); len(list.GetShop().GetGoods()) != 0 {
			t.Errorf("%s: a customer can order %v", name, list.GetShop().GetGoods())
		}
		_, err = h.sales.StartSubscription(two.ctx, &salesv1.StartSubscriptionRequest{CustomerId: anna.id, ProductId: two.product, PriceId: two.small})
		h.code(name+": sell by hand", err, connect.CodeFailedPrecondition, c.words)
		_, err = h.s.AcceptOrder(two.ctx, &shopv1.AcceptOrderRequest{Id: h.row(waits).ID.String()})
		h.code(name+": accept an order", err, connect.CodeFailedPrecondition, c.words)
		_, err = h.s.SetShop(two.ctx, &shopv1.SetShopRequest{Settings: &shopv1.ShopSettings{Looks: shopv1.ShopLooks_SHOP_LOOKS_ALL}})
		h.ok(name+": close the shop", err)
		_, err = h.s.SetShop(two.ctx, &shopv1.SetShopRequest{Settings: settings})
		h.code(name+": open the shop", err, connect.CodeFailedPrecondition, c.words)
		h.exec(c.goOn)
		_, err = h.s.SetShop(two.ctx, &shopv1.SetShopRequest{Settings: settings})
		h.ok("open the shop again", err)
		if open, n := two.offers(); !open || n == 0 {
			t.Errorf("after %s, the shop is open: %v, with %d goods", name, open, n)
		}
	}

	h.exec(`INSERT INTO reseller_stops (reseller_id, kind, at, reason) SELECT reseller_id, 'unpaid', now(), 'Bill 7.' FROM sellers WHERE reseller_id IS NOT NULL`)
	_, err = h.s.RefuseOrder(two.ctx, &shopv1.RefuseOrderRequest{Id: h.row(waits).ID.String()})
	h.ok("refuse the order", err)
	// Anna's bills come, and are paid, and she can end what she has.
	two.goBy(62)
	if n := bills(); n != had+2 {
		t.Errorf("in two months, Anna got %d bills, want 2", n-had)
	}
	account, err := h.billing.ReadAccount(anna.ctx, &billingv1.ReadAccountRequest{CustomerId: anna.id})
	h.ok("read her account", err)
	if b := account.GetBalances(); len(b) != 1 || b[0].GetOverdue().GetUnits() != 0 {
		t.Errorf("late is %v", b)
	}
	_, err = h.billing.PlanEnding(anna.ctx, &billingv1.PlanEndingRequest{CustomerId: anna.id, SubscriptionId: two.contract("Anna")})
	h.ok("end it", err)
	_, err = h.billing.TakeBackEnding(two.ctx, &billingv1.TakeBackEndingRequest{CustomerId: anna.id, SubscriptionId: two.contract("Anna")})
	h.ok("take that back as the reseller", err)
	ledgertest.Check(t, h.st.Pool(), "after a reseller was stopped")
}

// TestTakeOver: the host takes the customers of a reseller over. Their contracts end that day, and their websites go
// on. What is billed stays with the reseller (ADR-0069, decision 20).
func TestTakeOver(t *testing.T) {
	h := newServices(t)
	h.valid = true
	withHost(h)
	one, two := red(), resold(blue())
	one.settles(h, true)
	two.settles(h, false)
	two.comes("Anna", two.small, "", goodCard)
	two.comes("Bert", two.small, "", goodCard)
	two.orders("Tom", two.small, "", "") // whose transfer does not come
	h.pass(1)
	h.ok("make the sites", h.s.MakeSites(t.Context()))
	// Bert does not pay, and stands still for it.
	bert, anna := two.guests["Bert"], two.guests["Anna"]
	h.exec(`UPDATE ways_to_pay SET removed_at = now() WHERE customer_id = $1`, uuid.MustParse(bert.id))
	two.goBy(55)
	still := func() int64 {
		return h.count(`SELECT count(*) FROM hosting_accounts WHERE suspended_at IS NOT NULL AND removed_at IS NULL`)
	}
	if still() != 1 {
		t.Fatalf("%d projects stand still, want Bert's", still())
	}
	limits := h.tells(`SELECT string_agg(disk_bytes || '/' || memory_bytes, ' ' ORDER BY name) FROM hosting_accounts`)
	gives := func(ends bool, ids ...string) (problems []string) {
		t.Helper()
		res, err := h.resellers.GiveCustomers(h.ctx, &resellerv1.GiveCustomersRequest{CustomerIds: ids, EndContracts: ends})
		h.ok("take them over", err)
		for _, c := range res.GetCustomers() {
			problems = append(problems, c.GetProblem())
		}
		return problems
	}
	if p := gives(false, anna.id, bert.id); !strings.Contains(p[0], "contract with their reseller") || !strings.Contains(p[1], "contract with their reseller") {
		t.Errorf("without a word about contracts: %q", p)
	}
	papers := h.count(`SELECT count(*) FROM invoices`)
	h.jobs = nil
	if p := gives(true, anna.id, bert.id); p[0] != "" || p[1] != "" {
		t.Fatalf("they stay: %q", p)
	}
	if n := h.count(`SELECT count(*) FROM subscriptions s JOIN products p ON p.id = s.product_id WHERE s.ended_at IS NULL AND p.seller_id = $1 AND s.customer_id = ANY ($2::uuid[])`, two.id, []string{anna.id, bert.id}); n != 0 {
		t.Errorf("%d contracts go on", n)
	}
	if still() != 0 {
		t.Error("a bill of the reseller's keeps a website from going on")
	}
	if n := h.count(`SELECT count(*) FROM invoices`); n != papers {
		t.Errorf("%d papers were written in the name of the reseller", n-papers)
	}
	if now := h.tells(`SELECT string_agg(disk_bytes || '/' || memory_bytes, ' ' ORDER BY name) FROM hosting_accounts`); now != limits {
		t.Errorf("the projects have %s, and had %s", now, limits)
	}
	// They hear of it, from whoever looks after them now.
	letters := 0
	for _, m := range h.mails() {
		if strings.Contains(m.Subject, "Red Hosting looks after your websites from now on") && strings.Contains(m.Text, "What you had from Blue Hosting has ended today: Small hosting") {
			letters++
		}
	}
	if letters != 2 {
		t.Errorf("%d letters, want 2", letters)
	}

	// What is still to be paid is between them and the reseller. Nobody writes to them for it, and nothing stands
	// still, whatever the reseller has set up.
	late, err := h.billing.ListLate(two.ctx, &billingv1.ListLateRequest{})
	h.ok("list what is late", err)
	if n := len(late.GetBills()); n == 0 {
		t.Error("nothing is late with the reseller any more")
	}
	for _, b := range late.GetBills() {
		if b.GetCustomerId() == bert.id && b.GetWait() != billingv1.LateWait_LATE_WAIT_GONE {
			t.Errorf("%s waits for %v", b.GetNumber(), b.GetWait())
		}
	}
	h.sees = func(_ uuid.UUID, m mailer.Email) {
		if strings.HasPrefix(m.To, "bert") || strings.HasPrefix(m.To, "anna") {
			t.Errorf("somebody writes to %s: %s", m.To, m.Subject)
		}
	}
	two.goBy(45)
	h.sees = nil
	if still() != 0 || h.count(`SELECT count(*) FROM hosting_accounts WHERE removed_at IS NOT NULL OR leaving_since IS NOT NULL`) != 0 {
		t.Error("their websites do not go on")
	}
	// The host sells to them from here.
	_, err = h.sales.SaveBuyer(h.ctx, &salesv1.SaveBuyerRequest{CustomerId: anna.id, Buyer: &salesv1.Buyer{Name: "Anna", Email: "anna@customers.example", Address: &salesv1.PostalAddress{Lines: []string{"1 Quay"}, City: "Dublin", Country: "IE"}}})
	h.ok("say who Anna is", err)
	project := h.one(`SELECT id FROM hosting_accounts WHERE customer_id = $1`, uuid.MustParse(anna.id))
	h.exec(`INSERT INTO plan_limits (plan_id, kind, most) SELECT id, 'disk_space', 10737418240 FROM plans WHERE name = 'Red'`)
	_, err = h.sales.StartSubscription(h.ctx, &salesv1.StartSubscriptionRequest{CustomerId: anna.id, ProductId: one.product, PriceId: one.small, ProjectId: project.String()})
	h.ok("sell her something for her project", err)
	// The reseller has the money that comes later, and the books.
	bill := ""
	for _, b := range late.GetBills() {
		if b.GetCustomerId() == bert.id {
			bill = b.GetInvoiceId()
		}
	}
	_, err = h.billing.CreditInvoice(two.ctx, &billingv1.CreditInvoiceRequest{CustomerId: bert.id, InvoiceId: bill, Reason: "It ended early."})
	h.ok("give a part back"+h.logged.String(), err)
	if z := two.exports(late.GetBills()[0].GetDueOn(), late.GetBills()[0].GetDueOn()); len(z.File) == 0 {
		t.Error("the books are empty")
	}
	ledgertest.Check(t, h.st.Pool(), "after the host took customers over")
}
