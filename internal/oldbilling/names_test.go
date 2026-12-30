// SPDX-License-Identifier: AGPL-3.0-only

package oldbilling

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"

	oldbillingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/oldbilling/v1"
	"github.com/yacineoualid/innkeeper/internal/ledger/ledgertest"
	"github.com/yacineoualid/innkeeper/internal/migrate/whmcs"
	"github.com/yacineoualid/innkeeper/internal/migrate/whmcstest"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

func day(year int, month time.Month, n int) time.Time {
	return time.Date(year, month, n, 0, 0, 0, 0, time.UTC)
}

// theirs are the domains of a client: with the day to which it is paid there, and its end by the registrar's list and by the registrar.
func theirs() []whmcstest.Domain {
	x := func(id int, name string, due time.Time, price int64, change func(*whmcstest.Domain)) whmcstest.Domain {
		d := whmcstest.Domain{ID: id, Client: 1, Name: name, Registrar: "enom", Price: price, Years: 1, Since: day(2024, 1, 10), Ends: due, Status: "Active", Gateway: "stripe"}
		if change != nil {
			change(&d)
		}
		return d
	}
	return []whmcstest.Domain{
		x(1, "plain.example", day(2027, 1, 10), 1500, nil),
		x(2, "billed.example", day(2027, 1, 3), 1500, nil),
		x(3, "leaves.example", day(2027, 2, 10), 1500, func(d *whmcstest.Domain) { d.Leave = true }),
		x(4, "free.example", day(2027, 6, 1), 0, nil),
		x(5, "two.example", day(2027, 7, 1), 3001, func(d *whmcstest.Domain) { d.Years = 2 }),
		x(6, "silent.example", day(2027, 3, 1), 1500, nil),
		x(7, "longer.example", day(2027, 4, 1), 1500, nil),
	}
}

func withDomains(t *testing.T) *harness {
	t.Helper()
	h, _, _ := one(t, func(host *whmcstest.Host) {
		host.Domains = theirs()
		host.Invoices = []whmcstest.Invoice{bill(90, day(2027, 1, 3), whmcstest.Line{Kind: "Domain", For: 2, Text: "Domain Renewal - billed.example - 1 Year/s", Amount: 1500, Due: day(2027, 1, 3)})}
	})
	h.has("plain.example", day(2027, 1, 15), day(2027, 1, 15))
	h.has("billed.example", day(2027, 1, 5), day(2027, 1, 5))
	h.has("leaves.example", day(2027, 2, 10), day(2027, 2, 10))
	h.has("free.example", day(2027, 6, 1), day(2027, 6, 1))
	h.has("two.example", day(2027, 7, 1), day(2027, 7, 1))
	h.has("silent.example", day(2027, 3, 1), day(2027, 3, 1))
	h.has("longer.example", day(2027, 4, 1), day(2028, 4, 1))
	h.silent["silent.example"] = connect.NewError(connect.CodeUnavailable, "Openprovider does not answer now. Try again in a minute")
	return h
}

// contracts are those for domains.
func (h *harness) domainContracts() string {
	h.t.Helper()
	return h.text(`SELECT coalesce(string_agg(d.name || ' ' || coalesce(s.agreed_amount, c.amount) || ' ' || c.period || ' from ' || (s.billed_to + 1) || coalesce(' until ' || s.ends_on || ' by ' || s.ending_how, '') || ', ends ' || d.ends_at::date, '; ' ORDER BY d.name), '')
		FROM domains d JOIN subscriptions s ON s.id = d.subscription_id JOIN product_prices c ON c.id = s.price_id WHERE d.customer_id = s.customer_id`)
}

