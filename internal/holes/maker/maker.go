// SPDX-License-Identifier: AGPL-3.0-only

// Package maker makes the list of known holes in WordPress from the public CVE list (ADR-0089). Only the workflow that
// publishes the list runs it, or whoever wants to see whether it comes to the same.
package maker

import (
	"archive/tar"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"maps"
	"math"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/yacineoualid/innkeeper/internal/holes"
)

// Terms is what the CVE Program asks to be said with what comes from its list.
const Terms = "From the CVE List of the CVE Program (https://www.cve.org), sorted and shortened. CVE Usage: MITRE hereby grants you a perpetual, worldwide, " +
	"non-exclusive, no-charge, royalty-free, irrevocable copyright license to reproduce, prepare derivative works of, publicly display, publicly perform, " +
	"sublicense, and distribute Common Vulnerabilities and Exposures (CVE). Any copy you make for such purposes is authorized provided that you reproduce " +
	"MITRE's copyright designation and this license in any such copy. Copyright 1999-2027, The MITRE Corporation. CVE and the CVE logo are registered " +
	"trademarks of The MITRE Corporation. All of it is provided as is, without any warranty: https://www.cve.org/Legal/TermsOfUse"

// maxRecord is more than an entry has.
const maxRecord = 16 << 20

// Maker makes the list.
type Maker struct {
	// Names are what WordPress.org has.
	Names *Names
	// Safe are the versions of WordPress without a known hole.
	Safe []string
	// Newest asks WordPress.org for the newest version of a plugin or theme now; "" if it is not there. Names may be a
	// day old, and a hole may be closed by what came out since. nil asks nobody.
	Newest func(ctx context.Context, kind holes.Kind, folder string) (string, error)
	// Now is the clock.
	Now time.Time

	// Ways counts how each hole was given to a plugin.
	Ways map[string]int
}

// entry is one plugin or theme in an entry of the CVE list.
type entry struct {
	hole      holes.Hole
	title     string
	kind      holes.Kind
	folder    string
	links     []string
	alone     bool
	way       string
	published time.Time
}

// Make reads the CVE list, as git archive writes it, and returns what is in it about WordPress.
func (m *Maker) Make(ctx context.Context, archive io.Reader, of string) (*holes.List, error) {
	out := &holes.List{
		Format: holes.Format, Made: m.Now.UTC().Truncate(time.Second), Of: of, Terms: Terms, Core: holes.Core{Safe: m.Safe},
		Plugins: map[string]holes.Entry{}, Themes: map[string]holes.Entry{}, Titles: map[string][]holes.Hole{},
	}
	var all []*entry
	t := tar.NewReader(archive)
	for {
		h, err := t.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("read the CVE list: %w", err)
		}
		if name := path.Base(h.Name); h.Typeflag != tar.TypeReg || !strings.HasPrefix(name, "CVE-") || !strings.HasSuffix(name, ".json") {
			continue
		}
		b, err := io.ReadAll(io.LimitReader(t, maxRecord))
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", h.Name, err)
		}
		if !about(b) {
			continue
		}
		r := &record{}
		if err := json.Unmarshal(b, r); err != nil {
			// One that cannot be read must not stop all others. Their number is looked at.
			m.count("cannot be read")
			continue
		}
		more, core := m.read(r)
		all, out.Core.Holes = append(all, more...), append(out.Core.Holes, core...)
	}
	if err := m.place(ctx, all); err != nil {
		return nil, err
	}
	for _, e := range all {
		m.count(e.way)
		to, names := out.Plugins, m.Names.Plugins
		switch {
		case e.folder == "":
			if t := holes.Title(e.title); t != "" {
				out.Titles[t] = append(out.Titles[t], e.hole)
			}
			continue
		case e.kind == holes.Theme:
			to, names = out.Themes, m.Names.Themes
		}
		to[e.folder] = holes.Entry{Newest: names[e.folder].Newest, Holes: append(to[e.folder].Holes, e.hole)}
		if t := holes.Title(e.title); e.hole.Elsewhere && t != "" {
			// A paid edition may have a folder of its own.
			out.Titles[t] = append(out.Titles[t], e.hole)
		}
	}
	// The newest first, so that the same CVE list makes the same list.
	sorted := func(h []holes.Hole) {
		slices.SortStableFunc(h, func(a, b holes.Hole) int {
			return cmp.Or(cmp.Compare(len(b.CVE), len(a.CVE)), cmp.Compare(b.CVE, a.CVE))
		})
	}
	sorted(out.Core.Holes)
	for _, m := range []map[string]holes.Entry{out.Plugins, out.Themes} {
		for _, e := range m {
			sorted(e.Holes)
		}
	}
	for _, h := range out.Titles {
		sorted(h)
	}
	return out, nil
}

