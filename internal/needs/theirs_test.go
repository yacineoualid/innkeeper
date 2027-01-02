// SPDX-License-Identifier: AGPL-3.0-only

package needs

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	advicev1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/advice/v1"
	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	domainv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/domain/v1"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/hosting"
	"github.com/yacineoualid/innkeeper/internal/monitor"
)

// joins has somebody be in a customer, and returns them as they call.
func (h *harness) joins(name string, customer uuid.UUID, role string) context.Context {
	h.Helper()
	who := h.person(name)
	h.exec("INSERT INTO memberships (user_id, organization_id, role) VALUES ($1, $2, $3)", who, customer, role)
	return h.as(who, "")
}

func (h *harness) guest(name string, project uuid.UUID, role string) context.Context {
	h.Helper()
	who := h.person(name)
	h.exec("INSERT INTO project_members (user_id, account_id, role, created_at) VALUES ($1, $2, $3, now())", who, project, role)
	return h.as(who, "")
}

func TestTheirProjects(t *testing.T) {
	h := newHarness(t)
	lumen, kern := h.customer("Café Lumen", nil), h.customer("Studio Kern", nil)
	shop, others := h.project("lumen", lumen), h.project("kern", kern)
	anna, mia, rob := h.joins("anna", lumen, "owner"), h.joins("mia", lumen, "member"), h.joins("rob", lumen, "read_only")
	gus, ros := h.guest("gus", shop, "member"), h.guest("ros", shop, "read_only")
	for _, who := range []context.Context{anna, mia, rob, gus, ros} {
		h.want(who, "")
	}
	h.down(shop, "cafe-lumen.example", 40)
	h.down(others, "kern.example", 50)
	h.alert("project", "lumen", "the project lumen is full: it has used all of 20 GiB, and cannot write any more", true, 10, nil, shop, "")
	h.alert("mail", "news@cafe-lumen.example", "news@cafe-lumen.example cannot send mail for now: it sent to 400 addresses in an hour", true, 10, nil, shop, "too")
	h.alert("busy", "lumen", "the project lumen, whose customer is new, has used 98% of its share of the processor for 6 hours", false, 5, nil, shop, "only")
	h.alert("files", "lumen", "files of the project lumen look harmful", true, 5, nil, shop, "too")
	h.inside = []*advicev1.Advice{{Id: "files:" + shop.String(), Title: "Files look harmful", Why: "They look like what intruders leave behind.", Link: "/panel/projects/" + shop.String() + "/security", ProjectId: shop.String(), ProjectName: "lumen"}}
	h.other = []hosting.Elsewhere{{Project: shop, Name: "new.example", Since: h.now.Add(-2 * time.Hour), To: []string{"192.0.2.9"}}}
	h.fills = []monitor.Filling{{Project: shop, Name: "lumen", CustomerID: &lumen, Size: 100, Used: 95, EachDay: 1, FullAt: h.now.Add(5 * 24 * time.Hour)}, {Project: others, Name: "kern", CustomerID: &kern, Size: 100, Used: 95, EachDay: 1}}
	all := []string{
		"now: cafe-lumen.example does not work",
		"now: Your space is full",
		"today: Files look harmful",
		"today: news@cafe-lumen.example cannot send mail for now",
		"today: new.example does not lead here yet",
	}
	h.want(anna, "", all...)
	h.want(mia, "", all...)
	h.want(gus, "", all...)
	// Whoever may only look has nothing to settle.
	h.want(rob, "")
	h.want(ros, "")
	if n := h.find(anna, "new.example does not lead here yet"); n.GetWhy() != "Whoever opens it gets to 192.0.2.9." {
		t.Errorf("the domain: %v", n)
	}
	if n := h.find(anna, "Your space is full"); !n.GetUntil().AsTime().Equal(h.now.Add(5*24*time.Hour)) || n.GetLink() != "/panel/projects/"+shop.String() {
		t.Errorf("the space: %v", n)
	}

	// A site that answers with an error can go back, if there is a backup from shortly before.
	site := h.find(anna, "cafe-lumen.example does not work")
	if site.GetAction() != "Look at it" || !strings.HasSuffix(site.GetLink(), "/sites/cafe-lumen") {
		t.Errorf("without a backup: %v", site)
	}
	h.exec("INSERT INTO backups (account_id, kind, state, snapshot, created_at, started_at, ended_at) VALUES ($1, 'nightly', 'succeeded', 's', $2, $2, $2)", shop, h.now.Add(-7*time.Hour))
	if site = h.find(anna, "cafe-lumen.example does not work"); site.GetAction() != "Go back to the last backup" || !strings.HasSuffix(site.GetLink(), "/sites/cafe-lumen") {
		t.Errorf("with a backup: %v", site)
	}

	// With a second project, each says which one it is about.
	h.project("second", lumen)
	h.find(anna, "Your space of lumen is full")
	h.find(anna, "Files look harmful in lumen")
	h.find(gus, "Your space is full")

	// The staff who look as a customer see the projects', and what they put away themselves counts not.
	look := auth.WithPrincipal(t.Context(), &auth.Principal{UserID: h.jonas, Look: &auth.Look{Customer: kern, Staff: true}})
	h.want(look, "", "now: kern.example does not work", "soon: Your space runs out")

	// A project that is suspended, nobody can change.
	h.exec("UPDATE hosting_accounts SET suspended_at = now(), suspended_for = 'the bill' WHERE id = $1", others)
	h.want(look, "")
}

