// SPDX-License-Identifier: AGPL-3.0-only

package shop

import (
	"fmt"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yacineoualid/innkeeper/internal/sellers"
	"github.com/yacineoualid/innkeeper/internal/store/storetest"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"

	billingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/billing/v1"
	salesv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/sales/v1"
	shopv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/shop/v1"
	"github.com/yacineoualid/innkeeper/internal/billing"
	"github.com/yacineoualid/innkeeper/internal/mailer"
	"github.com/yacineoualid/innkeeper/internal/pay/stripe/stripetest"
)

// Cards with something strange about them, as Stripe has them for tests.
const (
	riskyCard   = "4000000000009235"
	wrongCode   = "4000000000000101"
	foreignCard = "4000001240000000"
	prepaidCard = "5105105105105100"
)

func (h *openShop) looks(l shopv1.ShopLooks) {
	h.t.Helper()
	_, err := h.s.SetShop(h.ctx, &shopv1.SetShopRequest{Settings: &shopv1.ShopSettings{Open: true, Looks: l}})
	h.ok("say which orders wait", err)
}

// somebody orders with a card, comes back from paying, and returns the order.
func (h *openShop) somebody(name, card string, change func(*salesv1.Buyer)) (token string) {
	h.t.Helper()
	b := anna()
	b.Name, b.Email = name, strings.ToLower(name)+"@example.com"
	if change != nil {
		change(b)
	}
	token = h.withSite(h.small, "en", b)
	h.pays(token, card)
	h.finish(token)
	return token
}

func (h *openShop) listed(token string) *shopv1.Order {
	h.t.Helper()
	res, err := h.s.ListOrders(h.ctx, &shopv1.ListOrdersRequest{})
	h.ok("list the orders", err)
	i := slices.IndexFunc(res.GetOrders(), func(o *shopv1.Order) bool { return o.GetId() == h.row(token).ID.String() })
	if i < 0 {
		h.t.Fatal("the order is not on the list")
	}
	return res.GetOrders()[i]
}

func (h *openShop) tend() {
	h.t.Helper()
	h.ok("look after the orders", h.s.Tend(h.t.Context()))
}

func (h *openShop) nothingMade(token string) {
	h.t.Helper()
	if n := h.count(`SELECT (SELECT count(*) FROM organizations WHERE id = $1) + (SELECT count(*) FROM invoices WHERE id = $2)`, h.row(token).CustomerID, h.row(token).InvoiceID); n != 0 {
		h.t.Errorf("a customer or a bill was made")
	}
}

