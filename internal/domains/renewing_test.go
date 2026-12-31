// SPDX-License-Identifier: AGPL-3.0-only

package domains

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/yacineoualid/innkeeper/internal/store/storetest"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	domainv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/domain/v1"
	"github.com/yacineoualid/innkeeper/internal/registrar/registrartest"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

const aDay = 24 * time.Hour

// bill has the next year of somebody's domain billed, to be paid within some days.
func (h *harness) bill(customer, subscription uuid.UUID, number string, days int) uuid.UUID {
	h.t.Helper()
	invoice := h.id(`INSERT INTO invoices (seller_id, customer_id, kind, currency, net, tax, gross, language, created_at, updated_at)
		VALUES ((SELECT id FROM sellers), $1, 'invoice', 'EUR', 1420, 270, 1690, 'en', now(), now()) RETURNING id`, customer)
	h.exec(`INSERT INTO invoice_lines (invoice_id, position, description, quantity, price, tax_included, by_hand, net, tax_position, period_from, period_to, subscription_id)
		SELECT $1, 1, 'x', 1, 1690, true, false, 1420, 1, billed_to + 1, (billed_to + interval '1 year')::date, id FROM subscriptions WHERE id = $2`, invoice, subscription)
	h.exec(`UPDATE invoices SET number = $2, issued_at = $3::timestamptz, issued_on = $3::timestamptz::date, due_on = $3::timestamptz::date + $4::integer WHERE id = $1`, invoice, number, h.now, days)
	h.exec(`UPDATE subscriptions SET billed_to = (billed_to + interval '1 year')::date WHERE id = $1`, subscription)
	h.moves(customer, invoice, "issue", 1690)
	return invoice
}

// moves writes a movement of what a customer owes on a bill.
func (h *harness) moves(customer, invoice uuid.UUID, kind string, units int64) {
	h.t.Helper()
	h.exec(`WITH e AS (INSERT INTO ledger_movements (seller_id, key, kind, customer_id, happened_at, created_at) VALUES ((SELECT seller_id FROM brands WHERE host IS NULL), $4 || $1::uuid::text, CASE $4::text WHEN 'issue' THEN 'issued' ELSE 'received' END, $2, now(), now()) RETURNING id)
		INSERT INTO ledger_entries (movement_id, account, currency, amount, customer_id, invoice_id) SELECT id, 'receivable', 'EUR', $3::bigint, $2::uuid, $1::uuid FROM e
		UNION ALL SELECT id, CASE $4::text WHEN 'issue' THEN 'income' ELSE 'bank' END, 'EUR', -$3::bigint, $2::uuid, NULL FROM e`, invoice, customer, units, kind)
}

func (h *harness) pays(customer, invoice uuid.UUID) {
	h.t.Helper()
	h.moves(customer, invoice, "pay", -1690)
}

// year is somebody who has had a domain for almost eleven months. Its first year is paid.
func (h *harness) year(b buyer, name string) *having {
	h.t.Helper()
	a := h.has(b, b.wish(name))
	h.exec(`UPDATE subscriptions SET billed_to = (started_at + interval '1 year')::date - 1, anchor = 4 WHERE id = $1`, h.domain(a.id).SubscriptionID)
	h.at(name).Set(func(w *registrartest.World) { w.Have(name).Proven = h.now })
	h.pass(330 * aDay)
	h.tend()
	h.staff, h.letters = nil, nil
	return a
}

func (h *having) bill(number string) uuid.UUID {
	h.t.Helper()
	return h.harness.bill(h.customer, h.domain(h.id).SubscriptionID, number, 20)
}

// until lets time go by until so long before the end that the domain has now, and tends to it.
func (h *having) until(before time.Duration) {
	h.t.Helper()
	at := h.domain(h.id).EndsAt.Add(-before)
	for h.now.Before(at) {
		h.pass(min(at.Sub(h.now), 2*aDay))
		h.tend()
	}
}