func TestTheirMail(t *testing.T) {
	h := newHarness(t)
	lumen := h.customer("Café Lumen", nil)
	shop := h.project("lumen", lumen)
	anna := h.joins("anna", lumen, "owner")
	domain := h.id("INSERT INTO mail_domains (account_id, name, selector, public_key, private_key, created_at, updated_at) VALUES ($1, 'lumen.example', 's', 'p', 'k', now(), now()) RETURNING id", shop)
	report := &agentv1.MailDomainReport{}
	for name, used := range map[string]uint64{"anna": 1000, "ben": 930, "cleo": 500} {
		id := h.id("INSERT INTO mailboxes (domain_id, name, size_bytes, created_at) VALUES ($1, $2, 1000, now()) RETURNING id", domain, name)
		report.Mailboxes = append(report.Mailboxes, &agentv1.MailboxUse{Id: id.String(), Bytes: used})
	}
	b, _ := proto.Marshal(report)
	h.exec("INSERT INTO node_objects (node_id, kind, object_id, generation, spec, revision, report) VALUES ($1, 'mail_domain', $2, 1, '', 1, $3)", h.node, domain, b)
	h.want(anna, "", "now: The mailbox anna@lumen.example is full", "soon: The mailbox ben@lumen.example is nearly full")
	if n := h.find(anna, "The mailbox ben@lumen.example is nearly full"); n.GetWhy() != "93% of its room is used." || n.GetLink() != "/panel/projects/"+shop.String()+"/email" {
		t.Errorf("the mailbox: %v", n)
	}
}

func TestTheirClaims(t *testing.T) {
	h := newHarness(t)
	lumen := h.customer("Café Lumen", nil)
	shop := h.project("lumen", lumen)
	anna := h.joins("anna", lumen, "owner")
	site := h.site(shop, "blog")
	h.exec("INSERT INTO site_domains (name, site_id, is_primary, created_at) VALUES ('blog.lumen.example', $1, true, now())", site)
	h.exec("INSERT INTO domain_claims (customer_id, name, state, word, entered_at) VALUES ($1, 'lumen.example', 'waits', 'w', $2), ($1, 'other.example', 'waits', 'w', $2)", lumen, h.now.Add(-time.Hour))
	h.want(anna, "", "today: Show that lumen.example is yours")
}

