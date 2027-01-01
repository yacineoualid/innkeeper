// SPDX-License-Identifier: AGPL-3.0-only

package unpaid

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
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

// TestSuspending follows a bill with the usual days: due on Monday, 1 March 2027.
func TestSuspending(t *testing.T) {
	rules := Rules{From: on("2027-01-01"), First: 3, Suspend: 14}
	b := Bill{Due: on("2027-03-01"), Suspends: true}
	is := func(what string, step Step, day string) {
		t.Helper()
		if s, d := rules.Next(b); s != step || !d.Equal(on(day)) {
			t.Errorf("%s: %v on %s, want %v on %s", what, s, d.Format(time.DateOnly), step, day)
		}
	}
	// writes sends a letter on a day, as the caller does.
	writes := func(day string, letter **time.Time) {
		t.Helper()
		if says, ok := rules.Says(b, on(day)); ok {
			b.On = &says
			if b.Said == nil {
				b.Said = at(day)
			}
		}
		*letter, b.Told = at(day), at(day)
	}
	is("three days late", First, "2027-03-04") // Thursday
	writes("2027-03-04", &b.First)
	if !b.On.Equal(on("2027-03-18")) { // Thursday
		t.Errorf("the first letter says %s", b.On)
	}
	is("a week before", Second, "2027-03-11")
	writes("2027-03-11", &b.Second)
	is("the day before", Last, "2027-03-17")
	kept := b
	writes("2027-03-17", &b.Last)
	is("and then", Suspend, "2027-03-18")

	// The last letter went out a day late: on Thursday. Nobody is suspended on a Friday.
	b = kept
	writes("2027-03-18", &b.Last)
	is("a day late", Suspend, "2027-03-22")

	// It is not about a small sum any more only after all letters went out.
	b = Bill{Due: on("2027-03-01"), First: at("2027-03-04"), Second: at("2027-03-11"), Last: at("2027-03-18"), Told: at("2027-03-18")}
	is("a small sum", None, "2027-03-25")
	b.Suspends = true
	is("not small any more", Last, "2027-03-25")
	writes("2027-03-25", &b.Last)
	if !b.On.Equal(on("2027-04-01")) {
		t.Errorf("it says %s", b.On)
	}
	is("a week later", Suspend, "2027-04-01")

	// The other way round: a part was paid, and the day was said.
	b = kept
	b.Suspends = false
	is("a small sum is left", Last, "2027-03-18")

	// Somebody turned suspending off after the letters said the day.
	b, rules.Suspend = kept, 0
	is("off", Last, "2027-03-18")

	// With the shortest time, there is no letter between the first one and the last one.
	rules.Suspend = 7
	b = Bill{Due: on("2027-03-01"), Suspends: true}
	writes("2027-03-04", &b.First)
	if !b.On.Equal(on("2027-03-11")) {
		t.Errorf("a week later is %s", b.On)
	}
	is("the shortest time", Last, "2027-03-10")
}

func TestOpen(t *testing.T) {
	for day, want := range map[string]string{
		"2027-03-01": "2027-03-01", "2027-03-04": "2027-03-04", "2027-03-05": "2027-03-08", "2027-03-06": "2027-03-08", "2027-03-07": "2027-03-08",
		"2027-12-22": "2027-12-22", "2027-12-23": "2028-01-03", "2028-01-02": "2028-01-03", "2026-12-23": "2027-01-04",
	} {
		if got := Open(on(day)); !got.Equal(on(want)) {
			t.Errorf("from %s on, it is %s and not %s", day, got.Format(time.DateOnly), want)
		}
	}
}

