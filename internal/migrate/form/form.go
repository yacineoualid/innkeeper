// SPDX-License-Identifier: AGPL-3.0-only

// Package form describes in which form data is written, without saying whose
// it is or what is in it. Hosts run it on their own server and send the
// report, so that Innkeeper learns to read what cPanel and WHMCS write
// (ADR-0059).
//
// A report says which places there are, such as a field of a file, and which
// shapes stand there, such as a domain or a number with five digits. Words
// are spelled out only by a rule: those on our list (words.txt), and others
// that stand with several different owners and have nobody's name in them.
// What stands in a field is never spelled out, unless it is on the list.
package form

import (
	_ "embed"
	"fmt"
	"io"
	"maps"
	"regexp"
	"slices"
	"strings"
)

//go:embed words.txt
var wordList string

var words = func() map[string]bool {
	out := map[string]bool{}
	for l := range strings.SplitSeq(wordList, "\n") {
		if l, _, _ = strings.Cut(l, "#"); strings.TrimSpace(l) != "" {
			for _, w := range listed.FindAllString(l, -1) {
				out[strings.Trim(w, `"`)] = true
			}
		}
	}
	return out
}()

// listed finds the words of a line, or several words between quotes.
var listed = regexp.MustCompile(`"[^"]+"|\S+`)

// Words returns the words that a report may always spell out, in order.
func Words() []string { return slices.Sorted(maps.Keys(words)) }

// Known reports whether w is on the list.
func Known(w string) bool { return words[w] }

// Least is the number of different owners that an unknown word must stand
// with before it is spelled out.
const Least = 5

// Data gathers the places and shapes of one owner: of an account, or of a
// whole database.
type Data struct {
	user    string // the owner's name in names of files and databases
	home    string // their home directory
	places  map[string]map[string]bool
	unknown map[string]bool
	names   map[string]bool
}

// NewData begins to describe one owner.
func NewData() *Data {
	return &Data{places: map[string]map[string]bool{}, unknown: map[string]bool{}, names: map[string]bool{}}
}

// Owner sets the owner's name and home directory, which turn into (user) and
// "path in the home".
func (d *Data) Owner(user, home string) {
	d.user, d.home = user, home
	d.Name(user)
}

// between joins the parts of a place. unknownFrom and unknownTo stand around
// a word that is not on the list.
const (
	between     = "\x00"
	unknownFrom = "\x01"
	unknownTo   = "\x02"
)

// Place makes a place of its parts, from the large to the small. Each part is
// a word of ours or comes from Key.
func Place(parts ...string) string { return strings.Join(parts, between) }

// Saw notes that shape stands at place. The shape is a word of ours, or comes
// from Shape.
func (d *Data) Saw(place, shape string) {
	if d.places[place] == nil {
		d.places[place] = map[string]bool{}
	}
	d.places[place][shape] = true
}

// Value notes the shape of what stands at place.
func (d *Data) Value(place, value string) { d.Saw(place, d.Shape(value)) }

// Name says that v is or holds the name of somebody: no unknown word with it
// is spelled out in any report.
func (d *Data) Name(v string) {
	for _, t := range tokens.FindAllString(strings.ToLower(v), -1) {
		if !ordinary[t] {
			d.names[t] = true
		}
	}
}

var tokens = regexp.MustCompile(`[\p{L}0-9]{4,}`)

// ordinary are words that mailboxes, packages and domains are often called
// by, and that are nobody's name. Without them, a mailbox called mail would
// hide every field with that word.
var ordinary = func() map[string]bool {
	out := map[string]bool{}
	for w := range strings.FieldsSeq(`
		abuse account accounts address admin administrator alert alerts alias archive assistant autoconfig autodiscover backup
		backups bill billing blog board book booking bounce bounces business cache calendar call career careers cart catalog
		client clients cloud company config contact contacts content copy cron customer customers daily data database default
		demo design desk dev devel development direct director disk domain domains download downloads editor email emails
		error errors event events example extra feedback file files finance forum free from ftp gallery general group guest
		help helpdesk hello home host hosting hostmaster html http https image images inbox index info invoice invoices
		jobs junk large legal limit limited link list lists live local localhost login mail mailbox mailer mailing main
		manager marketing master maximum media medium members message messages minimum mobile monitor news newsletter
		none noreply normal notice notification number office online order orders package page pages panel partner
		partners password path payment payments people photo photos plan play plus portal postmaster premium press print
		private privacy pro product products professional project projects public quota read receipt register report
		reports reseller reserve restore root sale sales save school search secret secure security send sent server
		service services setting settings setup shared shop site sites small spam staff staging standard start starter
		static statistics stats status store student students subscribe super support system table team temp test testing
		tests theme ticket tickets time trash type unlimited update updates upload uploads user username users value
		version video videos view virtual warning webdisk webmail webmaster website wiki word wordpress work world write
		year yearly month monthly week weekly basic bronze silver gold platinum economy deluxe ultimate enterprise`) {
		out[w] = true
	}
	return out
}()