// TestOrderWaits: an order with something strange about it is nobody's until one of the staff says
// yes, and then goes on as any other.
func TestOrderWaits(t *testing.T) {
	h := newShop(t)
	host := withHost(h)
	token := h.somebody("Mallory", riskyCard, nil)
	h.state(token, orderReview)
	h.nothingMade(token)
	if len(h.told) != 1 || !strings.Contains(h.told[0], "waits for you") || !strings.Contains(h.lastTold, "Stripe takes this payment for more dangerous") || !strings.Contains(h.lastTold, "/console/sales/orders") {
		t.Errorf("the staff hear %q: %s", h.told, h.lastTold)
	}
	sent := h.post()
	if len(sent) != 1 || !strings.Contains(sent[0].Text, "somebody here looks at it") || strings.Contains(sent[0].Text, "Stripe") || strings.Contains(sent[0].Subject, "confirm") || len(sent[0].Files) != 0 {
		t.Errorf("whoever ordered reads %+v", sent)
	}
	p := h.finish(token)
	if p.GetState() != shopv1.OrderState_ORDER_STATE_REVIEW || p.GetHostEmail() == "" || p.GetAccount() != 0 || p.GetRefusal() != "" {
		t.Errorf("the page has %v", p)
	}
	// Looking again and again changes nothing.
	h.news()
	h.now = h.now.Add(12 * time.Hour)
	h.tend()
	h.state(token, orderReview)
	if len(h.told) != 1 || len(h.post()) != 0 {
		t.Errorf("told again: %q", h.told)
	}
	o := h.listed(token)
	if o.GetState() != shopv1.OrderState_ORDER_STATE_REVIEW || len(o.GetSigns()) != 1 || o.GetEmail() != "mallory@example.com" || o.GetAddress() != "Backstraße 2, 80331 München, Germany" ||
		o.GetReviewUntil().AsTime().Sub(o.GetReviewSince().AsTime()) != refuseAfter || !slices.Equal(o.GetKnownBy(), []shopv1.UnwelcomeKind{shopv1.UnwelcomeKind_UNWELCOME_KIND_EMAIL, shopv1.UnwelcomeKind_UNWELCOME_KIND_CARD, shopv1.UnwelcomeKind_UNWELCOME_KIND_DOMAIN}) {
		t.Errorf("the staff see %v", o)
	}
	// Those that wait stand first, whatever came since.
	h.somebody("Berta", goodCard, nil)
	if res, err := h.s.ListOrders(h.ctx, &shopv1.ListOrdersRequest{}); err != nil || res.GetOrders()[0].GetId() != o.GetId() {
		t.Errorf("the first is %v, %v", res.GetOrders()[0], err)
	}

	_, err := h.s.AcceptOrder(h.ctx, &shopv1.AcceptOrderRequest{Id: o.GetId()})
	h.ok("accept it", err)
	h.state(token, orderAccepted)
	if h.owed(token) != 0 || h.count(`SELECT count(*) FROM orders WHERE id = $1 AND decided_by IS NOT NULL AND paid_at IS NOT NULL`, o.GetId()) != 1 {
		t.Errorf("%d are owed", h.owed(token))
	}
	h.ok("make the site", h.s.MakeSites(t.Context()))
	if len(host.made) != 2 { // and Berta's
		t.Errorf("%d sites are made", len(host.made))
	}
	if sent := h.post(); !slices.ContainsFunc(sent, func(m mailer.Email) bool {
		return m.To == "mallory@example.com" && strings.Contains(m.Subject, "Your order") && len(m.Files) > 0
	}) {
		t.Errorf("sent %v", sent)
	}
	_, err = h.s.AcceptOrder(h.ctx, &shopv1.AcceptOrderRequest{Id: o.GetId()})
	h.code("accept it again", err, connect.CodeFailedPrecondition, "does not wait any more")
	_, err = h.s.RefuseOrder(h.ctx, &shopv1.RefuseOrderRequest{Id: o.GetId()})
	h.code("refuse it now", err, connect.CodeFailedPrecondition, "does not wait any more")
	shop, err := h.s.ReadShop(h.ctx, &shopv1.ReadShopRequest{})
	h.ok("read the shop", err)
	if shop.GetLookedAt() != 1 || shop.GetLookedAtAccepted() != 1 {
		t.Errorf("%d waited, and %d were accepted", shop.GetLookedAt(), shop.GetLookedAtAccepted())
	}
	if got := h.count(`SELECT count(*) FROM audit_events WHERE action IN ('shop.order_waits', 'shop.order_let_in', 'shop.order_accepted') AND details->>'order' = $1`, h.row(token).Number); got != 3 {
		t.Errorf("%d entries in the audit log", got)
	}
}

// TestWhichOrdersWait: with the host's choices, and cards that are strange only together.
func TestWhichOrdersWait(t *testing.T) {
	h := newShop(t)
	withHost(h)
	ireland := func(b *salesv1.Buyer) { b.Address.Country, b.Address.City = "IE", "Dublin" }
	wait := func(name, card string, change func(*salesv1.Buyer), want string) string {
		t.Helper()
		token := h.somebody(name, card, change)
		if got := h.row(token).State; got != want {
			t.Errorf("%s: %s, want %s: %q", name, got, want, h.row(token).Signs)
		}
		return token
	}
	wait("Code", wrongCode, nil, orderReview)
	wait("Foreign", foreignCard, nil, orderAccepted)
	wait("Prepaid", prepaidCard, nil, orderReview) // it is from the USA, too
	wait("Day", goodCard, func(b *salesv1.Buyer) { b.Email = "day@mailinator.com" }, orderReview)
	wait("Ire", goodCard, ireland, orderAccepted)
	wait("Debit", goodDebit, nil, orderAccepted)
	// The third one with the same card within a day.
	h.somebody("One", goodCard, nil)
	third := wait("Two", goodCard, nil, orderReview)
	if s := h.row(third).Signs; len(s) != 1 || !strings.Contains(s[0], "same card") {
		t.Errorf("the signs are %q", s)
	}
	h.now = h.now.Add(25 * time.Hour)
	wait("Later", goodCard, nil, orderAccepted)

	h.looks(shopv1.ShopLooks_SHOP_LOOKS_NONE)
	wait("Risk", riskyCard, nil, orderAccepted)
	h.looks(shopv1.ShopLooks_SHOP_LOOKS_ALL)
	all := wait("Fine", foreignCard, nil, orderReview)
	if s := h.row(all).Signs; len(s) != 1 || !strings.Contains(s[0], "You look at every first order") {
		t.Errorf("the signs are %q", s)
	}
	if s, err := settings(t.Context(), h.st.Queries(), h.one("SELECT seller_id FROM brands WHERE host IS NULL")); err != nil || s.GetLooks() != shopv1.ShopLooks_SHOP_LOOKS_ALL {
		t.Errorf("the settings are %v, %v", s, err)
	}
	// An order that somebody pays by transfer waits for that already.
	transfer := h.begins("en", empty, "", func(p *shopv1.PlaceOrderRequest) { p.Transfer, p.KeepText = true, "" }).GetToken()
	h.state(transfer, orderWaiting)
}

