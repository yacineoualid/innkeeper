// SPDX-License-Identifier: AGPL-3.0-only

package billing

import (
	"math/rand/v2"
	"testing"
	"time"

	"github.com/yacineoualid/innkeeper/internal/money"
	"github.com/yacineoualid/innkeeper/internal/tax"
)

var someDay = time.Date(2027, 2, 1, 12, 0, 0, 0, time.UTC)

func euros(t *testing.T, units int64) money.Amount {
	t.Helper()
	a, err := money.New(units, "EUR")
	if err != nil {
		t.Fatal(err)
	}
	return a
}

// decider is how a seller in Germany with the One-Stop-Shop taxes a buyer.
func decider(b tax.Buyer) func(bool) tax.Decision {
	s := tax.Seller{At: tax.Place{Country: "DE"}, Status: tax.Registered, OneStop: true}
	return func(byHand bool) tax.Decision { return tax.Decide(s, b, byHand, someDay) }
}

func in(country string) tax.Buyer { return tax.Buyer{At: tax.Place{Country: country}} }

func TestSum(t *testing.T) {
	for name, tc := range map[string]struct {
		buyer           tax.Buyer
		lines           []Line
		nets            []int64
		taxes           int
		net, tax, gross int64
	}{
		"one line, with tax in it": {in("DE"), []Line{{Quantity: 1, Price: euros(t, 500), TaxIncluded: true}}, []int64{420}, 1, 420, 80, 500},
		// Each alone would be 420, and all three 1260 with 239 of tax: 1499.
		"three lines are one tax":      {in("DE"), []Line{{Quantity: 1, Price: euros(t, 500), TaxIncluded: true}, {Quantity: 1, Price: euros(t, 500), TaxIncluded: true}, {Quantity: 1, Price: euros(t, 500), TaxIncluded: true}}, []int64{421, 420, 420}, 1, 1261, 239, 1500},
		"three of one":                 {in("DE"), []Line{{Quantity: 3, Price: euros(t, 500), TaxIncluded: true}}, []int64{1261}, 1, 1261, 239, 1500},
		"with tax, and without":        {in("DE"), []Line{{Quantity: 1, Price: euros(t, 500), TaxIncluded: true}, {Quantity: 1, Price: euros(t, 9000)}}, []int64{420, 9000}, 1, 9420, 1790, 11210},
		"work by hand is another tax":  {in("FR"), []Line{{Quantity: 1, Price: euros(t, 500), TaxIncluded: true}, {Quantity: 1, Price: euros(t, 9000), ByHand: true}}, []int64{417, 9000}, 2, 9417, 1793, 11210},
		"a firm abroad pays no tax":    {tax.Buyer{At: tax.Place{Country: "FR"}, Firm: true, Proven: true}, []Line{{Quantity: 2, Price: euros(t, 500), TaxIncluded: true}, {Quantity: 1, Price: euros(t, 9000)}}, []int64{840, 9000}, 1, 9840, 0, 9840},
		"something free beside it":     {in("DE"), []Line{{Quantity: 1, Price: euros(t, 0), TaxIncluded: true}, {Quantity: 1, Price: euros(t, 500), TaxIncluded: true}}, []int64{0, 420}, 1, 420, 80, 500},
		"all of it free":               {in("DE"), []Line{{Quantity: 1, Price: euros(t, 0), TaxIncluded: true}}, []int64{0}, 1, 0, 0, 0},
		"half a percent, from Finland": {in("FI"), []Line{{Quantity: 1, Price: euros(t, 1000)}}, []int64{1000}, 1, 1000, 255, 1255},
	} {
		got, err := Sum("EUR", tc.lines, decider(tc.buyer))
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if got.Net.Units() != tc.net || got.Tax.Units() != tc.tax || got.Gross.Units() != tc.gross || len(got.Taxes) != tc.taxes {
			t.Errorf("%s: %s and %s are %s, with %d taxes; want %d, %d and %d with %d", name, got.Net, got.Tax, got.Gross, len(got.Taxes), tc.net, tc.tax, tc.gross, tc.taxes)
		}
		for i, l := range got.Lines {
			if l.Net.Units() != tc.nets[i] {
				t.Errorf("%s: line %d is %s, want %d", name, i+1, l.Net, tc.nets[i])
			}
		}
	}
	if _, err := Sum("EUR", nil, decider(in("DE"))); err == nil {
		t.Error("a bill with nothing on it")
	}
	yen, err := money.New(5, "JPY")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Sum("EUR", []Line{{Quantity: 1, Price: yen}}, decider(in("DE"))); err == nil {
		t.Error("yen on a bill in euros")
	}
}

// TestSumAddsUp makes bills up by the thousand, and looks at what e-invoices ask for: the
// lines are the net, the net of each tax is that of its lines, and its tax is the rate of it,
// but for what rounding a price with tax in it can move: less than one cent, and one more
// where prices of both kinds are together.
func TestSumAddsUp(t *testing.T) {
	rnd := rand.New(rand.NewPCG(5, 6)) //nolint:gosec // the same each time
	countries := []string{"DE", "FR", "HU", "FI", "LU", "US", ""}
	for range 20_000 {
		b := in(countries[rnd.IntN(len(countries))])
		b.Firm, b.Proven = rnd.IntN(3) == 0, rnd.IntN(2) == 0
		lines, whole, all := make([]Line, 1+rnd.IntN(6)), int64(0), true
		for i := range lines {
			lines[i] = Line{Quantity: 1 + rnd.IntN(5), Price: euros(t, rnd.Int64N(20_000)), TaxIncluded: rnd.IntN(2) == 0, ByHand: rnd.IntN(4) == 0}
			whole += int64(lines[i].Quantity) * lines[i].Price.Units()
			all = all && lines[i].TaxIncluded
		}
		got, err := Sum("EUR", lines, decider(b))
		if err != nil {
			t.Fatal(err)
		}
		nets := make([]int64, len(got.Taxes))
		var net int64
		for _, l := range got.Lines {
			nets[l.Tax-1] += l.Net.Units()
			net += l.Net.Units()
			if l.Net.Units() < 0 {
				t.Fatalf("a line below zero: %+v", got)
			}
		}
		var sum int64
		for i, x := range got.Taxes {
			if x.Net.Units() != nets[i] {
				t.Fatalf("the lines of a tax are %d, and not its %s: %+v", nets[i], x.Net, got)
			}
			exact, err := x.Rate.On(x.Net)
			if err != nil {
				t.Fatal(err)
			}
			if off := exact.Units() - x.Tax.Units(); off < -1 || off > 1 {
				t.Fatalf("%s of %s is %s, off by %d: %+v", x.Rate, x.Net, x.Tax, off, lines)
			}
			sum += x.Tax.Units()
		}
		if net != got.Net.Units() || sum != got.Tax.Units() || net+sum != got.Gross.Units() {
			t.Fatalf("it does not add up: %+v", got)
		}
		// Whoever reads prices with tax pays exactly these.
		if taxed := got.Tax.Units() > 0; all && taxed && len(got.Taxes) == 1 && got.Gross.Units() != whole {
			t.Fatalf("the prices are %d, and the bill is %s: %+v", whole, got.Gross, got)
		}
	}
}
