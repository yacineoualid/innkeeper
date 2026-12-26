// SPDX-License-Identifier: AGPL-3.0-only

package filter

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/yacineoualid/innkeeper/internal/attackfilter"
	"github.com/yacineoualid/innkeeper/internal/filterlist"
)

// Lists keep what looked like an attack, for each site (decision 15).
type Lists struct {
	Dir string
	// Now is the clock; nil means time.Now.
	Now func() time.Time

	mu    sync.Mutex
	sites map[string]*list
}

type list struct {
	entries []filterlist.Entry
	changed bool
	// quiet counts flushes without a change. One that nobody adds to is not kept in memory.
	quiet int
}

var siteID = regexp.MustCompile(`^[0-9a-f-]{36}$`)

func (l *Lists) now() time.Time {
	if l.Now != nil {
		return l.Now()
	}
	return time.Now()
}

// Add notes a request. One that is like the last ones from there only counts.
func (l *Lists) Add(q *attackfilter.Question, found []Finding) {
	if !siteID.MatchString(q.Site) {
		return
	}
	e := filterlist.Entry{At: l.now().UTC().Truncate(time.Second), From: q.From, Method: short(q.Method, 20), Path: short(cleanPath(q.URI), 300), Refused: q.Refuse, Times: 1}
	for _, f := range found[:min(len(found), filterlist.MaxFindings)] {
		e.Found = append(e.Found, filterlist.Finding{Rule: f.Rule, Where: f.Where})
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.sites == nil {
		l.sites = map[string]*list{}
	}
	s := l.sites[q.Site]
	if s == nil {
		s = &list{}
		s.entries, _ = filterlist.Read(l.Dir, q.Site, l.now()) // without the old ones, if they cannot be read
		l.sites[q.Site] = s
	}
	s.changed, s.quiet = true, 0
	if i := slices.IndexFunc(s.entries, e.Like); i >= 0 {
		e.Times += s.entries[i].Times
		s.entries = slices.Delete(s.entries, i, i+1)
	}
	s.entries = append([]filterlist.Entry{e}, s.entries...)
	s.entries = s.entries[:min(len(s.entries), filterlist.MaxEntries)]
}

func short(s string, most int) string {
	s = strings.ToValidUTF8(s, "?")
	if len(s) > most {
		s = strings.ToValidUTF8(s[:most], "") + "…"
	}
	return s
}

// Flush writes the lists that changed.
func (l *Lists) Flush() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	var errs []error
	for id, s := range l.sites {
		if !s.changed {
			if s.quiet++; s.quiet > 12 {
				delete(l.sites, id)
			}
			continue
		}
		b, err := json.Marshal(s.entries)
		if err == nil {
			err = write(filepath.Join(l.Dir, id+".json"), b)
		}
		if err != nil {
			errs = append(errs, err)
			continue
		}
		s.changed = false
	}
	return errors.Join(errs...)
}

func write(name string, b []byte) error {
	made := name + ".new"
	if err := os.Remove(made); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := os.WriteFile(made, b, 0o600); err != nil {
		return err
	}
	return os.Rename(made, name)
}