// TestThirdFromThere counts by the connection: one address, or 64 bits with IPv6.
func TestThirdFromThere(t *testing.T) {
	h := newShop(t)
	withHost(h)
	h.stripe.Lack("charge_read") // Stripe may not say how often somebody tried
	for i, c := range []struct{ ip, card, want string }{
		{"203.0.113.7", goodCard, orderAccepted},
		{"203.0.113.7", foreignCard, orderAccepted},
		{"203.0.113.8", goodDebit, orderAccepted},
		{"203.0.113.7", goodDebit, orderReview},
		{"2001:db8:0:1::1", goodDebit, orderAccepted},
		{"2001:db8:0:1::2", goodDebit, orderAccepted},
		{"2001:db8:0:2::3", goodDebit, orderAccepted},
		{"2001:db8:0:1:9::4", goodDebit, orderReview},
	} {
		b := anna()
		b.Name, b.Email = fmt.Sprint("N", i), fmt.Sprintf("n%d@example.com", i)
		token := h.withSite(h.small, "en", b)
		h.exec(`UPDATE orders SET ip = $1::inet WHERE id = $2`, c.ip, h.row(token).ID)
		h.pays(token, c.card)
		h.finish(token)
		if got := h.row(token).State; got != c.want {
			t.Errorf("number %d, from %s: %s, want %s: %q", i, c.ip, got, c.want, h.row(token).Signs)
		}
	}
	// Whoever orders twice is no crowd.
	for _, email := range []string{"same@example.com", "other@example.com", "SAME@example.com"} {
		again := h.withSite(h.small, "en", func() *salesv1.Buyer { b := anna(); b.Email = email; return b }())
		h.exec(`UPDATE orders SET ip = '198.51.100.1' WHERE id = $1`, h.row(again).ID)
		h.pays(again, goodDebit)
		h.finish(again)
		h.state(again, orderAccepted)
	}
}

// TestRefuse: the money goes back at once, and what was entered is forgotten after a week.
func TestRefuse(t *testing.T) {
	h := newShop(t)
	withHost(h)
	token := h.somebody("Mallory", riskyCard, nil)
	h.post()
	o := h.row(token)
	res, err := h.s.RefuseOrder(h.ctx, &shopv1.RefuseOrderRequest{Id: o.ID.String(), Reason: "A stolen card", Unwelcome: []shopv1.UnwelcomeKind{shopv1.UnwelcomeKind_UNWELCOME_KIND_EMAIL, shopv1.UnwelcomeKind_UNWELCOME_KIND_CARD}})
	h.ok("refuse it", err)
	if res.GetLater() || len(h.stripe.Refunds()) != 1 {
		t.Errorf("the money is not on its way back: %v, %v", res, h.stripe.Refunds())
	}
	h.nothingMade(token)
	h.state(token, orderRefused)
	if l := h.listed(token); l.GetMoneyBack() != shopv1.OrderMoney_ORDER_MONEY_DONE || l.GetEmail() != "" {
		t.Errorf("the staff see %v", l)
	}
	if p := h.finish(token); p.GetState() != shopv1.OrderState_ORDER_STATE_REFUSED {
		t.Errorf("the page has %v", p)
	}
	sent := h.post()
	if len(sent) != 1 || sent[0].To != "mallory@example.com" || !strings.Contains(sent[0].Text, "could not accept") || !strings.Contains(sent[0].Text, "All of your money goes back") || strings.Contains(sent[0].Text, "stolen") {
		t.Errorf("sent %v", sent)
	}
	// Once more, whoever asks.
	for range 3 {
		h.now = h.now.Add(time.Hour)
		h.tend()
	}
	if n := len(h.stripe.Refunds()); n != 1 {
		t.Errorf("it went back %d times", n)
	}

	// They do not get in again: neither with the address, nor with the card under another name.
	b := anna()
	b.Name, b.Email = "Mallory", "MALLORY@example.com"
	_, err = h.s.PlaceOrder(h.stranger(), order(h.ask(h.small, "", "de", b)))
	h.code("order with the same address", err, connect.CodeFailedPrecondition, "wir können hier keine Bestellung von Ihnen annehmen")
	h.looks(shopv1.ShopLooks_SHOP_LOOKS_NONE)
	other := h.somebody("Innocent", riskyCard, nil)
	h.state(other, orderReview)
	if s := h.row(other).Signs; len(s) != 1 || !strings.Contains(s[0], "on your list") {
		t.Errorf("the signs are %q", s)
	}

	h.now = h.now.Add(8 * 24 * time.Hour)
	h.tend()
	if o := h.row(token); string(o.Buyer) != "{}" || o.Ip != nil || o.CardID != "" || o.PayerID != nil {
		t.Errorf("after a week, there is %s, %v, %q", o.Buyer, o.Ip, o.CardID)
	}
	if n := h.stripe.Customers(); n != 1 { // the other one was refused only now
		t.Errorf("Stripe still knows %d of them", n)
	}
}

