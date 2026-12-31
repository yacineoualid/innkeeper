// SPDX-License-Identifier: AGPL-3.0-only

package needs

import (
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/yacineoualid/innkeeper/internal/auth"
)

// seller is a firm that sells here: the host's, or a reseller's.
func (h *harness) seller(name string, reseller any) uuid.UUID {
	h.Helper()
	return h.id(`INSERT INTO sellers (legal_name, address_lines, city, country, currency, reseller_id, created_at, updated_at) VALUES ($1, '{Quay 2}', 'Dublin', 'IE', 'EUR', $2, now(), now()) RETURNING id`, name, reseller)
}

// order is one that somebody has to say yes to.
func (h *harness) order(seller uuid.UUID, number, buyer string, hours int) {
	h.Helper()
	product := h.id(`INSERT INTO products (seller_id, kind, name, shelf, created_at, updated_at) VALUES ($1, 'other', $2, 'on_sale', now(), now()) RETURNING id`, seller, "Medium "+number)
	price := h.id(`INSERT INTO product_prices (product_id, currency, period, amount, setup, tax_included, created_at) VALUES ($1, 'EUR', 'year', 12000, 0, true, now()) RETURNING id`, product)
	h.exec(`INSERT INTO orders (number, seller_id, product_id, price_id, buyer, language, currency, gross, facts, agreed, real, state, signs, review_since, created_at, looked_at)
		VALUES ($1, $2, $3, $4, jsonb_build_object('name', $5::text), 'en', 'EUR', 12000, '{}', '{}', true, 'review', '{the third order from the same place in an hour}', $6, now(), now())`,
		number, seller, product, price, buyer, h.now.Add(-time.Duration(hours)*time.Hour))
}

func TestMoney(t *testing.T) {
	h := newHarness(t)
	owner := h.as(h.jonas, auth.RoleOwner)
	agency := h.customer("Rosas Agency", nil)
	h.exec("INSERT INTO resellers (organization_id, since) VALUES ($1, now())", agency)
	rosa := h.person("rosa")
	h.exec("INSERT INTO memberships (user_id, organization_id, role) VALUES ($1, $2, 'owner')", rosa, agency)
	host, hers := h.seller("Nordlicht", nil), h.seller("Rosa", agency)
	h.exec("UPDATE brands SET seller_id = $1 WHERE seller_id IS NULL OR id = '00000000-0000-4000-8000-000000000001'", host)
	h.order(host, "B-1", "Theo Marsh", 3)
	h.order(hers, "B-2", "Ada Moss", 2)
	kern := h.customer("Studio Kern", nil)
	h.exec("INSERT INTO billing_problems (customer_id, seller_id, problem, since) VALUES ($1, $2, 'Large has no price in francs', $3)", kern, host, h.now.Add(-9*time.Hour))
	h.exec("INSERT INTO cancellations (seller_id, received_at, extraordinary, reason, name, identity, contract, email, language) VALUES ($1, $2, false, '', 'Ina', '', '', 'ina@example.com', 'en')", host, h.now.Add(-time.Hour))
	h.exec("INSERT INTO withdrawals (seller_id, received_at, how, name, contract, email, language, state) VALUES ($1, $2, 'page', 'Ina', '', 'ina@example.com', 'en', 'open'), ($1, $2, 'page', 'Ben', '', 'ben@example.com', 'en', 'closed')", host, h.now.Add(-time.Hour))
	h.exec(`INSERT INTO registrars (seller_id, kind, account_id, trial, username, secret_sealed, currency, balance, checked_at, problem, problem_since, connected_at)
		VALUES ($1, 'openprovider', '1', false, 'n', 'x', 'EUR', 0, now(), 'the password is wrong', $2, now())`, host, h.now.Add(-2*time.Hour))
	stripe := h.id(`INSERT INTO payment_services (seller_id, service, account_id, real, public_key, key_sealed, key_hint, checked_at, problem, problem_since, connected_at)
		VALUES ($1, 'stripe', 'acct_1', true, 'pk', 'x', '1234', now(), 'Stripe does not take the key any more', $2, now()) RETURNING id`, host, h.now.Add(-time.Minute))
	bill := h.id(`INSERT INTO invoices (seller_id, customer_id, kind, currency, net, tax, gross, language, created_at, updated_at) VALUES ($1, $2, 'invoice', 'EUR', 1200, 0, 1200, 'en', now(), now()) RETURNING id`, host, kern)
	paid := h.id(`INSERT INTO payment_attempts (service_id, customer_id, invoice_id, currency, amount, real, created_at, looked_at) VALUES ($1, $2, $3, 'EUR', 1200, true, now(), now()) RETURNING id`, stripe, kern, bill)
	h.exec("INSERT INTO fraud_warnings (attempt_id, reason, taken, stopped, heard_at) VALUES ($1, 'x', false, false, $2)", paid, h.now.Add(-5*time.Hour))
	h.exec(`INSERT INTO gateway_disputes (service_id, dispute_id, attempt_id, currency, amount, reason, state, answer_by, opened_at, updated_at)
		VALUES ($1, 'dp_1', $2, 'EUR', 1200, 'fraudulent', 'open', $3, $4, now()), ($1, 'dp_2', $2, 'EUR', 900, 'fraudulent', 'waiting', $3, $4, now())`, stripe, paid, h.now.Add(72*time.Hour), h.now.Add(-4*time.Hour))

	all := []string{
		"now: The connection with Stripe does not work",
		"today: A bank says that a card was stolen",
		"today: Somebody takes €12.00 back through their bank",
		"today: An order waits for your word",
		"today: Studio Kern could not be billed",
		"today: The connection with your registrar does not work",
		"today: A cancellation needs you",
		"today: A withdrawal needs you",
	}
	h.want(owner, "", all...)
	h.want(h.as(h.jonas, auth.RoleBilling), "", all...)
	h.want(h.as(h.jonas, auth.RoleSysadmin), "")
	if n := h.find(owner, "An order waits for your word"); n.GetWhy() != "Theo Marsh: Medium B-1, €120.00. The third order from the same place in an hour." || n.GetLink() != "/console/sales/shop" {
		t.Errorf("the order: %v", n)
	}
	if n := h.find(owner, "Somebody takes €12.00 back through their bank"); !n.GetUntil().AsTime().Equal(h.now.Add(72 * time.Hour)) {
		t.Errorf("the dispute: %v", n)
	}
	// A reseller who sells has what is theirs.
	h.want(h.as(rosa, ""), agency.String(), "today: An order waits for your word")
	if n := h.list(h.as(rosa, ""), agency.String())[0]; n.GetWhy() != "Ada Moss: Medium B-2, €120.00. The third order from the same place in an hour." {
		t.Errorf("the reseller's order: %v", n)
	}
	for i := range 3 {
		h.order(host, "C-"+number(i), "Theo Marsh", 5+i)
	}
	n := h.find(owner, "4 orders wait for your word")
	if n.GetCount() != 4 || n.GetAction() != "Look at them" || !n.GetSince().AsTime().Equal(h.now.Add(-7*time.Hour)) {
		t.Errorf("four orders: %v", n)
	}
}

