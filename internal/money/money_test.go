// SPDX-License-Identifier: AGPL-3.0-only

package money

import (
	"cmp"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"math"
	"math/big"
	"math/rand/v2"
	"os"
	"slices"
	"strings"
	"testing"
)

func must(t *testing.T, units int64, currency string) Amount {
	t.Helper()
	a, err := New(units, currency)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func TestCurrencies(t *testing.T) {
	if !slices.IsSortedFunc(currencies, func(a, b Currency) int { return cmp.Compare(a.Code, b.Code) }) {
		t.Error("the currencies are not in order, so none is found")
	}
	for code, decimals := range map[string]int{"EUR": 2, "USD": 2, "GBP": 2, "CHF": 2, "JPY": 0, "KRW": 0, "ISK": 0, "TND": 3, "KWD": 3, "HUF": 2, "XCG": 2} {
		if c, ok := CurrencyOf(code); !ok || c.Decimals != decimals || c.Name == "" {
			t.Errorf("%s = %+v, %v", code, c, ok)
		}
	}
	// Without a code, gone since 2026, a metal, a fund, and one for tests.
	for _, code := range []string{"", "eur", "BGN", "XAU", "CHW", "XTS", "EURO"} {
		if _, err := New(1, code); !errors.Is(err, ErrCurrency) {
			t.Errorf("%q: %v", code, err)
		}
	}
}

func TestString(t *testing.T) {
	for want, a := range map[string]Amount{
		"11.90 EUR": must(t, 1190, "EUR"), "0.05 EUR": must(t, 5, "EUR"), "-0.05 EUR": must(t, -5, "EUR"), "0.00 USD": must(t, 0, "USD"),
		"1190 JPY": must(t, 1190, "JPY"), "-3 JPY": must(t, -3, "JPY"), "1.190 TND": must(t, 1190, "TND"),
		"-92233720368547758.08 EUR": must(t, math.MinInt64, "EUR"), "0": {},
	} {
		if got := a.String(); got != want {
			t.Errorf("%d %s = %q, want %q", a.Units(), a.Currency(), got, want)
		}
	}
}

func TestSums(t *testing.T) {
	five, seven := must(t, 500, "EUR"), must(t, 700, "EUR")
	if got, err := Sum("EUR", five, seven, five); err != nil || got.Units() != 1700 || got.Currency() != "EUR" {
		t.Errorf("Sum = %v, %v", got, err)
	}
	if got, err := Sum("EUR"); err != nil || !got.IsZero() || got.Currency() != "EUR" {
		t.Errorf("the sum of nothing = %v, %v", got, err)
	}
	for name, err := range map[string]error{
		"euros and dollars": second(five.Add(must(t, 1, "USD"))),
		"nothing and euros": second(Amount{}.Add(five)),
		"a wrong sum":       second(Sum("USD", five)),
	} {
		if !errors.Is(err, ErrMixed) {
			t.Errorf("%s: %v", name, err)
		}
	}
	most, least := must(t, math.MaxInt64, "EUR"), must(t, math.MinInt64, "EUR")
	for name, err := range map[string]error{
		"one more than the most": second(most.Add(must(t, 1, "EUR"))), "one less than the least": second(least.Add(must(t, -1, "EUR"))),
		"twice the most": second(most.Times(2)), "the least the other way": second(least.Neg()), "the least, less once": second(least.Times(-1)),
	} {
		if !errors.Is(err, ErrTooLarge) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if got, err := must(t, -250, "EUR").Times(3); err != nil || got.Units() != -750 {
		t.Errorf("three times = %v, %v", got, err)
	}
	if got, err := five.Neg(); err != nil || got.Units() != -500 {
		t.Errorf("Neg = %v, %v", got, err)
	}
}

func second(_ Amount, err error) error { return err }

func TestShare(t *testing.T) {
	for name, tc := range map[string]struct {
		units   int64
		weights []int64
		want    []int64
	}{
		"ten euros in three":           {1000, []int64{1, 1, 1}, []int64{334, 333, 333}},
		"a credit as the bill":         {-1000, []int64{1, 1, 1}, []int64{-334, -333, -333}},
		"twelve days of thirty-one":    {500, []int64{12, 19}, []int64{194, 306}},
		"the larger share if they tie": {2, []int64{1, 3}, []int64{0, 2}},
		"in the other order":           {2, []int64{3, 1}, []int64{2, 0}},
		"nothing for a weight of zero": {1000, []int64{0, 5, 0}, []int64{0, 1000, 0}},
		"less than there are parts":    {2, []int64{1, 1, 1}, []int64{1, 1, 0}},
		"the most there is":            {math.MaxInt64, []int64{math.MaxInt64, math.MaxInt64}, []int64{1 << 62, 1<<62 - 1}},
		"the least there is":           {math.MinInt64, []int64{1}, []int64{math.MinInt64}},
	} {
		got, err := must(t, tc.units, "EUR").Share(tc.weights...)
		if units := unitsOf(got); err != nil || !slices.Equal(units, tc.want) {
			t.Errorf("%s: %v, %v, want %v", name, units, err, tc.want)
		}
	}
	for name, weights := range map[string][]int64{"nobody": nil, "nothing for all": {0, 0}, "less than nothing": {2, -1}} {
		if _, err := must(t, 1, "EUR").Share(weights...); !errors.Is(err, ErrShares) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := must(t, 1, "EUR").Split(0); !errors.Is(err, ErrShares) {
		t.Errorf("in no parts: %v", err)
	}
}

func unitsOf(as []Amount) []int64 {
	out := make([]int64, len(as))
	for i, a := range as {
		out[i] = a.Units()
	}
	return out
}

// Whatever is shared, in whatever way: nothing is lost, everybody gets what is right but
// for less than one unit, and who gets what does not depend on the order.
func TestShareLosesNothing(t *testing.T) {
	seed := rand.Uint64()
	r := rand.New(rand.NewPCG(seed, 1)) //nolint:gosec // for a test
	some := func() int64 {
		n := r.Int64() >> r.IntN(63)
		if r.IntN(4) == 0 {
			return n % 10
		}
		return n
	}
	for range 50_000 {
		a := Amount{some(), currencies[r.IntN(len(currencies))].Code}
		if r.IntN(3) == 0 {
			a.units = -a.units
		}
		weights := make([]int64, 1+r.IntN(12))
		total := new(big.Int)
		for i := range weights {
			weights[i] = some()
			total.Add(total, big.NewInt(weights[i]))
		}
		if total.Sign() == 0 {
			continue
		}
		parts, err := a.Share(weights...)
		if err != nil {
			t.Fatalf("seed %d: %v by %v: %v", seed, a, weights, err)
		}
		if sum, err := Sum(a.Currency(), parts...); err != nil || sum != a {
			t.Fatalf("seed %d: %v by %v makes %v, which is %v, %v", seed, a, weights, parts, sum, err)
		}
		for i, p := range parts {
			// |part * total - whole * weight| < total
			off := new(big.Int).Mul(big.NewInt(p.Units()), total)
			off.Sub(off, new(big.Int).Mul(big.NewInt(a.Units()), big.NewInt(weights[i])))
			if off.CmpAbs(total) >= 0 {
				t.Fatalf("seed %d: %v by %v: part %d is %v", seed, a, weights, i, p)
			}
		}
		type got struct{ weight, units int64 }
		who := func(ws []int64, ps []Amount) []got {
			out := make([]got, len(ws))
			for i := range ws {
				out[i] = got{ws[i], ps[i].Units()}
			}
			slices.SortFunc(out, func(a, b got) int { return cmp.Or(cmp.Compare(a.weight, b.weight), cmp.Compare(a.units, b.units)) })
			return out
		}
		mixed := slices.Clone(weights)
		r.Shuffle(len(mixed), func(i, j int) { mixed[i], mixed[j] = mixed[j], mixed[i] })
		if again, err := a.Share(mixed...); err != nil || !slices.Equal(who(weights, parts), who(mixed, again)) {
			t.Fatalf("seed %d: %v by %v is not as by %v: %v, %v", seed, a, weights, mixed, parts, again)
		}
	}
}

// In the packages for money, nothing has a fraction.
func TestNoFractions(t *testing.T) {
	for _, dir := range []string{".", "../sales"} {
		files, err := fs.Glob(os.DirFS(dir), "*.go")
		if err != nil || len(files) == 0 {
			t.Fatalf("%s: %v, %v", dir, files, err)
		}
		for _, name := range files {
			fset := token.NewFileSet()
			f, err := parser.ParseFile(fset, dir+"/"+name, nil, 0)
			if err != nil {
				t.Fatal(err)
			}
			ast.Inspect(f, func(n ast.Node) bool {
				bad := false
				switch n := n.(type) {
				case *ast.Ident:
					bad = strings.HasPrefix(n.Name, "float") || strings.Contains(n.Name, "Float") && !strings.HasSuffix(name, "_test.go")
				case *ast.BasicLit:
					bad = n.Kind == token.FLOAT || n.Kind == token.IMAG
				}
				if bad {
					t.Errorf("%s: a number with a fraction", fset.Position(n.Pos()))
				}
				return true
			})
		}
	}
}

func TestParse(t *testing.T) {
	for _, c := range []struct {
		text, currency string
		units          int64
	}{
		{"9.77", "USD", 977},
		{"9.7", "USD", 970},
		{"9", "EUR", 900},
		{"0", "EUR", 0},
		{"9.770", "USD", 977},
		// A cost is never too low.
		{"9.7701", "USD", 978},
		{"9.771", "USD", 978},
		{"0.0001", "EUR", 1},
		{"-9.771", "EUR", -978},
		{"1200", "JPY", 1200},
		{"1200.1", "JPY", 1201},
		{"1.2345", "TND", 1235},
		{"92233720368547758.07", "EUR", math.MaxInt64},
	} {
		if a, err := Parse(c.text, c.currency); err != nil || a.Units() != c.units || a.Currency() != c.currency {
			t.Errorf("%s %s: %v, %v", c.text, c.currency, a, err)
		}
	}
	for _, text := range []string{"", ".", "-", "1.", ".5", "1,5", "1.2.3", "1e3", "1E999999999", " 1", "+1", "--1", "0x10", "NaN", "١", strings.Repeat("1", 41)} {
		if a, err := Parse(text, "EUR"); err == nil {
			t.Errorf("%q is %v", text, a)
		}
	}
	for _, text := range []string{"92233720368547758.08", "92233720368547758.071"} {
		if _, err := Parse(text, "EUR"); !errors.Is(err, ErrTooLarge) {
			t.Errorf("%s: %v", text, err)
		}
	}
	if _, err := Parse("1", "euro"); !errors.Is(err, ErrCurrency) {
		t.Errorf("a currency that is none: %v", err)
	}
}
