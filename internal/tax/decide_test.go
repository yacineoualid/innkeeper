// SPDX-License-Identifier: AGPL-3.0-only

package tax

import (
	"math/rand/v2"
	"testing"
	"time"
)

var today = time.Date(2027, 2, 1, 12, 0, 0, 0, time.UTC)

func at(country string, rest ...string) Place {
	p := Place{Country: country}
	if len(rest) > 0 {
		p.Postcode = rest[0]
	}
	if len(rest) > 1 {
		p.Region = rest[1]
	}
	return p
}

// TestDecide has a case for each rule of ADR-0046.
func TestDecide(t *testing.T) {
	german := Seller{At: at("DE", "10115"), Status: Registered}
	oneStop := Seller{At: at("DE", "10115"), Status: Registered, OneStop: true}
	small := Seller{At: at("DE", "10115"), Status: Small}
	british := Seller{At: at("GB", "SW1A 1AA"), Status: Registered}
	american := Seller{At: at("US", "73301", "Texas"), Status: Registered, Own: []OwnRate{{Country: "US", Region: "Texas", Name: "Sales tax", Rate: 660, Firms: true}}}
	consumer := func(p Place) Buyer { return Buyer{At: p} }
	firm := func(p Place) Buyer { return Buyer{At: p, Firm: true} }
	proven := func(p Place) Buyer { return Buyer{At: p, Firm: true, Proven: true} }
	for name, tc := range map[string]struct {
		seller Seller
		buyer  Buyer
		byHand bool
		want   Decision
	}{
		// At home, everybody pays the tax of home.
		"a consumer at home":         {german, consumer(at("DE", "80331")), false, Decision{Kind: Home, Country: "DE", Name: "VAT", Rate: 1900}},
		"a firm at home":             {german, proven(at("DE", "80331")), false, Decision{Kind: Home, Country: "DE", Name: "VAT", Rate: 1900}},
		"nobody knows where":         {german, consumer(Place{}), false, Decision{Kind: Home, Country: "DE", Name: "VAT", Rate: 1900, Caution: Unknown}},
		"a small seller":             {small, consumer(at("DE")), false, Decision{Kind: Exempt}},
		"in Madeira, from Lisbon":    {Seller{At: at("PT", "1000-001"), Status: Registered}, consumer(at("PT", "9000-001")), false, Decision{Kind: Home, Country: "PT", Name: "VAT", Rate: 2200}},
		"in Lisbon, from Madeira":    {Seller{At: at("PT", "9000-001"), Status: Registered}, consumer(at("PT", "1000-001")), false, Decision{Kind: Home, Country: "PT", Name: "VAT", Rate: 2300}},
		"in Jungholz, from Vienna":   {Seller{At: at("AT", "1010"), Status: Registered}, consumer(at("AT", "6691")), false, Decision{Kind: Home, Country: "AT", Name: "VAT", Rate: 1900}},
		"a rate that changed lately": {Seller{At: at("DE"), Status: Registered, Own: []OwnRate{{Country: "DE", Name: "VAT", Rate: 2100, Firms: true}}}, firm(at("DE")), false, Decision{Kind: Home, Country: "DE", Name: "VAT", Rate: 2100}},

		// Elsewhere in the EU.
		"a consumer in France, under the limit":           {german, consumer(at("FR", "75001")), false, Decision{Kind: Home, Country: "DE", Name: "VAT", Rate: 1900}},
		"a consumer in France, with the One-Stop-Shop":    {oneStop, consumer(at("FR", "75001")), false, Decision{Kind: Abroad, Country: "FR", Name: "VAT", Rate: 2000}},
		"a consumer in Finland, with half a percent":      {oneStop, consumer(at("FI", "00100")), false, Decision{Kind: Abroad, Country: "FI", Name: "VAT", Rate: 2550}},
		"work by hand for a consumer in France":           {oneStop, consumer(at("FR", "75001")), true, Decision{Kind: Home, Country: "DE", Name: "VAT", Rate: 1900}},
		"a firm in France with a good number":             {german, proven(at("FR", "75001")), false, Decision{Kind: Reverse, Country: "FR", Name: "VAT"}},
		"work by hand for that firm":                      {german, proven(at("FR", "75001")), true, Decision{Kind: Reverse, Country: "FR", Name: "VAT"}},
		"a firm in France without one":                    {german, firm(at("FR", "75001")), false, Decision{Kind: Home, Country: "DE", Name: "VAT", Rate: 1900, Caution: NotProven}},
		"a firm in France without one, One-Stop-Shop":     {oneStop, firm(at("FR", "75001")), false, Decision{Kind: Abroad, Country: "FR", Name: "VAT", Rate: 2000, Caution: NotProven}},
		"a small seller, a consumer in France":            {small, consumer(at("FR", "75001")), false, Decision{Kind: Exempt}},
		"a small seller, a firm in France":                {small, proven(at("FR", "75001")), false, Decision{Kind: Reverse, Country: "FR", Name: "VAT"}},
		"a consumer in Monaco is one in France":           {oneStop, consumer(at("MC", "98000")), false, Decision{Kind: Abroad, Country: "FR", Name: "VAT", Rate: 2000}},
		"a consumer in Madeira":                           {oneStop, consumer(at("PT", "9000-001")), false, Decision{Kind: Abroad, Country: "PT", Name: "VAT", Rate: 2200}},
		"registered in France, without the One-Stop-Shop": {Seller{At: at("DE"), Status: Registered, Elsewhere: []string{"FR"}}, consumer(at("FR")), false, Decision{Kind: Abroad, Country: "FR", Name: "VAT", Rate: 2000}},

		// Places that belong to a country of the EU, and not to its area of tax.
		"a consumer in the Canary Islands":             {oneStop, consumer(at("ES", "35001")), false, Decision{Kind: Outside, Caution: OwnRules}},
		"a consumer in the Canary Islands, from Spain": {Seller{At: at("ES", "28001"), Status: Registered}, consumer(at("ES", "38001")), false, Decision{Kind: Outside, Caution: OwnRules}},
		"a consumer on Heligoland, from Germany":       {german, consumer(at("DE", "27498")), false, Decision{Kind: Outside, Caution: OwnRules}},

		"a consumer on Åland":                           {oneStop, consumer(at("AX", "22100")), false, Decision{Kind: Outside, Caution: OwnRules}},
		"a consumer on Åland, from Finland":             {Seller{At: at("FI", "00100"), Status: Registered}, consumer(at("FI", "22100")), false, Decision{Kind: Outside, Caution: OwnRules}},
		"a firm on Åland":                               {oneStop, firm(at("AX", "22100")), false, Decision{Kind: Outside}},
		"a consumer on Réunion":                         {oneStop, consumer(at("RE", "97400")), false, Decision{Kind: Outside, Caution: OwnRules}},
		"a consumer on Réunion, from France":            {Seller{At: at("FR", "75001"), Status: Registered}, consumer(at("FR", "97400")), false, Decision{Kind: Home, Country: "FR", Name: "VAT", Rate: 850, Caution: OwnRules}},
		"a consumer in French Guiana, from France":      {Seller{At: at("FR", "75001"), Status: Registered}, consumer(at("GF", "97300")), false, Decision{Kind: Outside, Caution: OwnRules}},
		"a small seller in France, somebody on Réunion": {Seller{At: at("FR", "75001"), Status: Small}, consumer(at("FR", "97400")), false, Decision{Kind: Outside, Caution: OwnRules}},

		// Outside the EU.
		"a firm in the USA":                 {german, firm(at("US")), false, Decision{Kind: Outside}},
		"a consumer in the USA":             {german, consumer(at("US")), false, Decision{Kind: Outside}},
		"work by hand for a consumer there": {german, consumer(at("US")), true, Decision{Kind: Home, Country: "DE", Name: "VAT", Rate: 1900}},
		"a consumer in the UK":              {oneStop, consumer(at("GB")), false, Decision{Kind: Outside, Caution: NeedsRegistration}},
		"a consumer in the UK, registered":  {Seller{At: at("DE"), Status: Registered, Elsewhere: []string{"GB"}}, consumer(at("IM")), false, Decision{Kind: Abroad, Country: "GB", Name: "VAT", Rate: 2000}},
		"a firm in the UK, registered":      {Seller{At: at("DE"), Status: Registered, Elsewhere: []string{"GB"}}, firm(at("GB")), false, Decision{Kind: Outside}},
		"a consumer in Liechtenstein":       {Seller{At: at("DE"), Status: Registered, Elsewhere: []string{"CH"}}, consumer(at("LI")), false, Decision{Kind: Abroad, Country: "CH", Name: "VAT", Rate: 810}},
		"a rate of one's own for Australia": {Seller{At: at("DE"), Status: Registered, Own: []OwnRate{{Country: "AU", Name: "GST", Rate: 1000}}}, consumer(at("AU")), false, Decision{Kind: Own, Country: "AU", Name: "GST", Rate: 1000}},
		"which firms there do not pay":      {Seller{At: at("DE"), Status: Registered, Own: []OwnRate{{Country: "AU", Name: "GST", Rate: 1000}}}, firm(at("AU")), false, Decision{Kind: Outside}},

		// From the UK, Switzerland and the USA.
		"British, at home":                             {british, consumer(at("GB")), false, Decision{Kind: Home, Country: "GB", Name: "VAT", Rate: 2000}},
		"British, a consumer in France":                {british, consumer(at("FR")), false, Decision{Kind: Outside, Caution: NeedsOneStop}},
		"British, a consumer in France, One-Stop-Shop": {Seller{At: at("GB"), Status: Registered, OneStop: true}, consumer(at("FR")), false, Decision{Kind: Abroad, Country: "FR", Name: "VAT", Rate: 2000}},
		"British, a firm in France":                    {british, firm(at("FR")), false, Decision{Kind: Outside}},
		"British, work by hand for a consumer abroad":  {british, consumer(at("FR")), true, Decision{Kind: Home, Country: "GB", Name: "VAT", Rate: 2000}},
		"Swiss, a consumer in Germany":                 {Seller{At: at("CH"), Status: Registered}, consumer(at("DE")), true, Decision{Kind: Outside}},
		"American, a consumer in Texas":                {american, consumer(at("US", "75001", "texas ")), false, Decision{Kind: Home, Country: "US", Name: "Sales tax", Rate: 660}},
		"American, a consumer in Ohio":                 {american, consumer(at("US", "43004", "Ohio")), false, Decision{Kind: None}},
		"American, a consumer in France":               {american, consumer(at("FR")), false, Decision{Kind: Outside, Caution: NeedsOneStop}},
		"American, somebody of whom nothing is known":  {american, consumer(Place{}), false, Decision{Kind: Home, Country: "US", Name: "Sales tax", Rate: 660, Caution: Unknown}},
		"where there is no such tax":                   {Seller{At: at("US"), Status: Untaxed}, consumer(at("US")), false, Decision{Kind: None}},
		"somebody knows the taxes of the USA":          {Seller{At: at("DE", "10115"), Status: Registered, USA: true}, consumer(at("US", "73301", "TX")), false, Decision{Kind: Asked, Country: "US", Name: "Sales tax"}},
		"and a small seller has to ask, too":           {Seller{At: at("DE", "10115"), Status: Small, USA: true}, firm(at("US")), true, Decision{Kind: Asked, Country: "US", Name: "Sales tax"}},
		"work by hand from Germany is German":          {Seller{At: at("DE", "10115"), Status: Registered, USA: true}, consumer(at("US")), true, Decision{Kind: Home, Country: "DE", Name: "VAT", Rate: 1900}},
		"before one's own rates":                       {Seller{At: american.At, Status: Registered, Own: american.Own, USA: true}, consumer(at("US", "73301", "Texas")), true, Decision{Kind: Asked, Country: "US", Name: "Sales tax"}},
		"and not for others":                           {Seller{At: american.At, Status: Registered, Own: american.Own, USA: true}, consumer(at("FR")), false, Decision{Kind: Outside, Caution: NeedsOneStop}},
		"Canadian, registered, no rate entered":        {Seller{At: at("CA"), Status: Registered}, consumer(at("CA")), false, Decision{Kind: None, Caution: Unknown}},
	} {
		got := Decide(tc.seller, tc.buyer, tc.byHand, today)
		got.home = 0
		if got != tc.want {
			t.Errorf("%s:\n got %+v\nwant %+v", name, got, tc.want)
		}
	}
}

