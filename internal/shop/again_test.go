// SPDX-License-Identifier: AGPL-3.0-only

package shop

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"

	billingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/billing/v1"
	salesv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/sales/v1"
	shopv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/shop/v1"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/mailer"
)

// owner signs in as an owner of whoever ordered.
func (h *openShop) owner(token, email string) (ctx context.Context, customer string) {
	h.t.Helper()
	c := h.row(token).CustomerID
	id := h.one(`INSERT INTO users (email, name, webauthn_handle, email_confirmed_at, brand_id) SELECT $1, 'Anna', $2, now(), brand_id FROM organizations WHERE id = $3 RETURNING id`, email, []byte(uuid.NewString()), c)
	h.exec(`INSERT INTO memberships (user_id, organization_id, role) VALUES ($1, $2, 'owner')`, id, c)
	return auth.WithPrincipal(h.t.Context(), &auth.Principal{UserID: id, SessionID: uuid.New(), Name: "Anna", Email: email}), c.String()
}

// again asks what something costs for a customer, and returns what their page sends.
func (h *openShop) again(ctx context.Context, customer, price, voucher string) (*shopv1.OrderAgainRequest, *shopv1.QuoteAgainResponse) {
	h.t.Helper()
	res, err := h.s.QuoteAgain(ctx, &shopv1.QuoteAgainRequest{CustomerId: customer, PriceId: price, Voucher: voucher})
	h.ok("ask what it costs", err)
	q := res.GetQuote()
	return &shopv1.OrderAgainRequest{CustomerId: customer, Key: uuid.NewString(), PriceId: price, Voucher: voucher, Gross: q.GetGross(), Facts: q.GetFacts(), Consents: q.GetConsents(), Begins: empty}, res
}

func kinds(q *shopv1.QuoteResponse) (out []string) {
	for _, c := range q.GetConsents() {
		out = append(out, strings.TrimPrefix(c.GetKind().String(), "CONSENT_KIND_"))
	}
	return out
}