// TestNobodyLooks: the staff are reminded after a day, and after a week the money goes back.
func TestNobodyLooks(t *testing.T) {
	h := newShop(t)
	withHost(h)
	token := h.somebody("Mallory", riskyCard, nil)
	h.post()
	h.now = h.now.Add(25 * time.Hour)
	h.tend()
	h.tend()
	if len(h.told) != 2 || !strings.Contains(h.told[1], "still waits") || !strings.Contains(h.lastTold, "Stripe takes") {
		t.Errorf("the staff heard %q", h.told)
	}
	h.now = h.now.Add(5 * 24 * time.Hour)
	h.tend()
	h.state(token, orderReview)
	h.now = h.now.Add(24 * time.Hour)
	h.tend()
	h.state(token, orderRefused)
	if len(h.told) != 3 || len(h.stripe.Refunds()) != 1 {
		t.Errorf("the staff heard %q, and %d went back", h.told, len(h.stripe.Refunds()))
	}
	if sent := h.post(); len(sent) != 1 || !strings.Contains(sent[0].Text, "could not accept") {
		t.Errorf("sent %v", sent)
	}
	storetest.Happened(t, h.st, "order.waiting order.refused")
}

// TestBuyerCancels before anybody has looked. It works only then.
func TestBuyerCancels(t *testing.T) {
	h := newShop(t)
	withHost(h)
	token := h.somebody("Mallory", riskyCard, nil)
	h.post()
	for range 2 {
		res, err := h.s.CancelOrder(h.stranger(), &shopv1.CancelOrderRequest{Token: token})
		h.ok("cancel it", err)
		if res.GetOrder().GetState() != shopv1.OrderState_ORDER_STATE_REFUSED {
			t.Errorf("it is %v", res.GetOrder())
		}
	}
	if sent := h.post(); len(sent) != 1 || !strings.Contains(sent[0].Subject, "is cancelled") || len(h.stripe.Refunds()) != 1 {
		t.Errorf("sent %v, and %d went back", sent, len(h.stripe.Refunds()))
	}
	fine := h.somebody("Berta", goodCard, nil)
	_, err := h.s.CancelOrder(h.stranger(), &shopv1.CancelOrderRequest{Token: fine})
	h.code("cancel one that is accepted", err, connect.CodeFailedPrecondition, "not waiting any more")
	_, err = h.s.CancelOrder(h.stranger(), &shopv1.CancelOrderRequest{Token: strings.Repeat("0", 32)})
	h.code("cancel none", err, connect.CodeNotFound, "")
}