func (h *having) ends() string { h.t.Helper(); return h.domain(h.id).EndsAt.Format(time.DateOnly) }

func (h *having) listed() *domainv1.SoldDomain {
	h.t.Helper()
	r, err := h.s.ListSoldDomains(h.harness.ctx, &domainv1.ListSoldDomainsRequest{})
	h.ok(err)
	for _, d := range r.GetDomains() {
		if d.GetId() == h.id.String() {
			return d
		}
	}
	h.t.Fatal("it is not in the list")
	return nil
}

// hears looks for one email to the staff, and forgets it.
func (h *harness) hears(words ...string) {
	h.t.Helper()
	if len(h.staff) != 1 {
		h.t.Errorf("the staff got %d emails: %q", len(h.staff), h.staff)
		return
	}
	for _, w := range words {
		if !strings.Contains(h.staff[0], w) {
			h.t.Errorf("without %q, the staff read\n%s", w, h.staff[0])
		}
	}
	h.staff = nil
}

// TestRenews: what is paid is renewed, once, and nobody has to do anything.
func TestRenews(t *testing.T) {
	for name, want := range map[string]string{"tulips.com": "2029-01-04", "tulips.de": "2029-01-02"} {
		t.Run(name, func(t *testing.T) {
			h, b := begin(t)
			a := h.year(b, name)
			a.until(30 * aDay)
			if d := a.listed(); d.GetRenewal() != domainv1.DomainRenewal_DOMAIN_RENEWAL_RENEWS || d.GetBillId() != "" {
				t.Errorf("before the bill: %v", d)
			}
			invoice := a.bill("INV-7")
			if d := a.listed(); d.GetRenewal() != domainv1.DomainRenewal_DOMAIN_RENEWAL_TRUSTED || d.GetBillId() != invoice.String() || d.GetBillNumber() != "INV-7" {
				t.Errorf("with the bill: %v", d)
			}
			if d := a.read().GetDomain(); d.GetRenewal() != domainv1.DomainRenewal_DOMAIN_RENEWAL_TRUSTED || d.GetBillId() != invoice.String() || d.GetPayBy().AsTime().Sub(h.now) > 21*aDay {
				t.Errorf("its owner sees %v", d)
			}
			h.tend()
			before := h.at(name).Balance()
			if h.at(name).Asked("renew") != 0 {
				t.Error("it is renewed before it is paid")
			}
			h.pays(a.customer, invoice)
			h.pass(time.Hour)
			h.tend()
			if name == "tulips.de" {
				// Openprovider does that only in the last four weeks, and says so.
				if a.ends() != "2028-01-02" || a.domain(a.id).Problem != "" {
					t.Errorf("a month ahead: %+v", a.domain(a.id))
				}
				a.until(24 * aDay)
			}
			if a.ends() != want {
				t.Errorf("it is registered until %s, want %s", a.ends(), want)
			}
			h.pass(3 * aDay)
			h.tend()
			h.tend()
			if cost := before - h.at(name).Balance(); cost != map[string]int64{"tulips.com": 10_52, "tulips.de": 4_10}[name] {
				t.Errorf("that cost %d", cost)
			}
			if d := a.listed(); d.GetRenewal() != domainv1.DomainRenewal_DOMAIN_RENEWAL_RENEWS || d.GetBillId() != "" || d.GetNotice() != 0 || d.GetProblem() != "" {
				t.Errorf("afterwards: %v", d)
			}
			if n := a.inLog("domain.renewed"); n != 1 || len(h.staff) != 0 || len(h.letters) != 0 {
				t.Errorf("%d times in the log, and there are the emails %q and %q", n, h.staff, h.letters)
			}
		})
	}
}