// TestOrderAgain: a customer orders something more in the panel. They have it at once, and it is
// paid with what they keep.
func TestOrderAgain(t *testing.T) {
	h := newShop(t)
	host := withHost(h)
	first := h.bought(h.small, "de", goodCard, anna(), 40)
	_, err := h.billing.BillNow(h.ctx, &billingv1.BillNowRequest{CustomerId: h.row(first).CustomerID.String()})
	h.ok("bill what is due", err)
	ctx, customer := h.owner(first, "anna@example.com")

	list, err := h.s.ListGoods(ctx, &shopv1.ListGoodsRequest{CustomerId: customer})
	h.ok("list what is on sale", err)
	if s := list.GetShop(); !s.GetOpen() || list.GetProblem() != "" || s.GetLanguage() != "de" || len(s.GetGoods()) != 1 || s.GetGoods()[0].GetName() != "Kleines Hosting" {
		t.Errorf("they see %v", list)
	}
	_, res := h.again(ctx, customer, h.yearly, "")
	q := res.GetQuote()
	if q.GetButton() != "Zahlungspflichtig bestellen" || q.GetGross().GetUnits() != 6500 || !slices.Contains(q.GetFacts(), "Preis: 65,00 € im Jahr, inklusive 19 % Umsatzsteuer.") || q.GetCheckout() != nil || res.GetWay().GetLast4() != "4242" {
		t.Errorf("it costs %v, with %v", q, res.GetWay())
	}
	// They agreed to the terms before, and to these only as they were.
	if got := kinds(q); !slices.Equal(got, []string{"BEGIN"}) {
		t.Errorf("they have to tick %v", got)
	}
	_, err = h.sales.CreateTerms(h.ctx, &salesv1.CreateTermsRequest{Name: "House rules", Role: salesv1.TermsRole_TERMS_ROLE_OTHER, Version: &salesv1.NewVersion{Body: "Be quiet.", Asks: true}})
	h.ok("add a text", err)
	req, res := h.again(ctx, customer, h.yearly, "")
	if got := kinds(res.GetQuote()); !slices.Equal(got, []string{"TERMS", "BEGIN"}) || !strings.Contains(res.GetQuote().GetConsents()[0].GetText(), "House rules") || strings.Contains(res.GetQuote().GetConsents()[0].GetText(), "AGB") {
		t.Errorf("with a new text, they have to tick %v", res.GetQuote().GetConsents())
	}

	// Two clicks are one.
	var all sync.WaitGroup
	for range 4 {
		all.Go(func() {
			if _, err := h.s.OrderAgain(ctx, req); err != nil {
				t.Errorf("order: %v", err)
			}
		})
	}
	all.Wait()
	placed, err := h.s.OrderAgain(ctx, req)
	h.ok("order", err)
	o := h.row(placed.GetToken())
	if o.State != orderAccepted || !o.Again || o.CustomerID.String() != customer || o.Number != placed.GetNumber() || !placed.GetPaying() || h.count(`SELECT count(*) FROM orders`) != 2 {
		t.Errorf("the order: %+v, %v", o, placed)
	}
	if n := h.count(`SELECT count(*) FROM subscriptions WHERE customer_id = $1`, customer); n != 2 {
		t.Errorf("they have %d things", n)
	}
	if n := h.count(`SELECT count(*) FROM organizations WHERE kind = 'customer'`); n != 1 {
		t.Errorf("there are %d customers", n)
	}
	if n := h.count(`SELECT count(*) FROM agreements a JOIN term_versions v ON v.id = a.version_id JOIN terms t ON t.id = v.terms_id WHERE t.name = 'House rules' AND a.user_id IS NOT NULL`); n != 1 {
		t.Errorf("nobody agreed to the new text")
	}
	h.ok("make the site", h.s.MakeSites(t.Context()))
	if len(host.made) != 2 {
		t.Errorf("%d sites are made", len(host.made))
	}
	sent := h.post()
	i := slices.IndexFunc(sent, func(m mailer.Email) bool { return strings.HasPrefix(m.Subject, "Ihre Bestellung "+o.Number) })
	if i < 0 {
		t.Fatalf("no confirmation among %v", sent)
	}
	h.says(sent[i], "anna@example.com", "Kleines Hosting", "Ihre Website wird jetzt eingerichtet.", "Das finden Sie auch in Ihrem Kundenbereich", "können Sie die Bestellung widerrufen", "/store/done/"+placed.GetToken())
	if strings.Contains(sent[i].Text, "Überweisung") || strings.Contains(sent[i].Text, "E-Mail mit einem Link") {
		t.Errorf("it says\n%s", sent[i].Text)
	}
	// The terms to which they had agreed before hold for this, too.
	if !slices.ContainsFunc(sent[i].Files, func(f mailer.File) bool { return f.Name == "AGB.pdf" }) || strings.Contains(sent[i].Text, "Ich stimme zu: AGB") {
		t.Errorf("the terms are not with it, or it says that they agreed to them now:\n%s", sent[i].Text)
	}
	page := h.finish(placed.GetToken())
	if !page.GetAgain() || page.GetState() != shopv1.OrderState_ORDER_STATE_ACCEPTED {
		t.Errorf("the page of the order: %v", page)
	}
	orders, err := h.s.ListOrders(h.ctx, &shopv1.ListOrdersRequest{})
	h.ok("list the orders", err)
	if l := orders.GetOrders()[0]; !l.GetAgain() || l.GetTransfer() || l.GetCustomerId() != customer {
		t.Errorf("the staff see %v", l)
	}
	// They can withdraw from this one, and not from the first.
	r := h.rights(placed.GetToken()).GetRights()
	if len(r) != 1 || r[0].GetSubscriptionId() != o.SubscriptionID.String() {
		t.Errorf("they can withdraw from %v", r)
	}
}

// TestAgainWithoutAWay: whoever keeps nothing gets a bill, and has it all the same.
func TestAgainWithoutAWay(t *testing.T) {
	h := newShop(t)
	withHost(h)
	first := h.bought(h.small, "en", goodCard, anna(), 0)
	h.exec(`DELETE FROM ways_to_pay`)
	ctx, customer := h.owner(first, "anna@example.com")
	req, res := h.again(ctx, customer, h.small, "")
	if res.GetWay() != nil {
		t.Errorf("it is paid with %v", res.GetWay())
	}
	placed, err := h.s.OrderAgain(ctx, req)
	h.ok("order", err)
	if placed.GetPaying() || h.owed(placed.GetToken()) != 1550 || placed.GetInvoiceId() != h.row(placed.GetToken()).InvoiceID.String() {
		t.Errorf("ordered %v, and %d are owed", placed, h.owed(placed.GetToken()))
	}
	h.pass(30)
	h.ok("look after the orders", h.s.Tend(t.Context()))
	h.state(placed.GetToken(), orderAccepted) // it is a late bill, and no order that lapses
}