func TestMoves(t *testing.T) {
	h := newHarness(t)
	owner := h.as(h.jonas, auth.RoleOwner)
	old := h.id("INSERT INTO old_servers (node_id, host, port, host_key, confirmed_at, paused, problem, created_at) VALUES ($1, 'old.example', 22, 'k', now(), true, 'three in a row did not work', now()) RETURNING id", h.node)
	move := func(name, state string, from any, more string) uuid.UUID {
		return h.id("INSERT INTO moves (node_id, arrival, state, account_name, old_user, old_server_id, created_at, started_at, ended_at, problem) VALUES ($1, $2, $3, $2, $2, $4, now(), now(), $5, $6) RETURNING id", h.node, name, state, from, h.now.Add(-time.Hour), more)
	}
	one := move("bikes", "moved", nil, "")
	move("anna", "moved", old, "")
	move("bert", "moved", old, "")
	move("cleo", "looked", old, "its name is taken")
	move("dora", "looked", old, "") // it is in the queue
	going := move("emil", "moved", old, "")
	h.exec("INSERT INTO switches (move_id, old_server_id, job, state, wanted_at) VALUES ($1, $2, 'switch', 'running', now())", going, old)
	move("fred", "live", old, "")
	h.want(owner, "",
		"today: 2 accounts from old.example are here, and not live yet",
		"today: bikes is here, and not live yet",
		"today: cleo waits for an answer",
		"today: Nothing comes from old.example any more",
	)
	if n := h.find(owner, "bikes is here, and not live yet"); n.GetLink() != "/console/moves/"+one.String() {
		t.Errorf("one move: %v", n)
	}
	if n := h.find(owner, "2 accounts from old.example are here, and not live yet"); n.GetLink() != "/console/moves/from/"+old.String() || n.GetCount() != 2 {
		t.Errorf("two moves: %v", n)
	}
	h.exec("UPDATE switches SET state = 'failed'")
	h.find(owner, "The move of emil broke off")
	h.want(h.as(h.jonas, auth.RoleSupport), "")
}