// TestRenewsOnce: a lost answer, or a registrar who shows the new end later, costs nobody two years.
func TestRenewsOnce(t *testing.T) {
	for _, name := range []string{"tulips.com", "tulips.de"} {
		h, b := begin(t)
		a := h.year(b, name)
		a.until(20 * aDay)
		h.pays(a.customer, a.bill("INV-7"))
		before := h.at(name).Balance()
		h.at(name).Set(func(w *registrartest.World) { w.Lose(1) })
		h.pass(time.Hour)
		h.tend()
		if a.inLog("domain.renewed") != 0 || !strings.Contains(a.domain(a.id).Problem, "does not answer") {
			t.Errorf("without an answer: %+v", a.domain(a.id))
		}
		for range 5 {
			h.pass(askLater)
			h.tend()
		}
		if cost := before - h.at(name).Balance(); cost > 11_00 || cost == 0 || a.inLog("domain.renewed") != 1 || !strings.HasPrefix(a.ends(), "2029") || a.listed().GetNotice() != 0 || a.domain(a.id).Problem != "" {
			t.Errorf("it cost %d, and is %+v", cost, a.domain(a.id))
		}
	}
	h, b := begin(t)
	a := h.year(b, "tulips.com")
	old := *a.domain(a.id).EndsAt
	h.pays(a.customer, a.bill("INV-7"))
	h.pass(time.Hour)
	h.tend()
	asked := h.opensrs.World.Asked("renew")
	h.opensrs.World.Set(func(w *registrartest.World) { w.Have("tulips.com").Ends = old }) // it shows the old one
	h.exec(`UPDATE domains SET next_at = $1, ends_at = $2`, h.now, old)
	h.tend()
	if d := a.domain(a.id); d.NextAt == nil || d.Problem != "" || len(h.staff) != 0 {
		t.Errorf("for an hour: %+v, %q", d, h.staff)
	}
	h.staff = nil
	h.pass(25 * time.Hour)
	h.tend()
	h.hears("tulips.com", "until 4 January 2028", "still shows the old end")
	if h.opensrs.World.Asked("renew") != asked {
		t.Error("it is renewed twice")
		storetest.Happened(t, h.st, "customer.created project.created site.created subscription.started domain.registered bill.issued payment.received bill.settled domain.renewed")
	}
}

// TestUnpaidDomainGoesOn: whoever forgot one bill keeps their domain, and the staff hear of it before.
func TestUnpaidDomainGoesOn(t *testing.T) {
	h, b := begin(t)
	a := h.year(b, "tulips.com")
	a.until(30 * aDay)
	a.bill("INV-7")
	a.until(10*aDay + time.Hour)
	if len(h.staff) != 0 {
		t.Errorf("too early, the staff read %q", h.staff)
	}
	a.until(10 * aDay)
	h.hears("tulips.com of Annas Tulips, until 4 January 2028: INV-7 is not paid. Innkeeper renews it all the same, two days before it ends.")
	a.until(48*time.Hour + time.Minute)
	if h.opensrs.World.Asked("renew") != 0 {
		t.Error("it is renewed too early")
	}
	h.pass(time.Hour)
	h.tend()
	if a.ends() != "2029-01-04" || a.inLog("domain.renewed") != 1 || len(h.staff) != 0 {
		t.Errorf("it is registered until %s, and the staff read %q", a.ends(), h.staff)
	}
	// A year later, they still have not paid for that one. Another one is not trusted.
	h.pass(335 * aDay)
	h.tend()
	a.bill("INV-9")
	if d := a.listed(); d.GetRenewal() != domainv1.DomainRenewal_DOMAIN_RENEWAL_UNPAID {
		t.Errorf("a year later: %v", d)
	}
}

// TestPaidLate: the staff hear nothing of a domain that is paid just before they would.
func TestPaidLate(t *testing.T) {
	h, b := begin(t)
	a := h.year(b, "tulips.com")
	a.until(11 * aDay)
	h.pays(a.customer, a.bill("INV-7"))
	h.pass(2 * aDay)
	h.tend()
	if a.ends() != "2029-01-04" || len(h.staff) != 0 {
		t.Errorf("it is registered until %s, and the staff read %q", a.ends(), h.staff)
	}
}