// TestMoneyDoesNotGoBack: Stripe does not answer, then says no; or the bank does not take it.
func TestMoneyDoesNotGoBack(t *testing.T) {
	h := newShop(t)
	withHost(h)
	refuse := func(token string) *shopv1.RefuseOrderResponse {
		t.Helper()
		res, err := h.s.RefuseOrder(h.ctx, &shopv1.RefuseOrderRequest{Id: h.row(token).ID.String()})
		h.ok("refuse it", err)
		return res
	}
	slow := h.somebody("Slow", riskyCard, nil)
	lost := stripetest.Fault{Call: "POST /v1/refunds", After: true, Status: 502}
	h.stripe.Fail(lost, lost, lost)
	if !refuse(slow).GetLater() {
		t.Error("it says that the money is back")
	}
	h.now = h.now.Add(11 * time.Minute)
	h.tend()
	if m := h.row(slow).MoneyBack; m != backDone || len(h.stripe.Refunds()) != 1 {
		t.Errorf("after the next look, it is %q, with %d refunds", m, len(h.stripe.Refunds()))
	}

	// The host gave a part back at Stripe already, so all of it cannot go.
	part := h.somebody("Part", riskyCard, nil)
	h.ok("give some back there", h.stripe.RefundThere(*h.row(part).PaymentID, 100))
	_, err := h.s.AcceptOrder(h.ctx, &shopv1.AcceptOrderRequest{Id: h.row(part).ID.String()})
	h.code("accept what went back", err, connect.CodeFailedPrecondition, "gave money of it back at Stripe already")
	refuse(part)
	if o := h.row(part); o.MoneyBack != backFailed || !strings.Contains(h.told[len(h.told)-1], "did not go back") || !strings.Contains(h.lastTold, *o.PaymentID) {
		t.Errorf("it is %q (%s), and the staff heard %q", o.MoneyBack, o.MoneyProblem, h.told)
	}

	// The bank sends it back days later.
	late := h.somebody("Late", wrongCode, nil)
	refuse(late)
	refunds := h.stripe.Refunds()
	h.stripe.FailRefund(refunds[len(refunds)-1])
	h.now = h.now.Add(time.Minute)
	h.news()
	if o := h.row(late); o.MoneyBack != backFailed || h.listed(late).GetMoneyProblem() == "" {
		t.Errorf("it is %q", o.MoneyBack)
	}
}

// TestDebitInReview: the money of a debit is not there yet. It goes back once it is, and if it
// never comes, the order is over.
func TestDebitInReview(t *testing.T) {
	h := newShop(t)
	withHost(h)
	h.looks(shopv1.ShopLooks_SHOP_LOOKS_ALL)
	moving := h.somebody("Moving", goodDebit, nil)
	h.state(moving, orderReview)
	res, err := h.s.RefuseOrder(h.ctx, &shopv1.RefuseOrderRequest{Id: h.row(moving).ID.String()})
	h.ok("refuse it", err)
	if !res.GetLater() || h.row(moving).MoneyBack != backDue {
		t.Errorf("it says that the money is back: %v", res)
	}
	h.stripe.Arrive(*h.row(moving).PaymentID)
	h.now = h.now.Add(time.Hour)
	h.tend()
	if m := h.row(moving).MoneyBack; m != backDone {
		t.Errorf("once it is there, it is %q", m)
	}

	bad := h.somebody("Bad", badDebit, nil)
	h.post()
	h.stripe.Arrive(*h.row(bad).PaymentID)
	h.now = h.now.Add(time.Minute)
	h.news()
	h.state(bad, orderDropped)
	if sent := h.post(); len(sent) != 1 || !strings.Contains(sent[0].Text, "did not pay") {
		t.Errorf("sent %v", sent)
	}

	late := h.somebody("Late", badDebit, nil)
	h.stripe.Arrive(*h.row(late).PaymentID)
	_, err = h.s.AcceptOrder(h.ctx, &shopv1.AcceptOrderRequest{Id: h.row(late).ID.String()})
	h.code("accept what was not paid", err, connect.CodeFailedPrecondition, "did not pay it after all")
	h.state(late, orderDropped)
	h.nothingMade(late)

	// One that is refused, and never comes.
	never := h.somebody("Never", badDebit, nil)
	_, err = h.s.RefuseOrder(h.ctx, &shopv1.RefuseOrderRequest{Id: h.row(never).ID.String()})
	h.ok("refuse it", err)
	h.stripe.Arrive(*h.row(never).PaymentID)
	h.now = h.now.Add(time.Hour)
	h.tend()
	if m := h.row(never).MoneyBack; m != "" || len(h.stripe.Refunds()) != 1 {
		t.Errorf("it is %q, and %d went back", m, len(h.stripe.Refunds()))
	}
}

