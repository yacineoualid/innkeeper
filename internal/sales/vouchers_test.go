// SPDX-License-Identifier: AGPL-3.0-only

package sales

import (
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	salesv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/sales/v1"
)

func percent(code string, change func(*salesv1.Voucher)) *salesv1.Voucher {
	v := &salesv1.Voucher{Code: code, Kind: salesv1.VoucherKind_VOUCHER_KIND_PERCENT, Percent: 2500, Periods: 3}
	if change != nil {
		change(v)
	}
	return v
}

func (h *harness) voucher(v *salesv1.Voucher) *salesv1.Voucher {
	h.t.Helper()
	res, err := h.s.CreateVoucher(h.ctx, &salesv1.CreateVoucherRequest{Voucher: v})
	h.ok("make a voucher", err)
	return res.GetVoucher()
}

func (h *harness) vouchers() []*salesv1.Voucher {
	h.t.Helper()
	res, err := h.s.ListVouchers(h.ctx, &salesv1.ListVouchersRequest{})
	h.ok("list vouchers", err)
	return res.GetVouchers()
}

func TestVouchers(t *testing.T) {
	h := newHarness(t)
	day := func(d int) *timestamppb.Timestamp {
		return timestamppb.New(time.Date(2027, 1, d, 0, 0, 0, 0, time.UTC))
	}
	for name, tc := range map[string]struct {
		v     *salesv1.Voucher
		words string
	}{
		"no code":           {percent("", nil), "3 to 32 letters"},
		"a code with signs": {percent("50% off!", nil), "3 to 32 letters"},
		"no kind":           {percent("A-1", func(v *salesv1.Voucher) { v.Kind = 0 }), "say what the voucher takes off"},
		"nothing off":       {percent("A-1", func(v *salesv1.Voucher) { v.Percent = 0 }), "up to 100"},
		"more than all":     {percent("A-1", func(v *salesv1.Voucher) { v.Percent = 10001 }), "up to 100"},
		"no amount":         {&salesv1.Voucher{Code: "A-1", Kind: salesv1.VoucherKind_VOUCHER_KIND_AMOUNT, Amount: &salesv1.Money{Currency: "EUR"}}, "how much it takes off"},
		"many periods":      {percent("A-1", func(v *salesv1.Voucher) { v.Periods = 121 }), "up to 120 periods"},
		"fees twice":        {&salesv1.Voucher{Code: "A-1", Kind: salesv1.VoucherKind_VOUCHER_KIND_NO_FEE, Periods: 2}, "paid once"},
		"backwards":         {percent("A-1", func(v *salesv1.Voucher) { v.HoldsFrom, v.HoldsTo = day(9), day(8) }), "before the first one"},
	} {
		_, err := h.s.CreateVoucher(h.ctx, &salesv1.CreateVoucherRequest{Voucher: tc.v})
		h.code(name, err, connect.CodeInvalidArgument, tc.words)
	}
	_, err := h.s.CreateVoucher(h.ctx, &salesv1.CreateVoucherRequest{Voucher: percent("A-1", func(v *salesv1.Voucher) { v.ProductIds = []string{uuid.NewString()} })})
	h.code("for a product that is not there", err, connect.CodeNotFound, "")

	v := h.voucher(percent(" welcome ", func(v *salesv1.Voucher) { v.Percent, v.MostUses, v.Note = 1250, 5, "For the fair" }))
	if v.GetCode() != "WELCOME" || v.GetPercent() != 1250 || v.GetPeriods() != 3 || v.GetMostUses() != 5 || v.GetUses() != 0 {
		t.Errorf("it is %v", v)
	}
	if d := h.audited("sales.voucher_created"); d["code"] != "WELCOME" || d["off"] != "12.5%, periods: 3" {
		t.Errorf("audited %v", d)
	}
	_, err = h.s.CreateVoucher(h.ctx, &salesv1.CreateVoucherRequest{Voucher: percent("Welcome", nil)})
	h.code("the same code", err, connect.CodeAlreadyExists, "another one")

	// What it promises stays, whoever changes it.
	if _, err := h.st.Pool().Exec(t.Context(), `UPDATE vouchers SET percent = 100`); err == nil || !strings.Contains(err.Error(), "keeps what it promises") {
		t.Errorf("a promise was changed: %v", err)
	}
	// One that nobody has used is gone; the code can be used again.
	_, err = h.s.StopVoucher(h.ctx, &salesv1.StopVoucherRequest{Id: v.GetId()})
	h.ok("stop it", err)
	if got := h.vouchers(); len(got) != 0 {
		t.Errorf("there are %v", got)
	}
	_, err = h.s.StopVoucher(h.ctx, &salesv1.StopVoucherRequest{Id: v.GetId()})
	h.code("stop it again", err, connect.CodeNotFound, "no such voucher")
}

