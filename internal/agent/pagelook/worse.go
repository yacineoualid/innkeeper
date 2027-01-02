// SPDX-License-Identifier: AGPL-3.0-only

package pagelook

import (
	"cmp"
	"slices"
	"strings"
)

// What can be worse on a page.
const (
	// Fails: it answers with a fault, or not at all. Was and Is are the statuses, or Names has why.
	Fails = "fails"
	// Leads: it leads elsewhere now. Names has where to.
	Leads = "leads"
	// Says: it shows messages of PHP, in Names.
	Says = "says"
	// Raw: it shows shortcodes as they are, in Names.
	Raw = "raw"
	// Fields: what one could fill in or press is gone, by Names.
	Fields = "fields"
	// Pays: ways to pay are gone, by Names.
	Pays = "pays"
	// Parts: the server does not have styles or scripts, by Names, or the page names none any more.
	Parts = "parts"
	// Words: much of its text is gone. Was is how many lines there were, and Is how many of them are left.
	Words = "words"
	// Titled: it has no title any more.
	Titled = "title"
)

// Fault is one thing that is worse.
type Fault struct {
	What  string   `json:"what"`
	Names []string `json:"names,omitempty"`
	Was   int      `json:"was,omitempty"`
	Is    int      `json:"is,omitempty"`
}

const (
	// fewLines is how many lines of a page have to be gone before it says something, and of five how many.
	fewLines, ofFive = 5, 2
	// maxNamed is how many names a fault has.
	maxNamed = 10
)

// Worse says what is worse on a page after an update was tried in a copy, where nobody else changes anything. On a page for the
// administrators, it only counts whether it works and whether PHP complains: plugins put news of themselves there, or lead to them.
func Worse(kind string, was, is Seen) []Fault {
	if f := Broke(was, is); len(f) > 0 {
		return f // all else follows from it
	}
	if !was.ok() {
		return nil // it did not work before either
	}
	var out []Fault
	gone := func(what string, was, is []string) {
		if g := except(was, is); len(g) > 0 {
			out = append(out, Fault{What: what, Names: named(g), Was: len(was), Is: len(was) - len(g)})
		}
	}
	said := except(is.PHP, was.PHP)
	if len(said) > 0 {
		out = append(out, Fault{What: Says, Names: named(said)})
	}
	if kind == KindInside {
		if !strings.Contains(is.To, "/wp-admin/") && is.To != was.To && is.To != "" {
			out = append(out, Fault{What: Leads, Names: []string{is.To}})
		}
		return out
	}
	if is.To != was.To {
		out = append(out, Fault{What: Leads, Names: []string{cmp.Or(is.To, "itself")}})
		return out // it is another page, so there is nothing to compare
	}
	if n := except(is.Codes, was.Codes); len(n) > 0 {
		out = append(out, Fault{What: Raw, Names: named(n)})
	}
	gone(Pays, was.Pays, is.Pays)
	gone(Fields, was.Fields, is.Fields)
	if n := except(is.Missing, was.Missing); len(n) > 0 {
		out = append(out, Fault{What: Parts, Names: named(n)})
	} else if len(was.Styles) > 0 && len(is.Styles) == 0 {
		out = append(out, Fault{What: Parts, Was: len(was.Styles)})
	}
	if was.Title != "" && is.Title == "" {
		out = append(out, Fault{What: Titled})
	}
	if g := len(except(was.Lines, is.Lines)); g >= fewLines && g*5 >= len(was.Lines)*ofFive {
		out = append(out, Fault{What: Words, Was: len(was.Lines), Is: len(was.Lines) - g})
	}
	return out
}

// Brief is what Broke needs to know of how a page was.
func (s Seen) Brief() Seen { return Seen{Status: s.Status, Problem: s.Problem, PHP: s.PHP, Ms: s.Ms} }

// Broke says whether a page does not work any more. On a live site only this counts: what else is different there may be what somebody
// has written just now.
func Broke(was, is Seen) []Fault {
	if !was.ok() {
		return nil
	}
	if !is.ok() {
		f := Fault{What: Fails, Was: was.Status, Is: is.Status}
		if is.Problem != "" {
			f.Names = []string{is.Problem}
		}
		return []Fault{f}
	}
	fatal := slices.DeleteFunc(except(is.PHP, was.PHP), func(m string) bool {
		return !strings.Contains(strings.ToLower(m), "fatal error") && !strings.Contains(strings.ToLower(m), "parse error")
	})
	if len(fatal) > 0 {
		return []Fault{{What: Says, Names: named(fatal)}}
	}
	return nil
}

// except are those of a that are not in b.
func except(a, b []string) []string {
	return slices.DeleteFunc(slices.Clone(a), func(s string) bool { return slices.Contains(b, s) })
}

func named(in []string) []string { return in[:min(len(in), maxNamed)] }