// TestTheirUpdates: an update that made something worse waits for somebody, until another try or until they have seen to it.
func TestTheirUpdates(t *testing.T) {
	h := newHarness(t)
	lumen, kern := h.customer("Café Lumen", nil), h.customer("Studio Kern", nil)
	project := h.project("lumen", lumen)
	anna, rob := h.joins("anna", lumen, "owner"), h.joins("rob", lumen, "read_only")
	shop, other := h.site(project, "shop"), h.site(h.project("kern", kern), "blog")
	try := func(site uuid.UUID, ago time.Duration, outcome, updates string) {
		h.exec(`INSERT INTO wordpress_tries (id, site_id, at_night, wanted, state, outcome, tried, started_at, since, ended_at) VALUES (gen_random_uuid(), $1, true, '{}', 'ended', $2, $3, $4, $4, $4)`,
			site, outcome, `{"updates": [`+updates+`]}`, h.now.Add(-ago))
	}
	worse := func(title string) string {
		return `{"kind": "plugin", "name": "x", "title": "` + title + `", "to": "11.4", "state": "worse", "worse": [{"path": "/checkout/", "title": "Checkout", "faults": [{"what": "fails", "was": 200, "is": 500}]}]}`
	}
	try(other, time.Hour, "held", worse("Theirs"))
	try(shop, 3*time.Hour, "updated", `{"kind": "core", "title": "WordPress", "to": "7.2", "state": "good"}`)
	h.want(anna, "")
	try(shop, 2*time.Hour, "updated", `{"kind": "core", "title": "WordPress", "to": "7.2", "state": "good"}, `+worse("WooCommerce"))
	h.want(anna, "", "soon: WooCommerce 11.4 does not go well with shop")
	h.want(rob, "")
	if n := h.list(anna, "")[0]; n.GetWhy() != "Tried on a copy: the page Checkout answers with the error 500. The site keeps the version that it has." || !strings.HasSuffix(n.GetLink(), "/sites/shop") {
		t.Errorf("%v", n)
	}
	h.exec("UPDATE wordpress_tries SET settled = true WHERE site_id = $1", shop)
	h.want(anna, "")
	try(shop, time.Hour, "held", worse("WooCommerce")+", "+worse("Elementor"))
	h.want(anna, "", "soon: 2 updates do not go well with shop")
	try(shop, time.Minute, "failed", "")
	h.want(anna, "")
}