// Report is made of the data of any number of owners.
type Report struct {
	owners  int
	places  map[string]*seen
	unknown map[string]int
	names   map[string]bool
	hide    []string
	notes   []note
}

type seen struct {
	owners int
	shapes map[string]int
}

type note struct{ text, share string }

// NewReport begins a report. The words in hide are never spelled out.
func NewReport(hide ...string) *Report {
	r := &Report{places: map[string]*seen{}, unknown: map[string]int{}, names: map[string]bool{}}
	for _, h := range hide {
		if h = strings.ToLower(strings.TrimSpace(h)); h != "" {
			r.hide = append(r.hide, h)
		}
	}
	return r
}

// Add adds what was gathered of one owner.
func (r *Report) Add(d *Data) {
	r.owners++
	for p, shapes := range d.places {
		s := r.places[p]
		if s == nil {
			s = &seen{shapes: map[string]int{}}
			r.places[p] = s
		}
		s.owners++
		for shape := range shapes {
			s.shapes[shape]++
		}
	}
	for w := range d.unknown {
		r.unknown[w]++
	}
	maps.Copy(r.names, d.names)
}

// Owners is the number of owners so far.
func (r *Report) Owners() int { return r.owners }

// Note adds a line of our own, with the share of n in all.
func (r *Report) Note(text string, n, all int) {
	r.notes = append(r.notes, note{text, share(n, all)})
}

// spelled reports whether an unknown word may be written out.
func (r *Report) spelled(w string) bool {
	if r.unknown[w] < Least {
		return false
	}
	l := strings.ToLower(w)
	for _, h := range r.hide {
		if strings.Contains(l, h) {
			return false
		}
	}
	for n := range r.names {
		if strings.Contains(l, n) {
			return false
		}
	}
	return true
}

var marked = regexp.MustCompile(unknownFrom + `([^` + unknownTo + `]*)` + unknownTo)

// Write writes the places in order, one on a line, each with its shapes. It
// ends with the notes.
func (r *Report) Write(w io.Writer) error {
	// Two unknown words that are not spelled look the same, and become one.
	spell := map[string]string{}
	for u := range r.unknown {
		if r.spelled(u) {
			spell[u] = `"` + u + `"`
		} else {
			spell[u] = "(another " + Length(len([]rune(u))) + ")"
		}
	}
	out := map[string]*seen{}
	for p, s := range r.places {
		p = marked.ReplaceAllStringFunc(p, func(m string) string { return spell[m[1:len(m)-1]] })
		p = strings.ReplaceAll(p, between, " > ")
		have := out[p]
		if have == nil {
			have = &seen{shapes: map[string]int{}}
			out[p] = have
		}
		have.owners = min(have.owners+s.owners, r.owners)
		for shape, n := range s.shapes {
			have.shapes[shape] = min(have.shapes[shape]+n, r.owners)
		}
	}
	first := ""
	for _, p := range slices.Sorted(maps.Keys(out)) {
		if f, _, _ := strings.Cut(p, " > "); f != first {
			first = f
			if _, err := fmt.Fprintln(w); err != nil {
				return err
			}
		}
		s := out[p]
		shapes := slices.Sorted(maps.Keys(s.shapes))
		slices.SortStableFunc(shapes, func(a, b string) int { return s.shapes[b] - s.shapes[a] })
		for i, shape := range shapes {
			if n := s.shapes[shape]; n < s.owners || len(shapes) > 1 {
				shapes[i] = shape + " (" + share(n, r.owners) + ")"
			}
		}
		line := p + " [" + share(s.owners, r.owners) + "]"
		if len(shapes) > 0 && !slices.Equal(shapes, []string{""}) {
			line += ": " + strings.Join(shapes, ", ")
		}
		if _, err := fmt.Fprintln(w, line); err != nil {
			return err
		}
	}
	if len(r.notes) > 0 {
		if _, err := fmt.Fprintln(w); err != nil {
			return err
		}
	}
	for _, n := range r.notes {
		if _, err := fmt.Fprintf(w, "%s: %s\n", n.text, n.share); err != nil {
			return err
		}
	}
	return nil
}

// Share says how many n of all are, without a number.
func Share(n, all int64) string { return share(int(n), int(all)) }

func share(n, all int) string {
	switch {
	case n <= 0:
		return "none"
	case n >= all:
		return "all"
	case 2*n > all:
		return "most"
	case 10*n > all:
		return "some"
	default:
		return "few"
	}
}

// Steps says how large n is, in powers of ten.
func Steps(n int64) string {
	if n <= 1 {
		return fmt.Sprint(max(n, 0))
	}
	low := int64(1)
	for n > low*10 && low < 1e17 {
		low *= 10
	}
	return thousands(low) + " to " + thousands(low*10)
}

func thousands(n int64) string {
	s := fmt.Sprint(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

// Length says how long a word is, in powers of two.
func Length(n int) string {
	switch {
	case n > 256:
		return "word of more than 256 letters"
	case n <= 1:
		return "word of 1 letter"
	}
	up := 2
	for up < n {
		up *= 2
	}
	return fmt.Sprintf("word of up to %d letters", up)
}
