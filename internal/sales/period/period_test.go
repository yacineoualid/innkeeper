// SPDX-License-Identifier: AGPL-3.0-only

package period_test

import (
	"strings"
	"testing"
	"time"

	"github.com/yacineoualid/innkeeper/internal/sales/period"
)

func on(text string) time.Time {
	t, err := time.Parse(time.DateOnly, text)
	if err != nil {
		panic(err)
	}
	return t
}

func TestNext(t *testing.T) {
	for _, tc := range []struct {
		p      period.Period
		from   string
		anchor int
		want   string
	}{
		{period.Month, "2027-01-31", 31, "2027-02-28 2027-03-31 2027-04-30 2027-05-31"},
		{period.Month, "2027-12-05", 5, "2028-01-05 2028-02-05"},
		{period.Month, "2028-01-30", 30, "2028-02-29 2028-03-30"}, // a leap year
		{period.Quarter, "2026-11-30", 30, "2027-02-28 2027-05-30"},
		{period.HalfYear, "2027-08-31", 31, "2028-02-29 2028-08-31"},
		{period.Year, "2028-02-29", 29, "2029-02-28 2030-02-28 2031-02-28 2032-02-29"},
		{period.TwoYears, "2027-01-04", 4, "2029-01-04"},
		{period.ThreeYears, "2027-01-04", 4, "2030-01-04"},
	} {
		var got []string
		for d := range strings.FieldsSeq(tc.want) {
			next := tc.p.Next(on(tc.from), tc.anchor)
			if len(got) > 0 {
				next = tc.p.Next(on(got[len(got)-1]), tc.anchor)
			}
			got = append(got, next.Format(time.DateOnly))
			_ = d
		}
		if strings.Join(got, " ") != tc.want {
			t.Errorf("%s from %s: %v, want %s", tc.p, tc.from, got, tc.want)
		}
	}
}

func TestFirst(t *testing.T) {
	for _, tc := range []struct {
		name         string
		p            period.Period
		from, renews string
		anchor       int
		end          string
		full         int64
	}{
		{"a month in the middle of a month", period.Month, "2027-03-20", "2027-04-05", 5, "2027-04-05", 31},
		{"a month beside a year", period.Month, "2027-03-20", "2027-12-05", 5, "2027-04-05", 31},
		{"a year beside a year", period.Year, "2027-03-20", "2027-12-05", 5, "2027-12-05", 365},
		{"a year beside a month", period.Year, "2027-03-20", "2027-04-05", 5, "2027-04-05", 365},
		{"on the same day", period.Month, "2027-03-05", "2027-04-05", 5, "2027-04-05", 31},
		{"at the end of a month", period.Month, "2027-02-10", "2027-05-31", 31, "2027-02-28", 28},
	} {
		end, full := tc.p.First(on(tc.from), on(tc.renews), tc.anchor)
		if end.Format(time.DateOnly) != tc.end || full != tc.full {
			t.Errorf("%s: until %s of %d days, want %s of %d", tc.name, end.Format(time.DateOnly), full, tc.end, tc.full)
		}
		if days := period.Days(on(tc.from), end); days < 1 || days > full {
			t.Errorf("%s: %d of %d days", tc.name, days, full)
		}
	}
}
