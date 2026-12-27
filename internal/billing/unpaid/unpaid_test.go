// SPDX-License-Identifier: AGPL-3.0-only

package unpaid

import (
	"testing"
	"time"
)

func on(text string) time.Time {
	d, err := time.Parse(time.DateOnly, text)
	if err != nil {
		panic(err)
	}
	return d
}

func at(text string) *time.Time {
	if text == "" {
		return nil
	}
	d := on(text)
	return &d
}

func TestNext(t *testing.T) {
	for _, tt := range []struct {
		what                                         string
		from, due                                    string
		lost, more, first, second, last, told, wants string
		step                                         Step
	}{
		{what: "nothing yet", from: "2027-01-01", due: "2027-03-01", wants: "2027-03-04", step: First},
		{what: "late since before letters were turned on", from: "2027-05-10", due: "2027-03-01", wants: "2027-05-13", step: First},
		{what: "the bank took it back", from: "2027-01-01", due: "2027-03-01", lost: "2027-04-20", wants: "2027-04-23", step: First},
		{what: "more time", from: "2027-01-01", due: "2027-03-01", more: "2027-04-01", wants: "2027-04-04", step: First},
		{what: "more time that is shorter than what they had", from: "2027-01-01", due: "2027-03-01", more: "2027-02-01", wants: "2027-03-04", step: First},
		{what: "the bank's refusal was that day", from: "2027-01-01", due: "2027-03-01", told: "2027-03-04", wants: "2027-03-05", step: First},
		{what: "after the first letter", from: "2027-01-01", due: "2027-03-01", first: "2027-03-04", told: "2027-03-04", wants: "2027-03-11", step: Second},
		// It counts from the day on which the letter went out, and not from the bill.
		{what: "the first letter went out late", from: "2027-01-01", due: "2027-03-01", first: "2027-03-30", told: "2027-03-28", wants: "2027-04-06", step: Second},
		{what: "the second did not go out yesterday", from: "2027-01-01", due: "2027-03-01", first: "2027-03-04", told: "2027-03-15", wants: "2027-03-16", step: Second},
		{what: "after the second letter", from: "2027-01-01", due: "2027-03-01", first: "2027-03-04", second: "2027-03-11", wants: "2027-03-18", step: Last},
		{what: "after all of them", from: "2027-01-01", due: "2027-03-01", first: "2027-03-04", second: "2027-03-11", last: "2027-03-18", wants: "2027-03-25", step: None},
	} {
		step, day := Rules{From: on(tt.from), First: 3}.Next(Bill{
			Due: on(tt.due), Lost: at(tt.lost), More: at(tt.more), First: at(tt.first), Second: at(tt.second), Last: at(tt.last), Told: at(tt.told),
		})
		if step != tt.step || !day.Equal(on(tt.wants)) {
			t.Errorf("%s: %v on %s, want %v on %s", tt.what, step, day.Format(time.DateOnly), tt.step, tt.wants)
		}
	}
}

func TestAgain(t *testing.T) {
	first := on("2027-02-25")
	for tries, want := range map[int]string{0: "", 1: "2027-02-28", 2: "2027-03-04", 3: "2027-03-09", 4: "", 5: ""} {
		day, more := Again(first, tries)
		if more != (want != "") || more && !day.Equal(on(want)) {
			t.Errorf("after %d tries: %s, %v", tries, day.Format(time.DateOnly), more)
		}
	}
}
