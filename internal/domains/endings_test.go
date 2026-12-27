// SPDX-License-Identifier: AGPL-3.0-only

package domains

import (
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"

	domainv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/domain/v1"
	salesv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/sales/v1"
	"github.com/yacineoualid/innkeeper/internal/money"
	"github.com/yacineoualid/innkeeper/internal/registrar/registrartest"
	"github.com/yacineoualid/innkeeper/internal/sales"
)

func (h *harness) add(with string, names ...string) *domainv1.AddTldsResponse {
	h.t.Helper()
	r, err := h.s.AddTlds(h.ctx, &domainv1.AddTldsRequest{Names: names, RegistrarId: with})
	h.ok(err)
	return r
}

func (h *harness) endings() map[string]*domainv1.Tld {
	h.t.Helper()
	r, err := h.s.ListTlds(h.ctx, &domainv1.ListTldsRequest{})
	h.ok(err)
	out := map[string]*domainv1.Tld{}
	for _, e := range r.GetTlds() {
		out[e.GetName()] = e
	}
	return out
}

func euros(units int64) *salesv1.Money { return &salesv1.Money{Units: units, Currency: "EUR"} }

func (h *harness) price(taxIncluded bool, prices ...*domainv1.SetTldPricesRequest_New) error {
	_, err := h.s.SetTldPrices(h.ctx, &domainv1.SetTldPricesRequest{Currency: "EUR", TaxIncluded: taxIncluded, Prices: prices})
	return err
}

func (h *harness) sell(on bool, ids ...string) error {
	_, err := h.s.SellTlds(h.ctx, &domainv1.SellTldsRequest{Ids: ids, OnSale: on})
	return err
}

func TestAddTlds(t *testing.T) {
	h := newHarness(t)
	if _, err := h.s.AddTlds(h.ctx, &domainv1.AddTldsRequest{Names: []string{"com"}}); connect.CodeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "registrar") {
		t.Errorf("without a registrar: %v", err)
	}
	openprovider, opensrs := h.both()
	r := h.add("", ".COM", "com", " de ", "", "us", "uk", "fr", "shop", "co.uk", "bank", "xn--p1ai", "<b>", "eu")
	if strings.Join(r.GetAdded(), " ") != "com de us eu" {
		t.Errorf("added %v", r.GetAdded())
	}
	why := map[string]string{}
	for _, x := range r.GetRefused() {
		why[x.GetName()] = x.GetWhy()
	}
	for name, words := range map[string]string{
		"uk": "11 May 2027", "fr": "rules of this country", "shop": "sell", "co.uk": "one part", "bank": "prove it", "xn--p1ai": "scripts", "<b>": "no ending",
	} {
		if !strings.Contains(why[name], words) {
			t.Errorf(".%s is refused with %q", name, why[name])
		}
	}
	all := h.endings()
	// At OpenSRS, .com is 10.52 dollars, which is less than 10.52 euros. And .de is not sold there.
	if all["com"].GetRegistrarId() != opensrs || all["de"].GetRegistrarId() != openprovider {
		t.Errorf("the registrars are %s and %s", all["com"].GetRegistrarId(), all["de"].GetRegistrarId())
	}
	c := all["com"].GetCosts()
	if c.GetRenew().GetUnits() != 10_52 || c.GetRenew().GetCurrency() != "USD" || c.GetYearHere().GetUnits() != 8_41 || c.GetYearHere().GetCurrency() != "EUR" || c.GetRestore() != nil || c.GetRestoreHere() != nil {
		t.Errorf("the costs of .com are %v", c)
	}
	d := all["de"]
	if d.GetCosts().GetRestoreHere().GetUnits() != 25_00+4_10 || d.GetRestoreDays() != 30 || !d.GetSigns() || d.GetOnSale() || len(d.GetPrices()) != 0 || d.GetLeft() != nil {
		t.Errorf(".de is %v", d)
	}
	if again := h.add("", "com"); len(again.GetAdded()) != 0 || !strings.Contains(again.GetRefused()[0].GetWhy(), "already") {
		t.Errorf("again: %v", again)
	}
	if n := h.number(`SELECT count(*) FROM products WHERE kind = 'domain' AND name = '.com' AND shelf = 'preparing'`); n != 1 {
		t.Error("there is no product")
	}

	if _, err := h.s.AddTlds(h.ctx, &domainv1.AddTldsRequest{Names: []string{" ", "."}}); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("nothing: %v", err)
	}
	h.opensrs.World.Set(func(w *registrartest.World) { w.Down(true) })
	if _, err := h.s.AddTlds(h.ctx, &domainv1.AddTldsRequest{Names: []string{"us"}}); connect.CodeOf(err) != connect.CodeUnavailable {
		t.Errorf("no answer: %v", err)
	}
}