func TestUseVouchers(t *testing.T) {
	h := newHarness(t)
	_, err := h.s.SaveSeller(h.ctx, &salesv1.SaveSellerRequest{Seller: seller()})
	h.ok("say who sells", err)
	made, err := h.s.CreateProduct(h.ctx, h.hosting("Small", salesv1.Shelf_SHELF_ON_SALE, price(month, 500, "EUR"), price(year, 5000, "EUR")))
	h.ok("make a product", err)
	product := made.GetProduct()
	anna := h.one(`INSERT INTO organizations (name, kind, created_at) VALUES ('Annas Bakery', 'customer', now()) RETURNING id`)
	give := func(code string, period salesv1.Period, change func(*salesv1.StartSubscriptionRequest)) (*salesv1.Subscription, error) {
		req := &salesv1.StartSubscriptionRequest{CustomerId: anna.String(), ProductId: product.GetId(), Voucher: code}
		for _, p := range product.GetPrices() {
			if p.GetPeriod() == period {
				req.PriceId = p.GetId()
			}
		}
		if change != nil {
			change(req)
		}
		res, err := h.s.StartSubscription(h.ctx, req)
		return res.GetSubscription(), err
	}
	_, err = give("NOTHING", month, nil)
	h.code("a code that is not there", err, connect.CodeNotFound, "no such voucher")
	h.voucher(percent("YEARS", func(v *salesv1.Voucher) { v.OnlyPeriods = []salesv1.Period{year} }))
	_, err = give("YEARS", month, nil)
	h.code("for years only", err, connect.CodeFailedPrecondition, "another period")
	h.voucher(percent("NEW", func(v *salesv1.Voucher) { v.NewOnly = true }))
	_, err = give("NEW", month, func(r *salesv1.StartSubscriptionRequest) { r.Agreed = &salesv1.Money{Units: 100, Currency: "EUR"} })
	h.code("with another amount", err, connect.CodeInvalidArgument, "or enter a voucher")
	sub, err := give("new", month, nil)
	h.ok("give it to somebody new", err)
	if d := sub.GetDiscount(); d.GetCode() != "NEW" || d.GetPercent() != 2500 || d.GetPeriodsLeft() != 3 || d.GetPays().GetGross().GetUnits() != 375 {
		t.Errorf("they pay less: %v", d)
	}
	if d := h.audited("sales.subscription_started"); d["voucher"] != "NEW" {
		t.Errorf("audited %v", d)
	}
	_, err = give("NEW", month, nil)
	h.code("once more", err, connect.CodeFailedPrecondition, "for new customers")

	// Many at once cannot use it more often than it can be used. Each is for a customer and a
	// product of its own without a plan, as requests for the same ones wait for each other anyway.
	h.voucher(percent("THREE", func(v *salesv1.Voucher) { v.MostUses = 3 }))
	var wg sync.WaitGroup
	var mu sync.Mutex
	used := 0
	for i := range 12 {
		other := h.one(`INSERT INTO organizations (name, kind, created_at) VALUES ($1, 'customer', now()) RETURNING id`, "Customer "+strconv.Itoa(i))
		one, err := h.s.CreateProduct(h.ctx, &salesv1.CreateProductRequest{
			Kind: salesv1.ProductKind_PRODUCT_KIND_OTHER, Prices: []*salesv1.NewPrice{price(month, 500, "EUR")}, Details: &salesv1.ProductDetails{Name: "Work " + strconv.Itoa(i), Shelf: salesv1.Shelf_SHELF_ON_SALE},
		})
		h.ok("make a product", err)
		p := one.GetProduct()
		wg.Go(func() {
			_, err := give("THREE", month, func(r *salesv1.StartSubscriptionRequest) {
				r.CustomerId, r.ProductId, r.PriceId = other.String(), p.GetId(), p.GetPrices()[0].GetId()
			})
			if err == nil {
				mu.Lock()
				used++
				mu.Unlock()
			} else if connect.CodeOf(err) != connect.CodeFailedPrecondition {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if used != 3 {
		t.Errorf("it was used %d times", used)
	}
	// One that was used stays in the list once it is over, and holds for whoever has it.
	for _, v := range h.vouchers() {
		_, err := h.s.StopVoucher(h.ctx, &salesv1.StopVoucherRequest{Id: v.GetId()})
		h.ok("stop "+v.GetCode(), err)
	}
	if got := h.vouchers(); len(got) != 2 || got[0].GetStoppedAt() == nil || got[0].GetUses()+got[1].GetUses() != 4 {
		t.Errorf("there are %v", got)
	}
	_, err = give("THREE", month, nil)
	h.code("after its end", err, connect.CodeFailedPrecondition, "not hold any more")
	res, err := h.s.ListSubscriptions(h.ctx, &salesv1.ListSubscriptionsRequest{CustomerId: anna.String()})
	h.ok("list what they have", err)
	for _, s := range res.GetSubscriptions() {
		if s.GetDiscount() == nil {
			t.Errorf("%v pays the full price", s)
		}
	}
}