func (m *Maker) count(way string) {
	if m.Ways == nil {
		m.Ways = map[string]int{}
	}
	m.Ways[way]++
}

// firms look for holes in WordPress, and enter what they find. Of others, we only take what names WordPress.org.
var firms = map[string]bool{"Patchstack": true, "Wordfence": true, "WPScan": true}

// about reports whether an entry may have to do with WordPress, before it is read.
func about(b []byte) bool {
	for _, w := range []string{"ordpress", "atchstack", "ordfence", "WPScan", "ORDPRESS", "ordPress"} {
		if bytes.Contains(b, []byte(w)) {
			return true
		}
	}
	return false
}

// read takes an entry apart: into plugins and themes, and holes of WordPress itself.
func (m *Maker) read(r *record) (out []*entry, core []holes.Hole) {
	number, ok := strings.CutPrefix(r.Meta.ID, "CVE-")
	if !ok || r.Meta.State != "PUBLISHED" {
		return nil, nil
	}
	h := holes.Hole{CVE: number, What: r.what(), Used: r.used()}
	h.Who, h.Click = r.who()
	if p := r.points(); p != nil && p.Score > 0 && p.Score <= 10 {
		h.Points = int(math.Round(p.Score * 10))
	}
	links, kind := r.links()
	for _, a := range r.Containers.CNA.Affected {
		title := strings.TrimSpace(html.UnescapeString(a.Product))
		at := strings.ToLower(a.Collection)
		ours := firms[r.Meta.By] || strings.Contains(at, "wordpress.org/") || len(links) > 0
		if !ours && !isCore(a) {
			continue
		}
		h.In = a.ranges()
		if len(h.In) == 0 {
			m.count("names no versions")
			continue
		}
		if isCore(a) {
			core = append(core, h)
			continue
		}
		e := &entry{hole: h, title: title, kind: kind, links: links, alone: len(r.Containers.CNA.Affected) == 1, published: r.published()}
		switch {
		case strings.Contains(at, "/themes"):
			e.kind = holes.Theme
		case strings.Contains(at, "/plugins"):
			e.kind = holes.Plugin
		}
		if f := strings.ToLower(strings.TrimSpace(a.Package)); folder.MatchString(f) {
			e.folder, e.way = f, "named"
		}
		out = append(out, e)
	}
	return out, core
}

func isCore(a affected) bool {
	switch strings.ToLower(strings.TrimSpace(a.Product)) {
	case "wordpress", "wordpress core", "wordpress-develop":
		return a.Package == "" || strings.HasPrefix(strings.ToLower(a.Package), "wordpress")
	}
	return false
}

