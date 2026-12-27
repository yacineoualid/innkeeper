// SPDX-License-Identifier: AGPL-3.0-only

package shop

import (
	"crypto/sha256"
	"encoding/base64"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"

	billingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/billing/v1"
	shopv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/shop/v1"
	"github.com/yacineoualid/innkeeper/internal/hosting/suspend"
	"github.com/yacineoualid/innkeeper/internal/identity"
	"github.com/yacineoualid/innkeeper/internal/jobs"
)

const (
	noAccountYet = shopv1.OrderAccount_ORDER_ACCOUNT_UNSPECIFIED
	offered      = shopv1.OrderAccount_ORDER_ACCOUNT_OFFERED
)

func (h *openShop) account(token string, want shopv1.OrderAccount) {
	h.t.Helper()
	if got := h.finish(token).GetAccount(); got != want {
		h.t.Errorf("the account is %v, want %v", got, want)
	}
}

func (h *openShop) opens(token string) (string, error) {
	res, err := h.s.OpenAccount(h.stranger(), &shopv1.OpenAccountRequest{Token: token})
	return res.GetUrl(), err
}

// invitations asks for the jobs that send an invitation, since the last time.
func (h *openShop) invitations() (n int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, e := range h.jobs {
		if e.Type == "customers.invitation" {
			n++
		}
	}
	return n
}

func TestAccountAfterThePayment(t *testing.T) {
	h := newShop(t)
	token := h.begins("de", empty, "", nil).GetToken()
	h.account(token, noAccountYet)
	_, err := h.opens(token)
	h.code("before the payment", err, connect.CodeFailedPrecondition, "steht in unserer E-Mail")
	h.pays(token, goodCard)
	h.account(token, offered)
	h.newFor30Days(token)

	url, err := h.opens(token)
	h.ok("open the account", err)
	link, found := strings.CutPrefix(url, "https://panel.example.com/invite#token=")
	if !found {
		t.Fatalf("it leads to %q", url)
	}
	is := func(link string) int64 {
		raw, err := base64.RawURLEncoding.DecodeString(link)
		h.ok("read the link", err)
		sum := sha256.Sum256(raw)
		return h.count(`SELECT count(*) FROM invitations WHERE page_token_hash = $1 AND token_hash <> $1 AND organization_id = $2`, sum[:], h.row(token).CustomerID)
	}
	if is(link) != 1 {
		t.Error("the link opens nothing, or is the one of the email")
	}
	url, err = h.opens(token)
	h.ok("open it once more", err)
	if next := strings.TrimPrefix(url, "https://panel.example.com/invite#token="); is(next) != 1 || is(link) != 0 {
		t.Error("the first link still holds")
	}

	h.now = h.now.Add(accountIn + time.Minute)
	h.account(token, noAccountYet)
	_, err = h.opens(token)
	h.code("a day later", err, connect.CodeFailedPrecondition, "steht in unserer E-Mail")
	h.exec(`UPDATE invitations SET accepted_at = $1`, h.now)
	h.account(token, shopv1.OrderAccount_ORDER_ACCOUNT_THERE)
	_, err = h.opens(token)
	h.code("once it is there", err, connect.CodeFailedPrecondition, "")
	_, err = h.opens("nothing")
	h.code("no order", err, connect.CodeNotFound, "")
}

// newFor30Days checks that whoever paid just now is new from now on (ADR-0052, decision 9).
func (h *openShop) newFor30Days(token string) {
	h.t.Helper()
	if n := h.count(`SELECT count(*) FROM organizations WHERE id = $1 AND new_until = $2`, h.row(token).CustomerID, h.now.Add(suspend.NewFor)); n != 1 {
		h.t.Error("the customer is not new for 30 days")
	}
}

// TestAccountAfterATransfer: it is offered with the money, and the link holds from then on.
func TestAccountAfterATransfer(t *testing.T) {
	h := newShop(t)
	for _, days := range []int{2, 9} {
		h.invited(t, days)
	}
}

