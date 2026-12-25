// SPDX-License-Identifier: AGPL-3.0-only

// Package release is what a release of Innkeeper says of itself, in its
// release.json (ADR-0033, decision 3). The release workflow writes it, and
// installations read it.
package release

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"

	"github.com/yacineoualid/innkeeper/internal/version"
)

const (
	// Repository is where Innkeeper's releases are, on GitHub.
	Repository = "yacineoualid/innkeeper"
	// File is its name among a release's files.
	File = "release.json"
	// MaxBytes is more than it has.
	MaxBytes = 512 << 10
	// MaxChanges is how many changes, and how many mended problems, it names.
	MaxChanges = 300

	maxText = 500
)

// The kinds of changes.
const (
	Breaking = "breaking" // something works in another way
	Feature  = "feature"
	Fix      = "fix"
)

// Release describes a release.
type Release struct {
	Version string `json:"version"`
	// Date is the day of its last commit, as 2026-12-25.
	Date string `json:"date"`
	// From is the oldest version over which it can be installed.
	From string `json:"from"`
	// Changes are those since the release before, the weightiest first.
	Changes []Change `json:"changes,omitempty"`
	// Security has every security problem that was mended up to this release,
	// the newest first.
	Security []Mended `json:"security,omitempty"`
}

// Change is one thing that a release changes.
type Change struct {
	Kind string `json:"kind"`
	Text string `json:"text"`
}

// Mended is a security problem, and the first version without it.
type Mended struct {
	Version string `json:"version"`
	Text    string `json:"text"`
}

// Parse reads the release.json of a version. What it says may be shown: lines
// are plain text, and not too long.
func Parse(data []byte, want string) (Release, error) {
	var r Release
	if len(data) > MaxBytes {
		return r, errors.New("release.json is too large")
	}
	if err := json.Unmarshal(data, &r); err != nil {
		return r, fmt.Errorf("release.json: %w", err)
	}
	if r.Version != want {
		return r, fmt.Errorf("release.json is of version %q, not %s", r.Version, want)
	}
	if !version.Valid(r.From) {
		return r, fmt.Errorf("release.json has no version from which it can be installed: %q", r.From)
	}
	if _, err := time.Parse(time.DateOnly, r.Date); err != nil {
		return r, fmt.Errorf("release.json has the date %q", r.Date)
	}
	var changes []Change
	for _, c := range r.Changes[:min(len(r.Changes), MaxChanges)] {
		switch c.Kind {
		case Breaking, Feature, Fix:
			changes = append(changes, Change{Kind: c.Kind, Text: plain(c.Text)})
		}
	}
	var security []Mended
	for _, m := range r.Security[:min(len(r.Security), MaxChanges)] {
		if version.Valid(m.Version) {
			security = append(security, Mended{Version: m.Version, Text: plain(m.Text)})
		}
	}
	r.Changes, r.Security = changes, security
	return r, nil
}

// Mends returns the security problems that an installation of a version still
// has, and this release has not.
func (r Release) Mends(installed string) []string {
	var out []string
	for _, m := range r.Security {
		if c, err := version.Compare(m.Version, installed); err == nil && c > 0 {
			out = append(out, m.Text)
		}
	}
	return out
}

// plain makes a text fit into a line.
func plain(s string) string {
	s = strings.Join(strings.FieldsFunc(strings.ToValidUTF8(s, "?"), func(r rune) bool { return !unicode.IsPrint(r) || r == ' ' }), " ")
	if r := []rune(s); len(r) > maxText {
		s = string(r[:maxText]) + "…"
	}
	return s
}