func TestTheirMoney(t *testing.T) {
	h := newHarness(t)
	lumen := h.customer("Café Lumen", nil)
	h.project("lumen", lumen)
	anna, mia := h.joins("anna", lumen, "owner"), h.joins("mia", lumen, "member")
	host := h.seller("Nordlicht", nil)
	h.exec("UPDATE brands SET seller_id = $1", host)
	stripe := h.id(`INSERT INTO payment_services (seller_id, service, account_id, real, public_key, key_sealed, key_hint, checked_at, connected_at) VALUES ($1, 'stripe', 'acct_1', true, 'pk', 'x', '1234', now(), now()) RETURNING id`, host)
	way := h.id(`INSERT INTO ways_to_pay (service_id, customer_id, way_id, kind, brand, last4, ends_month, ends_year, agreed_text, agreed_at, agreed_on) VALUES ($1, $2, 'pm_1', 'card', 'visa', '4242', 12, 2026, '', now(), now()) RETURNING id`, stripe, lumen)
	bill := func(number, due string) uuid.UUID {
		id := h.id(`INSERT INTO invoices (seller_id, customer_id, kind, number, issued_at, issued_on, due_at, due_on, currency, net, tax, gross, language, created_at, updated_at)
			VALUES ($1, $2, 'invoice', $3, now(), '2026-12-01', now(), $4, 'EUR', 1900, 0, 1900, 'en', now(), now()) RETURNING id`, host, lumen, number, due)
		// Both sides at once, as the database wants them.
		h.exec(`WITH m AS (INSERT INTO ledger_movements (key, kind, customer_id, happened_at, created_at, seller_id) VALUES ($1::text, 'issued', $2::uuid, now(), now(), $3) RETURNING id)
			INSERT INTO ledger_entries (movement_id, account, customer_id, invoice_id, currency, amount)
			SELECT m.id, x.account, $2::uuid, x.invoice, 'EUR', x.amount FROM m, (VALUES ('receivable', $4::uuid, 1900), ('income', NULL, -1900)) x(account, invoice, amount)`, number, lumen, host, id)
		return id
	}
	late := bill("INV-1", "2026-12-20")
	h.want(anna, "", "today: The bill INV-1 is late")
	h.want(mia, "")
	if n := h.find(anna, "The bill INV-1 is late"); n.GetWhy() != "€19.00, due on 20 December." || n.GetLink() != "/panel/bills/"+lumen.String()+"/"+late.String() {
		t.Errorf("the late bill: %v", n)
	}
	// One that comes, for which the card is not good any more.
	next := bill("INV-2", "2027-01-10")
	h.want(anna, "", "today: The bill INV-1 is late", "soon: Your card ending in 4242 runs out")
	h.exec(`INSERT INTO payment_attempts (service_id, customer_id, invoice_id, currency, amount, real, way_id, by_itself, state, taken_result, refusal_text, created_at, looked_at) VALUES ($1, $2, $3, 'EUR', 1900, true, $4, true, 'new', 'another', 'the bank says that there is too little money', $5, now())`, stripe, lumen, next, way, h.now.Add(-time.Hour))
	h.want(anna, "", "today: The bill INV-1 is late", "today: The money for the bill INV-2 could not be taken", "soon: Your card ending in 4242 runs out")
	if n := h.find(anna, "The money for the bill INV-2 could not be taken"); n.GetWhy() != "€19.00, due on 10 January. The bank says that there is too little money." {
		t.Errorf("what could not be taken: %v", n)
	}
	// What the host waits longer for, nobody has to do anything about.
	h.exec("INSERT INTO late_bills (invoice_id, more_until) VALUES ($1, '2027-01-15')", late)
	h.want(anna, "", "today: The money for the bill INV-2 could not be taken", "soon: Your card ending in 4242 runs out")
	h.exec("UPDATE late_bills SET more_until = NULL, suspended_on = '2026-12-29'")
	h.want(anna, "", "now: The bill INV-1 is late", "today: The money for the bill INV-2 could not be taken", "soon: Your card ending in 4242 runs out")

	h.exec("UPDATE late_bills SET more_until = '2027-01-15'")
	h.exec("UPDATE ways_to_pay SET removed_at = now()")
	h.want(anna, "")
	h.terms = []string{"Terms of service", "Privacy"}
	h.own = []*domainv1.OwnDomain{
		{Id: "1", Name: "a.example", State: domainv1.OwnDomainState_OWN_DOMAIN_STATE_THERE, EndsAt: timestamppb.New(h.now.Add(9 * 24 * time.Hour)), Renewal: domainv1.DomainRenewal_DOMAIN_RENEWAL_ENDS},
		{Id: "2", Name: "b.example", State: domainv1.OwnDomainState_OWN_DOMAIN_STATE_THERE, EndsAt: timestamppb.New(h.now.Add(9 * 24 * time.Hour)), Renewal: domainv1.DomainRenewal_DOMAIN_RENEWAL_RENEWS},
		{Id: "3", Name: "c.example", State: domainv1.OwnDomainState_OWN_DOMAIN_STATE_THERE, EndsAt: timestamppb.New(h.now.Add(90 * 24 * time.Hour)), Renewal: domainv1.DomainRenewal_DOMAIN_RENEWAL_ENDS},
		{Id: "4", Name: "d.example", State: domainv1.OwnDomainState_OWN_DOMAIN_STATE_THERE, Proof: domainv1.HolderProof_HOLDER_PROOF_OPEN, HolderEmail: "anna@example.com", ProofBy: timestamppb.New(h.now.Add(5 * 24 * time.Hour))},
		{Id: "5", Name: "e.example", State: domainv1.OwnDomainState_OWN_DOMAIN_STATE_COMING, Move: &domainv1.DomainMove{Needs: domainv1.MoveNeeds_MOVE_NEEDS_CODE}},
		{Id: "6", Name: "f.example", State: domainv1.OwnDomainState_OWN_DOMAIN_STATE_OUT, EndsAt: timestamppb.New(h.now.Add(-24 * time.Hour)), BackUntil: timestamppb.New(h.now.Add(20 * 24 * time.Hour))},
		{Id: "7", Name: "g.example", State: domainv1.OwnDomainState_OWN_DOMAIN_STATE_OUT, EndsAt: timestamppb.New(h.now.Add(-24 * time.Hour)), ComesBack: true},
	}
	h.want(anna, "",
		"now: f.example has run out",
		"today: Confirm the email address of d.example",
		"today: The move of e.example needs you",
		"today: Please read, and agree to: Terms of service, Privacy",
		"soon: a.example ends, and nobody renews it",
	)
	h.want(mia, "")
	if n := h.find(anna, "a.example ends, and nobody renews it"); n.GetLink() != "/panel/domains/"+lumen.String()+"/1" || n.GetUntil() == nil {
		t.Errorf("the domain: %v", n)
	}
}

// Whoever is with two customers reads which one it is about.
func TestTwoCustomers(t *testing.T) {
	h := newHarness(t)
	lumen, kern := h.customer("Café Lumen", nil), h.customer("Studio Kern", nil)
	anna := h.joins("anna", lumen, "owner")
	h.exec("UPDATE brands SET seller_id = $1", h.seller("Nordlicht", nil))
	h.terms = []string{"Terms of service"}
	if n := h.list(anna, "")[0]; n.GetWhy() != "Your host asks you for that." {
		t.Errorf("with one: %v", n)
	}
	p, _ := auth.PrincipalFrom(anna)
	h.exec("INSERT INTO memberships (user_id, organization_id, role) VALUES ($1, $2, 'owner')", p.UserID, kern)
	list := h.list(anna, "")
	if len(list) != 2 || list[0].GetWhy() != "Café Lumen. Your host asks you for that." || list[1].GetWhy() != "Studio Kern. Your host asks you for that." {
		t.Errorf("with two: %v", list)
	}
}

