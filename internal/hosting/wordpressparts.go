// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"google.golang.org/protobuf/proto"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/holes"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// What each WordPress is made of, and the known holes in it (ADR-0089). Servers report it with the nightly look at the files, and it is
// read anew whenever somebody looks at a WordPress, and after its updates. It is compared here, with the list that keeper.Keeper has.

const (
	partCore, partPlugin, partTheme = "core", "plugin", "theme"
	// maxTitle is how much of a title is kept. Plugins write their own.
	maxTitle = 120
	// maxParts is more than a WordPress has.
	maxParts = 500
)

// wpPart is WordPress itself, a plugin or a theme in a site.
type wpPart struct {
	kind, folder, title, version, newest string
	// asked says that somebody asked WordPress.org about it, and unlisted and gone what it said.
	asked, unlisted, gone bool
	// active is nil if nobody knows.
	active *bool
}

// KnownHole is a hole as it is kept with a part: what the list says of it, and how urgent it is there.
type KnownHole struct {
	holes.Hole
	Grade holes.Grade `json:"g"`
}

// verdict is what the comparison says of a part.
type verdict struct {
	holes  []KnownHole
	grade  holes.Grade
	closes bool
}

// compareParts looks up the holes of all parts of a site. With no list, there are none.
func compareParts(l *holes.List, parts []wpPart) []verdict {
	out := make([]verdict, len(parts))
	if l == nil {
		return out
	}
	customers := slices.ContainsFunc(parts, func(p wpPart) bool {
		return p.kind == partPlugin && holes.Customers(p.folder) && (p.active == nil || *p.active)
	})
	for i, p := range parts {
		has := func(version string) []holes.Hole {
			switch p.kind {
			case partCore:
				found, safe := l.InCore(version)
				if !safe && len(found) == 0 {
					// WordPress.org knows of one, and the list does not say which.
					found = []holes.Hole{{}}
				}
				return found
			case partTheme:
				return l.In(holes.Item{Kind: holes.Theme, Folder: p.folder, Title: p.title, Version: version, Newest: p.newest, Unlisted: p.unlisted})
			}
			return l.In(holes.Item{Kind: holes.Plugin, Folder: p.folder, Title: p.title, Version: version, Newest: p.newest, Unlisted: p.unlisted})
		}
		v := &out[i]
		for _, h := range has(p.version) {
			g := h.Grade(customers)
			if p.active != nil && !*p.active && p.kind == partPlugin {
				// Nearly all holes of a plugin that is turned off are closed.
				g = holes.Better
			}
			v.holes, v.grade = append(v.holes, KnownHole{h, g}), max(v.grade, g)
		}
		slices.SortStableFunc(v.holes, func(a, b KnownHole) int { return int(b.Grade) - int(a.Grade) })
		v.closes = len(v.holes) > 0 && p.newest != "" && len(has(p.newest)) == 0
	}
	return out
}

// fromReport are the parts of the WordPress of each site, by its name, in what a server reported of a project.
func fromReport(r *agentv1.FileCheckReport) map[string][]wpPart {
	kinds := map[agentv1.PublishedKind]string{
		agentv1.PublishedKind_PUBLISHED_KIND_WORDPRESS: partCore, agentv1.PublishedKind_PUBLISHED_KIND_PLUGIN: partPlugin, agentv1.PublishedKind_PUBLISHED_KIND_THEME: partTheme,
	}
	out := map[string][]wpPart{}
	for _, i := range r.GetItems() {
		// A WordPress in a folder of a site is none of the panel's.
		dir := strings.Split(path.Clean(i.GetRoot()), "/")
		if len(dir) != 3 || dir[0] != "sites" || dir[2] != "public" || kinds[i.GetKind()] == "" {
			continue
		}
		p := wpPart{
			kind: kinds[i.GetKind()], folder: i.GetSlug(), title: i.GetTitle(), version: i.GetVersion(), asked: true, gone: i.GetGone(),
			unlisted: i.GetKind() != agentv1.PublishedKind_PUBLISHED_KIND_WORDPRESS && i.GetNewest() == "" && !i.GetGone() && !i.GetCompared(),
		}
		if holes.Compare(i.GetNewest(), i.GetVersion()) > 0 {
			p.newest = i.GetNewest()
		}
		out[dir[1]] = append(out[dir[1]], p)
	}
	return out
}