// TestDomainsCome: each with the year that its registrar has. One of whom that says nothing comes later, and all go back.
func TestDomainsCome(t *testing.T) {
	h := withDomains(t)
	d := h.day()
	if got := len(d.GetSoon()); got != 2 || d.GetAllSoon() != 2 || d.GetSoon()[0].GetDomain() != "billed.example" || d.GetSoon()[1].GetDomain() != "plain.example" || d.GetSoon()[0].GetName() != "John Smith" {
		t.Errorf("domains that end soon: %v", d.GetSoon())
	}
	was := h.all()
	unsold := `SELECT string_agg(name || ' ' || ends_at::date, ', ' ORDER BY name) FROM unsold_domains`
	h.comes(1)
	h.allCame()
	if soon := h.text(`SELECT soon::text FROM old_clients`); soon != "2027-01-05" {
		t.Errorf("their first domain ends on %s", soon)
	}
	const all = "billed.example 1500 year from 2028-01-05, ends 2027-01-05; free.example 0 year from 2027-06-01, ends 2027-06-01; leaves.example 1500 year from 2027-02-10 until 2027-02-09 by customer, ends 2027-02-10; " +
		"longer.example 1500 year from 2028-04-01, ends 2028-04-01; plain.example 1500 year from 2027-01-15, ends 2027-01-15; "
	if got := h.domainContracts(); got != all+"two.example 1501 year from 2027-07-01, ends 2027-07-01" {
		t.Errorf("their domains:\n  %s", got)
	}
	// The one whose bill is open is renewed once that is paid.
	rows, err := h.st.Queries().ContractsOfDomains(h.ctx, db.ContractsOfDomainsParams{Today: h.now})
	h.ok("read the contracts", err)
	for _, r := range rows {
		if r.Paid || (r.Name == "billed.example") != (r.BillNumber == "R-90") {
			t.Errorf("%s is paid: %v, by %s", r.Name, r.Paid, r.BillNumber)
		}
	}
	if got := h.text(unsold); got != "silent.example 2027-03-01" {
		t.Errorf("nobody has %s", got)
	}
	late := h.day().GetLate()
	if len(late) != 1 || late[0].GetDomain() != "silent.example" || late[0].GetText() != "Openprovider does not answer now. Try again in a minute." || late[0].GetCustomerName() != "John Smith" || late[0].GetNumber() != 1 {
		t.Errorf("late are %v", late)
	}

	// It is tried again after a while.
	delete(h.silent, "silent.example")
	h.ok("at once", h.s.DomainRound(t.Context()))
	if len(h.day().GetLate()) != 1 {
		t.Error("the registrar was asked at once")
	}
	h.now = h.now.Add(time.Hour)
	h.ok("an hour later", h.s.DomainRound(t.Context()))
	if got := h.domainContracts(); len(h.day().GetLate()) != 0 || !strings.Contains(got, "silent.example 1500 year from 2027-03-01, ends 2027-03-01") {
		t.Errorf("late are %v, and there are %s", h.day().GetLate(), got)
	}
	ledgertest.Check(t, h.st.Pool(), "with domains")

	h.exec(`UPDATE domains SET renewed_from = ends_at WHERE name = 'plain.example'`)
	h.code("with one that was renewed", h.back(1), connect.CodeFailedPrecondition, "a domain was renewed")
	h.exec(`UPDATE domains SET renewed_from = NULL`)
	h.ok("take them back", h.back(1))
	h.same("back again", was)
	if got := h.text(unsold); got != "billed.example 2027-01-05, free.example 2027-06-01, leaves.example 2027-02-10, longer.example 2028-04-01, plain.example 2027-01-15, silent.example 2027-03-01, two.example 2027-07-01" {
		t.Errorf("nobody has %s", got)
	}
}

// TestLateDomains: what can come of one that did not come with its client.
func TestLateDomains(t *testing.T) {
	h := withDomains(t)
	h.comes(1)
	h.allCame()
	h.ok("they go back while one is late", h.back(1))
	if late := h.day().GetLate(); len(late) != 0 {
		t.Errorf("late are %v", late)
	}
	h.comes(1)
	h.allCame()
	try := func() string {
		h.now = h.now.Add(time.Hour)
		h.ok("try again", h.s.DomainRound(t.Context()))
		if late := h.day().GetLate(); len(late) > 0 {
			return late[0].GetText()
		}
		return ""
	}
	h.silent["silent.example"] = errors.New("a fault")
	if got := try(); got != "Something went wrong with the registrar." {
		t.Errorf("with a fault: %s", got)
	}
	delete(h.silent, "silent.example")
	h.accounts["silent.example"] = day(2026, 1, 1).AddDate(0, 9, 0)
	if got := try(); !strings.HasPrefix(got, "They have paid until 1 March 2027, and at the registrar it ends on 1 October 2026. Renew it there first.") {
		t.Errorf("with a year too little: %s", got)
	}
	delete(h.accounts, "silent.example")
	if got := try(); !strings.HasPrefix(got, "It is in no account at a registrar that is connected here") {
		t.Errorf("without it: %s", got)
	}
	h.accounts["silent.example"] = day(2027, 3, 1)
	h.says(func(k *Kept) {
		k.Book.Domains = slices.DeleteFunc(k.Book.Domains, func(d *whmcs.Domain) bool { return d.Name == "silent.example" })
	})
	if got := try(); !strings.HasPrefix(got, "The database that was read last does not have it any more") {
		t.Errorf("gone there: %s", got)
	}
	h.exec(`DELETE FROM old_billings`)
	if got := try(); !strings.HasPrefix(got, "What was read of WHMCS is gone: give them the domain yourself") {
		t.Errorf("without a database: %s", got)
	}
	// Somebody gives it to them by hand.
	h.exec(`INSERT INTO domains (name, customer_id, subscription_id, registrar_id, holder, brought, state, registered_at, ready_at, ends_at, created_at, began_at, next_at, name_servers)
		SELECT 'silent.example', customer_id, (SELECT id FROM subscriptions WHERE called = '' AND ends_on IS NULL AND id NOT IN (SELECT subscription_id FROM domains) LIMIT 1), registrar_id, '{}', true, 'active', now(), now(), '2027-03-01', now(), now(), now(), '{}' FROM domains LIMIT 1`)
	h.exec(`INSERT INTO old_billings (seller_id, used_at) VALUES ($1, now())`, h.seller)
	if got := try(); got != "" {
		t.Errorf("given by hand: %s", got)
	}
}

