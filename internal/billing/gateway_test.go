// SPDX-License-Identifier: AGPL-3.0-only

package billing

import (
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"

	billingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/billing/v1"
	"github.com/yacineoualid/innkeeper/internal/pay/stripe/stripetest"
)

func (h *harness) connect(public, secret string) (*billingv1.Gateway, error) {
	r, err := h.s.ConnectGateway(h.ctx, &billingv1.ConnectGatewayRequest{Service: "stripe", PublicKey: public, SecretKey: secret})
	return r.GetGateway(), err
}

func (h *harness) gateway() *billingv1.Gateway {
	h.t.Helper()
	r, err := h.s.ReadGateway(h.ctx, &billingv1.ReadGatewayRequest{})
	h.ok("read the payment service", err)
	return r.GetGateway()
}

func TestGateway(t *testing.T) {
	h := newHarness(t)
	if r, err := h.s.ReadGateway(h.ctx, &billingv1.ReadGatewayRequest{}); err != nil || r.GetGateway() != nil || len(r.GetRights()) < 10 {
		t.Fatalf("before: %v, %v", r, err)
	}
	for name, pair := range map[string][2]string{
		"the key of the whole account":    {stripetest.RealPublic, "sk_live_madeupmadeupmadeup1"},
		"the same in the other field":     {"sk_live_madeupmadeupmadeup1", stripetest.RealKey},
		"no key":                          {stripetest.RealPublic, "hello"},
		"no publishable key":              {"", stripetest.RealKey},
		"one real, one for trying out":    {stripetest.RealPublic, stripetest.TrialKey},
		"a key that Stripe does not know": {stripetest.RealPublic, "rk_live_nobodyhasthis1"},
		"keys of two accounts":            {stripetest.OtherPublic, stripetest.RealKey},
	} {
		if _, err := h.connect(pair[0], pair[1]); connect.CodeOf(err) != connect.CodeInvalidArgument || strings.Contains(err.Error(), pair[1]) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if n := h.number("SELECT count(*) FROM payment_services"); n != 0 {
		t.Fatalf("%d were kept", n)
	}

	h.stripe.Lack("payout_read")
	g, err := h.connect(" "+stripetest.RealPublic+"\n", stripetest.RealKey+" ")
	h.ok("connect Stripe", err)
	if g.GetAccountId() != stripetest.Account || g.GetAccountName() != "Ada Hosting" || !g.GetReal() || g.GetKeyHint() != "eup1" || len(g.GetMissing()) != 1 || g.GetMissing()[0] != "Payouts" {
		t.Errorf("connected: %v", g)
	}
	h.stripe.Lack()
	h.now = h.now.Add(time.Hour)
	if r, err := h.s.CheckGateway(h.ctx, &billingv1.CheckGatewayRequest{}); err != nil || len(r.GetGateway().GetMissing()) != 0 || !r.GetGateway().GetCheckedAt().AsTime().Equal(h.now) {
		t.Errorf("checked again: %v, %v", r, err)
	}

	// The key is sealed, and bound to its row.
	var sealed []byte
	if err := h.st.Pool().QueryRow(t.Context(), `SELECT key_sealed FROM payment_services`).Scan(&sealed); err != nil || strings.Contains(string(sealed), "madeup") {
		t.Errorf("the key is not sealed: %v", err)
	}
	if n := h.number("SELECT count(*) FROM audit_events WHERE details::text LIKE '%madeup%'"); n != 0 {
		t.Error("a key is in the audit log")
	}

	// Another key of the same account takes its place, and one of the other kind does not.
	if g, err = h.connect(stripetest.RealPublic, stripetest.RealKey); err != nil || h.number("SELECT count(*) FROM payment_services") != 1 {
		t.Errorf("another key: %v, %v", g, err)
	}
	if _, err := h.connect(stripetest.TrialPublic, stripetest.TrialKey); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("a key for trying out in place of a real one: %v", err)
	}
	if _, err := h.s.SetTrialCustomer(h.ctx, &billingv1.SetTrialCustomerRequest{CustomerId: h.anna.String()}); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("a trial with real money: %v", err)
	}

	// Stripe takes the key no more: the page says since when.
	h.stripe.Revoke(true)
	since := h.now
	for range 2 {
		if r, err := h.s.CheckGateway(h.ctx, &billingv1.CheckGatewayRequest{}); err != nil || r.GetGateway().GetProblem() == "" || !r.GetGateway().GetProblemSince().AsTime().Equal(since) {
			t.Errorf("a key that is gone: %v, %v", r, err)
		}
		h.now = h.now.Add(time.Hour)
	}
	h.stripe.Revoke(false)
	if r, err := h.s.CheckGateway(h.ctx, &billingv1.CheckGatewayRequest{}); err != nil || r.GetGateway().GetProblem() != "" {
		t.Errorf("a key that is good again: %v, %v", r, err)
	}
	h.stripe.Fail(stripetest.Fault{Call: "GET /v1/account", Status: 400})
	if _, err := h.s.CheckGateway(h.ctx, &billingv1.CheckGatewayRequest{}); err == nil || h.gateway().GetProblem() != "" {
		t.Errorf("something odd is no problem of the key: %v", err)
	}

	_, err = h.s.DisconnectGateway(h.ctx, &billingv1.DisconnectGatewayRequest{})
	h.ok("disconnect Stripe", err)
	if h.gateway() != nil || h.number("SELECT count(*) FROM payment_services WHERE key_sealed IS NOT NULL") != 0 || h.number("SELECT count(*) FROM payment_services") != 1 {
		t.Error("the key is still there, or what it was for is gone")
	}
	if _, err := h.s.CheckGateway(h.ctx, &billingv1.CheckGatewayRequest{}); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("a check without a key: %v", err)
	}
}

func TestGatewayForTryingOut(t *testing.T) {
	h := newHarness(t)
	g, err := h.connect(stripetest.TrialPublic, stripetest.TrialKey)
	h.ok("connect Stripe", err)
	if g.GetReal() || g.GetTrialCustomerId() != "" {
		t.Errorf("connected: %v", g)
	}
	if _, err := h.s.SetTrialCustomer(h.ctx, &billingv1.SetTrialCustomerRequest{CustomerId: uuid.NewString()}); connect.CodeOf(err) != connect.CodeNotFound {
		t.Errorf("nobody: %v", err)
	}
	_, err = h.s.SetTrialCustomer(h.ctx, &billingv1.SetTrialCustomerRequest{CustomerId: h.anna.String()})
	h.ok("say who tries it", err)
	if g := h.gateway(); g.GetTrialCustomerId() != h.anna.String() || g.GetTrialCustomerName() != "Annas Bakery" {
		t.Errorf("who tries it: %v", g)
	}
	_, err = h.s.SetTrialCustomer(h.ctx, &billingv1.SetTrialCustomerRequest{})
	h.ok("say that nobody tries it", err)
	if g := h.gateway(); g.GetTrialCustomerId() != "" {
		t.Errorf("nobody tries it: %v", g)
	}
}
