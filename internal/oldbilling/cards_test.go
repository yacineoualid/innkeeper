// SPDX-License-Identifier: AGPL-3.0-only

package oldbilling

import (
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"

	billingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/billing/v1"
	oldbillingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/oldbilling/v1"
	"github.com/yacineoualid/innkeeper/internal/billing"
	"github.com/yacineoualid/innkeeper/internal/migrate/whmcstest"
	"github.com/yacineoualid/innkeeper/internal/pay/stripe/stripetest"
)

func (h *harness) askCards(p *program, secret string) error {
	h.t.Helper()
	_, err := h.s.AskOldCards(h.ctx, &oldbillingv1.AskOldCardsRequest{Url: p.URL, Identifier: "id", Secret: secret})
	return err
}

// TestCards: whoever is here pays with the card that they have saved, if Stripe has it. And back again, WHMCS goes on with it.
func TestCards(t *testing.T) {
	var host *whmcstest.Host
	h, _, _ := one(t, func(made *whmcstest.Host) {
		host = made
		for n := 2; n <= 7; n++ {
			c := host.Clients[0]
			c.ID, c.Email = n, number(int64(n))+"@shoes.example"
			host.Clients = append(host.Clients, c)
		}
	})
	p := h.program(host)
	h.code("before anybody is here", h.askCards(p, "very-secret"), connect.CodeFailedPrecondition, "nobody is here yet")
	h.exec(`UPDATE old_billings SET answers = '{"everybody": true}'`)
	h.comes()
	h.allCame()
	h.code("without Stripe", h.askCards(p, "very-secret"), connect.CodeFailedPrecondition, "connect Stripe first")
	stripe := stripetest.New(func() time.Time { return h.now })
	srv := httptest.NewServer(stripe)
	t.Cleanup(srv.Close)
	h.stripeAt(srv.URL)
	_, err := h.billing.ConnectGateway(h.ctx, &billingv1.ConnectGatewayRequest{Service: "stripe", PublicKey: stripetest.RealPublic, SecretKey: stripetest.RealKey})
	h.ok("connect Stripe", err)

	card := "RemoteCreditCard"
	one, ones := stripe.Existing(true, "4242424242424242")
	two, twos := stripe.Existing(true, "4000000000009235", "4242424242424242")
	three, threes := stripe.Existing(true, "4242424242424242")
	token := func(customer, method string) string {
		return `{"customer":"` + customer + `","method":"` + method + `"}`
	}
	host.Methods = []whmcstest.Method{
		{Client: 1, Type: card, Gateway: "stripe", Token: token(one, ones[0]), Last4: "4242", Ends: "12/29"},
		// The first one is gone at Stripe, and the second one is there.
		{Client: 2, Type: "RemoteBankAccount", Gateway: "gocardless", Token: "MD123456789"},
		{Client: 2, Type: card, Gateway: "stripe", Token: token(two, "pm_gone"), Last4: "1111", Ends: "12/29"},
		{Client: 2, Type: card, Gateway: "stripe", Token: token(two, twos[0]), Last4: "9235", Ends: "12/29"},
		{Client: 3, Type: "CreditCard", Last4: "4242", Ends: "12/29"},
		{Client: 4, Type: card, Gateway: "stripe", Token: token("cus_none", "pm_none"), Last4: "4242", Ends: "12/29"},
		{Client: 5, Type: card, Gateway: "stripe", Token: token(one, ones[0]), Last4: "4242", Ends: "12/29"},
		{Client: 6, Type: card, Gateway: "paypal", Token: token(two, twos[1])},
		{Client: 7, Type: "RemoteBankAccount", Gateway: "stripe", Token: token(three, threes[0]), Bank: "A bank"},
	}
	h.ok("ask", h.askCards(p, "very-secret"))
	if c := h.day().GetCards(); !c.GetAsking() || c.GetUnasked() != 7 || c.GetClients() != 7 || c.GetUrl() != p.URL {
		t.Errorf("at first: %v", c)
	}
	if n := h.number(`SELECT count(*) FROM old_cards WHERE position('very-secret'::bytea in key_sealed) > 0`); n != 0 {
		t.Error("the key is there for everybody to read")
	}
	h.ok("a round", h.s.CardRound(t.Context()))
	c := h.day().GetCards()
	if c.GetAsking() || c.GetProblem() != "" || c.GetUnasked() != 0 || c.GetKept() != 2 || c.GetThere() != 0 || c.GetNone() != 0 || c.GetElsewhere() != 3 || c.GetGone() != 1 || c.GetTaken() != 1 || !c.GetAskedAt().AsTime().Equal(h.now) {
		t.Errorf("after that: %v", c)
	}
	if n := h.number(`SELECT count(*) FROM old_cards WHERE key_sealed IS NOT NULL`); n != 0 {
		t.Error("the key is there still")
	}
	what := map[uint64]oldbillingv1.OldCard{}
	for _, m := range h.movers(oldbillingv1.OldMoverState_OLD_MOVER_STATE_HERE) {
		what[m.GetNumber()] = m.GetCard()
	}
	if what[1] != oldbillingv1.OldCard_OLD_CARD_KEPT || what[2] != oldbillingv1.OldCard_OLD_CARD_KEPT || what[3] != oldbillingv1.OldCard_OLD_CARD_ELSEWHERE || what[4] != oldbillingv1.OldCard_OLD_CARD_GONE || what[5] != oldbillingv1.OldCard_OLD_CARD_TAKEN || what[7] != oldbillingv1.OldCard_OLD_CARD_ELSEWHERE {
		t.Errorf("each of them: %v", what)
	}
	if got := h.text(`SELECT string_agg(w.last4 || ' ' || p.payer_id, ', ' ORDER BY w.last4) FROM ways_to_pay w JOIN payers p ON p.customer_id = w.customer_id`); got != "4242 "+one+", 9235 "+two {
		t.Errorf("they pay with %s", got)
	}

	// Asked again, only those are asked for of whom nothing has come. WHMCS stops in the middle, and it says so.
	asked := p.times()
	h.ok("ask again", h.askCards(p, "wrong"))
	h.ok("a round", h.s.CardRound(t.Context()))
	if c = h.day().GetCards(); c.GetProblem() != "WHMCS says: Authentication Failed." || c.GetUnasked() != 5 || c.GetKept() != 2 || p.times() != asked+1 {
		t.Errorf("with a wrong key, after %d times: %v", p.times()-asked, c)
	}
	h.ok("ask again", h.askCards(p, "very-secret"))
	_, err = h.s.StopAskingOldCards(h.ctx, &oldbillingv1.StopAskingOldCardsRequest{})
	h.ok("stop", err)
	asked = p.times()
	h.ok("a round", h.s.CardRound(t.Context()))
	if c = h.day().GetCards(); c.GetProblem() != "Somebody stopped it." || c.GetAsking() || p.times() != asked {
		t.Errorf("stopped: %v", c)
	}
	// Stopped in the middle, what was asked for is written down.
	stopAt := func(at int) {
		p.has(0, func(n int) {
			if n == at {
				if _, err := h.s.StopAskingOldCards(h.ctx, &oldbillingv1.StopAskingOldCardsRequest{}); err != nil {
					t.Error(err)
				}
			}
		})
	}
	h.ok("ask again", h.askCards(p, "very-secret"))
	stopAt(asked + 2) // the rest is asked for at once: that is the end, and somebody has stopped it all the same
	h.ok("a round", h.s.CardRound(t.Context()))
	if c = h.day().GetCards(); c.GetProblem() != "Somebody stopped it." || c.GetUnasked() != 0 {
		t.Errorf("stopped at the end: %v", c)
	}
	asked = p.times()
	h.ok("ask again", h.askCards(p, "very-secret"))
	stopAt(asked + 1)
	h.ok("a round", h.s.CardRound(t.Context()))
	p.has(0, nil)
	if c = h.day().GetCards(); c.GetProblem() != "Somebody stopped it." || c.GetUnasked() != 4 || p.times() != asked+1 {
		t.Errorf("stopped after %d: %v", p.times()-asked, c)
	}
	host.Methods = host.Methods[:len(host.Methods)-1]
	asked = p.times()
	stripe.Lack("payment_method_read")
	h.ok("ask again", h.askCards(p, "very-secret"))
	h.ok("a round", h.s.CardRound(t.Context()))
	if c = h.day().GetCards(); !strings.HasPrefix(c.GetProblem(), "The key for Stripe may not read what customers pay with.") || p.times() > asked+5 { // each of the five once
		t.Errorf("without the right at Stripe, after %d times: %v", p.times()-asked, c)
	}
	stripe.Lack()

	// Back again, the card is WHMCS's as before.
	h.ok("take one back", h.back(1))
	if h.number(`SELECT count(*) FROM ways_to_pay`) != 1 || h.number(`SELECT count(*) FROM payers`) != 1 || !strings.Contains(strings.Join(stripe.Ways(), " "), ones[0]) {
		t.Errorf("Stripe has %v", stripe.Ways())
	}
	// And the other one finds nothing in its way.
	h.now = h.now.Add(time.Hour)
	h.ok("ask again", h.askCards(p, "very-secret"))
	h.ok("a round", h.s.CardRound(t.Context()))
	if c = h.day().GetCards(); c.GetKept() != 2 || c.GetTaken() != 0 || c.GetNone() != 1 {
		t.Errorf("once the first one is back: %v", c)
	}
	h.exec(`UPDATE old_cards SET asking_since = now(), key_sealed = 'x', asked_by = (SELECT id FROM users LIMIT 1)`)
	h.ok("a round", h.s.CardRound(t.Context()))
	if c = h.day().GetCards(); c.GetProblem() != "Its key cannot be read any more. Enter it again." {
		t.Errorf("with a key of another server: %v", c)
	}
	h.exec(`UPDATE old_cards SET asking_since = now(), key_sealed = 'x', asked_by = NULL`)
	h.ok("a round", h.s.CardRound(t.Context()))
	if c = h.day().GetCards(); c.GetProblem() != "Whoever has asked for this is gone. Ask again." {
		t.Errorf("without whoever has asked: %v", c)
	}
}

// stripeAt has the books know where Stripe is.
func (h *harness) stripeAt(url string) {
	h.t.Helper()
	h.with.StripeURL, h.with.Keyring = url, h.s.cfg.Keyring
	h.billing = billing.New(h.st, h.with, h.log)
	h.s.cfg.Billing = h.billing
}
