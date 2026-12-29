// SPDX-License-Identifier: AGPL-3.0-only

package billing

import (
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	billingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/billing/v1"
)

// The rest of withdrawing is tested with real orders, in the shop.

func (h *harness) rights(customer uuid.UUID, want int) []*billingv1.Right {
	h.t.Helper()
	res, err := h.s.ListRights(h.ctx, &billingv1.ListRightsRequest{CustomerId: customer.String()})
	h.ok("list from what they can withdraw", err)
	if len(res.GetRights()) != want {
		h.t.Fatalf("on %s, they can withdraw from %v, want %d", h.now.Format("2 January 2006"), res.GetRights(), want)
	}
	return res.GetRights()
}

// on goes to 10 o'clock of a day, bills what is due, and looks at the withdrawals.
func (h *harness) on(y int, m time.Month, d int) {
	h.t.Helper()
	h.now = time.Date(y, m, d, 10, 0, 0, 0, time.UTC)
	h.run()
	h.ok("look at the withdrawals", h.s.LookAtWithdrawals(h.ctx))
}

func (h *harness) paysAll(customer uuid.UUID) {
	h.t.Helper()
	for _, b := range h.bills(customer) {
		if i := b.GetInvoice(); i.GetOwed().GetUnits() > 0 {
			h.pay(customer, i.GetOwed().GetUnits(), i.GetId())
		}
	}
}

func britain(t *testing.T, country, period string) (h *harness, sub string) {
	h = newHarness(t)
	h.relay = true
	h.address(h.anna, "en")
	h.exec(`UPDATE buyers SET country = $2 WHERE customer_id = $1`, h.anna, country)
	h.automatic(14)
	product, price := h.product("hosting", "Small", period, 6500, 900)
	sub = h.give(h.anna, product, price, "")
	h.project("shop", h.anna, sub)
	h.run()
	h.paysAll(h.anna)
	h.wrote = nil
	return h, sub
}

// TestWithdrawFromARenewal: in the United Kingdom, the 14 days begin again with each renewal of a
// year or more, and people hear of it on that day.
func TestWithdrawFromARenewal(t *testing.T) {
	h, sub := britain(t, "GB", "year")
	h.rights(h.anna, 0) // nobody ordered it in the shop
	h.on(2027, 12, 21)  // the bill for the next year comes two weeks before that
	h.rights(h.anna, 0)
	if len(h.wrote) != 1 || !strings.Contains(h.wrote[0], "Small (shop) renews on 4 January 2028") {
		t.Fatalf("before that, they are reminded: %v", h.wrote)
	}
	h.wrote = nil
	h.now = time.Date(2028, 1, 4, 5, 0, 0, 0, time.UTC)
	h.ok("look at the withdrawals", h.s.LookAtWithdrawals(h.ctx))
	if len(h.wrote) != 0 {
		t.Error("they are woken up")
	}
	h.on(2028, 1, 4)
	h.ok("look again", h.s.LookAtWithdrawals(h.ctx))
	if len(h.wrote) != 1 {
		t.Fatalf("they heard %v", h.wrote)
	}
	for _, want := range []string{
		"Your contract goes on, and you can cancel it until 18 January 2028: Small (shop)", "It was renewed on 4 January 2028, and runs until 3 January 2029.", "This right began on 4 January 2028, and ends with the end of 18 January 2028.",
		"https://panel.example.com/panel/products", "https://panel.example.com/withdraw", "the project shop is suspended", "less a part for the days until you cancel",
	} {
		if !strings.Contains(h.wrote[0], want) {
			t.Errorf("without %q, it says\n%s", want, h.wrote[0])
		}
	}
	h.on(2028, 1, 9)
	x := h.rights(h.anna, 1)[0]
	if !x.GetRenewal() || dayAt(x.GetUntil()) != "2028-01-18" || x.GetProjectName() != "shop" {
		t.Errorf("a renewal: %v", x)
	}
	h.paysAll(h.anna)
	// Without the tax of the EU, it is €54.62, of which five of 366 days are €0.75.
	if x = h.rights(h.anna, 1)[0]; x.GetKept().GetUnits() != 75 || x.GetBack().GetUnits() != 5387 {
		t.Errorf("one that is paid: %v comes back, and %v does not", x.GetBack(), x.GetKept())
	}
	first := h.bills(h.anna)[0].GetInvoice()
	h.on(2028, 1, 18)
	h.rights(h.anna, 1)
	h.on(2028, 1, 19)
	h.rights(h.anna, 0)
	h.now = time.Date(2028, 1, 9, 10, 0, 0, 0, time.UTC)
	_, err := h.s.WithdrawFrom(h.ctx, &billingv1.WithdrawFromRequest{CustomerId: h.anna.String(), SubscriptionId: sub})
	h.ok("withdraw", err)
	if last := h.wrote[len(h.wrote)-1]; !strings.Contains(last, "You get €53.87 back.") || !strings.Contains(last, "€0.75 of what you paid is for the 5 days on which you had it since the renewal.") {
		t.Errorf("they read\n%s", last)
	}
	if n := h.read(h.anna, first.GetId()).GetCreditNotes(); len(n) != 0 {
		t.Error("the first year comes back, too")
	}
	h.endedBy("withdrawn")
}