func TestWhoCannotOrderAgain(t *testing.T) {
	h := newShop(t)
	withHost(h)
	first := h.bought(h.small, "en", goodCard, anna(), 0)
	ctx, customer := h.owner(first, "anna@example.com")
	req, _ := h.again(ctx, customer, h.yearly, "")
	refused := func(what, words string, c connect.Code) {
		t.Helper()
		_, err := h.s.OrderAgain(ctx, req)
		h.code(what, err, c, words)
		if list, err := h.s.ListGoods(ctx, &shopv1.ListGoodsRequest{CustomerId: customer}); err != nil || list.GetProblem() == "" && list.GetShop().GetOpen() {
			t.Errorf("%s: the page does not say so: %v, %v", what, list, err)
		}
	}
	h.exec(`UPDATE buyers SET email = ''`)
	refused("without an address for the bill", "billing details", connect.CodeFailedPrecondition)
	h.exec(`UPDATE buyers SET email = 'anna@example.com'`)
	h.exec(`UPDATE billing_settings SET restored_from = now()`)
	refused("after a restore", "bills wait at the moment", connect.CodeFailedPrecondition)
	h.exec(`UPDATE billing_settings SET restored_from = NULL`)
	h.exec(`UPDATE orders SET state = 'waiting'`)
	refused("while the first order waits", "waits for its transfer", connect.CodeFailedPrecondition)
	h.exec(`UPDATE orders SET state = 'accepted'`)
	h.exec(`INSERT INTO suspensions (account_id, kind, at, reason) SELECT id, 'unpaid', now(), 'x' FROM hosting_accounts`)
	refused("while a bill is not paid", "Pay it first", connect.CodeFailedPrecondition)
	h.exec(`DELETE FROM suspensions`)
	h.exec(`WITH a AS (INSERT INTO organizations (name, kind) VALUES ('Agency', 'customer') RETURNING id), r AS (INSERT INTO resellers (organization_id, since) SELECT id, now() FROM a)
		SELECT 1`)
	h.exec(`UPDATE hosting_accounts SET plan_id = NULL`)
	h.exec(`UPDATE organizations SET reseller_id = (SELECT organization_id FROM resellers) WHERE id = $1`, customer)
	refused("who has a reseller", "Write to them if you need more", connect.CodeFailedPrecondition)
	h.exec(`UPDATE organizations SET reseller_id = NULL`)
	h.set(false, false)
	refused("while the shop is closed", "closed", connect.CodeFailedPrecondition)
	h.set(true, false)

	// The page shows something else than what holds.
	for name, change := range map[string]func(r *shopv1.OrderAgainRequest){
		"another sum":   func(r *shopv1.OrderAgainRequest) { r.Gross = euros(1) },
		"other facts":   func(r *shopv1.OrderAgainRequest) { r.Facts = r.GetFacts()[1:] },
		"no tick":       func(r *shopv1.OrderAgainRequest) { r.Consents = nil },
		"without a key": func(r *shopv1.OrderAgainRequest) { r.Key = "x" },
	} {
		r, _ := h.again(ctx, customer, h.yearly, "")
		change(r)
		if _, err := h.s.OrderAgain(ctx, r); err == nil {
			t.Errorf("%s: it is ordered", name)
		}
	}
	_, err := h.s.QuoteAgain(ctx, &shopv1.QuoteAgainRequest{CustomerId: uuid.NewString(), PriceId: h.yearly})
	h.code("a customer that is not there", err, connect.CodeNotFound, "")
	// A voucher for new customers is not for them.
	h.exec(`INSERT INTO vouchers (seller_id, code, kind, percent, new_only, created_at) VALUES ((SELECT seller_id FROM brands WHERE host IS NULL), 'NEW', 'percent', 5000, true, now())`)
	h.exec(`UPDATE buyers SET email = 'other@example.com'`)
	if _, res := h.again(ctx, customer, h.yearly, "NEW"); res.GetQuote().GetVoucherProblem() == "" || res.GetQuote().GetGross().GetUnits() != 6500 {
		t.Errorf("with a voucher for others: %v", res.GetQuote())
	}
	if n := h.count(`SELECT count(*) FROM orders`); n != 1 {
		t.Errorf("there are %d orders", n)
	}
	// The key of somebody else's order.
	h.exec(`UPDATE buyers SET email = 'anna@example.com'`)
	r, _ := h.again(ctx, customer, h.yearly, "")
	r.Key = h.row(first).ID.String()
	_, err = h.s.OrderAgain(ctx, r)
	h.code("the key of another order", err, connect.CodeNotFound, "")
}

// TestAgainIsNotNew: a debit that bounces suspends the project of somebody new at once, and not
// that of a customer.
func TestAgainIsNotNew(t *testing.T) {
	h := newShop(t)
	withHost(h)
	first := h.bought(h.small, "en", goodCard, anna(), 0)
	ctx, customer := h.owner(first, "anna@example.com")
	req, _ := h.again(ctx, customer, h.yearly, "")
	placed, err := h.s.OrderAgain(ctx, req)
	h.ok("order", err)
	is := func(token string) bool {
		ok, err := h.st.Queries().BillOfOrder(t.Context(), h.row(token).InvoiceID)
		h.ok("ask", err)
		return ok
	}
	if !is(first) || is(placed.GetToken()) {
		t.Error("a customer counts as somebody new")
	}
}
