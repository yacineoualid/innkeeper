// SPDX-License-Identifier: AGPL-3.0-only

// Package holes knows which versions of WordPress, its plugins and its themes have a known hole (ADR-0089). The list
// of them is made from the public CVE list by a workflow of this repository (package maker). Each installation loads
// all of it, and compares by itself what its sites have.
package holes

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"slices"
	"strings"
	"time"
	"unicode"
)

const (
	// Format is the one that this version reads. Another one may mean something else by the same words.
	Format = 1
	// File is the list's name where it is published, and Signature that of the word who made it.
	File, Signature = "holes.json.gz", "holes.json.gz.sigstore.json"
	// MaxPacked and maxPlain are more than a list has, packed and not.
	MaxPacked = 16 << 20
	maxPlain  = 128 << 20
)

// OldAfter is when a list is so old that holes may be missing.
const OldAfter = 3 * 24 * time.Hour

// Who can use a hole.
type Who string

// By how much they need before.
const (
	// Anyone needs nothing.
	Anyone Who = "anyone"
	// Account is somebody with any account, such as a customer of a shop.
	Account Who = "account"
	// Writer may write in the site, such as a contributor or an author.
	Writer Who = "writer"
	// Login has an account, and nobody says which kind it has to be.
	Login Who = "login"
	// Admin runs the site, or a part of it.
	Admin Who = "admin"
)

// What somebody can do with a hole.
type What string

// From the worst to the least.
const (
	Runs     What = "runs"     // run programs of their own in the site
	Takes    What = "takes"    // get in as somebody else, or get more rights
	Database What = "database" // read or change the database
	Files    What = "files"    // read, change or delete files
	Scripts  What = "scripts"  // put scripts into pages, which act as whoever opens them
	Rights   What = "rights"   // do what only others may
	Sees     What = "sees"     // see what is not for them
	Tricks   What = "tricks"   // have somebody who is signed in do something by a link
	Calls    What = "calls"    // have the server ask other servers
	Leads    What = "leads"    // lead visitors elsewhere
)

// Hole is one of them, in one plugin or theme, or in WordPress.
type Hole struct {
	// CVE is its number, such as 2026-48888.
	CVE string `json:"n"`
	// In are the versions that have it.
	In []Range `json:"v"`
	// Who can use it; empty if nobody says.
	Who Who `json:"w,omitempty"`
	// Click says that somebody with more rights has to open a page or a link for it.
	Click bool `json:"c,omitempty"`
	// What they can do; empty if nobody says.
	What What `json:"d,omitempty"`
	// Points is how bad it is, from 0 to 100; 0 if nobody says.
	Points int `json:"p,omitempty"`
	// Used says that it is known that somebody breaks into sites by it.
	Used bool `json:"u,omitempty"`
	// Elsewhere says that it is not in what WordPress.org has under this name, but in an edition that one gets
	// elsewhere, such as a paid one, which counts its versions differently.
	Elsewhere bool `json:"e,omitempty"`
}

// Range are versions: from From on, or from the first if it is empty, up to To, and before Fixed. One of To and Fixed
// is enough. If neither is there, no version closes it yet.
type Range struct {
	From, To, Fixed string
}

// MarshalJSON writes it short, as there are many of them.
func (r Range) MarshalJSON() ([]byte, error) { return json.Marshal([3]string{r.From, r.To, r.Fixed}) }

// UnmarshalJSON reads that.
func (r *Range) UnmarshalJSON(b []byte) error {
	var v [3]string
	if err := json.Unmarshal(b, &v); err != nil {
		return err
	}
	r.From, r.To, r.Fixed = v[0], v[1], v[2]
	return nil
}

// Has reports whether a version is among them.
func (r Range) Has(version string) bool {
	return (r.From == "" || Compare(r.From, version) <= 0) &&
		(r.Fixed == "" || Compare(version, r.Fixed) < 0) &&
		(r.To == "" || Compare(version, r.To) <= 0)
}

// Has reports whether a version has the hole.
func (h Hole) Has(version string) bool {
	return version != "" && slices.ContainsFunc(h.In, func(r Range) bool { return r.Has(version) })
}

// List is all that is known.
type List struct {
	Format int       `json:"format"`
	Made   time.Time `json:"made"`
	// Of is the state of the CVE list that it was made from, and Terms what its makers ask to be said.
	Of    string `json:"of"`
	Terms string `json:"terms"`
	Core  Core   `json:"wordpress"`
	// Plugins and Themes are by their folder's name.
	Plugins map[string]Entry `json:"plugins"`
	Themes  map[string]Entry `json:"themes"`
	// Titles are those of which only the title is known, as Title writes it.
	Titles map[string][]Hole `json:"titles"`
}

// Entry is a plugin or a theme with its holes.
type Entry struct {
	// Newest is the newest version at WordPress.org; empty if it is not there.
	Newest string `json:"v,omitempty"`
	Holes  []Hole `json:"h"`
}

// Core is about WordPress itself.
type Core struct {
	// Safe are the versions without a known hole, as WordPress.org says. It closes holes in older ones, too, so the
	// numbers alone do not tell.
	Safe  []string `json:"safe"`
	Holes []Hole   `json:"holes"`
}

// ErrFormat says that a list is in a form that this version does not know.
var ErrFormat = errors.New("the list of known holes is in a newer form: update Innkeeper")

