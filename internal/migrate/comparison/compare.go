// SPDX-License-Identifier: AGPL-3.0-only

// Package comparison says whether a site is the same on two servers (ADR-0064): on the old
// one, where visitors still are, and here.
//
// It asks as a visitor does, for the first page and some that it links to, always with the
// site's own name and always at the two addresses that it was given, whatever a page
// says. News and prices change, so what is different is for a person to look at.
package comparison

import (
	"regexp"
	"slices"
	"strings"
)

// Word is what is to be said of a page or a site. The worst of its pages counts for a site.
type Word string

// The words, from good to bad.
const (
	// Unknown is for what the old server does not show either.
	Unknown   Word = "unknown"
	Same      Word = "same"
	Different Word = "different"
	Worse     Word = "worse"
)

var rank = map[Word]int{Unknown: 0, Same: 1, Different: 2, Worse: 3}

// worst returns the worse one of two words.
func worst(a, b Word) Word {
	if rank[b] > rank[a] {
		return b
	}
	return a
}

// Difference is one of the things that can differ.
type Difference string

// The differences. Those of the first group are worse here.
const (
	// NoAnswer: nobody answers here, or with an error, and the old server did.
	NoAnswer Difference = "no_answer"
	// PHPMessage: a message of PHP stands in the page here, and not in the old one.
	PHPMessage Difference = "php"
	// PartsMissing: pictures, styles or scripts are there on the old server and not here.
	PartsMissing Difference = "parts"
	// LessText: not even half of the text is there.
	LessText Difference = "less_text"

	// Elsewhere: visitors end up at another address.
	Elsewhere Difference = "to"
	// OtherTitle and OtherText: they are not the same.
	OtherTitle Difference = "title"
	OtherText  Difference = "text"
	// BetterHere: it works here, and not on the old server.
	BetterHere Difference = "better"
)

var worse = map[Difference]bool{NoAnswer: true, PHPMessage: true, PartsMissing: true, LessText: true}

// Side is what one server showed of a page.
type Side struct {
	// Status is that of the answer, and 0 if there was none. Then Problem says why.
	Status  int
	Problem string
	// To is where visitors end up, if that is another address.
	To, Title string
	Words     int
	// Only are some lines that the other server does not show.
	Only []string
	PHP  []string
}

// Pair is a page on both servers.
type Pair struct {
	// Path is its address without the server's name.
	Path     string
	Word     Word
	What     []Difference
	Old, New Side
	// Missing are pictures, styles and scripts of the old page that are not there here, and
	// MissingMore how many more.
	Missing     []string
	MissingMore int
}

// Site is a site on both servers.
type Site struct {
	Host string
	Word Word
	// NoCertificate says that there is none here yet for its name.
	NoCertificate bool
	Pages         []Pair
}

const (
	// maxOnly is how many lines are shown of what one side alone has, and maxOnlyLine how
	// much of each.
	maxOnly, maxOnlyLine = 6, 200
	// maxMissing is how many missing files are named.
	maxMissing = 10
	// alike is from which part of the words on a page has the same text. Dates, counters and
	// a new comment are less.
	alike = 0.97
)

var digits = regexp.MustCompile(`[0-9]+`)

// key is what two lines have in common if they say the same: numbers change with each visit.
func key(line string) string { return digits.ReplaceAllString(strings.ToLower(line), "0") }

func words(lines []string) (n int) {
	for _, l := range lines {
		n += len(strings.Fields(l))
	}
	return n
}

// only returns the lines of a that b does not have, and how many words both share.
func only(a, b []string) (alone []string, shared int) {
	has := map[string]int{}
	for _, l := range b {
		has[key(l)]++
	}
	for _, l := range a {
		if k := key(l); has[k] > 0 {
			has[k]--
			shared += len(strings.Fields(l))
			continue
		}
		alone = append(alone, l)
	}
	return alone, shared
}

func side(p *page, alone []string) Side {
	s := Side{Status: p.Status, Problem: p.Problem, To: p.To, Title: p.Title, Words: words(p.Lines)}
	for _, l := range alone[:min(len(alone), maxOnly)] {
		s.Only = append(s.Only, tidy(l, maxOnlyLine))
	}
	for _, l := range p.PHP[:min(len(p.PHP), maxOnly)] {
		s.PHP = append(s.PHP, tidy(l, maxLine))
	}
	return s
}

// judge compares a page of both servers. missing are the files that are not there here.
func judge(at string, old, now *page, missing []string) Pair {
	oldOnly, shared := only(old.Lines, now.Lines)
	newOnly, _ := only(now.Lines, old.Lines)
	p := Pair{Path: at, Word: Same, Old: side(old, oldOnly), New: side(now, newOnly), Missing: missing}
	if len(missing) > maxMissing {
		p.Missing, p.MissingMore = missing[:maxMissing], len(missing)-maxMissing
	}
	differs := func(d Difference) {
		p.What = append(p.What, d)
		if worse[d] {
			p.Word = Worse
		} else {
			p.Word = worst(p.Word, Different)
		}
	}
	switch {
	case !old.ok() && now.ok():
		differs(BetterHere)
		return p
	case !old.ok():
		// Neither shows it. If it is the same answer, that is as it should be.
		if old.Status != now.Status || old.Status == 0 {
			p.Word = Unknown
		}
		return p
	case !now.ok():
		differs(NoAnswer)
		return p
	}
	if len(now.PHP) > 0 && slices.ContainsFunc(now.PHP, func(m string) bool {
		return !slices.ContainsFunc(old.PHP, func(o string) bool { return sameMessage(m, o) })
	}) {
		differs(PHPMessage)
	}
	if len(missing) > 0 {
		differs(PartsMissing)
	}
	if old.To != now.To {
		differs(Elsewhere)
	}
	if key(old.Title) != key(now.Title) {
		differs(OtherTitle)
	}
	if n := p.Old.Words + p.New.Words; n > 0 && float64(2*shared)/float64(n) < alike {
		if p.Old.Words >= 20 && p.New.Words*2 < p.Old.Words {
			differs(LessText)
		} else {
			differs(OtherText)
		}
	}
	return p
}

// sameMessage reports whether two messages of PHP say the same, wherever the program lies.
func sameMessage(a, b string) bool {
	without := func(s string) string {
		s, _, _ = strings.Cut(s, " in /")
		return key(s)
	}
	return without(a) == without(b)
}

// Mailbox is how many messages a mailbox has on both servers.
type Mailbox struct {
	Address  string
	Old, New int64
	// Problem says why nobody knows.
	Problem string
}

// Result is what a comparison of a whole account says.
type Result struct {
	Sites     []Site
	Mailboxes []Mailbox
	// MailProblem says why the mailboxes were not compared.
	MailProblem string
}

// Word is that of the worst site, and Different if a mailbox has less here than there.
func (r Result) Word() Word {
	w := Unknown
	for _, s := range r.Sites {
		w = worst(w, s.Word)
	}
	for _, b := range r.Mailboxes {
		if b.Problem == "" && b.New < b.Old {
			w = worst(w, Different)
		}
	}
	return w
}
