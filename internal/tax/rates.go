// SPDX-License-Identifier: AGPL-3.0-only

package tax

import (
	"slices"
	"strings"
	"time"
)

// standing is a rate that holds in a country, or in a region of one, from a day on.
type standing struct {
	country string
	from    string // a day, such as "2025-01-01"
	rate    Rate
}

// ratesBeside are those of Europe that the EU's list does not have: other countries, and
// regions with a rate of their own (regions.go).
var ratesBeside = []standing{
	{"GB", "2025-01-01", 2000},
	{"CH", "2025-01-01", 810}, // and Liechtenstein
	{"NO", "2025-01-01", 2500},

	{"AT-19", "2025-01-01", 1900}, // Jungholz and Mittelberg
	{"PT-20", "2025-01-01", 1600}, // the Azores
	{"PT-30", "2025-01-01", 2200}, // Madeira
	{"FR-DOM", "2025-01-01", 850}, // Guadeloupe, Martinique and Réunion
}

// rateOf returns the standard rate of a country or region of Europe on a day.
func rateOf(place string, on time.Time) (Rate, bool) {
	day, found := on.UTC().Format(time.DateOnly), false
	var out Rate
	for _, list := range [][]standing{ratesOfTheEU, ratesBeside} {
		for _, s := range list {
			// The first of each holds for what was before, too.
			if s.country == place && (!found || s.from <= day) {
				out, found = s.rate, true
			}
		}
	}
	return out, found
}

// InEU reports whether a country is in the EU.
func InEU(country string) bool {
	return slices.ContainsFunc(ratesOfTheEU, func(s standing) bool { return s.country == country })
}

// Change is a rate that holds from a day on.
type Change struct {
	Country string
	From    time.Time
	Rate    Rate
}

// Known returns the standard rates of Europe that come with this release, by country and
// then by day, for people to look through.
func Known() []Change {
	var out []Change
	for _, s := range slices.Concat(ratesOfTheEU, ratesBeside) {
		if strings.Contains(s.country, "-") {
			continue // a region
		}
		from, err := time.Parse(time.DateOnly, s.from)
		if err != nil {
			panic(err) // a test reads them all
		}
		out = append(out, Change{s.country, from, s.rate})
	}
	slices.SortStableFunc(out, func(a, b Change) int { return strings.Compare(a.Country, b.Country) })
	return out
}