// TestRenewsWithoutEmail: if nobody can be written to, domains are renewed all the same.
func TestRenewsWithoutEmail(t *testing.T) {
	h, b := begin(t)
	a := h.year(b, "tulips.com")
	a.until(31 * aDay)
	h.pays(a.customer, a.bill("INV-7"))
	h.exec(`UPDATE registrars SET balance = 0`) // of which the staff would hear
	h.s.cfg.Tell = func(context.Context, pgx.Tx, *db.Queries, string, string) (bool, error) {
		return false, errors.New("no mail")
	}
	h.pass(2 * aDay)
	if err := h.s.Tend(t.Context()); err == nil || !strings.Contains(err.Error(), "no mail") {
		t.Errorf("nobody hears of it: %v", err)
	}
	if a.ends() != "2029-01-04" {
		t.Error("it is not renewed")
	}
}

// TestUnpaidDomainRunsOut: whoever owes something else, too, has to pay first, unless the staff want
// it otherwise. So it is with all, if the host says so.
func TestUnpaidDomainRunsOut(t *testing.T) {
	h, b := begin(t)
	a := h.year(b, "tulips.com")
	a.until(30 * aDay)
	a.bill("INV-7")
	// Another domain, of which the bill is late.
	other := h.has2(b, "bulbs.de")
	h.exec(`UPDATE subscriptions SET billed_to = $2::timestamptz::date, anchor = 4 WHERE id = $1`, h.domain(other).SubscriptionID, h.now)
	h.bill(b.customer, h.domain(other).SubscriptionID, "INV-8", -1)
	if d := a.listed(); d.GetRenewal() != domainv1.DomainRenewal_DOMAIN_RENEWAL_UNPAID {
		t.Errorf("it is %v", d)
	}
	h.staff = nil
	a.until(10 * aDay)
	h.hears("INV-7 is not paid, and they owe you something else, too. It runs out, unless they pay, or you have it renewed.")
	a.until(time.Hour)
	if h.opensrs.World.Asked("renew") != 0 {
		t.Error("it is renewed")
	}
	renew := func(id uuid.UUID) error {
		_, err := h.s.RenewSoldDomain(h.ctx, &domainv1.RenewSoldDomainRequest{Id: id.String()})
		return err
	}
	a.refused("one that lasts for long", renew(other), connect.CodeFailedPrecondition, "two months")
	h.ok(renew(a.id))
	h.tend()
	if a.ends() != "2029-01-04" || a.inLog("domain.renewal_asked") != 1 || a.inLog("domain.renewed") != 1 {
		t.Errorf("it is registered until %s", a.ends())
	}
	a.refused("again", renew(a.id), connect.CodeFailedPrecondition, "two months")

	h, b = begin(t)
	a = h.year(b, "tulips.com")
	_, err := h.s.SaveDomainRenewal(h.ctx, &domainv1.SaveDomainRenewalRequest{RenewUnpaid: false})
	h.ok(err)
	if r, err := h.s.ListSoldDomains(h.ctx, &domainv1.ListSoldDomainsRequest{}); err != nil || r.GetRenewUnpaid() || r.GetDomains()[0].GetRenewal() != domainv1.DomainRenewal_DOMAIN_RENEWAL_RENEWS {
		t.Errorf("without a bill: %v, %v", r, err)
	}
	invoice := a.bill("INV-7")
	if d := a.listed(); d.GetRenewal() != domainv1.DomainRenewal_DOMAIN_RENEWAL_UNPAID {
		t.Errorf("with a bill: %v", d)
	}
	a.until(10 * aDay)
	h.hears("INV-7 is not paid. It runs out, unless they pay, or you have it renewed.")
	a.until(time.Hour)
	if h.opensrs.World.Asked("renew") != 0 {
		t.Error("it is renewed, although the host does not want that")
	}
	h.pays(a.customer, invoice)
	h.pass(30 * time.Minute)
	h.exec(`UPDATE domains SET next_at = $1`, h.now)
	h.tend()
	if a.ends() != "2029-01-04" {
		t.Error("paid in the last hour, it is not renewed")
	}
}

