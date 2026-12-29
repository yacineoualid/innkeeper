// SPDX-License-Identifier: AGPL-3.0-only

package sales

import (
	"strings"
	"testing"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"

	resellerv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/reseller/v1"
	salesv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/sales/v1"
)

// resellerPlan makes a plan for resellers, for so many customers.
func (h *harness) resellerPlan(name string, customers int) string {
	h.t.Helper()
	return h.one(`INSERT INTO reseller_plans (name, description, most_customers, promise_more, largest_id, own_brand, created_at, updated_at) VALUES ($1, '', $2, false, $3, false, now(), now()) RETURNING id`, name, customers, h.plan).String()
}

func reselling(name, plan string) *salesv1.CreateProductRequest {
	return &salesv1.CreateProductRequest{
		Kind: salesv1.ProductKind_PRODUCT_KIND_RESELLING, Prices: []*salesv1.NewPrice{price(month, 2380, "EUR")},
		Details: &salesv1.ProductDetails{Name: name, Shelf: salesv1.Shelf_SHELF_ON_SALE, ResellerPlanId: plan},
	}
}

// state is whether somebody is a reseller: with which plan, and what stops them.
func (h *shop) state(customer uuid.UUID) string {
	h.t.Helper()
	res, err := h.resellers.ReadReseller(h.ctx, &resellerv1.ReadResellerRequest{Id: customer.String()})
	if connect.CodeOf(err) == connect.CodeNotFound {
		return "none"
	}
	h.ok("read a reseller", err)
	out := res.GetReseller().GetPlan().GetName()
	if res.GetReseller().GetSold() {
		out += ", sold"
	}
	for _, s := range res.GetReseller().GetStops() {
		out += ", " + strings.ToLower(strings.TrimPrefix(s.GetKind().String(), "RESELLER_STOP_KIND_"))
	}
	return out
}

