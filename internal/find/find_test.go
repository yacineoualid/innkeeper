// SPDX-License-Identifier: AGPL-3.0-only

package find

import (
	"bytes"
	"context"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	findv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/find/v1"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/monitor"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
	"github.com/yacineoualid/innkeeper/internal/store/storetest"
)

type harness struct {
	*testing.T
	st    *store.Store
	svc   *Service
	now   time.Time
	node  uuid.UUID
	host  uuid.UUID
	fills []monitor.Filling
	log   bytes.Buffer
	n     int
}

func newHarness(t *testing.T) *harness {
	h := &harness{T: t, st: storetest.New(t), now: time.Date(2026, 12, 31, 9, 11, 0, 0, time.UTC), node: uuid.New()}
	h.svc = New(h.st, Config{
		Now: func() time.Time { return h.now }, Online: 90 * time.Second,
		FillingUp: func(context.Context) ([]monitor.Filling, error) { return h.fills, nil },
	}, slog.New(slog.NewTextHandler(&h.log, &slog.HandlerOptions{Level: slog.LevelDebug})))
	if _, err := h.st.Queries().InsertNode(t.Context(), db.InsertNodeParams{ID: h.node, Name: "fra-1", Roles: []string{"web"}, Now: h.now, CertSerial: "1", CertExpiresAt: h.now, Facts: []byte("{}")}); err != nil {
		t.Fatal(err)
	}
	h.exec("UPDATE nodes SET last_seen_at = $1, public_ipv4 = '192.0.2.10'", h.now.Add(-20*time.Second))
	h.host = h.id("SELECT id FROM sellers WHERE reseller_id IS NULL ORDER BY created_at LIMIT 1")
	return h
}

func (h *harness) id(sql string, args ...any) (id uuid.UUID) {
	h.Helper()
	if err := h.st.Pool().QueryRow(h.Context(), sql, args...).Scan(&id); err != nil {
		h.Fatalf("%s: %v", sql, err)
	}
	return id
}

func (h *harness) exec(sql string, args ...any) {
	h.Helper()
	if _, err := h.st.Pool().Exec(h.Context(), sql, args...); err != nil {
		h.Fatalf("%s: %v", sql, err)
	}
}

func (h *harness) person(name string) uuid.UUID {
	h.Helper()
	return h.id("INSERT INTO users (email, name, webauthn_handle, created_at) VALUES (lower($1) || '@example.com', $1, convert_to($1, 'UTF8'), now()) RETURNING id", name)
}

func (h *harness) as(user uuid.UUID, role string) context.Context {
	return auth.WithPrincipal(h.Context(), &auth.Principal{UserID: user, Role: role})
}

func (h *harness) staff(name, role string) context.Context { return h.as(h.person(name), role) }

func (h *harness) joins(name string, customer uuid.UUID, role string) context.Context {
	h.Helper()
	who := h.person(name)
	h.exec("INSERT INTO memberships (user_id, organization_id, role) VALUES ($1, $2, $3)", who, customer, role)
	return h.as(who, "")
}

func userOf(ctx context.Context) uuid.UUID {
	p, _ := auth.PrincipalFrom(ctx)
	return p.UserID
}

func (h *harness) customer(name string, reseller any) uuid.UUID {
	h.Helper()
	return h.id("INSERT INTO organizations (kind, name, reseller_id) VALUES ('customer', $1, $2) RETURNING id", name, reseller)
}

func (h *harness) project(name string, customer any) uuid.UUID {
	h.Helper()
	return h.id("INSERT INTO hosting_accounts (node_id, name, customer_id, cpu_percent, memory_bytes, processes, created_at, updated_at) VALUES ($1, $2, $3, 1, 1, 1, now(), now()) RETURNING id", h.node, name, customer)
}

func (h *harness) site(project uuid.UUID, name string, domains ...string) uuid.UUID {
	h.Helper()
	id := h.id("INSERT INTO sites (account_id, name, kind, created_at, updated_at) VALUES ($1, $2, 'static', now(), now()) RETURNING id", project, name)
	for i, d := range domains {
		h.exec("INSERT INTO site_domains (name, site_id, is_primary, created_at) VALUES ($1, $2, $3, now())", d, id, i == 0)
	}
	return id
}

func (h *harness) zone(project uuid.UUID, name, leads string) uuid.UUID {
	h.Helper()
	return h.id("INSERT INTO zones (account_id, name, serial, leads, created_at, updated_at) VALUES ($1, $2, 1, $3, now(), now()) RETURNING id", project, name, leads)
}

