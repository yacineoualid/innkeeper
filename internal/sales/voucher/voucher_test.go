// SPDX-License-Identifier: AGPL-3.0-only

package voucher

import (
	"math/rand/v2"
	"testing"
	"time"

	"github.com/yacineoualid/innkeeper/internal/money"
)

func amount(t *testing.T, units int64, currency string) money.Amount {
	t.Helper()
	a, err := money.New(units, currency)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func TestCode(t *testing.T) {
	for in, want := range map[string]string{
		"welcome": "WELCOME", " Summer 2027 ": "SUMMER2027", "a-1": "A-1", "": "", "ab": "", "-abc": "", "abc-": "", "ÄPFEL": "", "x'; --": "", "ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789": "",
	} {
		if got := Code(in); got != want {
			t.Errorf("Code(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestPercentText(t *testing.T) {
	for in, want := range map[int]string{1: "0,01", 50: "0,5", 100: "1", 1250: "12,5", 3333: "33,33", 10000: "100"} {
		if got := PercentText(in, ","); got != want {
			t.Errorf("PercentText(%d) = %q, want %q", in, got, want)
		}
	}
}

func TestOff(t *testing.T) {
	half, all := Less{Kind: Percent, Percent: 50_00, Periods: -1}, Less{Kind: Percent, Percent: Whole, Periods: 1}
	five := Less{Kind: Amount, Amount: amount(t, 500, "EUR"), Periods: 2}
	for name, tc := range map[string]struct {
		less        Less
		price, want int64
	}{
		"half":               {half, 650, 325},
		"half of an odd one": {half, 651, 326},
		"a third of a cent":  {Less{Kind: Percent, Percent: 33_33, Periods: 1}, 100, 67},
		"all":                {all, 650, 0},
		"five":               {five, 650, 150},
		"more than there is": {five, 300, 0},
		"it is over":         {Less{Kind: Percent, Percent: 50_00}, 650, 650},
		"the fee, not this":  {Less{Kind: NoFee, Periods: 1}, 650, 650},
		"nothing costs less": {half, 0, 0},
		"no percent":         {Less{Kind: Percent, Periods: 1}, 650, 650},
	} {
		if got, err := tc.less.Off(amount(t, tc.price, "EUR")); err != nil || got != amount(t, tc.want, "EUR") {
			t.Errorf("%s: %v, %v, want %d", name, got, err, tc.want)
		}
	}
	if _, err := five.Off(amount(t, 650, "USD")); err == nil {
		t.Error("euros were taken off dollars")
	}
	if five.Next().Periods != 1 || five.Next().Next().Next().Periods != 0 || half.Next().Periods != -1 {
		t.Error("the periods are counted wrong")
	}
	for range 20_000 {
		price, l := amount(t, rand.Int64N(1_000_000), "EUR"), Less{Kind: Percent, Percent: rand.IntN(Whole + 1), Periods: 1}
		got, err := l.Off(price)
		if err != nil || got.Units() < 0 || got.Units() > price.Units() {
			t.Fatalf("%+v off %v is %v, %v", l, price, got, err)
		}
	}
}

func TestHolds(t *testing.T) {
	day := func(d int) time.Time { return time.Date(2027, 3, d, 0, 0, 0, 0, time.UTC) }
	at := func(d int) *time.Time { t := day(d); return &t }
	use := Use{Product: "p1", Period: "month", Currency: "EUR", Today: day(10)}
	for name, tc := range map[string]struct {
		terms Terms
		use   func(*Use)
		want  Why
	}{
		"anything":            {Terms{Kind: Percent}, nil, Fine},
		"stopped":             {Terms{Stopped: true}, nil, Over},
		"until yesterday":     {Terms{To: at(9)}, nil, Over},
		"until today":         {Terms{To: at(10)}, nil, Fine},
		"from today":          {Terms{From: at(10)}, nil, Fine},
		"from tomorrow":       {Terms{From: at(11)}, nil, NotYet},
		"one is left":         {Terms{Uses: 4, Most: 5}, nil, Fine},
		"none is left":        {Terms{Uses: 5, Most: 5}, nil, UsedUp},
		"without a limit":     {Terms{Uses: 5}, nil, Fine},
		"for this product":    {Terms{Products: []string{"p2", "p1"}}, nil, Fine},
		"for another product": {Terms{Products: []string{"p2"}}, nil, OtherProduct},
		"for years":           {Terms{Periods: []string{"year"}}, nil, OtherPeriod},
		"in dollars":          {Terms{Kind: Amount, Currency: "USD"}, nil, OtherCurrency},
		"for new ones":        {Terms{NewOnly: true}, nil, Fine},
		"not for known ones":  {Terms{NewOnly: true}, func(u *Use) { u.Known = true }, ForNew},
		"no fee":              {Terms{Kind: NoFee}, nil, NoFeeThere},
		"a fee":               {Terms{Kind: NoFee}, func(u *Use) { u.Fee = true }, Fine},
	} {
		u := use
		if tc.use != nil {
			tc.use(&u)
		}
		if got := tc.terms.Holds(u); got != tc.want {
			t.Errorf("%s: %v, want %v", name, got, tc.want)
		}
	}
}
