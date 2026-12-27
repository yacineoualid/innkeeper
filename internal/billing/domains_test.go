// SPDX-License-Identifier: AGPL-3.0-only

package billing

import (
	"testing"
	"time"

	"github.com/google/uuid"

	billingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/billing/v1"
)

// domain gives a customer a domain that a registrar has until a day.
func (h *harness) domain(customer, price uuid.UUID, name string, ends time.Time) string {
	h.t.Helper()
	sub := h.one(`INSERT INTO subscriptions (customer_id, product_id, price_id, started_at, billed_to, anchor, fresh) SELECT $1, product_id, id, $3::timestamptz, $3::timestamptz::date - 1, extract(day FROM $3::timestamptz), true FROM product_prices WHERE id = $2 RETURNING id`, customer, price, h.now)
	h.exec(`INSERT INTO registrars (id, seller_id, kind, account_id, account_name, trial, username, secret_sealed, currency, balance, checked_at, connected_at) SELECT gen_random_uuid(), id, 'openprovider', '1', '', false, 'x', 'x', 'EUR', 0, now(), now() FROM sellers
		WHERE NOT EXISTS (SELECT 1 FROM registrars)`)
	h.exec(`INSERT INTO domains (name, customer_id, subscription_id, registrar_id, holder, name_servers, state, created_at, began_at, registered_at, ready_at, ends_at) SELECT $1, $2, $3, id, '{}', '{a,b}', 'active', $4, $4, $4, $4, $5 FROM registrars`, name, customer, sub, h.now, ends)
	h.now = h.now.Add(time.Second) // so that they have an order
	return sub.String()
}

// TestBillsForDomains: the bill for the next year of a domain comes 30 days before the day by which
// its registrar has to know, and is to be paid ten days before it.
func TestBillsForDomains(t *testing.T) {
	h := newHarness(t) // it is 4 January 2027
	_, year := h.product("domain", ".com", "year", 1190, 0)
	h.automatic(14)
	h.domain(h.anna, year, "tulips.com", ymd(2028, 1, 4))
	// This registrar wants to know a week before.
	h.domain(h.anna, year, "tulips.de", ymd(2027, 12, 28).Add(9*time.Hour))
	h.run()
	h.want("the first", h.newest(h.anna), "Domain tulips.com 2027-01-04 to 2028-01-03 11.90 EUR", "Domain tulips.de 2027-01-04 to 2028-01-03 11.90 EUR")
	h.paysAll(h.anna)

	for _, want := range []struct{ came, due, line string }{
		{"2027-11-28", "2027-12-18", "Domain tulips.de 2028-01-04 to 2029-01-03 11.90 EUR"},
		{"2027-12-05", "2027-12-25", "Domain tulips.com 2028-01-04 to 2029-01-03 11.90 EUR"},
	} {
		came, _ := time.Parse(time.DateOnly, want.came)
		n := len(h.bills(h.anna))
		h.now = came.Add(-14 * time.Hour)
		h.run()
		if now := len(h.bills(h.anna)); now != n {
			t.Fatalf("the day before %s, there are %d bills", want.came, now)
		}
		h.now = came.Add(10 * time.Hour)
		res, err := h.s.ReadRenewals(h.ctx, &billingv1.ReadRenewalsRequest{CustomerId: h.anna.String()})
		h.ok("read what comes", err)
		if first := res.GetComing()[0]; !first.GetDue() || len(first.GetLines()) != 1 || first.GetBillOn().AsTime().Format(time.DateOnly) != want.came {
			t.Errorf("what comes next is %v", first)
		}
		h.run()
		b := h.newest(h.anna)
		h.want(want.came, b, want.line)
		if due := b.GetInvoice().GetDueOn().AsTime().Format(time.DateOnly); due != want.due {
			t.Errorf("it is due on %s, want %s", due, want.due)
		}
		h.run()
		if now := len(h.bills(h.anna)); now != n+1 {
			t.Errorf("there are %d bills", now-n)
		}
	}
	// The registrar says the new day, and that is the one that counts a year later.
	h.exec(`UPDATE domains SET ends_at = ends_at + interval '1 year'`)
	h.now = ymd(2028, 11, 27).Add(10 * time.Hour)
	n := len(h.bills(h.anna))
	h.run()
	if now := len(h.bills(h.anna)); now != n {
		t.Errorf("a day too early, there are %d more", now-n)
	}
	h.now = h.now.AddDate(0, 0, 1)
	h.run()
	h.want("a year later", h.newest(h.anna), "Domain tulips.de 2029-01-04 to 2030-01-03 11.90 EUR")
}

