// SPDX-License-Identifier: AGPL-3.0-only

package tax

import (
	"errors"
	"math"
	"math/rand/v2"
	"testing"

	"github.com/yacineoualid/innkeeper/internal/money"
)

func euros(t *testing.T, units int64) money.Amount {
	t.Helper()
	a, err := money.New(units, "EUR")
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func TestRateString(t *testing.T) {
	for r, want := range map[Rate]string{0: "0%", 5: "0.05%", 810: "8.1%", 1900: "19%", 2000: "20%", 2550: "25.5%", 825: "8.25%", 10000: "100%"} {
		if got := r.String(); got != want {
			t.Errorf("%d is %s, want %s", r, got, want)
		}
	}
}

func TestOnAndIn(t *testing.T) {
	for _, tc := range []struct {
		rate    Rate
		of      int64
		on, ins int64
	}{
		{1900, 500, 95, 80},       // 0.95 on 5.00; 0.798 in it
		{2000, 1200, 240, 200},    // even both ways
		{2550, 1000, 255, 203},    // 2.0318…
		{810, 1000, 81, 75},       // 0.7493…
		{2000, 3, 1, 1},           // 0.6 on 3 cents; 0.5 in them goes up
		{2000, -3, -1, -1},        // and a credit takes back as much
		{0, 1234, 0, 0},           //
		{10000, 100, 100, 50},     //
		{2100, 0, 0, 0},           //
		{1, 5000, 1, 0},           // half a cent goes up; 0.4999… does not
		{2500, 100, 25, 20},       //
		{600, 1, 0, 0},            //
		{1900, -500, -95, -80},    //
		{2700, 999, 270, 212},     // 269.73, 212.38…
		{2300, 12345, 2839, 2308}, // 2839.35, 2308.4…
	} {
		on, err := tc.rate.On(euros(t, tc.of))
		in, err2 := tc.rate.In(euros(t, tc.of))
		if err := errors.Join(err, err2); err != nil || on.Units() != tc.on || in.Units() != tc.ins || on.Currency() != "EUR" {
			t.Errorf("%s of %d: %d on it and %d in it, %v, want %d and %d", tc.rate, tc.of, on.Units(), in.Units(), err, tc.on, tc.ins)
		}
	}
	for _, r := range []Rate{-1, 10001} {
		if _, err := r.On(euros(t, 1)); !errors.Is(err, ErrRate) {
			t.Errorf("%d on: %v", r, err)
		}
		if _, err := r.In(euros(t, 1)); !errors.Is(err, ErrRate) {
			t.Errorf("%d in: %v", r, err)
		}
	}
}

// TestTaxIsNearest: whatever the amount and the rate, the tax is the whole number of units
// that is nearest to what would be exact, and a credit takes back what the bill had.
func TestTaxIsNearest(t *testing.T) {
	rnd := rand.New(rand.NewPCG(1, 2)) //nolint:gosec // the same each time
	for range 50_000 {
		r := Rate(rnd.IntN(10001))
		units := rnd.Int64N(1 << uint(1+rnd.IntN(45)))
		for _, tc := range []struct {
			tax   func(money.Amount) (money.Amount, error)
			whole int64
		}{{r.On, 10000}, {r.In, 10000 + int64(r)}} {
			got, err := tc.tax(euros(t, units))
			back, err2 := tc.tax(euros(t, -units))
			if err != nil || err2 != nil || back.Units() != -got.Units() {
				t.Fatalf("%s of %d: %s and back %s, %v, %v", r, units, got, back, err, err2)
			}
			// 2 * |tax*whole - units*r| <= whole
			if off := 2 * (got.Units()*tc.whole - units*int64(r)); off > tc.whole || off <= -tc.whole {
				t.Fatalf("%s of %d is %d of %d: off by %d", r, units, got.Units(), tc.whole, off)
			}
		}
	}
	if got, err := Most.On(euros(t, math.MaxInt64)); err != nil || got.Units() != math.MaxInt64 {
		t.Errorf("the most of the most: %s, %v", got, err)
	}
}