// TestRenewalUntold: whoever does not hear of it on the day has longer, and pays nothing.
func TestRenewalUntold(t *testing.T) {
	h, _ := britain(t, "GB", "year")
	h.on(2027, 12, 21)
	h.paysAll(h.anna)
	h.relay = false
	h.on(2028, 1, 9)
	if x := h.rights(h.anna, 1)[0]; dayAt(x.GetUntil()) != "2029-01-18" || x.GetKept() != nil || x.GetBack().GetUnits() != 5462 {
		t.Errorf("nobody told them: %v", x)
	}
	h.on(2028, 3, 1)
	h.rights(h.anna, 1)
	h.relay = true
	h.wrote = nil
	h.on(2028, 3, 2)
	if len(h.wrote) != 1 || !strings.Contains(h.wrote[0], "you can cancel it until 16 March 2028") || !strings.Contains(h.wrote[0], "you have longer for it than 14 days") || !strings.Contains(h.wrote[0], "You get back all that you paid") {
		t.Fatalf("they heard %v", h.wrote)
	}
	if x := h.rights(h.anna, 1)[0]; dayAt(x.GetUntil()) != "2028-03-16" || x.GetKept() != nil {
		t.Errorf("told late: %v", x)
	}
	h.on(2028, 3, 17)
	h.rights(h.anna, 0)
}

// TestWhoseRenewal: neither in other countries nor each month, nor for firms, for contracts from
// before the law, or for what has ended.
func TestWhoseRenewal(t *testing.T) {
	for name, tc := range map[string]struct{ country, period, then string }{
		"Germany":      {"DE", "year", ""},
		"each month":   {"GB", "month", ""},
		"a firm":       {"GB", "year", `UPDATE buyers SET firm = true`},
		"before 2027":  {"GB", "year", `UPDATE subscriptions SET contract_since = '2026-12-31T12:00:00Z'`},
		"it has ended": {"GB", "year", `UPDATE subscriptions SET ends_on = billed_to, ending_at = now(), ending_how = 'customer'`},
	} {
		t.Run(name, func(t *testing.T) {
			h, _ := britain(t, tc.country, tc.period)
			if tc.then != "" {
				h.exec(tc.then)
			}
			for m := time.February; m <= time.December; m++ {
				h.on(2027, m, 21)
				h.paysAll(h.anna)
			}
			h.on(2028, 1, 4)
			h.rights(h.anna, 0)
			for _, m := range h.wrote {
				if strings.Contains(m, "you can cancel it until") {
					t.Errorf("they are told\n%s", m)
				}
			}
		})
	}
}

// TestFirstFullPrice: the first price without what a voucher took off lets them withdraw, too.
func TestFirstFullPrice(t *testing.T) {
	h, _ := britain(t, "GB", "month")
	voucher := h.one(`INSERT INTO vouchers (seller_id, code, kind, percent, periods, created_at) VALUES ((SELECT seller_id FROM brands WHERE host IS NULL), 'HALF', 'percent', 5000, 3, now()) RETURNING id`)
	h.exec(`UPDATE subscriptions SET voucher_id = $1, voucher_left = 2`, voucher)
	told := func() (n int) {
		for _, m := range h.wrote {
			if strings.Contains(m, "you can cancel it until") {
				n++
			}
		}
		return n
	}
	for i, m := range []time.Month{time.February, time.March, time.April, time.May, time.June} {
		h.on(2027, m, 4)
		h.paysAll(h.anna)
		want := 0
		if i >= 2 {
			want = 1 // February and March were cheaper
		}
		if n := told(); n != want {
			t.Fatalf("in %s, they were told %d times", m, n)
		}
		if i == 2 {
			h.rights(h.anna, 1)
		} else {
			h.rights(h.anna, 0)
		}
	}
}