// Read reads a list as it is published.
func Read(packed []byte) (*List, error) {
	if len(packed) > MaxPacked {
		return nil, errors.New("the list of known holes is too large")
	}
	z, err := gzip.NewReader(bytes.NewReader(packed))
	if err != nil {
		return nil, fmt.Errorf("unpack the list of known holes: %w", err)
	}
	plain, err := io.ReadAll(io.LimitReader(z, maxPlain+1))
	if err != nil {
		return nil, fmt.Errorf("unpack the list of known holes: %w", err)
	}
	if len(plain) > maxPlain {
		return nil, errors.New("the list of known holes is too large")
	}
	l := &List{}
	if err := json.Unmarshal(plain, l); err != nil {
		return nil, fmt.Errorf("read the list of known holes: %w", err)
	}
	if l.Format != Format {
		return nil, ErrFormat
	}
	if l.Made.IsZero() || len(l.Plugins) == 0 || len(l.Core.Safe) == 0 {
		return nil, errors.New("the list of known holes is not whole")
	}
	return l, nil
}

// Pack writes a list as it is published. The same list is the same bytes.
func (l *List) Pack() ([]byte, error) {
	plain, err := json.Marshal(l)
	if err != nil {
		return nil, err
	}
	var b bytes.Buffer
	z, err := gzip.NewWriterLevel(&b, gzip.BestCompression)
	if err != nil {
		return nil, err
	}
	if _, err := z.Write(plain); err != nil {
		return nil, err
	}
	if err := z.Close(); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// Count is how many holes it has.
func (l *List) Count() int {
	n := len(l.Core.Holes)
	for _, m := range []map[string]Entry{l.Plugins, l.Themes} {
		for _, e := range m {
			n += len(e.Holes)
		}
	}
	for _, h := range l.Titles {
		n += len(h)
	}
	return n
}

// Kind is what something is.
type Kind int

// The kinds.
const (
	Plugin Kind = iota + 1
	Theme
)

// Item is a plugin or a theme in a site.
type Item struct {
	Kind Kind
	// Folder is its name, and Title what it calls itself.
	Folder, Title, Version string
	// Newest is the newest version at WordPress.org, if the site knows a newer one than the list.
	Newest string
	// Unlisted says that WordPress.org does not have it, as far as anybody here has asked.
	Unlisted bool
}

// In returns the holes that something has, the worst first.
func (l *List) In(i Item) []Hole {
	all := l.Plugins
	if i.Kind == Theme {
		all = l.Themes
	}
	e := all[strings.ToLower(i.Folder)]
	newest := e.Newest
	if Compare(i.Newest, newest) > 0 {
		newest = i.Newest
	}
	// What is newer than the newest at WordPress.org, or is not there, was got elsewhere.
	elsewhere := i.Unlisted || newest == "" || Compare(i.Version, newest) > 0
	var out []Hole
	take := func(list []Hole) {
		for _, h := range list {
			if (!h.Elsewhere || elsewhere) && h.Has(i.Version) && !slices.ContainsFunc(out, func(o Hole) bool { return o.CVE == h.CVE }) {
				out = append(out, h)
			}
		}
	}
	take(e.Holes)
	// Titles at WordPress.org led to a folder already. Another plugin there may have the same one.
	if t := Title(i.Title); t != "" && i.Unlisted {
		take(l.Titles[t])
	}
	slices.SortStableFunc(out, worst)
	return out
}

// InCore returns the holes that a version of WordPress has, the worst first. safe is false if WordPress.org says that
// it has some, of which there may be none in the list.
func (l *List) InCore(version string) (found []Hole, safe bool) {
	if version == "" || slices.ContainsFunc(l.Core.Safe, func(s string) bool { return Compare(s, version) <= 0 && sameBranch(s, version) }) || l.newerThanAll(version) {
		return nil, true
	}
	for _, h := range l.Core.Holes {
		if h.Has(version) {
			found = append(found, h)
		}
	}
	slices.SortStableFunc(found, worst)
	return found, false
}

// newerThanAll is so for a version that came out since the list was made, and for one that is being tried.
func (l *List) newerThanAll(version string) bool {
	return !slices.ContainsFunc(l.Core.Safe, func(s string) bool { return Compare(s, version) >= 0 })
}

// sameBranch is so for 7.1.2 and 7.1.5: WordPress closes holes by the last of the numbers.
func sameBranch(a, b string) bool {
	x, y := parts(a), parts(b)
	return partAt(x, 0) == partAt(y, 0) && partAt(x, 1) == partAt(y, 1)
}

// Grade is how urgent a hole is, as with advice (ADR-0041).
type Grade int

// From the least to the most.
const (
	// Better is for what only administrators can use, or what does little.
	Better Grade = iota + 1
	// Soon is for what needs an account, or a click of somebody's.
	Soon
	// Now is for what anybody can use, and is bad, or is being used.
	Now
)

const (
	badPoints    = 70
	littlePoints = 40
)

// Grade says how urgent it is. In a shop, or where else everybody gets an account, customers says so.
func (h Hole) Grade(customers bool) Grade {
	bad := h.Points >= badPoints && !h.Click
	switch {
	case h.Used, bad && h.Who == Anyone, bad && h.Who == Account && customers:
		return Now
	case h.Who == Admin, h.Points > 0 && h.Points < littlePoints:
		return Better
	}
	return Soon
}

// worst sorts what is used first, then by who can use it, and by the points.
func worst(a, b Hole) int {
	order := func(h Hole) int {
		n := 0
		if h.Used {
			n += 1000
		}
		switch h.Who {
		case Anyone:
			n += 200
		case Account:
			n += 100
		case Admin:
			n -= 200
		}
		if h.Click {
			n -= 60
		}
		return n + h.Points
	}
	return order(b) - order(a)
}

// Title is how titles are compared: in small letters, without signs, and without the words that some leave out.
func Title(s string) string {
	words := strings.FieldsFunc(strings.ToLower(html.UnescapeString(s)), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	words = slices.DeleteFunc(words, func(w string) bool { return w == "wordpress" || w == "plugin" || w == "theme" })
	return strings.Join(words, " ")
}
