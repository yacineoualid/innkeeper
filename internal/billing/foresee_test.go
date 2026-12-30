// SPDX-License-Identifier: AGPL-3.0-only

package billing

import (
	"testing"
	"time"

	"github.com/yacineoualid/innkeeper/internal/sales/period"
	"github.com/yacineoualid/innkeeper/internal/tax"
)

// TestForesee: what contracts would bring that are not there yet.
func TestForesee(t *testing.T) {
	on := func(text string) time.Time {
		d, err := time.Parse(time.DateOnly, text)
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	until, end := on("2027-04-05"), on("2027-04-09")
	bills, err := Foresee([]Contract{
		{Period: period.Month, Price: amount(1002, "EUR"), From: on("2027-01-31")},
		{Period: period.Month, Price: amount(1002, "EUR"), From: on("2027-02-28")},
		{Period: period.Once, Price: amount(5000, "EUR"), From: on("2027-04-06")}, // a day too late
		{Period: period.Once, Price: amount(700, "EUR"), From: on("2027-04-05")},
		{Period: period.Month, Price: amount(0, "EUR"), From: on("2027-01-31")},
		{Period: period.Quarter, Price: amount(300, "EUR"), From: on("2027-01-10"), Until: &end},
	}, func(bool) tax.Decision { return tax.Decision{Kind: tax.Home, Rate: 1900} }, on("2027-01-05"), until, 14)
	if err != nil {
		t.Fatal(err)
	}
	type line struct {
		of  int
		day string
	}
	want := []struct {
		on    string
		gross int64
		lines []line
	}{
		// What is due within the days ahead is billed today.
		{"2027-01-05", 357, []line{{5, "2027-01-10"}}},
		{"2027-01-17", 1192, []line{{0, "2027-01-31"}}},
		{"2027-02-14", 2385, []line{{0, "2027-02-28"}, {1, "2027-02-28"}}},
		{"2027-03-14", 1192, []line{{1, "2027-03-28"}}},
		{"2027-03-17", 1192, []line{{0, "2027-03-31"}}},
		// What is billed once has a day like all others.
		{"2027-03-22", 833, []line{{3, "2027-04-05"}}},
	}
	if len(bills) != len(want) {
		t.Fatalf("%d bills: %+v", len(bills), bills)
	}
	for i, w := range want {
		b := bills[i]
		if !b.On.Equal(on(w.on)) || b.Total.Gross.Units() != w.gross || len(b.Of) != len(w.lines) {
			t.Errorf("bill %d is of %s, %s, for %v", i, b.On, b.Total.Gross, b.Of)
			continue
		}
		for n, l := range w.lines {
			if b.Of[n] != l.of || !b.Days[n].Equal(on(l.day)) {
				t.Errorf("line %d of bill %d is for %d from %s", n, i, b.Of[n], b.Days[n])
			}
		}
	}
}