func TestProposePrices(t *testing.T) {
	h := newHarness(t)
	openprovider, _ := h.both()
	h.add(openprovider, "com", "de")
	propose := func(currency string, r *domainv1.PriceRule) (map[string][2]int64, error) {
		res, err := h.s.ProposePrices(h.ctx, &domainv1.ProposePricesRequest{Currency: currency, Rule: r})
		names := map[string]string{}
		for n, e := range h.endings() {
			names[e.GetId()] = n
		}
		out := map[string][2]int64{}
		for _, p := range res.GetProposals() {
			out[names[p.GetTldId()]] = [2]int64{p.GetYear().GetUnits(), p.GetBack().GetUnits()}
		}
		return out, err
	}
	// Ten and a half euros, a third more is 13.68, with 19% tax 16.28, and up to the next .90.
	got, err := propose("EUR", &domainv1.PriceRule{Percent: 30, Rounding: domainv1.Rounding_ROUNDING_90, TaxIncluded: true})
	if err != nil || got["com"] != [2]int64{16_90, 140_90} || got["de"] != [2]int64{6_90, 45_90} {
		t.Errorf("%v, %v", got, err)
	}
	got, err = propose("USD", &domainv1.PriceRule{Percent: 0, Plus: &salesv1.Money{Units: 1_00, Currency: "USD"}, Rounding: domainv1.Rounding_ROUNDING_NONE})
	if err != nil || got["com"][0] != 14_15 {
		t.Errorf("in dollars: %v, %v", got, err)
	}
	// The rule is there the next time, and no price has changed.
	r, err := h.s.ListTlds(h.ctx, &domainv1.ListTldsRequest{})
	h.ok(err)
	if r.GetRule().GetPlus().GetUnits() != 1_00 || r.GetRule().GetRounding() != domainv1.Rounding_ROUNDING_NONE || r.GetRule().GetTaxIncluded() || r.GetCurrency() != "EUR" {
		t.Errorf("the rule is %v", r.GetRule())
	}
	if h.number(`SELECT count(*) FROM product_prices`) != 0 {
		t.Error("a proposal has changed a price")
	}
	for name, bad := range map[string]*domainv1.PriceRule{
		"too much": {Percent: 1001, Rounding: domainv1.Rounding_ROUNDING_90}, "no rounding": {}, "another currency": {Rounding: domainv1.Rounding_ROUNDING_90, Plus: euros(1)},
		"less than nothing": {Rounding: domainv1.Rounding_ROUNDING_90, Plus: &salesv1.Money{Units: -1, Currency: "USD"}},
	} {
		if _, err := propose("USD", bad); connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("%s: %v", name, err)
		}
	}
	h.noRates = true
	if _, err := propose("USD", &domainv1.PriceRule{Rounding: domainv1.Rounding_ROUNDING_90}); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("without rates: %v", err)
	}
	// Costs are still there in the registrar's currency.
	if c := h.endings()["com"].GetCosts(); c.GetYearHere().GetUnits() != 10_52 {
		t.Errorf("%v", c)
	}
}