// has2 is a second domain of the same customer.
func (h *harness) has2(b buyer, name string) uuid.UUID {
	h.t.Helper()
	id := h.orders(b, b.wish(name))
	h.tend()
	return id
}

// TestContractEnds: what somebody ended is not renewed, whoever wants it.
func TestContractEnds(t *testing.T) {
	h, b := begin(t)
	a := h.year(b, "tulips.com")
	sub := h.domain(a.id).SubscriptionID
	h.exec(`UPDATE subscriptions SET ends_on = '2028-01-03', ending_at = now(), ending_how = 'customer' WHERE id = $1`, sub)
	if d := a.read().GetDomain(); d.GetRenewal() != domainv1.DomainRenewal_DOMAIN_RENEWAL_ENDS || d.GetContractEndsOn().AsTime().Format(time.DateOnly) != "2028-01-03" {
		t.Errorf("its owner sees %v", d)
	}
	a.until(10 * aDay)
	h.hears("tulips.com of Annas Tulips, until 4 January 2028: its contract ends.")
	_, err := h.s.RenewSoldDomain(h.ctx, &domainv1.RenewSoldDomainRequest{Id: a.id.String()})
	a.refused("one whose contract ends", err, connect.CodeFailedPrecondition, "contract")
	a.until(time.Hour)
	h.exec(`UPDATE subscriptions SET ended_at = $2 WHERE id = $1`, sub, h.now)
	h.pass(2 * time.Hour)
	h.tend()
	if d, _ := h.opensrs.World.Copy("tulips.com"); d.Ends.Year() != 2028 || h.opensrs.World.Asked("renew") != 0 {
		t.Errorf("the registry has %+v", d)
	}
	if d := a.listed(); d.GetRenewal() != domainv1.DomainRenewal_DOMAIN_RENEWAL_ENDS || len(h.staff) != 0 {
		t.Errorf("it is %v, and the staff read %q", d, h.staff)
	}
}

// TestNoMoneyToRenew: the staff hear a month ahead that their account does not reach, and again when
// something cannot be renewed because of it. Then it goes on by itself.
func TestNoMoneyToRenew(t *testing.T) {
	h, b := begin(t)
	a := h.year(b, "tulips.com")
	h.opensrs.World.Set(func(w *registrartest.World) { w.SetBalance(5_00) })
	h.ok(h.s.CheckRegistrars(t.Context()))
	a.until(30*aDay + time.Hour)
	low := func() []Low {
		t.Helper()
		l, err := h.s.LowMoney(t.Context())
		h.ok(err)
		return l
	}
	if len(h.staff) != 0 || len(low()) != 0 {
		t.Errorf("too early, the staff read %q, and %v", h.staff, low())
	}
	a.until(30 * aDay)
	if l := low(); len(l) != 1 || l[0].Registrar != "OpenSRS" || l[0].Domains != 1 || l[0].There.Units() != 5_00 || l[0].Costs.Units() != 10_52 || !l[0].First.Equal(h.now.Add(30*aDay)) {
		t.Errorf("there is too little at %+v", l)
	}
	h.hears("Put money into your account at OpenSRS", "for 10.52 USD", "There are 5.00 USD")
	for _, r := range h.registrars() {
		if n := map[domainv1.RegistrarKind]uint32{domainv1.RegistrarKind_REGISTRAR_KIND_OPENSRS: 1}[r.GetKind()]; r.GetRenews() != n || r.GetRenewsFor().GetUnits() != int64(n)*10_52 {
			t.Errorf("the account is %v", r)
		}
	}
	h.pays(a.customer, a.bill("INV-7"))
	h.pass(time.Hour)
	h.tend()
	h.hears("Innkeeper cannot go on with the domain tulips.com", "is registered until 4 January 2028", "not enough money")
	h.pass(time.Hour)
	h.tend()
	h.opensrs.World.Set(func(w *registrartest.World) { w.SetBalance(50_00) })
	h.ok(h.s.CheckRegistrars(t.Context()))
	h.pass(askLater)
	h.tend()
	if d := a.domain(a.id); a.ends() != "2029-01-04" || d.Problem != "" || d.ToldAt != nil || len(h.staff) != 0 {
		t.Errorf("it is %+v, and the staff read %q", d, h.staff)
	}
	h.pass(time.Hour)
	h.tend()
	if n := h.number(`SELECT count(*) FROM registrars WHERE low_told_at IS NOT NULL`); n != 0 {
		t.Error("they would not hear of the next time")
	}
	if l := low(); len(l) != 0 {
		t.Errorf("there is still too little at %+v", l)
	}
}

