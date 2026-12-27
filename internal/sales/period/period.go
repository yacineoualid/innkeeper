// SPDX-License-Identifier: AGPL-3.0-only

// Package period counts the times that a subscription is billed for (ADR-0048): months and
// years of the calendar, which begin on the same day of the month as the first one.
package period

import "time"

// Period is how long a price is for, as the database has it.
type Period string

// The periods of prices. Once is none.
const (
	Once       Period = "once"
	Month      Period = "month"
	Quarter    Period = "quarter"
	HalfYear   Period = "half_year"
	Year       Period = "year"
	TwoYears   Period = "two_years"
	ThreeYears Period = "three_years"
)

var months = map[Period]int{Month: 1, Quarter: 3, HalfYear: 6, Year: 12, TwoYears: 24, ThreeYears: 36}

// Months is how many months a period has; 0 for one that does not come again.
func (p Period) Months() int { return months[p] }

func date(y int, m time.Month, d int) time.Time { return time.Date(y, m, d, 0, 0, 0, 0, time.UTC) }

// Next is the first day of the period after one that begins on a day. The anchor is the day of
// the month on which the subscription began: who began on the 31st of January pays on the
// 28th of February, and on the 31st of March again.
func (p Period) Next(first time.Time, anchor int) time.Time {
	y, m, _ := first.Date()
	month := date(y, m+time.Month(p.Months()), 1)
	last := month.AddDate(0, 1, -1).Day()
	return month.AddDate(0, 0, min(anchor, last)-1)
}

// Days is how many days there are from a day to another one, which is not counted.
func Days(from, to time.Time) int64 { return int64(to.Sub(from) / (24 * time.Hour)) }

// First is the end of the first period of something that has to renew together with something
// else: the first day after it, which is that on which the other one renews, or whole periods
// before it. Full is how many days a whole period has that ends there, to count what the
// shorter one costs.
func (p Period) First(from, renews time.Time, anchor int) (end time.Time, full int64) {
	end = renews
	for {
		before := p.Before(end, anchor)
		if !before.After(from) {
			return end, Days(before, end)
		}
		end = before
	}
}

// Before is the first day of the period that ends where another one begins.
func (p Period) Before(first time.Time, anchor int) time.Time {
	y, m, _ := first.Date()
	month := date(y, m-time.Month(p.Months()), 1)
	last := month.AddDate(0, 1, -1).Day()
	return month.AddDate(0, 0, min(anchor, last)-1)
}