func TestTheirAnswers(t *testing.T) {
	h := newHarness(t)
	lumen := h.customer("Café Lumen", nil)
	anna := h.joins("anna", lumen, "owner")
	mia := h.joins("mia", lumen, "member")
	id := func(ctx context.Context) uuid.UUID { p, _ := auth.PrincipalFrom(ctx); return p.UserID }
	h.ticket("My shop is slow", "answered", 90, lumen, id(anna), nil)
	h.ticket("Another thing", "open", 90, lumen, id(anna), nil)
	h.want(anna, "", "today: You have an answer")
	h.want(mia, "")
	n := h.list(anna, "")[0]
	if n.GetWhy() != "“My shop is slow”" || !strings.HasPrefix(n.GetLink(), "/panel/help/") {
		t.Errorf("the answer: %v", n)
	}
	for i := range 3 {
		h.ticket("More "+number(i), "answered", 60, lumen, id(anna), nil)
	}
	h.want(anna, "", "today: You have 4 answers")
}

// TestHoles has known holes in WordPress sites, for the people of the sites and for the host (ADR-0089).
func TestHoles(t *testing.T) {
	h := newHarness(t)
	lumen, kern := h.customer("Café Lumen", nil), h.customer("Studio Kern", nil)
	project, theirs := h.project("lumen", lumen), h.project("kern", kern)
	anna, rob := h.joins("anna", lumen, "owner"), h.joins("rob", lumen, "read_only")
	shop, host := h.site(project, "shop"), h.as(h.jonas, auth.RoleOwner)
	part := func(site uuid.UUID, kind, folder, title string, grade int, closes bool, ago time.Duration) {
		h.exec("INSERT INTO wordpress_sites (site_id, read_at) VALUES ($1, $2) ON CONFLICT DO NOTHING", site, h.now)
		h.exec(`INSERT INTO wordpress_parts (site_id, kind, folder, title, version, newest, grade, holes, update_closes, open_since) VALUES ($1, $2, $3, $4, '1', '2', $5, $6, $7, $8)`,
			site, kind, folder, title, grade, fmt.Sprintf(`[{"n": "2026-1", "v": [["", "", "2"]], "w": "anyone", "d": "database", "p": 75, "g": %d}]`, grade), closes, h.now.Add(-ago))
	}
	// What no update closes, and not everybody can use, waits for nobody.
	part(shop, "plugin", "forms", "Forms", 2, false, time.Hour)
	part(shop, "plugin", "small", "Small", 1, true, time.Hour)
	h.want(anna, "")
	part(shop, "theme", "meadow", "Meadow", 2, true, time.Hour)
	h.want(anna, "", "soon: Meadow on shop has a hole")
	h.want(host, "")
	part(shop, "plugin", "woocommerce", "WooCommerce", 3, true, 2*time.Hour)
	h.want(anna, "", "now: WooCommerce and one more on shop have holes")
	h.want(rob, "")
	h.want(host, "", "now: WooCommerce on shop has a hole that anybody can use")
	if n := h.list(host, "")[0]; n.GetWhy() != "Anybody can read the database. Version 2 closes it." || n.GetAction() != "Close it" || !strings.HasSuffix(n.GetLink(), "/sites/shop") {
		t.Errorf("%v", n)
	}
	h.exec("UPDATE wordpress_parts SET update_closes = false, gone = true WHERE folder = 'woocommerce'")
	if n := h.list(host, "")[0]; !strings.HasSuffix(n.GetWhy(), "No update will come: WordPress.org has taken it away.") {
		t.Errorf("%v", n)
	}
	// Many sites are one entry for the host.
	for i := range 6 {
		part(h.site(theirs, fmt.Sprintf("site%d", i)), "core", "", "", 3, true, time.Hour)
	}
	h.want(host, "", "now: 7 sites have a hole that anybody can use")
	if n := h.list(host, "")[0]; n.GetLink() != "/console/wordpress" || n.GetCount() != 7 {
		t.Errorf("%v", n)
	}
	h.want(anna, "", "now: WooCommerce and one more on shop have holes")
}