// mail adds a domain with mail and a mailbox in which so much is used, and an address that leads to it.
func (h *harness) mail(project uuid.UUID, domain, box, address string, used uint64) {
	h.Helper()
	m := h.id("INSERT INTO mail_domains (account_id, name, selector, public_key, private_key, created_at, updated_at) VALUES ($1, $2, 's', 'p', 'k', now(), now()) RETURNING id", project, domain)
	b := h.id("INSERT INTO mailboxes (domain_id, name, size_bytes, created_at) VALUES ($1, $2, 5000, now()) RETURNING id", m, box)
	h.exec("INSERT INTO mail_addresses (domain_id, name, leads_to, created_at) VALUES ($1, $2, '{x@example.com}', now())", m, address)
	report, err := proto.Marshal(&agentv1.MailDomainReport{Mailboxes: []*agentv1.MailboxUse{{Id: b.String(), Bytes: used}}})
	if err != nil {
		h.Fatal(err)
	}
	h.n++
	h.exec("INSERT INTO node_objects (node_id, kind, object_id, generation, spec, revision, report) VALUES ($1, 'mail_domain', $2, 1, '', $4, $3)", h.node, m, report, h.n)
}

func (h *harness) ticket(number, subject, state string, minutes int, customer, project, asker, reseller any) uuid.UUID {
	h.Helper()
	return h.id(`INSERT INTO tickets (number, thread, customer_id, project_id, asked_by, topic, subject, state, since, language, created_at, changed_at, reseller_id)
		VALUES ($1, gen_random_uuid()::text, $2, $3, $4, 'trouble', $5, $6, $7, 'en', $7, $7, $8) RETURNING id`, number, customer, project, asker, subject, state, h.now.Add(-time.Duration(minutes)*time.Minute), reseller)
}

// bill is one of 19 euros, of which so much is still to pay.
func (h *harness) bill(seller, customer uuid.UUID, number, issued string, owed int64) uuid.UUID {
	h.Helper()
	id := h.id(`INSERT INTO invoices (seller_id, customer_id, kind, number, issued_at, issued_on, due_at, due_on, currency, net, tax, gross, language, created_at, updated_at)
		VALUES ($1, $2, 'invoice', $3, $4::date, $4::date, $4::date + 14, $4::date + 14, 'EUR', 1900, 0, 1900, 'en', now(), now()) RETURNING id`, seller, customer, number, issued)
	move := func(kind string, amount int64) {
		h.exec(`WITH m AS (INSERT INTO ledger_movements (key, kind, customer_id, happened_at, created_at, seller_id) VALUES ($1::text, 'issued', $2::uuid, now(), now(), $3) RETURNING id)
			INSERT INTO ledger_entries (movement_id, account, customer_id, invoice_id, currency, amount)
			SELECT m.id, x.account, $2::uuid, x.invoice, 'EUR', x.amount FROM m, (VALUES ('receivable', $4::uuid, $5::bigint), ('income', NULL, -$5::bigint)) x(account, invoice, amount)`, kind+number, customer, seller, id, amount)
	}
	if move("a", 1900); owed < 1900 {
		move("b", owed-1900)
	}
	return id
}

// registered is a domain that a customer has through the host.
func (h *harness) registered(customer uuid.UUID, project any, name string) uuid.UUID {
	h.Helper()
	product := h.id(`INSERT INTO products (seller_id, kind, name, shelf, created_at, updated_at) VALUES ($1, 'other', $2, 'on_sale', now(), now()) RETURNING id`, h.host, name)
	price := h.id(`INSERT INTO product_prices (product_id, currency, period, amount, setup, tax_included, created_at) VALUES ($1, 'EUR', 'year', 1200, 0, true, now()) RETURNING id`, product)
	sub := h.id(`INSERT INTO subscriptions (customer_id, product_id, price_id, started_at) VALUES ($1, $2, $3, now()) RETURNING id`, customer, product, price)
	registrar := h.id(`INSERT INTO registrars (seller_id, kind, account_id, trial, username, secret_sealed, currency, balance, checked_at, connected_at, disconnected_at) VALUES ($1, 'openprovider', $2, false, 'x', NULL, 'EUR', 0, now(), now(), now()) RETURNING id`, h.host, name)
	return h.id(`INSERT INTO domains (name, customer_id, project_id, subscription_id, registrar_id, holder, name_servers, state, created_at, began_at, registered_at, ready_at, ends_at)
		VALUES ($1, $2, $3, $4, $5, '{}', '{a,b}', 'active', now(), now(), now(), now(), now() + interval '1 year') RETURNING id`, name, customer, project, sub, registrar)
}

