// SPDX-License-Identifier: AGPL-3.0-only

package shop

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"

	billingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/billing/v1"
	salesv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/sales/v1"
	shopv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/shop/v1"
	"github.com/yacineoualid/innkeeper/internal/brands"
	"github.com/yacineoualid/innkeeper/internal/store"
)

// reselling puts a product with a plan for resellers on sale, and returns its price for a month.
func (h *openShop) reselling(name string, customers int, price int64) string {
	h.t.Helper()
	plan := h.one(`INSERT INTO reseller_plans (name, description, most_customers, disk_bytes, promise_more, largest_id, own_brand, created_at, updated_at)
		SELECT $1, '', $2, 107374182400, false, id, true, now(), now() FROM plans WHERE name = 'Small' RETURNING id`, name, customers)
	made, err := h.sales.CreateProduct(h.ctx, &salesv1.CreateProductRequest{
		Kind: salesv1.ProductKind_PRODUCT_KIND_RESELLING, Prices: []*salesv1.NewPrice{{Period: salesv1.Period_PERIOD_MONTH, Amount: euros(price), TaxIncluded: true}},
		Details: &salesv1.ProductDetails{Name: name, Shelf: salesv1.Shelf_SHELF_ON_SALE, ResellerPlanId: plan.String()},
	})
	h.ok("put a plan for resellers on sale", err)
	return made.GetProduct().GetPrices()[0].GetId()
}

// resells reports whether whoever ordered is a reseller, and with which plan.
func (h *openShop) resells(token string) string {
	h.t.Helper()
	customer := h.row(token).CustomerID
	if _, err := h.st.Queries().GetReseller(h.t.Context(), customer); store.IsNotFound(err) {
		return ""
	}
	var plan string
	h.ok("read the plan of a reseller", h.st.Pool().QueryRow(h.t.Context(), `SELECT p.name FROM resellers r JOIN reseller_plans p ON p.id = r.plan_id WHERE r.organization_id = $1`, customer).Scan(&plan))
	return plan
}

// TestResellerOrders: whoever orders a plan for resellers is one as soon as it is paid.
func TestResellerOrders(t *testing.T) {
	h := newShop(t)
	price := h.reselling("Reseller 10", 10, 2380)
	front, err := h.s.ReadShopfront(h.stranger(), &shopv1.ReadShopfrontRequest{Language: "en"})
	h.ok("read what is on sale", err)
	i := slices.IndexFunc(front.GetGoods(), func(g *shopv1.Goods) bool { return g.GetKind() == salesv1.ProductKind_PRODUCT_KIND_RESELLING })
	if i < 0 {
		t.Fatalf("it is not on sale: %v", front.GetGoods())
	}
	if g := front.GetGoods()[i]; g.GetSite() || len(g.GetLimits()) != 0 || g.GetReselling().GetCustomers() != 10 || g.GetReselling().Projects != nil || g.GetReselling().GetDiskBytes() != 100<<30 || !g.GetReselling().GetOwnBrand() || len(g.GetReselling().GetLargest()) == 0 {
		t.Errorf("they see %v", g)
	}

	// By card: with the payment, and not before.
	rosa := anna()
	rosa.Name, rosa.Email = "Rosa Web", "rosa@example.com"
	token := h.places(price, "", "en", rosa).GetToken()
	if n := h.count(`SELECT count(*) FROM resellers`); n != 0 {
		t.Error("somebody is a reseller before the payment")
	}
	h.pays(token, goodCard)
	h.finish(token)
	h.state(token, orderAccepted)
	if got := h.resells(token); got != "Reseller 10" {
		t.Fatalf("after the payment, she has the plan %q", got)
	}

	// In the panel, there is no second one: another plan is a change of what she has.
	h.reselling("Reseller 50", 50, 4760)
	ctx, customer := h.owner(token, "rosa@example.com")
	list, err := h.s.ListGoods(ctx, &shopv1.ListGoodsRequest{CustomerId: customer})
	h.ok("list what is on sale", err)
	if slices.ContainsFunc(list.GetShop().GetGoods(), func(g *shopv1.Goods) bool { return g.GetReselling() != nil }) {
		t.Error("she can order a second one")
	}
	_, err = h.s.QuoteAgain(ctx, &shopv1.QuoteAgainRequest{CustomerId: customer, PriceId: price})
	h.code("a second one", err, connect.CodeFailedPrecondition, "you are a reseller already")

	// Whoever has something else orders it in the panel, and has it at once.
	first := h.bought(h.small, "en", goodCard, anna(), 40)
	_, err = h.billing.BillNow(h.ctx, &billingv1.BillNowRequest{CustomerId: h.row(first).CustomerID.String()})
	h.ok("bill what is due", err)
	ctx, customer = h.owner(first, "anna@example.com")
	req, _ := h.again(ctx, customer, price, "")
	req.Begins = shopv1.SiteBegins_SITE_BEGINS_UNSPECIFIED
	_, err = h.s.OrderAgain(ctx, req)
	h.ok("order it in the panel", err)
	if got := h.resells(first); got != "Reseller 10" {
		t.Errorf("after the order in the panel, the plan is %q", got)
	}
}