// TestNobodyIsSurprised follows many bills with odd days: letters that go out late, sums that
// become small and large, and rules that change. Whatever happens, somebody who is suspended
// had a letter that said the day a week before, and one on the day before or earlier.
func TestNobodyIsSurprised(t *testing.T) {
	rnd := rand.New(rand.NewPCG(1, 50))
	suspended := 0
	for range 3000 {
		rules := Rules{From: on("2027-01-01"), First: 1 + rnd.IntN(20), Suspend: 7 + rnd.IntN(40)}
		b := Bill{Due: add(on("2026-11-01"), rnd.IntN(300)), Suspends: rnd.IntN(4) > 0}
		// said are the letters, each with the day that it said.
		type letter struct{ sent, says time.Time }
		var said []letter
		for day := on("2027-01-02"); day.Before(on("2028-06-01")); day = add(day, 1) {
			if rnd.IntN(60) == 0 {
				b.Suspends = !b.Suspends
			}
			if rnd.IntN(4) == 0 {
				continue // Innkeeper is off
			}
			step, when := rules.Next(b)
			if step == None || when.After(day) {
				continue
			}
			if step == Suspend {
				if !Open(day).Equal(day) {
					continue
				}
				suspended++
				warned := slices.ContainsFunc(said, func(l letter) bool { return !add(l.sent, Warning).After(day) && !l.says.After(day) })
				if len(said) == 0 || !warned || !said[len(said)-1].sent.Before(day) || said[len(said)-1].says.After(day) {
					t.Fatalf("suspended on %s with %v after %v", day, rules, said)
				}
				break
			}
			b.Told = &day
			if rnd.IntN(5) == 0 {
				continue // it did not go out
			}
			sent := day
			if says, ok := rules.Says(b, day); ok {
				b.On = &says
				if b.Said == nil {
					b.Said = &sent
				}
				said = append(said, letter{sent, says})
			}
			switch step {
			case First:
				b.First = &sent
			case Second:
				b.Second = &sent
			default:
				b.Last = &sent
			}
		}
	}
	if suspended < 1000 {
		t.Errorf("only %d were suspended", suspended)
	}
}

func days(all []Day) string {
	out := make([]string, len(all))
	for i, d := range all {
		out[i] = fmt.Sprintf("%d %s", d.Step, d.On.Format("01-02"))
	}
	return strings.Join(out, ", ")
}

func TestAhead(t *testing.T) {
	rules := Rules{From: on("2027-01-01"), First: 3, Suspend: 14, End: 45}
	b := Bill{Due: on("2027-03-01"), Suspends: true}
	is := func(what, got, want string) {
		t.Helper()
		if got != want {
			t.Errorf("%s: %s, want %s", what, got, want)
		}
	}
	is("nothing yet", days(rules.Ahead(b, nil, nil, on("2027-03-02"))), "1 03-04, 2 03-11, 3 03-17, 4 03-18, 5 04-25, 6 05-03")
	// Nothing could be sent for two weeks: all of it comes later, and not at once.
	is("much too late", days(rules.Ahead(b, nil, nil, on("2027-03-15"))), "1 03-15, 2 03-22, 3 03-28, 4 03-29, 5 05-06, 6 05-13")
	is("it stands still", days(rules.Ahead(b, at("2027-03-18"), nil, on("2027-03-20"))), "5 04-25, 6 05-03")
	is("they read of the end", days(rules.Ahead(b, at("2027-03-18"), at("2027-04-25"), on("2027-04-26"))), "6 05-03")
	b.More = at("2027-04-01")
	is("more time", days(rules.Ahead(b, nil, nil, on("2027-03-02"))), "1 04-04, 2 04-12, 3 04-18, 4 04-19, 5 05-27, 6 06-03")
	b.Suspends, b.More = false, nil
	is("a small sum", days(rules.Ahead(b, nil, nil, on("2027-03-02"))), "1 03-04, 2 03-11, 3 03-18")
	rules.End = 0
	b.Suspends = true
	is("it never ends", days(rules.Ahead(b, nil, nil, on("2027-03-02"))), "1 03-04, 2 03-11, 3 03-17, 4 03-18")
}