// fromAnswer are the parts of a WordPress that its server has just read.
func fromAnswer(got *agentv1.ReadWordPressResponse) []wpPart {
	out := []wpPart{{kind: partCore, version: got.GetVersion(), newest: got.GetNewVersion()}}
	add := func(kind string, all []*agentv1.WordPressExtension) {
		for _, e := range all {
			p := wpPart{kind: kind, folder: e.GetName(), title: e.GetTitle(), version: e.GetVersion(), newest: e.GetNewVersion()}
			if got.GetError() == "" {
				// Without the site's own code, WordPress does not know what is turned on.
				p.active = new(e.GetActive())
			}
			out = append(out, p)
		}
	}
	add(partPlugin, got.GetPlugins())
	add(partTheme, got.GetThemes())
	return out
}

func (s *Service) holeList(ctx context.Context) (*holes.List, error) {
	if s.cfg.Holes == nil {
		return nil, nil
	}
	return s.cfg.Holes(ctx)
}

// tidy makes sure that what plugins say of themselves is one short line, and that no two parts are the same.
func tidy(parts []wpPart) []wpPart {
	there := map[partKey]bool{}
	out := make([]wpPart, 0, min(len(parts), maxParts))
	for _, p := range parts {
		line := func(s string, most int) string {
			s = strings.Map(func(r rune) rune {
				if unicode.IsControl(r) && !unicode.IsSpace(r) {
					return -1
				}
				return r
			}, strings.ToValidUTF8(s, ""))
			r := []rune(strings.Join(strings.Fields(s), " "))
			return string(r[:min(len(r), most)])
		}
		p.title, p.version, p.newest = line(p.title, maxTitle), line(p.version, 40), line(p.newest, 40)
		k := partKey{p.kind, p.folder}
		if there[k] || len(out) == maxParts || p.folder != line(p.folder, 100) || (p.folder == "") != (p.kind == partCore) {
			continue
		}
		there[k] = true
		out = append(out, p)
	}
	return out
}

// takeParts keeps what a site's WordPress was made of at a time, with the holes in it, unless somebody has read it since.
func (s *Service) takeParts(ctx context.Context, siteID uuid.UUID, at time.Time, parts []wpPart) error {
	l, err := s.holeList(ctx)
	if err != nil {
		return err
	}
	parts = tidy(parts)
	return s.store.Tx(ctx, func(q *db.Queries) error {
		n, err := q.SetWordPressSite(ctx, db.SetWordPressSiteParams{SiteID: siteID, ReadAt: at, ComparedWith: madeAt(l)})
		if err != nil || n == 0 {
			return err
		}
		return s.writeParts(ctx, q, l, siteID, parts)
	})
}

func madeAt(l *holes.List) *time.Time {
	if l == nil {
		return nil
	}
	return new(l.Made)
}

type partKey struct{ kind, folder string }

// writeParts compares parts and writes them in place of those that are there. What only some who read them know stays.
func (s *Service) writeParts(ctx context.Context, q *db.Queries, l *holes.List, siteID uuid.UUID, parts []wpPart) error {
	rows, err := q.WordPressParts(ctx, siteID)
	if err != nil {
		return err
	}
	old := map[partKey]db.WordpressPart{}
	for _, r := range rows {
		old[partKey{r.Kind, r.Folder}] = r
	}
	for i, p := range parts {
		o, known := old[partKey{p.kind, p.folder}]
		if !known {
			continue
		}
		if p.active == nil {
			parts[i].active = boolOf(o.Active)
		}
		if !p.asked {
			parts[i].unlisted, parts[i].gone = o.Unlisted, o.Gone
		}
	}
	now := s.cfg.Now()
	for i, v := range compareParts(l, parts) {
		p := parts[i]
		k := partKey{p.kind, p.folder}
		o, known := old[k]
		delete(old, k)
		var since *time.Time
		if len(v.holes) > 0 {
			if since = o.OpenSince; since == nil {
				since = &now
			}
		}
		all, err := json.Marshal(v.holes)
		if err != nil {
			return err
		}
		if v.holes == nil {
			all = []byte("[]")
		}
		if known && o.Title == p.title && o.Version == p.version && o.Newest == p.newest && o.Unlisted == p.unlisted && o.Gone == p.gone && sameBool(boolOf(o.Active), p.active) &&
			o.Grade == int16(v.grade) && o.UpdateCloses == v.closes && slices.EqualFunc(holesOf(o.Holes), v.holes, sameHole) { //nolint:gosec // at most 3
			continue
		}
		if err := q.SetWordPressPart(ctx, db.SetWordPressPartParams{
			SiteID: siteID, Kind: p.kind, Folder: p.folder, Title: p.title, Version: p.version, Newest: p.newest, Unlisted: p.unlisted, Gone: p.gone, Active: boolTo(p.active),
			Grade: int16(v.grade), Holes: all, UpdateCloses: v.closes, OpenSince: since, //nolint:gosec // at most 3
		}); err != nil {
			return err
		}
	}
	for k := range maps.Keys(old) {
		if err := q.DeleteWordPressPart(ctx, db.DeleteWordPressPartParams{SiteID: siteID, Kind: k.kind, Folder: k.folder}); err != nil {
			return err
		}
	}
	return nil
}