// TestNothingIsSoldAtAReseller: at the address of a reseller there is no shop, and nobody ends a contract
// with the host, who has none with whoever is there.
func TestNothingIsSoldAtAReseller(t *testing.T) {
	h := newShop(t)
	rosa := h.one(`INSERT INTO organizations (name, kind) VALUES ('Rosa', 'customer') RETURNING id`)
	h.one(`INSERT INTO resellers (organization_id, since) VALUES ($1, now()) RETURNING organization_id`, rosa)
	at := func(name string, reseller *uuid.UUID) context.Context {
		host := "panel." + strings.ToLower(name) + ".example"
		id := h.one(`INSERT INTO brands (seller_id, name, host, reseller_id, created_at, updated_at) VALUES ((SELECT seller_id FROM brands WHERE host IS NULL), $1, $2, $3, now(), now()) RETURNING id`, name, host, reseller)
		return brands.With(t.Context(), brands.Brand{ID: id, Name: name, Host: host, URL: "https://" + host, OfReseller: reseller != nil})
	}
	for name, ctx := range map[string]context.Context{"Blue": at("Blue", nil), "Studio": at("Studio", &rosa)} {
		none := name == "Studio"
		front, err := h.s.ReadShopfront(ctx, &shopv1.ReadShopfrontRequest{Language: "en"})
		h.ok("look at the shop", err)
		if front.GetOpen() || front.GetNone() != none || front.GetFoot().GetWithdraw() == none || front.GetFoot().GetCancel() == none || none && len(front.GetFoot().GetTexts()) > 0 || front.GetHost() != name {
			t.Errorf("at %s, the shop is %v", name, front)
		}
		cancel, err := h.billing.ReadCancellationPage(ctx, &billingv1.ReadCancellationPageRequest{})
		h.ok("read the page to cancel", err)
		withdraw, err := h.billing.ReadWithdrawalPage(ctx, &billingv1.ReadWithdrawalPageRequest{})
		h.ok("read the page to withdraw", err)
		if cancel.GetOffered() == none || withdraw.GetOffered() == none {
			t.Errorf("at %s: to cancel %v, to withdraw %v", name, cancel, withdraw)
		}
		_, cancelled := h.billing.Cancel(ctx, &billingv1.CancelRequest{Name: "Carl", Contract: "Coffee", Email: "carl@example.com", Language: "en"})
		_, withdrawn := h.billing.Withdraw(ctx, &billingv1.WithdrawRequest{Name: "Carl", Contract: "Coffee", Email: "carl@example.com", Language: "en"})
		if (cancelled == nil) == none || (withdrawn == nil) == none {
			t.Errorf("at %s: cancelled %v, withdrawn %v", name, cancelled, withdrawn)
		}
	}
}

// TestResellerByTransfer: a stranger who has not paid yet makes no customers and projects.
func TestResellerByTransfer(t *testing.T) {
	h := newShop(t)
	price := h.reselling("Reseller 10", 10, 2380)
	place := func(name string) string {
		t.Helper()
		b := anna()
		b.Name, b.Email = name, strings.ToLower(name)+"@example.com"
		r, q := h.ask(price, "", "en", b)
		p := order(r, q)
		p.Transfer, p.KeepText = true, ""
		res, err := h.s.PlaceOrder(h.stranger(), p)
		h.ok("order", err)
		h.finish(res.GetToken())
		return res.GetToken()
	}
	paid, never := place("Paul"), place("Nora")
	if h.resells(paid) != "" || h.resells(never) != "" {
		t.Error("they are resellers before the transfer")
	}
	o := h.row(paid)
	_, err := h.billing.RecordPayment(h.ctx, &billingv1.RecordPaymentRequest{CustomerId: o.CustomerID.String(), Amount: euros(2380), Method: billingv1.PaymentMethod_PAYMENT_METHOD_TRANSFER, InvoiceId: o.InvoiceID.String(), Key: uuid.NewString()})
	h.ok("book the transfer", err)
	h.ok("look after the orders", h.s.Tend(t.Context()))
	h.state(paid, orderAccepted)
	if got := h.resells(paid); got != "Reseller 10" {
		t.Errorf("after the transfer, the plan is %q", got)
	}
	h.now = h.now.Add(transferIn + 24*time.Hour)
	for range 2 {
		h.ok("look after the orders", h.s.Tend(t.Context()))
	}
	h.state(never, orderLapsed)
	if h.resells(never) != "" || h.count(`SELECT count(*) FROM resellers`) != 1 {
		t.Error("whoever never paid is a reseller")
	}
}