func TestRatesHaveDays(t *testing.T) {
	for _, tc := range []struct {
		place string
		day   string
		want  Rate
	}{
		{"EE", "2025-06-30", 2200},
		{"EE", "2025-07-01", 2400},
		{"RO", "2025-07-31", 1900},
		{"RO", "2026-01-01", 2100},
		{"DE", "2020-01-01", 1900}, // the first holds for what was before
	} {
		on, err := time.Parse(time.DateOnly, tc.day)
		if err != nil {
			t.Fatal(err)
		}
		if got, ok := rateOf(tc.place, on); !ok || got != tc.want {
			t.Errorf("%s on %s: %s, %v, want %s", tc.place, tc.day, got, ok, tc.want)
		}
	}
	if len(Known()) != len(ratesOfTheEU)+3 {
		t.Errorf("%d rates to look through", len(Known()))
	}
}

func TestPrice(t *testing.T) {
	german := Seller{At: at("DE"), Status: Registered, OneStop: true}
	for name, tc := range map[string]struct {
		buyer           Buyer
		in              bool
		net, tax, gross int64
	}{
		"at home, with tax in it":           {Buyer{At: at("DE")}, true, 420, 80, 500},
		"in Hungary, it costs the same":     {Buyer{At: at("HU")}, true, 394, 106, 500},
		"a firm in France pays without tax": {Buyer{At: at("FR"), Firm: true, Proven: true}, true, 420, 0, 420},
		"so does somebody in the USA":       {Buyer{At: at("US")}, true, 420, 0, 420},
		"at home, without tax":              {Buyer{At: at("DE")}, false, 500, 95, 595},
		"in Hungary, without tax":           {Buyer{At: at("HU")}, false, 500, 135, 635},
		"a firm in France, without tax":     {Buyer{At: at("FR"), Firm: true, Proven: true}, false, 500, 0, 500},
	} {
		got, err := Decide(german, tc.buyer, false, today).Price(euros(t, 500), tc.in)
		if err != nil || got.Net.Units() != tc.net || got.Tax.Units() != tc.tax || got.Gross.Units() != tc.gross {
			t.Errorf("%s: %+v, %v", name, got, err)
		}
	}
	// A small seller's price is what it is, for all.
	small := Seller{At: at("DE"), Status: Small}
	if got, err := Decide(small, Buyer{At: at("US")}, false, today).Price(euros(t, 500), true); err != nil || got.Net.Units() != 500 || got.Tax.Units() != 0 {
		t.Errorf("a small seller's: %+v, %v", got, err)
	}
}

