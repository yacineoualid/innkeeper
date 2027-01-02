// SPDX-License-Identifier: AGPL-3.0-only

// Package statuspage makes the host's status page of what is known (ADR-0055, decisions 11 to 20): a
// file with all that visitors read, one with when somebody last wrote, and a feed. They can lie anywhere,
// so the page needs nothing but these files.
package statuspage

import (
	"slices"
	"time"

	"github.com/google/uuid"
)

// Part is what visitors and customers use of a server.
type Part string

// The parts, in the order in which they stand on the page. The panel and the name servers are one for
// all servers.
const (
	Sites     Part = "sites"
	Email     Part = "email"
	Databases Part = "databases"
	Panel     Part = "panel"
	DNS       Part = "dns"
)

// Parts are all of them.
var Parts = []Part{Sites, Email, Databases, Panel, DNS}

// OfServer says whether each server has one of its own.
func (p Part) OfServer() bool { return p != Panel && p != DNS }

// State is how something is. The larger one is the worse one.
type State int

// The states.
const (
	Works State = iota
	WorkedOn
	Trouble
	Away
)

// Server is one as the page has it.
type Server struct {
	ID uuid.UUID
	// Name is empty if there is one alone, whose name says nothing.
	Name  string
	Parts []Part
	// Since is when it came: nobody knows of a day before.
	Since time.Time
}

// Words is what the staff said at some time, by language.
type Words struct {
	At   time.Time
	Text map[string]string
}

// Entry is a fault, or work that is planned.
type Entry struct {
	ID   uuid.UUID
	Work bool
	// Server is uuid.Nil for all.
	Server uuid.UUID
	Parts  []Part
	// State is Trouble or Away.
	State State
	Began time.Time
	// Ends is zero while a fault goes on. For work it is when it is planned to end.
	Ends  time.Time
	Words []Words
}

// Page is all that the page is made of.
type Page struct {
	Host string
	// Colour is the host's, as #RRGGBB; empty for our own.
	Colour string
	// Panel is where the host's panel is.
	Panel string
	// Watched says that somebody is woken if the server says nothing any more.
	Watched bool
	// Language is in which the page is for whoever has no other wish.
	Language string
	Servers  []Server
	// Common are the parts that are one for all, if there are any.
	Common []Part
	// Entries are what goes on, what comes, and what was, in any order.
	Entries []Entry
}

const (
	// soon is how long before work stands on the page.
	soon = 7 * 24 * time.Hour
	// Kept is how long what is over stays on it.
	Kept = 90 * 24 * time.Hour
)

// goesOn says whether an entry is about now.
func (e Entry) goesOn(now time.Time) bool {
	return !e.Began.After(now) && (e.Ends.IsZero() || e.Ends.After(now))
}

// over says whether it is no more.
func (e Entry) over(now time.Time) bool { return !e.Ends.IsZero() && !e.Ends.After(now) }

// StateOf is how a part of a server is. For the parts that are one for all, server is uuid.Nil. What
// fails while somebody works on it is part of the work.
func (p Page) StateOf(server uuid.UUID, part Part, now time.Time) State {
	worst := Works
	for _, e := range p.Entries {
		if !e.goesOn(now) || !slices.Contains(e.Parts, part) || part.OfServer() && e.Server != uuid.Nil && e.Server != server {
			continue
		}
		if e.Work {
			return WorkedOn
		}
		worst = max(worst, e.State)
	}
	return worst
}

// overall is how all is together: the worst that there is, and the parts that are not as they should be.
func (p Page) overall(now time.Time) (worst State, parts []Part) {
	see := func(server uuid.UUID, part Part) {
		s := p.StateOf(server, part, now)
		worst = max(worst, s)
		if s != Works && !slices.Contains(parts, part) {
			parts = append(parts, part)
		}
	}
	for _, s := range p.Servers {
		for _, part := range s.Parts {
			see(s.ID, part)
		}
	}
	for _, part := range p.Common {
		see(uuid.Nil, part)
	}
	return worst, parts
}

const (
	// shown is how many days each part has on the page, and short how long something has to be wrong to
	// count for a day.
	shown = 90
	short = 5 * time.Minute
)

// unknown is the state of a day before a server was here.
const unknown State = -1

// days is how a part of a server was on each of the last days, in UTC, the last one today. What was worked
// on, and was said before, was not wrong.
func (p Page) days(server uuid.UUID, part Part, since, now time.Time) []State {
	out := make([]State, shown)
	today := now.UTC().Truncate(24 * time.Hour)
	for i := range out {
		from := today.Add(-time.Duration(shown-1-i) * 24 * time.Hour)
		until := from.Add(24 * time.Hour)
		if !until.After(since) {
			out[i] = unknown
			continue
		}
		for _, e := range p.Entries {
			if e.Work || !slices.Contains(e.Parts, part) || part.OfServer() && e.Server != uuid.Nil && e.Server != server {
				continue
			}
			began, ended := e.Began, e.Ends
			if ended.IsZero() || ended.After(now) {
				ended = now
			}
			if began.Before(from) {
				began = from
			}
			if ended.After(until) {
				ended = until
			}
			if ended.Sub(began) >= short {
				out[i] = max(out[i], e.State)
			}
		}
	}
	return out
}

// since is when the first server came: what is one for all is as old.
func (p Page) since() time.Time {
	var first time.Time
	for _, s := range p.Servers {
		if first.IsZero() || s.Since.Before(first) {
			first = s.Since
		}
	}
	return first
}

// sorted returns some of the entries: those that pass, the newest first.
func (p Page) sorted(pass func(Entry) bool) []Entry {
	var out []Entry
	for _, e := range p.Entries {
		if pass(e) {
			out = append(out, e)
		}
	}
	slices.SortStableFunc(out, func(a, b Entry) int { return b.Began.Compare(a.Began) })
	return out
}

func (p Page) now(now time.Time) []Entry {
	return p.sorted(func(e Entry) bool { return e.goesOn(now) })
}

func (p Page) coming(now time.Time) []Entry {
	out := p.sorted(func(e Entry) bool { return e.Work && e.Began.After(now) && !e.Began.After(now.Add(soon)) })
	slices.Reverse(out) // the next one first
	return out
}

func (p Page) past(now time.Time) []Entry {
	return p.sorted(func(e Entry) bool { return e.over(now) && e.Ends.After(now.Add(-Kept)) })
}

// serverName is what the page calls the server of an entry, or nothing if that says nothing.
func (p Page) serverName(e Entry) string {
	for _, s := range p.Servers {
		if s.ID == e.Server {
			return s.Name
		}
	}
	return ""
}
