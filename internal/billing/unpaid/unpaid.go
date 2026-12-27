// SPDX-License-Identifier: AGPL-3.0-only

// Package unpaid counts the days when somebody does not pay (ADR-0050): which letter comes
// next, and when, and when a card is tried again. It knows no database and no clock. Days are
// at midnight in UTC.
package unpaid

import "time"

// Step is what happens next to a bill that is late.
type Step int

// These are the steps, one after the other. None is what is left once all letters went out.
const (
	None Step = iota
	First
	Second
	Last
)

// Between is how many days are between two letters.
const Between = 7

// Rules are the days that a host has set.
type Rules struct {
	// From is the day on which letters were turned on: what was late already counts from it.
	From time.Time
	// First is how many days after a bill was due the first letter goes out.
	First int
}

// Bill is what is known of a bill that is late.
type Bill struct {
	// Due is the last day on which it was to be paid.
	Due time.Time
	// Lost is the day on which a bank took the money for it back for good, and More the last
	// one of the time that the staff gave. Nil for neither.
	Lost, More *time.Time
	// First, Second and Last are the days on which the letters went out.
	First, Second, Last *time.Time
	// Told is the last day on which the customer was written to about it, or was to be.
	Told *time.Time
}

func add(day time.Time, n int) time.Time { return day.AddDate(0, 0, n) }

// Next returns the next step, and its day, which can be over. Each step counts from the one
// before it, so that none comes early after a time in which nothing could be sent. With None,
// it is the day from which on somebody has to decide.
func (r Rules) Next(b Bill) (Step, time.Time) {
	var step Step
	var on time.Time
	switch {
	case b.First == nil:
		since := b.Due
		for _, d := range []*time.Time{&r.From, b.Lost, b.More} {
			if d != nil && d.After(since) {
				since = *d
			}
		}
		step, on = First, add(since, r.First)
	case b.Second == nil:
		step, on = Second, add(*b.First, Between)
	case b.Last == nil:
		step, on = Last, add(*b.Second, Between)
	default:
		return None, add(*b.Last, Between)
	}
	// One letter a day about a bill at most. One that did not go out is tried again on the
	// next day.
	if b.Told != nil && !on.After(*b.Told) {
		on = add(*b.Told, 1)
	}
	return step, on
}

// again is how many days after the first try a card is tried again.
var again = []int{3, 7, 12}

// Again returns the day on which a card is tried once more after so many tries, of which the
// first was on a day. False for no more.
func Again(first time.Time, tries int) (time.Time, bool) {
	if tries < 1 || tries > len(again) {
		return time.Time{}, false
	}
	return add(first, again[tries-1]), true
}
