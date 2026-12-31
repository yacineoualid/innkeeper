// SPDX-License-Identifier: AGPL-3.0-only

package needs

import (
	"testing"
	"time"

	"github.com/google/uuid"

	needv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/need/v1"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/domains"
	"github.com/yacineoualid/innkeeper/internal/money"
	"github.com/yacineoualid/innkeeper/internal/monitor"
)

func TestBeforeItHappens(t *testing.T) {
	h := newHarness(t)
	owner := h.as(h.jonas, auth.RoleOwner)
	ours, theirs := h.project("intranet", nil), h.project("shop", nil)
	kern := h.customer("Studio Kern", nil)
	h.fills = []monitor.Filling{
		{NodeID: h.node, Server: "fra-1", Path: "/", Size: 960, Used: 845, EachDay: 12, FullAt: h.now.Add(9 * 24 * time.Hour)},
		{NodeID: h.node, Server: "fra-1", Path: "/srv/data", Size: 100, Used: 90, EachDay: 2, FullAt: h.now.Add(5 * 24 * time.Hour)},
		{NodeID: h.node, Project: ours, Name: "intranet", Size: 100, Used: 93, EachDay: 1, FullAt: h.now.Add(7 * 24 * time.Hour)},
		{NodeID: h.node, Project: theirs, Name: "shop", CustomerID: &kern, Size: 100, Used: 93, EachDay: 1, FullAt: h.now.Add(7 * 24 * time.Hour)},
	}
	there, _ := money.New(1840, "EUR")
	costs, _ := money.New(6420, "EUR")
	h.low = []domains.Low{{ID: uuid.New(), Registrar: "Openprovider", There: there, Costs: costs, Domains: 5, First: h.now.Add(6 * 24 * time.Hour)}}
	// What comes first is first.
	h.want(owner, "",
		"soon: The disk /srv/data of fra-1 fills up",
		"soon: Your money at Openprovider runs low",
		"soon: The space of the project intranet runs out",
		"soon: fra-1 fills up",
	)
	disk := h.find(owner, "fra-1 fills up")
	if disk.GetWhy() != "88% now, and 1.2% more each day." || disk.GetLink() != "/console/servers/"+h.node.String()+"/disk?path=%2F" || disk.GetAction() != "What helps" || !disk.GetUntil().AsTime().Equal(h.now.Add(9*24*time.Hour)) {
		t.Errorf("the disk: %v", disk)
	}
	if low := h.find(owner, "Your money at Openprovider runs low"); low.GetWhy() != "€18.40 are there. 5 domains renew within a month: €64.20." {
		t.Errorf("the money: %v", low)
	}
	h.want(h.as(h.jonas, auth.RoleBilling), "", "soon: Your money at Openprovider runs low")
	h.want(h.as(h.jonas, auth.RoleSupport), "")

	// Once there is an alert, the disk stands there once, and still says when it is full.
	h.alert("disk", "/", "the disk / of fra-1 is full to 96%", true, 10, nil, nil, "")
	now := h.list(owner, "")[0]
	if len(h.list(owner, "")) != 4 || now.GetUrgency() != needv1.NeedUrgency_NEED_URGENCY_NOW || now.GetId() != disk.GetId() || now.GetUntil() == nil || now.GetLink() != disk.GetLink() {
		t.Errorf("a disk with an alert: %v", h.list(owner, ""))
	}
}

func TestCards(t *testing.T) {
	h := newHarness(t)
	owner := h.as(h.jonas, auth.RoleOwner)
	host := h.seller("Nordlicht", nil)
	h.exec("UPDATE brands SET seller_id = $1", host)
	stripe := h.id(`INSERT INTO payment_services (seller_id, service, account_id, real, public_key, key_sealed, key_hint, checked_at, connected_at) VALUES ($1, 'stripe', 'acct_1', true, 'pk', 'x', '1234', now(), now()) RETURNING id`, host)
	product := h.id(`INSERT INTO products (seller_id, kind, name, shelf, created_at, updated_at) VALUES ($1, 'other', 'Care', 'on_sale', now(), now()) RETURNING id`, host)
	price := h.id(`INSERT INTO product_prices (product_id, currency, period, amount, setup, tax_included, created_at) VALUES ($1, 'EUR', 'month', 900, 0, true, now()) RETURNING id`, product)
	// Each has a card that ends with December, and something that comes again on a day.
	has := func(name, next string, month int) {
		c := h.customer(name, nil)
		h.exec(`INSERT INTO ways_to_pay (service_id, customer_id, way_id, kind, brand, last4, ends_month, ends_year, agreed_text, agreed_at, agreed_on) VALUES ($1, $2, $3, 'card', 'visa', '4242', $4, 2026, '', now(), now())`, stripe, c, "pm_"+name, month)
		h.exec(`INSERT INTO subscriptions (customer_id, product_id, price_id, started_at, billed_to, anchor) VALUES ($1, $2, $3, now(), $4, 1)`, c, product, price, next)
	}
	has("Marsh & Sons", "2027-01-12", 12)
	has("In time", "2026-12-31", 12)
	h.want(owner, "", "soon: The card of Marsh & Sons runs out before the next bill")
	n := h.list(owner, "")[0]
	if n.GetUntil().AsTime().Format(time.DateOnly) != "2027-01-12" || n.GetCount() != 1 {
		t.Errorf("one card: %v", n)
	}
	has("Bakery Low", "2027-01-05", 12)
	has("Much later", "2027-06-01", 12)
	has("Old", "2027-01-20", 11)
	has("Older", "2027-01-21", 11)
	h.want(owner, "", "soon: The cards of 4 customers run out before the next bill")
	if n := h.list(owner, "")[0]; n.GetWhy() != "Bakery Low, Marsh & Sons, Old, and 1 more." || n.GetCount() != 4 || n.GetUntil().AsTime().Format(time.DateOnly) != "2027-01-05" {
		t.Errorf("four cards: %v", n)
	}
	h.want(h.as(h.jonas, auth.RoleSysadmin), "")
}
