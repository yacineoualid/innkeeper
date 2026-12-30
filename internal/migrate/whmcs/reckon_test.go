// SPDX-License-Identifier: AGPL-3.0-only

package whmcs

import (
	"testing"
	"time"
)

// TestWay: how taxes are rounded is in no setting, only in the bills. Those of the last year count first, and older ones where these say nothing.
func TestWay(t *testing.T) {
	day := time.Date(2026, 12, 29, 0, 0, 0, 0, time.UTC)
	cents := func(n int64) Amount { return Amount(n * 100) }
	// bill has two lines, whose taxes are one cent more or less together, and one that is the same either way.
	bill := func(id int64, months int, tax int64, lines ...int64) *Invoice {
		i := &Invoice{ID: id, Date: day.AddDate(0, -months, 0), Status: "Paid", Rate: 19_000, Tax: cents(tax)}
		for _, n := range lines {
			i.Lines, i.Subtotal = append(i.Lines, Line{Kind: "Hosting", Amount: cents(n), Taxed: true}), i.Subtotal.plus(cents(n))
		}
		return i
	}
	same := func(id int64) *Invoice { return bill(id, 2, 1900, 10000) }
	odd := []int64{27980, -2798} // 47.85 of the sum, and 53.16 less 5.32 of the lines
	for name, c := range map[string]struct {
		bills   []*Invoice
		perLine bool
	}{
		"nothing":                         {nil, true},
		"nothing that says it":            {[]*Invoice{same(1)}, true},
		"for the bill":                    {[]*Invoice{bill(1, 2, 4785, odd...)}, false},
		"for each line":                   {[]*Invoice{bill(1, 2, 4784, odd...)}, true},
		"only an older one says it":       {[]*Invoice{bill(1, 20, 4785, odd...), same(2)}, false},
		"it was another way before":       {[]*Invoice{bill(1, 20, 4785, odd...), bill(2, 21, 4785, odd...), bill(3, 2, 4784, odd...)}, true},
		"it was another way before, too":  {[]*Invoice{bill(1, 20, 4784, odd...), bill(2, 21, 4784, odd...), bill(3, 2, 4785, odd...)}, false},
		"a draft and an untaxed one, too": {[]*Invoice{{ID: 1, Date: day, Status: "Draft", Rate: 19_000}, {ID: 2, Date: day, Status: "Paid"}}, true},
	} {
		b := &Book{Day: day, Settings: map[string]string{}, Invoices: map[int64]*Invoice{}}
		for _, i := range c.bills {
			b.Invoices[i.ID] = i
		}
		if got := b.way(); got.PerLine != c.perLine || got.Inclusive || got.Compound || len(got.Against) > 0 {
			t.Errorf("%s: %+v", name, got)
		}
	}
}
