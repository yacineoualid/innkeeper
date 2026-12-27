// SPDX-License-Identifier: AGPL-3.0-only

package billing

import (
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	billingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/billing/v1"
	salesv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/sales/v1"
)

func (h *harness) voucher(v *salesv1.Voucher) {
	h.t.Helper()
	_, err := h.sales.CreateVoucher(h.ctx, &salesv1.CreateVoucherRequest{Voucher: v})
	h.ok("make a voucher", err)
}

func (h *harness) giveWith(code string, product, price uuid.UUID, project string) string {
	h.t.Helper()
	res, err := h.sales.StartSubscription(h.ctx, &salesv1.StartSubscriptionRequest{CustomerId: h.anna.String(), ProductId: product.String(), PriceId: price.String(), ProjectId: project, Voucher: code})
	h.ok("give a product with a voucher", err)
	return res.GetSubscription().GetId()
}

// month goes on by a month, and bills what is due.
func (h *harness) month() {
	h.t.Helper()
	h.now = h.now.AddDate(0, 1, 0)
	h.run()
}

func half(periods uint32) *salesv1.Voucher {
	return &salesv1.Voucher{Code: "half", Kind: salesv1.VoucherKind_VOUCHER_KIND_PERCENT, Percent: 5000, Periods: periods}
}

func TestVoucherForSomePeriods(t *testing.T) {
	h := newHarness(t) // it is 4 January 2027
	hosting, monthly := h.product("hosting", "Small", "month", 651, 500)
	h.automatic(14)
	h.voucher(half(2))
	h.giveWith(" half ", hosting, monthly, "")
	if d := h.subscription(h.anna).GetDiscount(); d.GetCode() != "HALF" || d.GetPeriodsLeft() != 2 || d.GetPays().GetGross().GetUnits() != 326 {
		t.Errorf("before the first bill: %v", d)
	}
	h.run()
	h.month()
	all := h.bills(h.anna)
	if len(all) != 2 {
		t.Fatalf("there are %d bills", len(all))
	}
	h.want("the first", all[0], "Small, fee at the beginning 5.00 EUR", "Small, less 50% (HALF) 2027-01-04 to 2027-02-03 3.26 EUR")
	h.want("the second", all[1], "Small, less 50% (HALF) 2027-02-04 to 2027-03-03 3.26 EUR")
	if d := h.subscription(h.anna).GetDiscount(); d != nil {
		t.Errorf("it is over, and there is %v", d)
	}
	h.month()
	h.want("the third", h.bills(h.anna)[2], "Small 2027-03-04 to 2027-04-03 6.51 EUR")
}

// TestVoucherOverALongTime bills several periods at once, of which the voucher holds for some.
func TestVoucherOverALongTime(t *testing.T) {
	h := newHarness(t)
	hosting, monthly := h.product("hosting", "Small", "month", 1000, 0)
	h.automatic(14)
	h.voucher(half(3))
	h.giveWith("HALF", hosting, monthly, "")
	h.run()
	h.now = ymd(2027, 5, 1).Add(10 * time.Hour)
	h.run()
	h.want("what came at once", h.bills(h.anna)[1],
		"Small, less 50% (HALF) 2027-02-04 to 2027-03-03 5.00 EUR", "Small, less 50% (HALF) 2027-03-04 to 2027-04-03 5.00 EUR", "Small 2027-04-04 to 2027-05-03 10.00 EUR", "Small 2027-05-04 to 2027-06-03 10.00 EUR")
}