// TestLooksAtAll: once a day, Innkeeper compares all domains with those at the registrars.
func TestLooksAtAll(t *testing.T) {
	h, b := begin(t)
	a := h.year(b, "tulips.com")
	h.has2(b, "bulbs.com")
	h.has2(b, "roses.com")
	h.staff = nil
	look := func() {
		h.t.Helper()
		h.pass(24 * time.Hour)
		h.ok(h.s.LookAtAll(t.Context()))
		h.tend()
	}
	look()
	if len(h.staff) != 0 {
		t.Errorf("all is well, and the staff read %q", h.staff)
	}
	calls := h.opensrs.World.Calls("GET")
	h.ok(h.s.LookAtAll(t.Context()))
	if h.opensrs.World.Calls("GET") != calls {
		t.Error("it looks more than once a day")
	}
	// Somebody renews one there, has another one renew by itself, and unlocks it.
	h.opensrs.World.Set(func(w *registrartest.World) {
		d := w.Have("tulips.com")
		d.Ends = d.Ends.AddDate(1, 0, 0)
		w.Have("bulbs.com").Itself, w.Have("bulbs.com").Locked = true, false
	})
	look()
	h.hears("- tulips.com of Annas Tulips: somebody renewed it at OpenSRS. It is registered until 4 January 2029.", "- bulbs.com of Annas Tulips: OpenSRS renews it by itself, whoever pays.")
	if d, _ := h.opensrs.World.Copy("bulbs.com"); !d.Locked {
		t.Error("it stays unlocked")
	}
	if d := a.listed(); d.GetNotice() != domainv1.DomainNotice_DOMAIN_NOTICE_RENEWED || a.ends() != "2029-01-04" {
		t.Errorf("it is %v", d)
	}
	_, err := h.s.SeenSoldDomain(h.ctx, &domainv1.SeenSoldDomainRequest{Id: a.id.String()})
	h.ok(err)
	_, err = h.s.SeenSoldDomain(h.ctx, &domainv1.SeenSoldDomainRequest{Id: a.id.String()})
	a.refused("seen twice", err, connect.CodeFailedPrecondition, "no notice")
	h.opensrs.World.Set(func(w *registrartest.World) {
		w.Have("bulbs.com").Itself = false
		d := w.Have("tulips.com")
		d.Ends = d.Ends.AddDate(0, -3, 0)
		w.Leave("roses.com")
	})
	h.exec(`UPDATE domains SET locked = false, unlocked_at = now() WHERE name = 'roses.com'`) // its owners wanted that
	look()
	if len(h.staff) != 2 || !strings.Contains(h.staff[0]+h.staff[1], "tulips.com of Annas Tulips: it ends earlier than before. It is registered until 4 October 2028.") || !strings.Contains(h.staff[0]+h.staff[1], "roses.com is registered until") {
		t.Errorf("the staff read %q", h.staff)
	}
	if n := h.number(`SELECT count(*) FROM domains WHERE name = 'bulbs.com' AND noticed = ''`); n != 1 {
		t.Error("what was put right is still there")
	}
	h.staff = nil
	look()
	if len(h.staff) != 0 {
		t.Errorf("again, the staff read %q", h.staff)
	}
	// A registrar that does not answer changes nothing.
	h.opensrs.World.Set(func(w *registrartest.World) { w.Down(true) })
	h.pass(24 * time.Hour)
	if err := h.s.LookAtAll(t.Context()); err == nil {
		t.Error("no answer is all right")
	}
	if n := h.number(`SELECT count(*) FROM domains WHERE state = 'active' AND name <> 'roses.com' AND problem <> ''`); n != 0 {
		t.Error("they have a problem now")
	}
}