// TestAheadIsWhatComes has many bills go through all of it, day by day, and compares that with what was said
// at the beginning and on a day in between.
func TestAheadIsWhatComes(t *testing.T) {
	rnd := rand.New(rand.NewPCG(9, 84))
	for range 2000 {
		rules := Rules{From: on("2027-01-01"), First: 1 + rnd.IntN(20), Suspend: 7 * rnd.IntN(8), End: 14 * rnd.IntN(6)}
		b := Bill{Due: add(on("2026-11-01"), rnd.IntN(400)), Suspends: rnd.IntN(4) > 0}
		if rnd.IntN(4) == 0 {
			b.More = at(add(b.Due, rnd.IntN(60)).Format(time.DateOnly))
		}
		var suspended, said *time.Time
		start := add(b.Due, 1)
		told, later := rules.Ahead(b, nil, nil, start), []Day(nil)
		look := add(start, rnd.IntN(100))
		var came []Day
		for day := start; day.Before(add(start, 500)); day = add(day, 1) {
			if day.Equal(look) {
				later = append(slices.Clone(came), rules.Ahead(b, suspended, said, day)...)
			}
			step, when := rules.Next(b)
			if suspended != nil {
				var more bool
				if step, when, more = rules.Ending(*suspended, said, b.Told); !more {
					break
				}
			}
			if step == None {
				break
			}
			if when.After(day) {
				continue
			}
			sent := day
			came = append(came, Day{step, sent})
			if step == End {
				break
			}
			if step == Suspend {
				suspended = &sent
				continue
			}
			b.Told = &sent
			if says, ok := rules.Says(b, day); ok && step != EndsLetter {
				b.On = &says
				if b.Said == nil {
					b.Said = &sent
				}
			}
			switch step {
			case First:
				b.First = &sent
			case Second:
				b.Second = &sent
			case Last:
				b.Last = &sent
			default:
				said = &sent
			}
		}
		if days(came) != days(told) || later != nil && days(came) != days(later) {
			t.Fatalf("with %v, %v came, %v was said at first and %v on %s", rules, days(came), days(told), days(later), look.Format(time.DateOnly))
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

func TestEnding(t *testing.T) {
	r := Rules{End: 45}
	suspended := on("2027-03-18")
	is := func(what string, said, told *time.Time, step Step, day string) {
		t.Helper()
		s, d, ok := r.Ending(suspended, said, told)
		if s != step || !d.Equal(on(day)) || !ok {
			t.Errorf("%s: %v on %s, want %v on %s", what, s, d.Format(time.DateOnly), step, day)
		}
	}
	is("a week before", nil, nil, EndsLetter, "2027-04-25")
	is("the letter did not go out", nil, at("2027-04-28"), EndsLetter, "2027-04-29")
	is("after it", at("2027-04-25"), nil, End, "2027-05-03") // 2 May is a Sunday
	is("it went out late", at("2027-05-04"), nil, End, "2027-05-11")
	r.End = 0
	if _, _, ok := r.Ending(suspended, nil, nil); ok {
		t.Error("it ends, though it never should")
	}
}

func TestRemoval(t *testing.T) {
	r := Removal{Ended: on("2027-03-01"), From: on("2027-01-01"), After: 30}
	is := func(what string, remove bool, day string) {
		t.Helper()
		if x, d := r.Next(); x != remove || !d.Equal(on(day)) {
			t.Errorf("%s: %v on %s, want %v on %s", what, x, d.Format(time.DateOnly), remove, day)
		}
	}
	is("a week before", false, "2027-03-24")
	r.Said = at("2027-03-24")
	is("after the letter", true, "2027-03-31")
	r.Said = at("2027-03-29")
	is("the letter went out late", true, "2027-04-05")
	r.Keep = at("2027-06-30")
	is("it is kept", true, "2027-07-01")
	r.Said = nil
	is("it is kept, and nobody has written", false, "2027-06-24")
	r.Keep, r.From = nil, on("2027-05-01")
	is("it ended before this was turned on", false, "2027-05-24")
}