var folder = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,99}$`)

const inLink = `([a-zA-Z0-9][a-zA-Z0-9._-]{0,99})`

// leads are the links that name a folder. The first group says which kind it is, if the link does.
var leads = []*regexp.Regexp{
	regexp.MustCompile(`\b(plugin|theme)s\.trac\.wordpress\.org/browser/` + inLink + `(?:[/?#]|$)`),
	regexp.MustCompile(`\b(plugin|theme)s\.trac\.wordpress\.org/changeset/[0-9]+/` + inLink + `(?:[/?#]|$)`),
	regexp.MustCompile(`\b(plugin|theme)s\.trac\.wordpress\.org/[^ ]*?[?&](?:new|old)=[^&]*?(?:%40|@)` + inLink + `(?:%2F|/)`),
	regexp.MustCompile(`\b(plugin|theme)s\.trac\.wordpress\.org/[^ ]*?[?&](?:new|old)_path=(?:%2F|/)` + inLink + `(?:%2F|/)`),
	regexp.MustCompile(`\b(plugin|theme)s\.svn\.wordpress\.org/` + inLink + `(?:[/?#]|$)`),
	regexp.MustCompile(`\bwordpress\.org/(?:support/)?(plugin|theme)s?/` + inLink + `(?:[/?#]|$)`),
	regexp.MustCompile(`\bpatchstack\.com/database/(?:wordpress|vulnerability)/(plugin|theme)/` + inLink + `/`),
}

// notFolders are words that stand in links where a folder's name does.
var notFolders = map[string]bool{"tags": true, "trunk": true, "branches": true, "plugins": true, "themes": true, "browser": true, "changeset": true, "log": true, "search": true, "developers": true, "advanced": true}

// links returns the folders that an entry's links name, the most named first, and which kind they say it is.
func (r *record) links() ([]string, holes.Kind) {
	n := map[string]int{}
	plugins, themes := 0, 0
	for _, ref := range r.Containers.CNA.References {
		for _, l := range leads {
			for _, f := range l.FindAllStringSubmatch(ref.URL, -1) {
				name := strings.ToLower(f[2])
				if notFolders[name] || strings.Trim(name, "0123456789.") == "" {
					continue
				}
				n[name]++
				if f[1] == "theme" {
					themes++
				} else {
					plugins++
				}
			}
		}
	}
	kind := holes.Kind(0)
	switch {
	case themes > plugins:
		kind = holes.Theme
	case plugins > 0:
		kind = holes.Plugin
	}
	return slices.SortedFunc(maps.Keys(n), func(a, b string) int { return cmp.Or(cmp.Compare(n[b], n[a]), cmp.Compare(a, b)) }), kind
}

// settled is how old a hole is at least for which nobody asks WordPress.org again.
const settled = 7 * 24 * time.Hour

// place finds out which plugin or theme each is about.
func (m *Maker) place(ctx context.Context, all []*entry) error {
	// What the sure ones call a folder helps with the others.
	known := map[string]map[string]int{}
	note := func(e *entry, folder string, weight int) {
		t := holes.Title(e.title)
		if known[t] == nil {
			known[t] = map[string]int{}
		}
		known[t][folder] += weight
	}
	for _, e := range all {
		switch {
		case e.folder != "":
			note(e, e.folder, 3)
		case e.alone && len(e.links) == 1:
			note(e, e.links[0], 1)
		}
	}
	titles := m.Names.titles()
	for _, e := range all {
		if e.folder == "" {
			m.guess(e, titles[holes.Title(e.title)], known[holes.Title(e.title)])
		}
		if e.folder == "" {
			e.way = "by title only"
			continue
		}
		m.kind(e)
		if err := m.edition(ctx, e); err != nil {
			return err
		}
	}
	return nil
}

// guess takes the surest way that there is: one link, one title at WordPress.org, what others with this title are about.
func (m *Maker) guess(e *entry, at []string, known map[string]int) {
	lower := strings.ToLower(e.title)
	switch most, only := leading(known); {
	case e.alone && len(e.links) == 1:
		e.folder, e.way = e.links[0], "one link"
	case len(at) == 1:
		e.folder, e.way = at[0], "title at WordPress.org"
	case len(at) > 1 && len(e.links) > 0 && slices.Contains(at, e.links[0]):
		e.folder, e.way = e.links[0], "title at WordPress.org"
	case only:
		e.folder, e.way = most, "title of others"
	case m.Names.has(lower):
		e.folder, e.way = lower, "title is a folder"
	}
}

// leading returns the folder that most are about, if it is twice as often as the next.
func leading(known map[string]int) (string, bool) {
	all := slices.SortedFunc(maps.Keys(known), func(a, b string) int { return cmp.Or(cmp.Compare(known[b], known[a]), cmp.Compare(a, b)) })
	if len(all) == 0 || len(all) > 1 && known[all[0]] < 2*known[all[1]] {
		return "", false
	}
	return all[0], true
}

// kind says whether it is a plugin or a theme, where the entry does not.
func (m *Maker) kind(e *entry) {
	_, plugin := m.Names.Plugins[e.folder]
	_, theme := m.Names.Themes[e.folder]
	switch {
	case e.kind != 0:
	case theme && !plugin, !plugin && strings.Contains(strings.ToLower(e.title), "theme"):
		e.kind = holes.Theme
	default:
		e.kind = holes.Plugin
	}
}

// edition finds holes of paid editions: in a version that the plugin never had at WordPress.org.
func (m *Maker) edition(ctx context.Context, e *entry) error {
	names := m.Names.Plugins
	if e.kind == holes.Theme {
		names = m.Names.Themes
	}
	n, there := names[e.folder]
	if !there || n.Newest == "" || !beyond(e.hole, n.Newest) {
		return nil
	}
	if m.Newest != nil && m.Now.Sub(e.published) < settled {
		v, err := m.Newest(ctx, e.kind, e.folder)
		if err != nil {
			return err
		}
		if v == "" || !beyond(e.hole, v) {
			return nil
		}
	}
	e.hole.Elsewhere = true
	m.count("of another edition")
	return nil
}

// beyond reports whether a hole goes up to a version that is newer than the newest.
func beyond(h holes.Hole, newest string) bool {
	return slices.ContainsFunc(h.In, func(r holes.Range) bool {
		end := cmp.Or(r.Fixed, r.To)
		return end != "" && holes.Compare(end, newest) > 0
	})
}