func (h *harness) search(ctx context.Context, req *findv1.FindRequest) *findv1.FindResponse {
	h.Helper()
	r, err := h.svc.Find(ctx, req)
	if err != nil {
		h.Fatalf("%q: %v", req.GetWords(), err)
	}
	return r
}

var kindNames = map[findv1.FoundKind]string{}

func init() {
	for n, name := range findv1.FoundKind_name {
		kindNames[findv1.FoundKind(n)] = strings.ReplaceAll(strings.ToLower(strings.TrimPrefix(name, "FOUND_KIND_")), "_", " ")
	}
}

func names(r *findv1.FindResponse) []string {
	var out []string
	for _, f := range r.GetFound() {
		out = append(out, kindNames[f.GetKind()]+" "+f.GetName())
	}
	return out
}

func (h *harness) want(ctx context.Context, words string, want ...string) {
	h.Helper()
	h.wants(ctx, &findv1.FindRequest{Words: words}, want...)
}

func (h *harness) wants(ctx context.Context, req *findv1.FindRequest, want ...string) {
	h.Helper()
	if got := names(h.search(ctx, req)); !slices.Equal(got, want) {
		h.Errorf("%q finds\n  %s\nand should find\n  %s", req.GetWords(), strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
}

// town is a host with two customers, a reseller with one, and a project of the host's own. In the name of each thing is a
// word that says whose it is: tulip, bike, quince and inn.
type town struct {
	*harness
	tulips, bikes, agency, quinces     uuid.UUID
	tulipShop, bikeShop, bikeSecond    uuid.UUID
	firm                               uuid.UUID
	anna, mia, rob, bert, gus, nobody  context.Context
	owner, admin, billing, support, au context.Context
	rita, ron                          context.Context
}

func newTown(t *testing.T) *town {
	h := newHarness(t)
	n := &town{harness: h}
	n.tulips, n.bikes = h.customer("Annas Tulips", nil), h.customer("Bert Bikes", nil)
	n.agency = h.customer("Agency Zeder", nil)
	h.exec("INSERT INTO resellers (organization_id, since) VALUES ($1, now())", n.agency)
	n.firm = h.id(`INSERT INTO sellers (legal_name, address_lines, city, country, currency, reseller_id, created_at, updated_at) VALUES ('Zeder', '{Quay 2}', 'Dublin', 'IE', 'EUR', $1, now(), now()) RETURNING id`, n.agency)
	n.quinces = h.customer("Quince Garden", n.agency)
	brand := h.id("INSERT INTO brands (seller_id, reseller_id, name, host, created_at, updated_at) VALUES ($1, $2, 'Zeder', 'panel.zeder.example', now(), now()) RETURNING id", n.firm, n.agency)
	h.exec("UPDATE organizations SET brand_id = $1 WHERE id = $2", brand, n.quinces)
	n.anna, n.mia, n.rob = h.joins("Anna", n.tulips, "owner"), h.joins("Mia", n.tulips, "member"), h.joins("Rob", n.tulips, "read_only")
	n.bert, n.nobody = h.joins("Bert", n.bikes, "owner"), h.as(h.person("Nobody"), "")
	n.rita, n.ron = h.joins("Rita", n.agency, "owner"), h.joins("Ron", n.agency, "read_only")
	quentin := h.person("Quentin")
	h.exec("UPDATE users SET brand_id = $1 WHERE id = $2", brand, quentin)
	h.exec("INSERT INTO memberships (user_id, organization_id, role) VALUES ($1, $2, 'owner')", quentin, n.quinces)
	n.owner, n.admin, n.billing = h.staff("Jonas", auth.RoleOwner), h.staff("Sam", auth.RoleSysadmin), h.staff("Bea", auth.RoleBilling)
	n.support, n.au = h.staff("Sue", auth.RoleSupport), h.staff("Aud", auth.RoleAuditor)

	filled := func(word string, customer any) uuid.UUID {
		p := h.project(word+"shop", customer)
		h.site(p, word+"-site", word+"-tree.example", "www."+word+"-tree.example")
		h.zone(p, word+"-tree.example", "used")
		h.mail(p, word+"-tree.example", "orders", "sales", 1400)
		h.exec("INSERT INTO databases (account_id, engine, name, created_at, updated_at) VALUES ($1, 'mariadb', $2, now(), now())", p, word+"_wp")
		h.exec("INSERT INTO processes (account_id, node_id, name, kind, command, runtime_kind, created_at, updated_at) VALUES ($1, $2, $3, 'worker', 'true', 'none', now(), now())", p, h.node, word+"-queue")
		h.n++
		h.exec("INSERT INTO container_apps (id, account_id, node_id, name, file, services, findings, network, created_at, updated_at) VALUES (gen_random_uuid(), $1, $2, $3, 'services: {}', '', '', $4, now(), now())", p, h.node, word+"-cloud", h.n)
		return p
	}
	n.tulipShop, n.bikeShop = filled("tulip", n.tulips), filled("bike", n.bikes)
	filled("quince", n.quinces)
	filled("inn", nil)
	n.bikeSecond = h.project("bikesecond", n.bikes)
	h.site(n.bikeSecond, "bike-blog", "bike-blog.example")
	gus := h.person("Gus")
	h.exec("INSERT INTO project_members (user_id, account_id, role, created_at) VALUES ($1, $2, 'read_only', now())", gus, n.bikeShop)
	n.gus = h.as(gus, "")

	h.registered(n.tulips, n.tulipShop, "tulip-tree.example")
	h.registered(n.tulips, nil, "tulip-new.example")
	h.registered(n.bikes, nil, "bike-new.example")
	h.bill(h.host, n.tulips, "TULIP-1", "2026-12-14", 0)
	h.bill(h.host, n.bikes, "BIKE-1", "2026-12-20", 1900)
	h.bill(n.firm, n.quinces, "QUINCE-1", "2026-11-01", 1900)
	h.ticket("T-TULIP1", "The tulip page is slow", "open", 69, n.tulips, n.tulipShop, userOf(n.mia), nil)
	h.ticket("T-BIKE1", "A bike is missing", "answered", 100, n.bikes, n.bikeShop, nil, nil)
	h.ticket("T-BIKE2", "How do I add a bike?", "open", 30, n.bikes, n.bikeShop, gus, nil)
	h.ticket("T-QUINCE1", "Jam of quince", "open", 20, n.quinces, nil, nil, n.agency)
	return n
}

// all is what there is of a customer, by the word in its names.
func all(word string, but ...string) []string {
	out := []string{
		"site " + word + "-site", "project " + word + "shop", "domain " + word + "-tree.example", "mailbox orders@" + word + "-tree.example", "mail address sales@" + word + "-tree.example",
		"database " + word + "_wp", "app " + word + "-cloud", "app " + word + "-queue",
	}
	return slices.DeleteFunc(out, func(s string) bool { return slices.Contains(but, strings.Fields(s)[0]) })
}

// TestWhoFindsWhat has everybody look for everything, by the word that is in the names of each side.
func TestWhoFindsWhat(t *testing.T) {
	n := newTown(t)
	sorted := func(lists ...[]string) []string {
		out := slices.Concat(lists...)
		slices.Sort(out)
		return out
	}
	tulip := sorted(all("tulip"))
	mine := []string{"domain tulip-new.example", "ticket The tulip page is slow", "bill TULIP-1"}
	bikes := []string{"domain bike-new.example", "ticket A bike is missing", "ticket How do I add a bike?", "bill BIKE-1", "site bike-blog", "project bikesecond"}
	quince := []string{"ticket Jam of quince", "bill QUINCE-1"}
	for _, c := range []struct {
		who      string
		ctx      context.Context
		reseller uuid.UUID
		finds    map[string][]string
	}{
		{"an owner", n.anna, uuid.Nil, map[string][]string{"tulip": sorted(tulip, mine)}},
		{"a member, who asked", n.mia, uuid.Nil, map[string][]string{"tulip": sorted(tulip, mine[1:2])}},
		{"somebody who only reads", n.rob, uuid.Nil, map[string][]string{"tulip": tulip}},
		{"another owner", n.bert, uuid.Nil, map[string][]string{"bike": sorted(all("bike"), bikes)}},
		{"a guest of one project, who asked", n.gus, uuid.Nil, map[string][]string{"bike": sorted(all("bike"), bikes[2:3])}},
		{"nobody's", n.nobody, uuid.Nil, nil},
		{"a reseller's owner, for what is their own", n.rita, uuid.Nil, nil},
		{"a reseller's owner", n.rita, n.agency, map[string][]string{"quince": sorted(all("quince"), quince, []string{"customer Quince Garden", "person Quentin"})}},
		{"somebody there who only reads", n.ron, n.agency, map[string][]string{"quince": sorted(all("quince"), quince[:1], []string{"customer Quince Garden", "person Quentin"})}},
		{"who looks as a customer", auth.WithPrincipal(t.Context(), &auth.Principal{UserID: uuid.New(), Look: &auth.Look{Customer: n.tulips, CustomerName: "Annas Tulips", Staff: true}}), uuid.Nil, map[string][]string{"tulip": tulip}},
		{"who looks as a guest", auth.WithPrincipal(t.Context(), &auth.Principal{UserID: uuid.New(), Look: &auth.Look{Customer: n.bikes, Project: n.bikeShop, CustomerName: "Bert Bikes", Staff: true}}), uuid.Nil, map[string][]string{"bike": all("bike")}},
		{"the host's owner", n.owner, uuid.Nil, map[string][]string{
			"tulip": sorted(tulip, mine, []string{"customer Annas Tulips", "person Anna", "person Mia", "person Rob"}), "inn": all("inn"),
			"bike": sorted(all("bike"), bikes, []string{"customer Bert Bikes", "person Bert"}), "quince": sorted(all("quince"), quince[:1], []string{"customer Quince Garden", "person Quentin"}),
		}},
		{"who does the billing", n.billing, uuid.Nil, map[string][]string{
			"tulip": sorted(tulip, mine, []string{"customer Annas Tulips", "person Anna", "person Mia", "person Rob"}), "inn": all("inn"),
			"bike": sorted(all("bike"), bikes, []string{"customer Bert Bikes", "person Bert"}), "quince": sorted(all("quince"), quince[:1], []string{"customer Quince Garden", "person Quentin"}),
		}},
		{"a sysadmin, who does not see money", n.admin, uuid.Nil, map[string][]string{
			"tulip": sorted(tulip, mine[1:2], []string{"customer Annas Tulips", "person Anna", "person Mia", "person Rob"}), "inn": all("inn"),
			"bike": sorted(all("bike"), bikes[1:3], bikes[4:], []string{"customer Bert Bikes", "person Bert"}), "quince": sorted(all("quince"), quince[:1], []string{"customer Quince Garden", "person Quentin"}),
		}},
		{"an auditor, who does not read tickets", n.au, uuid.Nil, map[string][]string{
			"tulip": sorted(tulip, mine[:1], mine[2:], []string{"customer Annas Tulips", "person Anna", "person Mia", "person Rob"}), "inn": all("inn"),
			"bike": sorted(all("bike"), bikes[:1], bikes[3:], []string{"customer Bert Bikes", "person Bert"}), "quince": sorted(all("quince"), []string{"customer Quince Garden", "person Quentin"}),
		}},
	} {
		for _, word := range []string{"tulip", "bike", "quince", "inn"} {
			var resellerID string
			if c.reseller != uuid.Nil {
				resellerID = c.reseller.String()
			}
			got := names(n.search(c.ctx, &findv1.FindRequest{Words: word, ResellerId: resellerID}))
			slices.Sort(got)
			want := slices.Sorted(slices.Values(c.finds[word]))
			if !slices.Equal(got, want) {
				t.Errorf("%s finds by %q\n  %s\nand should find\n  %s", c.who, word, strings.Join(got, "\n  "), strings.Join(want, "\n  "))
			}
		}
	}
}

// TestNobodyLearnsMore has each of them look for what others have, in every way that comes to mind. Nothing is found, and nothing
// says that there would be something: not even whose a project is, to a guest of it.
func TestNobodyLearnsMore(t *testing.T) {
	n := newTown(t)
	empty := func(who string, ctx context.Context, reseller string, words ...string) {
		t.Helper()
		for _, w := range words {
			if r := n.search(ctx, &findv1.FindRequest{Words: w, ResellerId: reseller}); len(r.GetFound()) > 0 || r.GetMore() || r.GetInside() != nil {
				t.Errorf("%s finds by %q: %v", who, w, r)
			}
		}
	}
	berts := []string{"bike", "Bert Bikes", "BIKE-1", "T-BIKE1", "orders@bike-tree.example", "https://www.bike-tree.example/", "bike_wp", "bike-queue", "bert@example.com", "bikesecond"}
	empty("anna", n.anna, "", berts...)
	empty("a member", n.mia, "", append(berts, "TULIP-1", "tulip-new")...)
	empty("nobody", n.nobody, "", append(berts, "tulip", "quince", "inn", "fra-1", "mail", "sites", "bill", "192.0.2.10")...)
	// A guest does not learn whose the project is, neither what else they have.
	empty("a guest", n.gus, "", "bert", "Bert Bikes", "bert orders", "bikesecond", "bike-blog", "bike-new", "BIKE-1", "T-BIKE1", "missing")
	for _, w := range []string{"bike", "orders", "site", "ticket"} {
		for _, f := range n.search(n.gus, &findv1.FindRequest{Words: w}).GetFound() {
			if f.GetCustomer() != "" || f.GetCustomerId() != "" || strings.Contains(f.String(), "Bert") {
				t.Errorf("a guest reads whose it is: %v", f)
			}
		}
	}
	// People of customers do not find each other here, nor servers, nor what the host has.
	empty("anna", n.anna, "", "mia", "rob@example.com", "fra-1", "192.0.2.10", "inn", "Jonas", "guard")
	empty("a reseller's owner", n.rita, n.agency.String(), append(berts, "tulip", "inn", "fra-1", "TULIP-1", "Agency", "192.0.2.10")...)
	// Nor what another reseller has.
	other := n.customer("Agency Other", nil)
	n.exec("INSERT INTO resellers (organization_id, since) VALUES ($1, now())", other)
	theirs := n.customer("Plum Farm", other)
	n.site(n.project("plumshop", theirs), "plum-site", "plum.example")
	n.ticket("T-PLUM", "Jam of plum", "open", 20, theirs, nil, nil, other)
	empty("a reseller's owner", n.rita, n.agency.String(), "plum", "T-PLUM")
	empty("one there who only reads", n.ron, n.agency.String(), "QUINCE-1")
	empty("who does the billing", n.billing, "", "fra-1", "192.0.2.10")
	empty("an auditor", n.au, "", "T-BIKE1", "missing")
	empty("a sysadmin", n.admin, "", "BIKE-1", "bike-new.example")
	// What a reseller sells, the host does not see.
	empty("the owner", n.owner, "", "QUINCE-1")

	for who, c := range map[string]struct {
		ctx context.Context
		req *findv1.FindRequest
	}{
		"a customer, for a reseller":                        {n.anna, &findv1.FindRequest{Words: "quince", ResellerId: n.agency.String()}},
		"the staff, as a reseller":                          {n.owner, &findv1.FindRequest{Words: "quince", ResellerId: n.agency.String()}},
		"a reseller's owner, with no ID":                    {n.rita, &findv1.FindRequest{Words: "quince", ResellerId: "x"}},
		"a reseller's owner, while they look as a customer": {auth.WithPrincipal(t.Context(), &auth.Principal{UserID: userOf(n.rita), Look: &auth.Look{Customer: n.quinces}}), &findv1.FindRequest{Words: "quince", ResellerId: n.agency.String()}},
		"a customer, within another one":                    {n.anna, &findv1.FindRequest{CustomerId: n.bikes.String()}},
		"a guest, within the customer":                      {n.gus, &findv1.FindRequest{CustomerId: n.bikes.String()}},
		"a reseller's, within one of the host's":            {n.rita, &findv1.FindRequest{ResellerId: n.agency.String(), CustomerId: n.bikes.String()}},
		"a reseller's, within one of another's":             {n.rita, &findv1.FindRequest{ResellerId: n.agency.String(), CustomerId: theirs.String()}},
		"a reseller's, for another one":                     {n.rita, &findv1.FindRequest{Words: "plum", ResellerId: other.String()}},
		"a reseller's, within their own firm":               {n.rita, &findv1.FindRequest{ResellerId: n.agency.String(), CustomerId: n.agency.String()}},
		"the staff, within nobody":                          {n.owner, &findv1.FindRequest{CustomerId: uuid.NewString()}},
	} {
		if r, err := n.svc.Find(c.ctx, c.req); connect.CodeOf(err) != connect.CodeNotFound || r != nil {
			t.Errorf("%s: %v, %v", who, r, err)
		}
	}
	if _, err := n.svc.Find(t.Context(), &findv1.FindRequest{Words: "tulip"}); connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Errorf("without somebody: %v", err)
	}
	// Whoever leaves finds nothing any more, and neither is what was removed found.
	n.exec("DELETE FROM memberships WHERE user_id = $1", userOf(n.mia))
	empty("who has left", n.mia, "", "tulip", "slow")
	n.exec("UPDATE hosting_accounts SET removed_at = now() WHERE id = $1", n.bikeShop)
	n.want(n.bert, "bike-tree")
	n.want(n.owner, "bike-tree")
	n.want(n.gus, "bike", "ticket How do I add a bike?") // that they may still read
}
