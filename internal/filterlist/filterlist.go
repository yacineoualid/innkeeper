// SPDX-License-Identifier: AGPL-3.0-only

// Package filterlist is the list of requests to a site that looked like an attack
// (ADR-0040, decision 15), as ik-filter writes it and the agent reads it.
package filterlist

import (
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/netip"
	"os"
	"slices"
	"time"
	"unicode/utf8"

	"golang.org/x/sys/unix"
)

const (
	// Dir is where the lists are, each in a file of its own that has the site's ID.
	Dir = "/var/lib/innkeeper-filter"
	// MaxEntries and Kept are how many there are, and for how long.
	MaxEntries = 200
	Kept       = 7 * 24 * time.Hour
	// MaxFindings is how many an entry has.
	MaxFindings = 5
	maxFile     = 1 << 20
	// alike is how close together requests are that are counted in one entry.
	alike = time.Hour
)

// Entry is a request that looked like an attack, and those that were like it.
type Entry struct {
	// At is when the last one came.
	At     time.Time `json:"at"`
	From   string    `json:"from"`
	Method string    `json:"method"`
	Path   string    `json:"path"`
	// Refused says that the site did not see it.
	Refused bool      `json:"refused,omitempty"`
	Times   int       `json:"times"`
	Found   []Finding `json:"found"`
}

// Finding is why it looked like one.
type Finding struct {
	Rule  int    `json:"rule"`
	Where string `json:"where"`
}

// Like reports whether a request that came before is like this one.
func (e Entry) Like(before Entry) bool {
	return e.From == before.From && e.Path == before.Path && e.Method == before.Method && e.Refused == before.Refused &&
		slices.Equal(e.Found, before.Found) && e.At.Sub(before.At) < alike
}

// Read returns a site's list, newest first; none if there is none. The file is ik-filter's,
// which reads what strangers send: nothing in it is taken for granted.
func Read(dir, site string, now time.Time) ([]Entry, error) {
	root, err := os.OpenRoot(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	f, err := root.OpenFile(site+".json", os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	if fi, err := f.Stat(); err != nil || !fi.Mode().IsRegular() {
		return nil, errors.Join(errors.New("the list is no file"), err)
	}
	b, err := io.ReadAll(io.LimitReader(f, maxFile))
	if err != nil {
		return nil, err
	}
	var all []Entry
	if err := json.Unmarshal(b, &all); err != nil {
		return nil, err
	}
	all = slices.DeleteFunc(all, func(e Entry) bool { return !e.sound() || now.Sub(e.At) > Kept || e.At.Sub(now) > time.Minute })
	return all[:min(len(all), MaxEntries)], nil
}

func (e Entry) sound() bool {
	_, err := netip.ParseAddr(e.From)
	text := []string{e.Method, e.Path}
	for _, f := range e.Found {
		text = append(text, f.Where)
	}
	return err == nil && len(e.Found) > 0 && len(e.Found) <= MaxFindings && e.Times > 0 && !slices.ContainsFunc(text, func(s string) bool { return len(s) > 400 || !utf8.ValidString(s) })
}
