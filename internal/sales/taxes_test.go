// SPDX-License-Identifier: AGPL-3.0-only

package sales

import (
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	salesv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/sales/v1"
)

func day(year int, month time.Month, d int) *timestamppb.Timestamp {
	return timestamppb.New(time.Date(year, month, d, 0, 0, 0, 0, time.UTC))
}

func TestTaxes(t *testing.T) {
	h := newHarness(t)
	_, err := h.s.ReadTaxes(h.ctx, &salesv1.ReadTaxesRequest{})
	h.code("before anybody said who sells", err, connect.CodeFailedPrecondition, "say who sells first")
	_, err = h.s.SaveSeller(h.ctx, &salesv1.SaveSellerRequest{Seller: seller()})
	h.ok("save the seller", err)

	try := func(country string, change func(*salesv1.TryTaxRequest)) *salesv1.TryTaxResponse {
		t.Helper()
		req := &salesv1.TryTaxRequest{Country: country, Amount: &salesv1.Money{Units: 500, Currency: "EUR"}, TaxIncluded: true}
		if change != nil {
			change(req)
		}
		res, err := h.s.TryTax(h.ctx, req)
		h.ok("try a sale to "+country, err)
		return res
	}
	// What nobody said is as with a seller who is registered, and under the limit.
	if got := try("FR", nil); got.GetTax().GetKind() != salesv1.SaleKind_SALE_KIND_HOME || got.GetTax().GetRate() != 1900 || got.GetAmount().GetTax().GetUnits() != 80 || got.GetAmount().GetNet().GetUnits() != 420 {
		t.Errorf("before anybody said anything: %v", got)
	}
	read, err := h.s.ReadTaxes(h.ctx, &salesv1.ReadTaxesRequest{})
	h.ok("read the taxes", err)
	if read.GetSettings().GetStatus() != 0 || !read.GetInEu() || read.GetCountry() != "DE" || read.GetUsualNote() == "" || len(read.GetKnown()) < 30 {
		t.Errorf("read %v", read)
	}

	saved, err := h.s.SaveTaxes(h.ctx, &salesv1.SaveTaxesRequest{Settings: &salesv1.TaxSettings{
		Status: salesv1.TaxStatus_TAX_STATUS_REGISTERED, OneStop: true, Elsewhere: []string{"gb", "CH", "GB"},
	}})
	h.ok("save the taxes", err)
	if e := saved.GetSettings().GetElsewhere(); len(e) != 2 || e[0] != "CH" || e[1] != "GB" || saved.GetSettings().GetUpdatedAt() == nil {
		t.Errorf("saved %v", saved)
	}
	if d := h.audited("sales.taxes_saved"); d["status"] != "registered" || d["one_stop"] != "yes" || d["elsewhere"] != "CH, GB" {
		t.Errorf("the audit log has %v", d)
	}
	for country, want := range map[string]struct {
		kind salesv1.SaleKind
		rate uint32
		tax  int64
	}{
		"DE": {salesv1.SaleKind_SALE_KIND_HOME, 1900, 80}, "FI": {salesv1.SaleKind_SALE_KIND_ABROAD, 2550, 102},
		"GB": {salesv1.SaleKind_SALE_KIND_ABROAD, 2000, 83}, "US": {salesv1.SaleKind_SALE_KIND_OUTSIDE, 0, 0},
	} {
		if got := try(country, nil); got.GetTax().GetKind() != want.kind || got.GetTax().GetRate() != want.rate || got.GetAmount().GetTax().GetUnits() != want.tax {
			t.Errorf("a consumer in %s: %v", country, got)
		}
	}
	if got := try("FR", func(r *salesv1.TryTaxRequest) { r.Firm, r.Proven = true, true }); got.GetTax().GetKind() != salesv1.SaleKind_SALE_KIND_REVERSE || got.GetAmount().GetGross().GetUnits() != 420 {
		t.Errorf("a firm in France: %v", got)
	}
	// Only a firm has a number that can be good.
	if got := try("FR", func(r *salesv1.TryTaxRequest) { r.Proven = true }); got.GetTax().GetKind() != salesv1.SaleKind_SALE_KIND_ABROAD {
		t.Errorf("a consumer with a number: %v", got)
	}
}