// TestPriceAddsUp: whatever is sold to whomever, net and tax are the whole, and a price with
// tax in it is what a buyer with tax pays.
func TestPriceAddsUp(t *testing.T) {
	rnd := rand.New(rand.NewPCG(3, 4)) //nolint:gosec // the same each time
	var countries []string
	for _, c := range Known() {
		countries = append(countries, c.Country)
	}
	countries = append(countries, "US", "MC", "GP", "")
	pick := func() Place { return Place{Country: countries[rnd.IntN(len(countries))]} }
	statuses := []Status{Registered, Registered, Small, Untaxed}
	for range 20_000 {
		s := Seller{At: pick(), Status: statuses[rnd.IntN(len(statuses))], OneStop: rnd.IntN(2) == 0}
		b := Buyer{At: pick(), Firm: rnd.IntN(2) == 0, Proven: rnd.IntN(2) == 0}
		in, price := rnd.IntN(2) == 0, euros(t, rnd.Int64N(1_000_000))
		d := Decide(s, b, rnd.IntN(4) == 0, today)
		got, err := d.Price(price, in)
		if err != nil || got.Net.Units()+got.Tax.Units() != got.Gross.Units() || got.Tax.Units() < 0 {
			t.Fatalf("%+v to %+v for %s: %+v, %v", s, b, price, got, err)
		}
		if (d.Rate == 0) != got.Tax.IsZero() && price.Units() > 10 {
			t.Fatalf("%+v: a rate of %s, and %s of tax", d, d.Rate, got.Tax)
		}
		if in && d.Rate > 0 && got.Gross != price || !in && got.Net != price {
			t.Fatalf("%+v: %s became %+v", d, price, got)
		}
	}
}