func TestRound(t *testing.T) {
	for _, c := range []struct {
		rounding, currency string
		units, want        int64
	}{
		{"99", "EUR", 16_28, 16_99},
		{"99", "EUR", 16_99, 16_99},
		{"99", "EUR", 17_00, 17_99},
		{"90", "EUR", 16_91, 17_90},
		{"90", "EUR", 16_90, 16_90},
		{"50", "EUR", 16_28, 16_50},
		{"50", "EUR", 16_51, 17_50},
		{"whole", "EUR", 16_01, 17_00},
		{"whole", "EUR", 16_00, 16_00},
		{"none", "EUR", 16_28, 16_28},
		{"99", "EUR", 1, 99},
		{"99", "JPY", 1628, 1699},
		{"90", "JPY", 1628, 1690},
		{"whole", "JPY", 1628, 1700},
		{"99", "TND", 16_280, 16_990},
		{"50", "TND", 16_280, 16_500},
	} {
		a, err := money.New(c.units, c.currency)
		if err != nil {
			t.Fatal(err)
		}
		if got, err := (rule{rounding: c.rounding}).round(a); err != nil || got.Units() != c.want {
			t.Errorf("%s to %s is %s, and not %d, %v", a, c.rounding, got, c.want, err)
		}
	}
}

func TestSellTlds(t *testing.T) {
	h := newHarness(t)
	openprovider, _ := h.both()
	h.add(openprovider, "com", "de", "eu")
	com, de := h.endings()["com"].GetId(), h.endings()["de"].GetId()
	if err := h.sell(true, com); connect.CodeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "no price") {
		t.Errorf("without a price: %v", err)
	}
	h.ok(h.price(true, &domainv1.SetTldPricesRequest_New{TldId: com, Year: euros(16_90), Back: euros(140_90)}, &domainv1.SetTldPricesRequest_New{TldId: de, Year: euros(6_90)}))
	h.ok(h.sell(true, com, de))
	e := h.endings()["com"]
	// Without the tax, 16.90 are 14.20, and 10.52 of them go to the registrar.
	if !e.GetOnSale() || len(e.GetPrices()) != 2 || e.GetLeft().GetUnits() != 14_20-10_52 {
		t.Errorf("%v", e)
	}
	// What nobody changed stays the same price, and what is another one takes its place.
	h.ok(h.price(true, &domainv1.SetTldPricesRequest_New{TldId: com, Year: euros(17_90), Back: euros(140_90)}))
	if n := h.number(`SELECT count(*) FROM product_prices WHERE product_id = $1 AND ended_at IS NOT NULL`, com); n != 1 {
		t.Errorf("%d prices ended", n)
	}
	// A price in another currency does not touch those in this one.
	_, err := h.s.SetTldPrices(h.ctx, &domainv1.SetTldPricesRequest{Currency: "USD", Prices: []*domainv1.SetTldPricesRequest_New{{TldId: com, Year: &salesv1.Money{Units: 18_00, Currency: "USD"}}}})
	h.ok(err)
	if e := h.endings()["com"]; len(e.GetPrices()) != 3 || e.GetLeft().GetUnits() != 15_04-10_52 {
		t.Errorf("%v", e)
	}

	for name, c := range map[string]struct {
		change *domainv1.SetTldPricesRequest_New
		code   connect.Code
	}{
		"for nothing":              {&domainv1.SetTldPricesRequest_New{TldId: com, Year: euros(0)}, connect.CodeInvalidArgument},
		"in another currency":      {&domainv1.SetTldPricesRequest_New{TldId: com, Year: &salesv1.Money{Units: 1, Currency: "USD"}}, connect.CodeInvalidArgument},
		"back without a year":      {&domainv1.SetTldPricesRequest_New{TldId: com, Back: euros(5)}, connect.CodeInvalidArgument},
		"none, while it is sold":   {&domainv1.SetTldPricesRequest_New{TldId: de}, connect.CodeFailedPrecondition},
		"of something that is not": {&domainv1.SetTldPricesRequest_New{TldId: "x", Year: euros(5)}, connect.CodeNotFound},
	} {
		if err := h.price(true, c.change); connect.CodeOf(err) != c.code {
			t.Errorf("a price %s: %v", name, err)
		}
	}

	h.exec(`UPDATE domain_endings SET cannot = 'It is closed.' WHERE name = 'eu'`)
	eu := h.endings()["eu"].GetId()
	h.ok(h.price(true, &domainv1.SetTldPricesRequest_New{TldId: eu, Year: euros(9_90)}))
	if err := h.sell(true, eu); connect.CodeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "It is closed.") {
		t.Errorf("one that the registrar does not sell: %v", err)
	}
	h.ok(h.sell(false, com))
	if h.endings()["com"].GetOnSale() || !h.endings()["de"].GetOnSale() {
		t.Error("the wrong one is on sale")
	}
	if _, err := h.s.DisconnectRegistrar(h.ctx, &domainv1.DisconnectRegistrarRequest{Id: openprovider}); err != nil {
		t.Fatal(err)
	}
	if e := h.endings()["com"]; !strings.Contains(e.GetCannot(), "disconnected") || e.GetRegistrarId() != "" {
		t.Errorf("%v", e)
	}
	if err := h.sell(true, com); connect.CodeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "disconnected") {
		t.Errorf("without its registrar: %v", err)
	}
}