// TestBooksOfAReview: the money of an order that waits for days is not booked as somebody else's
// before it is decided. Then the books and Stripe agree, whatever was decided.
func TestBooksOfAReview(t *testing.T) {
	h := newShop(t)
	withHost(h)
	yes, no := h.somebody("Yes", riskyCard, nil), h.somebody("No", wrongCode, nil)
	entries := func(where string) int64 {
		return h.count(`SELECT count(*) FROM gateway_entries WHERE kind = 'payment' AND ` + where)
	}
	for range 3 {
		h.now = h.now.Add(24 * time.Hour)
		h.news()
	}
	if entries(`booked_at IS NULL`) != 2 {
		t.Fatalf("%d are booked", entries(`booked_at IS NOT NULL`))
	}
	_, err := h.s.AcceptOrder(h.ctx, &shopv1.AcceptOrderRequest{Id: h.row(yes).ID.String()})
	h.ok("accept one", err)
	_, err = h.s.RefuseOrder(h.ctx, &shopv1.RefuseOrderRequest{Id: h.row(no).ID.String()})
	h.ok("refuse the other", err)
	h.now = h.now.Add(time.Hour)
	h.news()
	h.news()
	if entries(`booked_at IS NOT NULL AND NOT elsewhere`) != 1 || entries(`elsewhere`) != 1 {
		t.Errorf("%d are ours, and %d are not", entries(`booked_at IS NOT NULL AND NOT elsewhere`), entries(`elsewhere`))
	}
	if n := h.count(`SELECT coalesce(sum(amount), 0)::bigint FROM ledger_entries WHERE account = 'elsewhere' AND movement_id NOT IN (SELECT id FROM ledger_movements WHERE key LIKE 'opening:%')`); n != 0 {
		t.Errorf("what was refused leaves %d", n)
	}
	if n := h.count(`SELECT (SELECT sum(amount) FROM ledger_entries WHERE account = 'gateway')::bigint - (SELECT (balance->'EUR'->>'has')::bigint FROM payment_services)`); n != 0 {
		t.Errorf("the books and Stripe are %d apart", n)
	}
}

// TestCardTesters: ten refusals end an order, and nobody orders from there for a day.
func TestCardTesters(t *testing.T) {
	h := newShop(t)
	withHost(h)
	token := h.withSite(h.small, "en", anna())
	from := netip.MustParseAddr("203.0.113.7")
	h.exec(`UPDATE orders SET ip = $1::inet`, from.String())
	try := func(n int) {
		for range n {
			if err := h.stripe.Pay(*h.row(token).PaymentID, emptyCard, true); err == nil {
				t.Fatal("the card was not refused")
			}
		}
		h.now = h.now.Add(time.Minute)
		h.news()
	}
	seller, err := sellers.First(t.Context(), h.st.Queries())
	h.ok("read who sells", err)
	may := func(email, ip string) error {
		return h.s.mayOrder(t.Context(), h.st.Queries(), seller, "en", email, netip.MustParseAddr(ip))
	}
	try(9)
	h.state(token, orderOpen)
	if n := h.row(token).Refusals; n != 9 {
		t.Errorf("%d were counted", n)
	}
	h.ok("order from there", may("anna@example.com", "203.0.113.7"))
	try(1)
	h.state(token, orderDropped)
	h.code("order from there", may("anna@example.com", "203.0.113.7"), connect.CodeFailedPrecondition, "write to")
	h.ok("order from elsewhere", may("anna@example.com", "203.0.113.8"))
	h.now = h.now.Add(25 * time.Hour)
	h.ok("order from there a day later", may("anna@example.com", "203.0.113.7"))
}

// TestTookBack: a card with which somebody took a payment back is strange from then on.
func TestTookBack(t *testing.T) {
	h := newShop(t)
	withHost(h)
	first := h.somebody("Mallory", goodCard, nil)
	h.stripe.Dispute(*h.row(first).PaymentID, 1550, "fraudulent", false)
	h.now = h.now.Add(25 * time.Hour)
	h.news()
	second := h.somebody("Innocent", goodCard, nil)
	h.state(second, orderReview)
	if s := h.row(second).Signs; len(s) != 1 || !strings.Contains(s[0], "took a payment back") {
		t.Errorf("the signs are %q", s)
	}
	storetest.Happened(t, h.st, "customer.created subscription.started bill.issued order.accepted payment.received bill.settled payment.taken_back bill.reopened order.waiting")
}

