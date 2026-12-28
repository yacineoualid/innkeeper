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

// overall is how all is together: the worst that there is.
func (p Page) overall(now time.Time) State {
	worst := Works
	for _, s := range p.Servers {
		for _, part := range s.Parts {
			worst = max(worst, p.StateOf(s.ID, part, now))
		}
	}
	for _, part := range p.Common {
		worst = max(worst, p.StateOf(uuid.Nil, part, now))
	}
	return worst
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