// What a registrar charges is asked for each day. The staff hear once of what costs more than
// they take.
func TestLowPrices(t *testing.T) {
	h := newHarness(t)
	openprovider, _ := h.both()
	h.add(openprovider, "com", "de")
	com, de := h.endings()["com"].GetId(), h.endings()["de"].GetId()
	h.ok(h.price(false, &domainv1.SetTldPricesRequest_New{TldId: com, Year: euros(15_00)}, &domainv1.SetTldPricesRequest_New{TldId: de, Year: euros(1_00)}))
	h.ok(h.sell(true, com))
	asked := func() int { return h.openprovider.World.Calls("GET /v1/tlds") }
	before := asked()
	h.pass(19 * time.Hour)
	h.ok(h.s.LookAtOldEndings(t.Context()))
	if asked() != before {
		t.Error("it was asked again on the same day")
	}
	h.openprovider.World.Set(func(w *registrartest.World) {
		w.SetPrices("com", registrartest.Prices{Register: 12_00, Renew: 16_00, Move: 12_00, Restore: 80_00})
	})
	for range 3 {
		h.pass(24 * time.Hour)
		h.ok(h.s.LookAtOldEndings(t.Context()))
	}
	if asked() != before+3 {
		t.Errorf("it was asked %d times in three days", asked()-before)
	}
	// Of .de, which is not on sale, nobody has to hear.
	if len(h.staff) != 1 || !strings.Contains(h.staff[0], "- .com: the registrar takes 16.00 EUR for a year\n") || strings.Contains(h.staff[0], ".de") {
		t.Errorf("the staff heard %q", h.staff)
	}
	if e := h.endings()["com"]; e.GetLeft().GetUnits() != -1_00 || e.GetCosts().GetRenew().GetUnits() != 16_00 {
		t.Errorf("%v", e)
	}
	// Another price that is still too low is told again.
	h.ok(h.price(false, &domainv1.SetTldPricesRequest_New{TldId: com, Year: euros(15_50)}))
	_, err := h.s.LookAtTlds(h.ctx, &domainv1.LookAtTldsRequest{})
	h.ok(err)
	if len(h.staff) != 2 {
		t.Errorf("the staff heard %q", h.staff)
	}
	h.openprovider.World.Set(func(w *registrartest.World) { w.Down(true) })
	if _, err := h.s.LookAtTlds(h.ctx, &domainv1.LookAtTldsRequest{}); connect.CodeOf(err) != connect.CodeUnavailable {
		t.Errorf("no answer: %v", err)
	}
	if e := h.endings()["com"]; e.GetCosts().GetRenew().GetUnits() != 16_00 {
		t.Errorf("what was known is gone: %v", e)
	}
}