func TestTaxRates(t *testing.T) {
	h := newHarness(t)
	_, err := h.s.SaveSeller(h.ctx, &salesv1.SaveSellerRequest{Seller: seller()})
	h.ok("save the seller", err)
	add := func(country, region string, rate uint32, from *timestamppb.Timestamp) (*salesv1.TaxRate, error) {
		res, err := h.s.AddTaxRate(h.ctx, &salesv1.AddTaxRateRequest{Rate: &salesv1.TaxRate{Country: country, Region: region, Name: "VAT", Rate: rate, Firms: true, HoldsFrom: from}})
		return res.GetRate(), err
	}
	rateNow := func() uint32 {
		t.Helper()
		res, err := h.s.TryTax(h.ctx, &salesv1.TryTaxRequest{Country: "DE", Amount: &salesv1.Money{Units: 10000, Currency: "EUR"}})
		h.ok("try a sale", err)
		return res.GetTax().GetRate()
	}
	// Germany raises its tax in summer, says the host, and once more next year.
	first, err := add("de", "", 2100, day(2027, 7, 1))
	h.ok("enter a rate", err)
	if first.GetCountry() != "DE" || first.GetHoldsFrom().AsTime() != time.Date(2027, 7, 1, 0, 0, 0, 0, time.UTC) {
		t.Errorf("entered %v", first)
	}
	_, err = add("DE", "", 2200, day(2028, 1, 1))
	h.ok("enter another", err)
	_, err = add("DE", "", 2300, day(2028, 1, 1))
	h.code("two from the same day on", err, connect.CodeAlreadyExists, "a rate from the same day on")
	for _, tc := range []struct {
		now  time.Time
		want uint32
	}{
		{time.Date(2027, 6, 30, 23, 59, 0, 0, time.UTC), 1900}, {time.Date(2027, 7, 1, 0, 0, 0, 0, time.UTC), 2100}, {time.Date(2028, 3, 1, 0, 0, 0, 0, time.UTC), 2200},
	} {
		if h.now = tc.now; rateNow() != tc.want {
			t.Errorf("on %s it is %d, want %d", tc.now, rateNow(), tc.want)
		}
	}
	read, err := h.s.ReadTaxes(h.ctx, &salesv1.ReadTaxesRequest{})
	h.ok("read the taxes", err)
	if len(read.GetRates()) != 2 || read.GetRates()[0].GetRate() != 2200 {
		t.Errorf("there are %v", read.GetRates())
	}
	_, err = h.s.RemoveTaxRate(h.ctx, &salesv1.RemoveTaxRateRequest{Id: read.GetRates()[0].GetId()})
	h.ok("take the last one back", err)
	if got := rateNow(); got != 2100 {
		t.Errorf("without it, it is %d", got)
	}
	if d := h.audited("sales.tax_rate_removed"); d["rate"] != "22%" || d["country"] != "DE" || d["holds_from"] != "2028-01-01" {
		t.Errorf("the audit log has %v", d)
	}
	_, err = add("DE", "", 2300, day(2028, 1, 1))
	h.ok("enter another in its place", err)
}

func TestTaxesRefused(t *testing.T) {
	h := newHarness(t)
	_, err := h.s.SaveSeller(h.ctx, &salesv1.SaveSellerRequest{Seller: seller()})
	h.ok("save the seller", err)
	registered := salesv1.TaxStatus_TAX_STATUS_REGISTERED
	for words, in := range map[string]*salesv1.TaxSettings{
		"how you stand with the tax office": {OneStop: true},
		"from the list":                     {Status: registered, Elsewhere: []string{"England"}},
		"DE is where the seller is":         {Status: registered, Elsewhere: []string{"DE"}},
	} {
		_, err := h.s.SaveTaxes(h.ctx, &salesv1.SaveTaxesRequest{Settings: in})
		h.code(words, err, connect.CodeInvalidArgument, words)
	}
	good := func() *salesv1.TaxRate { return &salesv1.TaxRate{Country: "AU", Name: "GST", Rate: 1000} }
	for words, change := range map[string]func(*salesv1.TaxRate){
		"choose a country":        func(r *salesv1.TaxRate) { r.Country = "" },
		"enter the tax's name":    func(r *salesv1.TaxRate) { r.Name = " " },
		"between 0% and 100%":     func(r *salesv1.TaxRate) { r.Rate = 10001 },
		"from which the rate":     func(r *salesv1.TaxRate) { r.HoldsFrom = day(27, 1, 1) },
		"the state or province h": func(r *salesv1.TaxRate) { r.Region = strings.Repeat("x", 200) },
	} {
		in := good()
		change(in)
		_, err := h.s.AddTaxRate(h.ctx, &salesv1.AddTaxRateRequest{Rate: in})
		if connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("%s: %v", words, err)
		}
	}
	for _, id := range []string{"", uuid.NewString()} {
		_, err := h.s.RemoveTaxRate(h.ctx, &salesv1.RemoveTaxRateRequest{Id: id})
		h.code("remove "+id, err, connect.CodeNotFound, "no such rate")
	}
	_, err = h.s.TryTax(h.ctx, &salesv1.TryTaxRequest{Amount: &salesv1.Money{Units: 1, Currency: "EUR"}})
	h.code("nowhere", err, connect.CodeInvalidArgument, "the buyer's country")
	h.exec(`UPDATE installation SET profile = 'personal_shared'`)
	_, err = h.s.ReadTaxes(h.ctx, &salesv1.ReadTaxesRequest{})
	h.code("where nothing is sold", err, connect.CodeFailedPrecondition, "nothing is sold here")
}

func TestWorkByHand(t *testing.T) {
	h := newHarness(t)
	made, err := h.s.CreateProduct(h.ctx, &salesv1.CreateProductRequest{Kind: salesv1.ProductKind_PRODUCT_KIND_OTHER, Details: &salesv1.ProductDetails{
		Name: "An hour of work", Shelf: salesv1.Shelf_SHELF_PREPARING, ByHand: true,
	}})
	h.ok("make a product", err)
	if !made.GetProduct().GetByHand() {
		t.Errorf("made %v", made)
	}
	_, err = h.s.CreateProduct(h.ctx, &salesv1.CreateProductRequest{Kind: salesv1.ProductKind_PRODUCT_KIND_HOSTING, Details: &salesv1.ProductDetails{
		Name: "Hosting by hand", Shelf: salesv1.Shelf_SHELF_PREPARING, PlanId: h.plan.String(), ByHand: true,
	}})
	h.code("hosting by hand", err, connect.CodeInvalidArgument, "only something else is done by people")
}