// TestWarnedOrder: a bank warns of a card while an order waits, and of one that was accepted.
func TestWarnedOrder(t *testing.T) {
	h := newShop(t)
	withHost(h)
	waits := h.somebody("Mallory", riskyCard, nil)
	h.told = nil
	h.stripe.Warn(*h.row(waits).PaymentID, "made_with_stolen_card")
	h.news()
	h.stripe.Warn(*h.row(waits).PaymentID, "misc")
	h.news()
	h.state(waits, orderReview)
	if s := h.row(waits).Signs; len(s) != 2 || s[0] != warnedSign || len(h.told) != 1 || !strings.HasPrefix(h.told[0], "Refuse the order") {
		t.Errorf("the signs are %q, and the staff hear %q", s, h.told)
	}

	first := h.somebody("Tilda", goodCard, nil)
	h.state(first, orderAccepted)
	h.told = nil
	h.stripe.Warn(*h.row(first).PaymentID, "made_with_stolen_card")
	h.news()
	if len(h.told) != 1 || !strings.HasPrefix(h.told[0], "A stolen card?") {
		t.Errorf("of one that was accepted, the staff hear %q", h.told)
	}
	h.now = h.now.Add(25 * time.Hour)
	second := h.somebody("Innocent", goodCard, nil)
	h.state(second, orderReview)
	_, err := h.billing.LetWarnedGoOn(h.ctx, &billingv1.LetWarnedGoOnRequest{CustomerId: h.row(first).CustomerID.String()})
	h.ok("all is well with the first", err)
	h.now = h.now.Add(25 * time.Hour)
	third := h.somebody("Third", goodCard, nil)
	h.state(third, orderAccepted)
}

// TestReviewAfterARestore: one of them may have been decided since the backup. So nothing goes
// back by itself, and nobody accepts it before the numbers of bills are clear.
func TestReviewAfterARestore(t *testing.T) {
	h := newShop(t)
	withHost(h)
	token := h.somebody("Mallory", riskyCard, nil)
	if held, err := billing.Hold(t.Context(), h.st.Queries(), h.now); err != nil || !held {
		t.Fatalf("put a backup back: %v, %v", held, err)
	}
	h.now = h.now.Add(9 * 24 * time.Hour)
	h.tend()
	h.state(token, orderReview)
	_, err := h.s.AcceptOrder(h.ctx, &shopv1.AcceptOrderRequest{Id: h.row(token).ID.String()})
	h.code("accept it", err, connect.CodeFailedPrecondition, "Turn them on again first")
	h.state(token, orderReview)
	_, err = h.s.RefuseOrder(h.ctx, &shopv1.RefuseOrderRequest{Id: h.row(token).ID.String()})
	h.ok("refuse it", err)
	if len(h.stripe.Refunds()) != 1 {
		t.Error("the money did not go back")
	}
}