func TestOneEnding(t *testing.T) {
	h := newHarness(t)
	openprovider, opensrs := h.both()
	h.add(openprovider, "com", "de", "eu")
	all := h.endings()
	com, de, eu := all["com"].GetId(), all["de"].GetId(), all["eu"].GetId()

	_, err := h.s.SortTlds(h.ctx, &domainv1.SortTldsRequest{Ids: []string{eu, com, de}})
	h.ok(err)
	r, err := h.s.ListTlds(h.ctx, &domainv1.ListTldsRequest{})
	h.ok(err)
	var order []string
	for _, e := range r.GetTlds() {
		order = append(order, e.GetName())
	}
	if !slices.Equal(order, []string{"eu", "com", "de"}) {
		t.Errorf("the order is %v", order)
	}
	for name, ids := range map[string][]string{"some": {com, de}, "twice": {com, com, de}, "none": {}, "another": {com, de, openprovider}} {
		if _, err := h.s.SortTlds(h.ctx, &domainv1.SortTldsRequest{Ids: ids}); err == nil {
			t.Errorf("sorted with %s", name)
		}
	}

	_, err = h.s.SetTldRegistrar(h.ctx, &domainv1.SetTldRegistrarRequest{Id: com, RegistrarId: opensrs})
	h.ok(err)
	if e := h.endings()["com"]; e.GetRegistrarId() != opensrs || e.GetCosts().GetRenew().GetCurrency() != "USD" || e.GetRestoreDays() != 0 {
		t.Errorf("%v", e)
	}
	if _, err := h.s.SetTldRegistrar(h.ctx, &domainv1.SetTldRegistrarRequest{Id: de, RegistrarId: opensrs}); connect.CodeOf(err) != connect.CodeFailedPrecondition || h.endings()["de"].GetRegistrarId() != openprovider {
		t.Errorf(".de at OpenSRS: %v", err)
	}

	// The products of endings are changed here, and not among the others.
	products := sales.New(h.st, sales.Config{Now: func() time.Time { return h.now }}, h.s.log)
	list, err := products.ListProducts(h.ctx, &salesv1.ListProductsRequest{})
	h.ok(err)
	if len(list.GetProducts()) != 3 || list.GetProducts()[0].GetKind() != salesv1.ProductKind_PRODUCT_KIND_DOMAIN {
		t.Errorf("%v", list)
	}
	details := &salesv1.ProductDetails{Name: ".com", Shelf: salesv1.Shelf_SHELF_ON_SALE}
	if _, err := products.UpdateProduct(h.ctx, &salesv1.UpdateProductRequest{Id: com, Details: details}); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("changed as a product: %v", err)
	}
	if _, err := products.CreateProduct(h.ctx, &salesv1.CreateProductRequest{Kind: salesv1.ProductKind_PRODUCT_KIND_DOMAIN, Details: details}); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("made as a product: %v", err)
	}
	if _, err := products.SetPrices(h.ctx, &salesv1.SetPricesRequest{ProductId: com}); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("priced as a product: %v", err)
	}
	if _, err := products.RemoveProduct(h.ctx, &salesv1.RemoveProductRequest{Id: com}); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("removed as a product: %v", err)
	}

	h.ok(h.price(true, &domainv1.SetTldPricesRequest_New{TldId: com, Year: euros(16_90)}))
	customer := h.st.Pool().QueryRow(t.Context(), `INSERT INTO organizations (name, kind, created_at) VALUES ('Mia', 'customer', now()) RETURNING id::text`)
	var id string
	h.ok(customer.Scan(&id))
	h.exec(`INSERT INTO subscriptions (customer_id, product_id, price_id, started_at) SELECT $1, product_id, id, now() FROM product_prices WHERE product_id = $2`, id, com)
	if _, err := h.s.RemoveTld(h.ctx, &domainv1.RemoveTldRequest{Id: com}); connect.CodeOf(err) != connect.CodeFailedPrecondition || h.endings()["com"].GetDomains() != 1 {
		t.Errorf("removed while somebody has one: %v", err)
	}
	_, err = h.s.RemoveTld(h.ctx, &domainv1.RemoveTldRequest{Id: de})
	h.ok(err)
	if len(h.endings()) != 2 || h.number(`SELECT count(*) FROM products`) != 2 {
		t.Error("it is still there")
	}
	if _, err := h.s.RemoveTld(h.ctx, &domainv1.RemoveTldRequest{Id: de}); connect.CodeOf(err) != connect.CodeNotFound {
		t.Errorf("removed twice: %v", err)
	}
}