// TestDecide: what is renewed, and when.
func TestDecide(t *testing.T) {
	ends := time.Date(2028, 1, 4, 10, 0, 0, 0, time.UTC)
	const (
		renews, trusted = domainv1.DomainRenewal_DOMAIN_RENEWAL_RENEWS, domainv1.DomainRenewal_DOMAIN_RENEWAL_TRUSTED
		unpaid, over    = domainv1.DomainRenewal_DOMAIN_RENEWAL_UNPAID, domainv1.DomainRenewal_DOMAIN_RENEWAL_ENDS
	)
	bill := uuid.New()
	earlier := ends.AddDate(-1, 0, 0)
	for name, c := range map[string]struct {
		db.ContractsOfDomainsRow
		no     bool
		before time.Duration
		is     domainv1.DomainRenewal
		due    bool
	}{
		"paid":                           {db.ContractsOfDomainsRow{GoesOn: true, Paid: true}, true, 200 * aDay, renews, true},
		"paid, and owes something":       {db.ContractsOfDomainsRow{GoesOn: true, Paid: true, Owes: true}, true, aDay, renews, true},
		"paid, and its contract ends":    {db.ContractsOfDomainsRow{Paid: true}, false, aDay, over, false},
		"wanted, and its contract ends":  {db.ContractsOfDomainsRow{RenewAnyway: &ends}, false, aDay, over, false},
		"wanted by the staff":            {db.ContractsOfDomainsRow{GoesOn: true, RenewAnyway: &ends, Owes: true, BillID: bill}, true, 20 * aDay, renews, true},
		"wanted a year ago":              {db.ContractsOfDomainsRow{GoesOn: true, RenewAnyway: &earlier, Owes: true, BillID: bill}, false, aDay, unpaid, false},
		"no bill yet":                    {db.ContractsOfDomainsRow{GoesOn: true}, false, 40 * aDay, renews, false},
		"no bill at all":                 {db.ContractsOfDomainsRow{GoesOn: true}, false, 48 * time.Hour, renews, true},
		"no bill, and owes something":    {db.ContractsOfDomainsRow{GoesOn: true, Owes: true}, false, 40 * aDay, renews, false},
		"no bill, owes, and the end":     {db.ContractsOfDomainsRow{GoesOn: true, Owes: true}, false, 9 * aDay, unpaid, false},
		"not paid":                       {db.ContractsOfDomainsRow{GoesOn: true, BillID: bill}, false, 49 * time.Hour, trusted, false},
		"not paid at the end":            {db.ContractsOfDomainsRow{GoesOn: true, BillID: bill}, false, 48 * time.Hour, trusted, true},
		"not paid, and the host says no": {db.ContractsOfDomainsRow{GoesOn: true, BillID: bill}, true, time.Hour, unpaid, false},
		"not paid, and owes something":   {db.ContractsOfDomainsRow{GoesOn: true, BillID: bill, Owes: true}, false, time.Hour, unpaid, false},
	} {
		c.EndsAt = ends
		if is, due := decide(c.ContractsOfDomainsRow, !c.no, ends.Add(-c.before)); is != c.is || due != c.due {
			t.Errorf("%s: %v, %v", name, is, due)
		}
	}
}