// TestLateBillForDomain: whoever is billed late has a week to pay, and somebody whose host takes less
// than that has that. With other things on the same bill, the domain's day counts.
func TestLateBillForDomain(t *testing.T) {
	h := newHarness(t)
	_, year := h.product("domain", ".com", "year", 1190, 0)
	hosting, yearly := h.product("hosting", "Small", "year", 12000, 0)
	h.automatic(14)
	h.domain(h.anna, year, "tulips.com", ymd(2028, 1, 4))
	h.give(h.anna, hosting, yearly, "")
	h.run()
	h.paysAll(h.anna)
	h.now = ymd(2027, 12, 27).Add(10 * time.Hour) // nobody was billed for three weeks
	h.run()
	b := h.newest(h.anna)
	h.want("both", b, "Small 2028-01-04 to 2029-01-03 120.00 EUR", "Domain tulips.com 2028-01-04 to 2029-01-03 11.90 EUR")
	if due := b.GetInvoice().GetDueOn().AsTime(); due != ymd(2028, 1, 3) {
		t.Errorf("it is due on %s", due)
	}
	for _, c := range []struct {
		when paidBy
		days int
		want time.Time
	}{
		{paidBy{}, 14, ymd(2027, 1, 18)},
		{paidBy{notBefore: at(2027, 1, 10)}, 14, ymd(2027, 1, 18)},
		{paidBy{notBefore: at(2027, 1, 20)}, 14, ymd(2027, 1, 20)},
		{paidBy{notBefore: at(2027, 1, 20), by: at(2027, 1, 15)}, 14, ymd(2027, 1, 15)},
		{paidBy{by: at(2027, 2, 15)}, 14, ymd(2027, 2, 15)},
		{paidBy{by: at(2027, 1, 5)}, 14, ymd(2027, 1, 11)},
		{paidBy{by: at(2027, 1, 5)}, 3, ymd(2027, 1, 7)},
	} {
		if got := c.when.due(ymd(2027, 1, 4), c.days); !got.Equal(c.want) {
			t.Errorf("%v in %d days: %s, want %s", c.when, c.days, got, c.want)
		}
	}
}

func at(y, m, d int) *time.Time { t := ymd(y, m, d); return &t }

// TestRemindsOfDomain: whoever has a domain hears that it renews 45 days before, as with other things,
// and in any case a week before the bill.
func TestRemindsOfDomain(t *testing.T) {
	h := newHarness(t)
	_, year := h.product("domain", ".com", "year", 1190, 0)
	h.automatic(14)
	h.domain(h.anna, year, "tulips.com", ymd(2028, 1, 4))
	h.domain(h.anna, year, "tulips.ch", ymd(2027, 12, 4)) // its registrar wants to know a month before
	h.run()
	h.paysAll(h.anna)
	h.ownedBy(h.anna, "anna@tulips.example")
	for _, want := range []struct {
		on   time.Time
		name string
	}{{ymd(2027, 10, 28), "tulips.ch"}, {ymd(2027, 11, 20), "tulips.com"}} {
		h.now = want.on.Add(-14 * time.Hour)
		h.run()
		n := len(h.wrote)
		h.now = want.on.Add(10 * time.Hour)
		h.run()
		h.run()
		if now := len(h.wrote); now != n+1 {
			t.Fatalf("they heard of %s %d times", want.name, now-n)
		}
		h.lastLetter("Domain "+want.name, "4 January 2028")
	}
}

// TestRenewBy: which day of a registrar belongs to which period.
func TestRenewBy(t *testing.T) {
	h := newHarness(t)
	_, year := h.product("domain", ".com", "year", 1190, 0)
	h.domain(h.anna, year, "tulips.com", ymd(2028, 1, 4))
	rows, err := h.s.store.Queries().LivingSubscriptions(h.ctx, &h.anna)
	h.ok("read", err)
	r := rows[0]
	for _, c := range []struct {
		ends, first, want time.Time
		earlier           int
	}{
		{ymd(2028, 1, 4), ymd(2028, 1, 4), ymd(2028, 1, 4), 16},
		{ymd(2027, 12, 1), ymd(2028, 1, 4), ymd(2027, 12, 1), 16 + 34},
		{ymd(2028, 1, 20), ymd(2028, 1, 4), ymd(2028, 1, 4), 16},
		// Its next year is billed, and not renewed yet.
		{ymd(2028, 1, 1), ymd(2029, 1, 4), ymd(2029, 1, 1), 19},
	} {
		r.DomainEnds = &c.ends
		if got := renewBy(r, c.first); !got.Equal(c.want) || earlierBy(r, c.first, 14) != c.earlier {
			t.Errorf("it ends on %s, and a period begins on %s: by %s, %d days earlier", c.ends, c.first, got, earlierBy(r, c.first, 14))
		}
	}
	if earlierBy(r, ymd(2028, 1, 4), 60) != 0 {
		t.Error("a host who bills all things 60 days ahead bills domains later")
	}
	if r.DomainEnds = nil; earlierBy(r, ymd(2028, 1, 4), 14) != 0 {
		t.Error("other things are billed earlier")
	}
}