func TestVoucherForAsLongAsTheyHaveIt(t *testing.T) {
	h := newHarness(t)
	hosting, monthly := h.product("hosting", "Small", "month", 1000, 0)
	_, largeMonth := h.product("hosting", "Large", "month", 3000, 0)
	extra, extraMonth := h.product("extra", "More room", "month", 310, 0)
	h.automatic(14)
	h.voucher(&salesv1.Voucher{Code: "FRIEND", Kind: salesv1.VoucherKind_VOUCHER_KIND_AMOUNT, Amount: units(400, "EUR")})
	place := h.giveWith("FRIEND", hosting, monthly, "")
	project := h.project("bakery", h.anna, place)
	h.run()
	h.month()
	h.month()
	h.want("the third", h.bills(h.anna)[2], "Small (bakery), less €4.00 (FRIEND) 2027-03-04 to 2027-04-03 6.00 EUR")
	// An extra costs less than the voucher takes off: it is free, and nothing comes back.
	h.giveWith("FRIEND", extra, extraMonth, project.String())
	n := len(h.bills(h.anna))
	h.run()
	if got := len(h.bills(h.anna)); got != n {
		t.Errorf("there is a bill for nothing: %d", got-n)
	}
	// What comes in its place costs what it costs. For the 16 days that are left, they get back
	// of what they paid, and not of the price.
	h.now = ymd(2027, 3, 19).Add(10 * time.Hour)
	choices, err := h.s.ListChoices(h.ctx, &billingv1.ListChoicesRequest{CustomerId: h.anna.String(), SubscriptionId: place})
	h.ok("list what it can become", err)
	if c := choices.GetChoices(); len(c) != 1 || c[0].GetBill().GetUnits() != 1548 {
		t.Errorf("the page says %v", c)
	}
	_, err = h.s.ChangeSubscription(h.ctx, &billingv1.ChangeSubscriptionRequest{CustomerId: h.anna.String(), SubscriptionId: place, PriceId: largeMonth.String()})
	h.ok("take the bigger one", err)
	var back, now []string
	for _, b := range h.bills(h.anna)[n:] {
		for _, l := range b.GetLines() {
			if b.GetInvoice().GetKind() == billingv1.InvoiceKind_INVOICE_KIND_CREDIT_NOTE {
				back = append(back, amount(b.GetInvoice().GetGross().GetUnits(), "EUR").String())
			} else {
				now = append(now, says(l))
			}
		}
	}
	if len(back) != 1 || strings.TrimPrefix(back[0], "-") != "3.09 EUR" {
		t.Errorf("they get back %q", back) // 16 of the 31 days for which they paid 6.00, and the tax on that
	}
	if len(now) != 1 || now[0] != "Large (bakery) 2027-03-19 to 2027-04-03 15.48 EUR" {
		t.Errorf("the bigger one is billed as %q", now)
	}
	res, err := h.sales.ListSubscriptions(h.ctx, &salesv1.ListSubscriptionsRequest{CustomerId: h.anna.String()})
	h.ok("list what they have", err)
	for _, s := range res.GetSubscriptions() {
		if s.GetProductName() == "Large" && s.GetDiscount() != nil {
			t.Errorf("the bigger one is cheaper, too: %v", s.GetDiscount())
		}
	}
}

func TestVoucherWithoutAFee(t *testing.T) {
	h := newHarness(t)
	hosting, monthly := h.product("hosting", "Small", "month", 1000, 500)
	h.automatic(14)
	h.voucher(&salesv1.Voucher{Code: "NOFEE", Kind: salesv1.VoucherKind_VOUCHER_KIND_NO_FEE})
	h.giveWith("NOFEE", hosting, monthly, "")
	h.run()
	h.want("the first", h.bills(h.anna)[0], "Small 2027-01-04 to 2027-02-03 10.00 EUR")
	h.month()
	h.want("the second", h.bills(h.anna)[1], "Small 2027-02-04 to 2027-03-03 10.00 EUR")
}

// TestVoucherForAllOfIt has the first month cost nothing: no bill comes for it.
func TestVoucherForAllOfIt(t *testing.T) {
	h := newHarness(t)
	hosting, monthly := h.product("hosting", "Small", "month", 1000, 0)
	h.automatic(14)
	h.voucher(&salesv1.Voucher{Code: "TRY", Kind: salesv1.VoucherKind_VOUCHER_KIND_PERCENT, Percent: 10000, Periods: 1})
	h.giveWith("TRY", hosting, monthly, "")
	h.run()
	if n := len(h.bills(h.anna)); n != 0 {
		t.Errorf("there are %d bills for nothing", n)
	}
	h.month()
	h.want("the second month", h.bills(h.anna)[0], "Small 2027-02-04 to 2027-03-03 10.00 EUR")
}

// TestVoucherInReminders has the emails about what renews say what is really paid.
func TestVoucherInReminders(t *testing.T) {
	h := newHarness(t)
	small, _ := h.product("hosting", "Small", "month", 1000, 0)
	year := h.price(small, "year", 9600)
	h.automatic(14)
	h.voucher(half(2))
	h.giveWith("HALF", small, year, "")
	h.run()
	h.now = ymd(2027, 11, 22).Add(10 * time.Hour)
	h.run()
	h.lastLetter("Small renews on 4 January 2028", "It costs €48.00 a year.")
	h.now = ymd(2027, 12, 22).Add(10 * time.Hour) // when the bill for it comes
	h.run()
	h.now = ymd(2028, 11, 22).Add(10 * time.Hour)
	h.run()
	h.lastLetter("Small renews on 4 January 2029", "It costs €96.00 a year.")
}

func TestVoucherThenAgreed(t *testing.T) {
	h := newHarness(t)
	hosting, monthly := h.product("hosting", "Small", "month", 1000, 0)
	h.automatic(14)
	h.voucher(half(0))
	place := h.giveWith("HALF", hosting, monthly, "")
	h.run()
	_, err := h.sales.AgreePrice(h.ctx, &salesv1.AgreePriceRequest{SubscriptionId: place, Agreed: units(800, "EUR")})
	h.ok("agree on another price", err)
	h.month()
	h.want("after that", h.bills(h.anna)[1], "Small 2027-02-04 to 2027-03-03 8.00 EUR")
}