func TestProductForResellers(t *testing.T) {
	h := newShop(t)
	ten, fifty := h.resellerPlan("Ten", 10), h.resellerPlan("Fifty", 50)

	// What it takes, and what it cannot have.
	for what, c := range map[string]struct {
		change func(d *salesv1.CreateProductRequest)
		words  string
	}{
		"without a plan":            {func(r *salesv1.CreateProductRequest) { r.Details.ResellerPlanId = "" }, "choose the plan for resellers"},
		"with a plan for a project": {func(r *salesv1.CreateProductRequest) { r.Details.PlanId = h.plan.String() }, "only hosting has a plan"},
		"done by people":            {func(r *salesv1.CreateProductRequest) { r.Details.ByHand = true }, "a program does this"},
		"hosting with one": {func(r *salesv1.CreateProductRequest) {
			r.Kind, r.Details.PlanId = salesv1.ProductKind_PRODUCT_KIND_HOSTING, h.plan.String()
		}, "only what makes somebody a reseller has a plan for resellers"},
	} {
		r := reselling("X", ten)
		c.change(r)
		_, err := h.s.CreateProduct(h.ctx, r)
		h.code(what, err, connect.CodeInvalidArgument, c.words)
	}
	_, err := h.s.CreateProduct(h.ctx, reselling("X", uuid.NewString()))
	h.code("with a plan that is gone", err, connect.CodeFailedPrecondition, "not there any more")
	made, err := h.s.CreateProduct(h.ctx, reselling("Reseller 10", ten))
	h.ok("make the product", err)
	p := made.GetProduct()
	if p.GetResellerPlanId() != ten || p.GetResellerPlanName() != "Ten" || p.GetPlanId() != "" {
		t.Errorf("the product is %v", p)
	}
	_, err = h.resellers.RemoveResellerPlan(h.ctx, &resellerv1.RemoveResellerPlanRequest{Id: ten})
	h.code("remove a plan that is sold", err, connect.CodeFailedPrecondition, "a product comes with this plan")

	// By hand, the staff make somebody a reseller with it.
	_, err = h.s.StartSubscription(h.ctx, h.start(p, h.project.String()))
	h.code("for a project", err, connect.CodeInvalidArgument, "is not about a project")
	sub := h.give(p, "")
	if sub.GetResellerPlanName() != "Ten" || sub.GetKind() != salesv1.ProductKind_PRODUCT_KIND_RESELLING {
		t.Errorf("they have %v", sub)
	}
	if got := h.state(h.customer); got != "Ten, sold" {
		t.Fatalf("with the product, they are %q", got)
	}
	_, err = h.s.StartSubscription(h.ctx, h.start(p, ""))
	h.code("twice", err, connect.CodeFailedPrecondition, "a reseller by another product already")
	_, err = h.resellers.SetResellerPlan(h.ctx, &resellerv1.SetResellerPlanRequest{Id: h.customer.String(), PlanId: fifty})
	h.code("another plan past the product", err, connect.CodeFailedPrecondition, "they are a reseller by a product")
	_, err = h.resellers.EndReseller(h.ctx, &resellerv1.EndResellerRequest{Id: h.customer.String()})
	h.code("end it past the product", err, connect.CodeFailedPrecondition, "they are a reseller by a product")
	d := &salesv1.ProductDetails{Name: "Reseller 10", Shelf: salesv1.Shelf_SHELF_ON_SALE, ResellerPlanId: fifty}
	_, err = h.s.UpdateProduct(h.ctx, &salesv1.UpdateProductRequest{Id: p.GetId(), Details: d})
	h.code("another plan for a product that somebody has", err, connect.CodeFailedPrecondition, "customers have this product, and with it the plan")

	// Without customers, the end is the end.
	h.end(sub.GetId(), false)
	if got := h.state(h.customer); got != "none" {
		t.Errorf("after the end, they are %q", got)
	}
	_, err = h.s.UpdateProduct(h.ctx, &salesv1.UpdateProductRequest{Id: p.GetId(), Details: d})
	h.ok("another plan once nobody has it", err)

	// With one, they stay a reseller who changes nothing, and the staff hear of it.
	sub = h.give(p, "")
	theirs := h.one(`INSERT INTO organizations (name, kind, reseller_id) VALUES ('Berta', 'customer', $1) RETURNING id`, h.customer)
	h.told = nil
	if d := h.end(sub.GetId(), false); d["still_has_customers"] != "1" {
		t.Errorf("the audit log says %v", d)
	}
	if got := h.state(h.customer); got != "Fifty, ended" {
		t.Errorf("after the end, they are %q", got)
	}
	if len(h.told) != 1 || !strings.Contains(h.told[0], "is no reseller any more, and still has a customer") || !strings.Contains(h.told[0], "https://panel.example.com/console/customers") {
		t.Errorf("the staff hear %q", h.told)
	}
	// With the product again, they go on.
	sub = h.give(p, "")
	if got := h.state(h.customer); got != "Fifty, sold" {
		t.Errorf("with the product again, they are %q", got)
	}
	// Or the host lets them have a plan without one.
	h.end(sub.GetId(), false)
	_, err = h.resellers.SetResellerPlan(h.ctx, &resellerv1.SetResellerPlanRequest{Id: h.customer.String(), PlanId: ten})
	h.ok("give them a plan without a product", err)
	if got := h.state(h.customer); got != "Ten" {
		t.Errorf("with a plan of the host's, they are %q", got)
	}
	// One whom the host made a reseller buys it: then the product says what they may have.
	h.give(p, "")
	if got := h.state(h.customer); got != "Fifty, sold" {
		t.Errorf("after they bought it, they are %q", got)
	}
	// A reseller's customer cannot have one.
	_, err = h.s.StartSubscription(h.ctx, &salesv1.StartSubscriptionRequest{CustomerId: theirs.String(), ProductId: p.GetId(), PriceId: p.GetPrices()[0].GetId()})
	h.code("a reseller below a reseller", err, connect.CodeFailedPrecondition, "a reseller looks after Berta")
}