func (h *openShop) invited(t *testing.T, days int) {
	t.Helper()
	h.post()
	placed := h.begins("en", withWordPress, "", func(p *shopv1.PlaceOrderRequest) { p.Transfer, p.KeepText = true, "" })
	h.account(placed.GetToken(), noAccountYet)
	if _, err := h.opens(placed.GetToken()); err == nil {
		t.Error("somebody who has not paid makes an account with any address")
	}
	h.now = h.now.Add(time.Duration(days) * 24 * time.Hour)
	h.post()
	o := h.row(placed.GetToken())
	_, err := h.billing.RecordPayment(h.ctx, &billingv1.RecordPaymentRequest{CustomerId: o.CustomerID.String(), Amount: euros(1550), Method: billingv1.PaymentMethod_PAYMENT_METHOD_TRANSFER, InvoiceId: o.InvoiceID.String(), Key: uuid.NewString()})
	h.ok("book the transfer", err)
	h.ok("look after the orders", h.s.Tend(t.Context()))
	h.state(placed.GetToken(), orderAccepted)
	h.account(placed.GetToken(), offered)
	h.newFor30Days(placed.GetToken())
	if n := h.count(`SELECT count(*) FROM invitations WHERE organization_id = $1 AND expires_at = $2`, o.CustomerID, h.now.Add(identity.InvitationTTL)); n != 1 {
		t.Errorf("after %d days, the link does not hold as if it were new", days)
	}
	want := 0
	if days > 7 {
		want = 1 // the one that they have is dead for good
	}
	if n := h.invitations(); n != want {
		t.Errorf("after %d days, %d more invitations are sent, want %d", days, n, want)
	}
}

// TestCorrectedAddress: whoever mistyped it gets what went to the wrong one.
func TestCorrectedAddress(t *testing.T) {
	h := newShop(t)
	token := h.begins("en", empty, "", nil).GetToken()
	h.pays(token, goodCard)
	h.finish(token)
	if sent := h.post(); len(sent) != 1 || sent[0].To != "anna@example.com" {
		t.Fatalf("sent %v", sent)
	}
	o := h.row(token)
	user := h.one(`INSERT INTO users (email, email_confirmed_at, name, webauthn_handle) VALUES ('anna@right.example', now(), 'Anna', 'anna') RETURNING id`)
	hears := func(data map[string]string) {
		t.Helper()
		h.ok("hear of it", h.s.Subscribers()[1].Handle(t.Context(), jobs.Event{Type: identity.EventAddressChanged, Subject: user.String(), Data: data}))
	}
	goes := func() string {
		b, err := h.st.Queries().GetBuyer(t.Context(), o.CustomerID)
		h.ok("read the customer", err)
		return b.Buyer.Email
	}
	// It is about somebody else's customer, or about an address that was theirs.
	hears(map[string]string{identity.AddressBefore: "anna@example.com"})
	h.exec(`INSERT INTO memberships (organization_id, user_id, role) VALUES ($1, $2, 'owner')`, o.CustomerID, user)
	hears(map[string]string{identity.AddressBefore: "anna@example.com", identity.AddressWasTheirs: "yes"})
	hears(map[string]string{identity.AddressBefore: "bert@example.com"})
	if sent := h.post(); goes() != "anna@example.com" || len(sent) != 0 {
		t.Errorf("their bills go to %s, and they got %v", goes(), sent)
	}

	bills := func() int64 {
		return h.count(`SELECT count(*) FROM invoice_emails WHERE invoice_id = $1 AND address = 'anna@right.example' AND letter = ''`, o.InvoiceID)
	}
	hears(map[string]string{identity.AddressBefore: "Anna@example.com"})
	sent := h.post()
	if len(sent) != 1 || sent[0].To != "anna@right.example" || !strings.HasPrefix(sent[0].Subject, "Your order "+o.Number) || len(sent[0].Files) == 0 {
		t.Errorf("sent %v", sent)
	}
	if goes() != "anna@right.example" || bills() != 1 || h.count(`SELECT count(*) FROM audit_events WHERE action = 'sales.buyer_saved' AND actor_user_id = $1`, user) != 1 {
		t.Errorf("their bills go to %s, and %d were sent again", goes(), bills())
	}
	hears(map[string]string{identity.AddressBefore: "anna@example.com"})
	if len(h.post()) != 0 || bills() != 1 {
		t.Error("the same news twice sends everything twice")
	}
}
