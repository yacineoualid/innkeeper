// SPDX-License-Identifier: AGPL-3.0-only

// Package unpaid counts the days when somebody does not pay (ADR-0050): which letter comes
// next, and when, and when a card is tried again. It knows no database and no clock. Days are
// at midnight in UTC.
package unpaid

import "time"

// Step is what happens next to a bill that is late.
type Step int

// These are the steps, one after the other. None is what is left once all letters went out,
// and nothing more happens by itself.
const (
	None Step = iota
	First
	Second
	Last
	Suspend
	// EndsLetter is the letter that says when the products on the bill end, and End is that.
	EndsLetter
	End
)

const (
	// Between is how many days are between two letters.
	Between = 7
	// Warning is how many days there are at least between the letter that says on which day
	// projects are suspended, and that day. Card companies ask for seven, too, in which
	// somebody can pay in another way.
	Warning = 7
)

// Rules are the days that a host has set.
type Rules struct {
	// From is the day on which letters were turned on: what was late already counts from it.
	From time.Time
	// First is how many days after a bill was due the first letter goes out.
	First int
	// Suspend is how many days after the first letter its projects are suspended. 0 for never.
	Suspend int
	// End is how many days after that the products on it end. 0 for never.
	End int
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
	// Suspends says that projects can be suspended for it: there are some, and it is not about
	// a small sum.
	Suspends bool
	// On is the day that the letters say, and Said when the first one that says it went out.
	On, Said *time.Time
}

func add(day time.Time, n int) time.Time { return day.AddDate(0, 0, n) }

func latest(day time.Time, others ...*time.Time) time.Time {
	for _, o := range others {
		if o != nil && o.After(day) {
			day = *o
		}
	}
	return day
}

// Open returns the first day from a day on on which something may be suspended: from Monday to
// Thursday, and not over Christmas, so that there is somebody to talk to on the next one.
func Open(day time.Time) time.Time {
	for ; ; day = add(day, 1) {
		_, m, d := day.Date()
		if w := day.Weekday(); w == time.Friday || w == time.Saturday || w == time.Sunday || m == time.December && d >= 23 || m == time.January && d <= 2 {
			continue
		}
		return day
	}
}

// Says returns the day that a letter which goes out today says projects are suspended on. False
// if it says none.
func (r Rules) Says(b Bill, today time.Time) (time.Time, bool) {
	if !b.Suspends || r.Suspend == 0 {
		return time.Time{}, false
	}
	on, said := today, today
	if b.Said != nil {
		said = *b.Said
	}
	switch {
	case b.On != nil:
		on = *b.On
	case b.First == nil:
		on = add(today, r.Suspend)
	}
	soonest := add(said, Warning)
	return Open(latest(on, &soonest)), true
}

// Next returns the next step, and its day, which can be over. Each step counts from the one
// before it, so that none comes early after a time in which nothing could be sent. With None,
// it is the day from which on somebody has to decide.
func (r Rules) Next(b Bill) (Step, time.Time) {
	step, on := r.next(b)
	// One letter a day about a bill at most. One that did not go out is tried again on the
	// next day.
	if step != None && step != Suspend && b.Told != nil && !on.After(*b.Told) {
		on = add(*b.Told, 1)
	}
	return step, on
}

func (r Rules) next(b Bill) (Step, time.Time) {
	if b.First == nil {
		return First, add(latest(b.Due, &r.From, b.Lost, b.More), r.First)
	}
	if b.Said != nil {
		if day, ok := r.Says(b, *b.Said); ok {
			return b.until(day)
		}
	}
	switch {
	case b.Second == nil && b.Last == nil:
		return Second, add(*b.First, Between)
	case b.Last == nil:
		return Last, add(*b.Second, Between)
	case b.Suspends && r.Suspend > 0:
		// All of them went out while it was about a small sum, or while nothing was suspended.
		// So there is another one, which says the day.
		return Last, add(*b.Last, Between)
	}
	return None, add(*b.Last, Between)
}