// TestOddDomains: one that they have here already, one that is over there, and one that is in the list and not in the account any more.
func TestOddDomains(t *testing.T) {
	h, _, _ := one(t, func(host *whmcstest.Host) {
		host.Domains = theirs()[:2]
		over := host.Domains[0]
		over.ID, over.Name, over.Status = 8, "over.example", "Cancelled"
		stays := host.Domains[0]
		stays.ID, stays.Name = 9, "stays.example"
		host.Domains = append(host.Domains, over, stays)
	})
	h.has("plain.example", day(2027, 1, 15), day(2027, 1, 15))
	h.has("billed.example", day(2027, 1, 5), day(2027, 1, 5))
	h.has("over.example", day(2027, 1, 15), day(2027, 1, 15))
	h.silent["over.example"] = errors.New("a fault")
	john := h.one(`INSERT INTO organizations (name, kind, brand_id, created_at) SELECT 'John', 'customer', id, now() FROM brands WHERE host IS NULL RETURNING id`)
	p := h.one(`SELECT product_id FROM domain_endings WHERE name = 'example'`)
	price := h.one(`INSERT INTO product_prices (product_id, currency, period, amount, setup, tax_included, created_at) VALUES ($1, 'EUR', 'year', 900, 0, true, now()) RETURNING id`, p)
	sub := h.one(`INSERT INTO subscriptions (customer_id, product_id, price_id, started_at) VALUES ($1, $2, $3, now()) RETURNING id`, john, p, price)
	h.exec(`INSERT INTO domains (name, customer_id, subscription_id, registrar_id, holder, brought, state, registered_at, ready_at, ends_at, created_at, began_at, next_at, name_servers) VALUES ('plain.example', $1, $2, $3, '{}', true, 'active', now(), now(), '2027-01-15', now(), now(), now(), '{}')`, john, sub, h.registrar)
	h.exec(`UPDATE old_billings SET answers = $1`, `{"clients": {"1": {"customer": "`+john.String()+`"}}}`)
	h.silent["stays.example"] = errors.New("a fault")
	_, err := h.s.MoveOldClients(h.ctx, &oldbillingv1.MoveOldClientsRequest{Numbers: []uint64{1}, EvenSo: true})
	h.code("with one that is in no list", err, connect.CodeFailedPrecondition, "stays.example: It is in no account at a registrar")
	h.has("stays.example", day(2027, 1, 10), day(2027, 1, 10))
	h.exec(`UPDATE old_billings SET answers = jsonb_set(answers, '{things}', '{"domain:9": {"behind": true}}')`)

	delete(h.accounts, "billed.example")
	h.comes(1)
	if m := h.movers(oldbillingv1.OldMoverState_OLD_MOVER_STATE_FAILED); len(m) != 1 || !strings.HasPrefix(m[0].GetProblem(), "Billed.example: It is in no account at a registrar") {
		t.Errorf("without one that is in the list: %v", m)
	}
	h.accounts["billed.example"] = day(2027, 1, 5)
	h.comes(1)
	h.allCame()
	if got := h.text(`SELECT string_agg(name, ' ' ORDER BY name) FROM domains`); got != "billed.example plain.example" || len(h.day().GetLate()) != 0 {
		t.Errorf("they have %s, and late are %v", got, h.day().GetLate())
	}
	if n := h.number(`SELECT count(*) FROM subscriptions WHERE customer_id = $1`, john); n != 3 {
		t.Errorf("they have %d things", n)
	}
}

// TestSoonComesFirst: whose domain ends first comes first.
func TestSoonComesFirst(t *testing.T) {
	h, _, _ := one(t, func(host *whmcstest.Host) {
		c := host.Clients[0]
		c.ID, c.Email = 2, "mary@shoes.example"
		host.Clients = append(host.Clients, c)
		c.ID, c.Email = 3, "paul@shoes.example"
		host.Clients = append(host.Clients, c)
		d := theirs()[0]
		d.ID, d.Client, d.Name = 1, 2, "later.example"
		host.Domains = append(host.Domains, d)
		d.ID, d.Client, d.Name = 2, 3, "first.example"
		host.Domains = append(host.Domains, d)
		d.ID, d.Client, d.Name = 3, 1, "stays.example"
		host.Domains = append(host.Domains, d)
	})
	h.has("stays.example", day(2027, 1, 2), day(2027, 1, 2))
	h.exec(`UPDATE old_billings SET answers = '{"things": {"domain:3": {"behind": true}}}'`)
	h.has("later.example", day(2027, 1, 12), day(2027, 1, 12))
	h.has("first.example", day(2027, 1, 11), day(2027, 1, 11))
	_, err := h.s.MoveOldClients(h.ctx, &oldbillingv1.MoveOldClientsRequest{All: true, EvenSo: true})
	h.ok("ask", err)
	var order []string
	for range 3 {
		n, err := h.st.Queries().NextOldClient(t.Context())
		h.ok("who is next", err)
		order = append(order, number(n.Client))
		h.ok("they come", h.s.carry(t.Context(), n.SellerID, n.Client))
	}
	if got := strings.Join(order, " "); got != "3 2 1" {
		t.Errorf("they come as %s", got)
	}
}