func TestUnwelcome(t *testing.T) {
	h := newShop(t)
	add := func(kind shopv1.UnwelcomeKind, value string, forGood bool) (*shopv1.Unwelcome, error) {
		res, err := h.s.AddUnwelcome(h.ctx, &shopv1.AddUnwelcomeRequest{Kind: kind, Value: value, Reason: "Spam", ForGood: forGood})
		return res.GetUnwelcome(), err
	}
	const email, domain, network, card = shopv1.UnwelcomeKind_UNWELCOME_KIND_EMAIL, shopv1.UnwelcomeKind_UNWELCOME_KIND_DOMAIN, shopv1.UnwelcomeKind_UNWELCOME_KIND_NETWORK, shopv1.UnwelcomeKind_UNWELCOME_KIND_CARD
	for _, bad := range []struct {
		kind  shopv1.UnwelcomeKind
		value string
	}{{email, "mallory"}, {email, ""}, {domain, "gmail.com"}, {domain, "co.uk"}, {domain, "x y.com"}, {network, "somewhere"}, {network, "0.0.0.0/0"}, {network, "10.0.0.0/8"}, {network, "2001::/16"}, {card, "abc"}, {0, "x"}} {
		if u, err := add(bad.kind, bad.value, false); connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("%v %q: %v, %v", bad.kind, bad.value, u, err)
		}
	}
	for _, c := range []struct {
		kind        shopv1.UnwelcomeKind
		value, want string
		forGood     bool
	}{
		{email, " Mallory@Example.com ", "mallory@example.com", false},
		{domain, "@evil.example", "evil.example", true},
		{network, "203.0.113.9/24", "203.0.113.0/24", false},
		{network, "2001:db8:1:2:3::4", "2001:db8:1:2::/64", false},
		{network, "198.51.100.7", "198.51.100.7", false},
	} {
		u, err := add(c.kind, c.value, c.forGood)
		h.ok("add "+c.value, err)
		if u.GetValue() != c.want || (u.GetEndsAt() == nil) != c.forGood {
			t.Errorf("%q became %v", c.value, u)
		}
	}
	find := func(email, ip string) bool {
		t.Helper()
		var from *netip.Addr
		if ip != "" {
			a := netip.MustParseAddr(ip)
			from = &a
		}
		no, err := h.s.unwelcome(t.Context(), h.st.Queries(), h.one("SELECT seller_id FROM brands WHERE host IS NULL"), email, from, "")
		h.ok("look somebody up", err)
		return no
	}
	for _, c := range []struct {
		email, ip string
		want      bool
	}{
		{"MALLORY@example.com", "", true},
		{"anna@example.com", "", false},
		{"x@evil.example", "", true},
		{"x@mail.evil.example", "", true},
		{"x@notevil.example", "", false},
		{"a@example.com", "203.0.113.200", true},
		{"a@example.com", "203.0.114.1", false},
		{"a@example.com", "2001:db8:1:2:ffff::1", true},
		{"a@example.com", "2001:db8:1:3::1", false},
		{"", "198.51.100.7", true},
	} {
		if got := find(c.email, c.ip); got != c.want {
			t.Errorf("%q from %q: %v", c.email, c.ip, got)
		}
	}
	list, err := h.s.ListUnwelcome(h.ctx, &shopv1.ListUnwelcomeRequest{})
	h.ok("list them", err)
	if len(list.GetUnwelcome()) != 5 || list.GetUnwelcome()[0].GetReason() != "Spam" {
		t.Errorf("the list is %v", list)
	}
	// The same one again is still one, and ends anew.
	if _, err := add(email, "mallory@example.com", true); err != nil || h.count(`SELECT count(*) FROM unwelcome WHERE kind = 'email' AND ends_at IS NULL`) != 1 {
		t.Errorf("add one again: %v", err)
	}
	h.now = h.now.AddDate(1, 0, 1)
	h.tend()
	if !find("mallory@example.com", "") || find("a@example.com", "203.0.113.200") || h.count(`SELECT count(*) FROM unwelcome`) != 2 {
		t.Error("after a year, the wrong ones are there")
	}
	id := h.one(`SELECT id FROM unwelcome WHERE kind = 'email'`).String()
	_, err = h.s.RemoveUnwelcome(h.ctx, &shopv1.RemoveUnwelcomeRequest{Id: id})
	h.ok("take one off", err)
	if find("mallory@example.com", "") {
		t.Error("they are still unwelcome")
	}
	for _, id := range []string{id, uuid.NewString(), "x"} {
		_, err = h.s.RemoveUnwelcome(h.ctx, &shopv1.RemoveUnwelcomeRequest{Id: id})
		h.code("take one off that is gone", err, connect.CodeNotFound, "not on the list")
	}
}

// TestVoucherOfAReview: an order that waits keeps its voucher, however long, until it is refused.
func TestVoucherOfAReview(t *testing.T) {
	h := newShop(t)
	withHost(h)
	_, err := h.sales.CreateVoucher(h.ctx, &salesv1.CreateVoucherRequest{Voucher: &salesv1.Voucher{Code: "once", Kind: salesv1.VoucherKind_VOUCHER_KIND_PERCENT, Percent: 5000, Periods: 1, MostUses: 1}})
	h.ok("make a voucher", err)
	token := h.places(h.small, "once", "en", anna()).GetToken()
	h.pays(token, riskyCard)
	h.finish(token)
	h.state(token, orderReview)
	h.now = h.now.Add(2 * time.Hour)
	if _, q := h.ask(h.small, "once", "en", nil); q.GetVoucherProblem() == "" {
		t.Error("somebody else can use it")
	}
	_, err = h.s.RefuseOrder(h.ctx, &shopv1.RefuseOrderRequest{Id: h.row(token).ID.String()})
	h.ok("refuse it", err)
	if _, q := h.ask(h.small, "once", "en", nil); q.GetVoucherProblem() != "" {
		t.Errorf("nobody can use it: %s", q.GetVoucherProblem())
	}
}

// TestPricesThatCost: whoever asks for many prices with a tax of the USA waits.
func TestPricesThatCost(t *testing.T) {
	h := newShop(t)
	b := anna()
	b.Address = &salesv1.PostalAddress{Lines: []string{"1 Main Street"}, Postcode: "10001", City: "New York", Region: "NY", Country: "US"}
	var err error
	n := 0
	for ; err == nil && n < 100; n++ {
		_, err = h.s.Quote(h.stranger(), &shopv1.QuoteRequest{PriceId: h.small, Language: "en", Buyer: b})
	}
	h.code("ask very often", err, connect.CodeResourceExhausted, "too many prices")
	if n != 31 {
		t.Errorf("after %d", n)
	}
	h.ask(h.small, "", "en", anna()) // others cost nothing
}