func boolOf(b pgtype.Bool) *bool {
	if !b.Valid {
		return nil
	}
	return &b.Bool
}

func boolTo(b *bool) pgtype.Bool {
	if b == nil {
		return pgtype.Bool{}
	}
	return pgtype.Bool{Bool: *b, Valid: true}
}

func sameBool(a, b *bool) bool { return a == b || a != nil && b != nil && *a == *b }

func sameHole(a, b KnownHole) bool {
	return a.CVE == b.CVE && a.Grade == b.Grade && a.Who == b.Who && a.What == b.What && a.Click == b.Click && a.Points == b.Points && a.Used == b.Used
}

// holesOf reads the holes that are kept with a part.
func holesOf(raw []byte) []KnownHole {
	var out []KnownHole
	_ = json.Unmarshal(raw, &out) // it was written here
	return out
}

// takeReports keeps what servers have reported since the last time.
func (s *Service) takeReports(ctx context.Context) error {
	q := s.store.Queries()
	rows, err := q.WordPressReports(ctx, s.reportsTaken)
	if err != nil {
		return err
	}
	var errs []error
	for _, row := range rows {
		r := &agentv1.FileCheckReport{}
		if err := proto.Unmarshal(row.Report, r); err != nil {
			errs = append(errs, fmt.Errorf("read the report of project %s: %w", row.AccountID, err))
			continue
		}
		if r.GetLookedAt() != nil {
			if err := s.takeReport(ctx, row.AccountID, r); err != nil {
				return err // and begin with it the next time
			}
		}
		s.reportsTaken = row.ReportedAt
	}
	return errors.Join(errs...)
}

func (s *Service) takeReport(ctx context.Context, account uuid.UUID, r *agentv1.FileCheckReport) error {
	sites, err := s.store.Queries().SitesWithWordPress(ctx, account)
	if err != nil {
		return err
	}
	at, found := r.GetLookedAt().AsTime(), fromReport(r)
	for _, st := range sites {
		switch parts := found[st.Name]; {
		case st.ReadAt != nil && !st.ReadAt.Before(at):
		case len(parts) > 0:
			if err := s.takeParts(ctx, st.ID, at, parts); err != nil {
				return err
			}
		case st.ReadAt != nil:
			if err := s.store.Queries().DropWordPressSite(ctx, db.DropWordPressSiteParams{SiteID: st.ID, ReadAt: at}); err != nil {
				return err
			}
		}
	}
	return nil
}

// compareAll compares the sites anew that were compared with another list than the one that is there.
func (s *Service) compareAll(ctx context.Context) error {
	l, err := s.holeList(ctx)
	if err != nil || l == nil {
		return err
	}
	for {
		sites, err := s.store.Queries().WordPressesToCompare(ctx, madeAt(l))
		if err != nil || len(sites) == 0 {
			return err
		}
		for _, id := range sites {
			if err := s.compareSite(ctx, l, id); err != nil {
				return err
			}
		}
	}
}

func (s *Service) compareSite(ctx context.Context, l *holes.List, id uuid.UUID) error {
	return s.store.Tx(ctx, func(q *db.Queries) error {
		w, err := q.LockWordPressSite(ctx, id)
		if store.IsNotFound(err) {
			return nil
		}
		if err != nil {
			return err
		}
		rows, err := q.WordPressParts(ctx, id)
		if err != nil {
			return err
		}
		parts := make([]wpPart, len(rows))
		for i, r := range rows {
			parts[i] = wpPart{kind: r.Kind, folder: r.Folder, title: r.Title, version: r.Version, newest: r.Newest, unlisted: r.Unlisted, gone: r.Gone, active: boolOf(r.Active)}
		}
		if err := s.writeParts(ctx, q, l, id, parts); err != nil {
			return err
		}
		_, err = q.SetWordPressSite(ctx, db.SetWordPressSiteParams{SiteID: id, ReadAt: w.ReadAt, ComparedWith: madeAt(l)})
		return err
	})
}
