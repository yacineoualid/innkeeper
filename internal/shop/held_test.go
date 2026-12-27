// SPDX-License-Identifier: AGPL-3.0-only

package shop

import (
	"strings"
	"testing"

	"connectrpc.com/connect/v2"

	billingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/billing/v1"
	shopv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/shop/v1"
	"github.com/yacineoualid/innkeeper/internal/billing"
)

// TestShopAfterARestore: the numbers of the bills since the backup are not known. So the shop is
// closed, whoever was just paying is not a customer yet, and nothing is taken back, until somebody
// has looked at them.
func TestShopAfterARestore(t *testing.T) {
	h := newShop(t)
	withHost(h)
	transfer := h.begins("en", empty, "", func(p *shopv1.PlaceOrderRequest) { p.Transfer, p.KeepText = true, "" }).GetToken()
	paying := h.withSite(h.small, "en", carl())
	h.pays(paying, goodCard)
	bills := func() int64 { return h.count(`SELECT count(*) FROM invoices`) }
	if bills() != 1 {
		t.Fatalf("there are %d bills", bills())
	}
	if held, err := billing.Hold(t.Context(), h.st.Queries(), h.now); err != nil || !held {
		t.Fatalf("put a backup back: %v, %v", held, err)
	}
	h.ok("ask what was paid since", billing.Missed(t.Context(), h.st.Queries(), h.now))

	front, err := h.s.ReadShopfront(h.stranger(), &shopv1.ReadShopfrontRequest{})
	if err != nil || front.GetOpen() {
		t.Errorf("the shop is open: %v", err)
	}
	if s := h.finish(paying).GetState(); s != shopv1.OrderState_ORDER_STATE_MOVING {
		t.Errorf("whoever just paid sees %s", s)
	}
	h.pass(20)
	h.ok("look after the orders", h.s.Tend(t.Context()))
	h.state(paying, orderMoving)
	h.state(transfer, orderWaiting)
	if bills() != 1 {
		t.Errorf("there are %d bills", bills())
	}
	shop, err := h.s.ReadShop(h.ctx, &shopv1.ReadShopRequest{})
	h.ok("read the shop", err)
	found := false
	for _, n := range shop.GetNeeds() {
		found = found || !n.GetMet() && strings.Contains(n.GetMissing(), "put back from a backup")
	}
	if !found {
		t.Errorf("it does not say what is missing: %v", shop.GetNeeds())
	}
	_, err = h.s.SetShop(h.ctx, &shopv1.SetShopRequest{Settings: &shopv1.ShopSettings{Open: true}})
	h.code("open it again", err, connect.CodeFailedPrecondition, "something is missing")

	_, err = h.billing.SetAutomaticBilling(h.ctx, &billingv1.SetAutomaticBillingRequest{Automatic: true, LeadDays: 7})
	h.ok("turn bills on again", err)
	h.ok("look after the orders", h.s.Tend(t.Context()))
	h.state(paying, orderAccepted)
	h.state(transfer, orderLapsed)
	if n := h.owed(paying); n != 0 || bills() != 3 {
		t.Errorf("%d are owed, and there are %d bills", n, bills())
	}
	h.exec(`UPDATE nodes SET last_seen_at = $1`, h.now)
	h.set(true, false)
}