// until is what comes before a day that the letters said: one a week before it, one on the day
// before it, and then it comes.
func (b Bill) until(day time.Time) (Step, time.Time) {
	if b.Last != nil {
		tomorrow := add(*b.Last, 1)
		return Suspend, Open(latest(day, &tomorrow))
	}
	if second := add(day, -Between); b.Second == nil && !second.Before(add(*b.First, 2)) {
		return Second, second
	}
	after := add(latest(*b.First, b.Second, b.Said), 1)
	return Last, latest(add(day, -1), &after)
}

// Notice is how many days there are at least between a letter that says that something ends or
// is removed, and that day.
const Notice = 7

// Ending returns what comes next for a bill whose projects were suspended on a day, and when:
// the letter that says when its products end, or the end. said is the day on which that letter
// went out, and told that on which the customer was written to last. False for never.
func (r Rules) Ending(suspended time.Time, said, told *time.Time) (Step, time.Time, bool) {
	if r.End == 0 {
		return None, time.Time{}, false
	}
	if said != nil {
		return End, r.EndsOn(suspended, *said), true
	}
	day := add(suspended, max(1, r.End-Notice))
	if told != nil && !day.After(*told) {
		day = add(*told, 1)
	}
	return EndsLetter, day, true
}

// EndsOn is the day that a letter which goes out on a day says.
func (r Rules) EndsOn(suspended, said time.Time) time.Time {
	soonest := add(said, Notice)
	return Open(latest(add(suspended, r.End), &soonest))
}

// Day is a step, and the day on which it comes.
type Day struct {
	Step Step
	On   time.Time
}

// Ahead returns all that comes of a bill from today on if nobody pays it, one after the other. It does with a
// copy of the bill what happens with the real one, step by step, so that it cannot say anything else than what
// will happen. suspended is the day on which its projects were suspended, and said the one on which the letter
// about the end went out. Nil for neither.
func (r Rules) Ahead(b Bill, suspended, said *time.Time, today time.Time) []Day {
	var out []Day
	for {
		step, on := r.Next(b)
		if suspended != nil {
			var more bool
			if step, on, more = r.Ending(*suspended, said, b.Told); !more {
				return out
			}
		}
		if step == None {
			return out
		}
		if on.Before(today) {
			on = today
		}
		if step == Suspend || step == End {
			on = Open(on)
		}
		out, today = append(out, Day{step, on}), on
		switch step {
		case First, Second, Last:
			if day, ok := r.Says(b, on); ok {
				b.On = &day
				if b.Said == nil {
					b.Said = &on
				}
			}
			switch step {
			case First:
				b.First = &on
			case Second:
				b.Second = &on
			case Last:
				b.Last = &on
			}
			b.Told = &on
		case Suspend:
			suspended = &on
		case EndsLetter:
			said, b.Told = &on, &on
		case End:
			return out
		}
	}
}

// Removal is what is known of a project whose product has ended.
type Removal struct {
	// Ended is the day on which it did.
	Ended time.Time
	// From is the day on which removing was turned on, and After how many days later.
	From  time.Time
	After int
	// Keep is the day until which the staff keep it, and Said when its owners were written to.
	Keep, Said *time.Time
}

// On is the day on which it is removed, if a letter goes out on said, or went out then.
func (r Removal) On(said time.Time) time.Time {
	soonest := add(said, Notice)
	day := latest(add(latest(r.Ended, &r.From), r.After), &soonest)
	if r.Keep != nil {
		after := add(*r.Keep, 1)
		day = latest(day, &after)
	}
	return Open(day)
}

// Next returns whether it is to be removed, or its owners are to be written to first, and when.
func (r Removal) Next() (remove bool, on time.Time) {
	if r.Said != nil {
		return true, r.On(*r.Said)
	}
	// A week before the day on which it would be removed otherwise.
	day := add(latest(r.Ended, &r.From), r.After)
	if r.Keep != nil {
		after := add(*r.Keep, 1)
		day = latest(day, &after)
	}
	return false, add(day, -Notice)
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
