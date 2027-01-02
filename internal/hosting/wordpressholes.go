// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/timestamppb"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	"github.com/yacineoualid/innkeeper/internal/holes"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// What people hear of known holes in their WordPress sites (ADR-0089): on the page of a site, and by email.

const (
	// holesEvery is how often it is looked whether servers have reported something new.
	holesEvery = time.Minute
	// A hole that not everybody can use is told of once it has been open for so long, and then again and again.
	tellOpenAfter, tellAgainAfter = 14 * 24 * time.Hour, 7 * 24 * time.Hour
	// closeWithin is how long a hole that is closed by itself may be open before somebody hears of it.
	closeWithin = 2 * time.Hour
)

// HolesChanged has all sites compared with the list of known holes, as there is a new one.
func (s *Service) HolesChanged() {
	select {
	case s.holesWake <- struct{}{}:
	default:
	}
}

// watchHoles keeps what is known of each WordPress up to date, until ctx ends.
func (s *Service) watchHoles(ctx context.Context) {
	for {
		for _, step := range []struct {
			what string
			do   func(context.Context) error
		}{
			{"read what servers say of WordPress", s.takeReports}, {"compare the sites with the known holes", s.compareAll}, {"tell of known holes", s.tellOfHoles},
		} {
			if err := step.do(ctx); err != nil && ctx.Err() == nil {
				s.log.WarnContext(ctx, "could not "+step.what, "error", err)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-s.holesWake:
		case <-time.After(holesEvery):
		}
	}
}

// addHoles compares a WordPress that was just read, adds its holes to the answer, and keeps all of it. A copy is closed to visitors, and
// what it has comes from its site.
func (s *Service) addHoles(ctx context.Context, st db.GetSiteForSyncRow, got *agentv1.ReadWordPressResponse, out *hostingv1.WordPress) error {
	if out == nil || st.CopyOf != nil || out.GetVersion() == "" {
		return nil
	}
	l, err := s.holeList(ctx)
	if err != nil {
		return err
	}
	if err := s.takeParts(ctx, st.ID, s.cfg.Now(), fromAnswer(got)); err != nil {
		return err
	}
	if l == nil {
		return nil
	}
	out.HolesKnownAt = timestamppb.New(l.Made)
	rows, err := s.store.Queries().WordPressParts(ctx, st.ID)
	if err != nil {
		return err
	}
	has, gone := map[partKey]*hostingv1.WordPressHoles{}, map[partKey]bool{}
	for _, r := range rows {
		k := partKey{r.Kind, r.Folder}
		has[k], gone[k] = holesMessage(r.Holes, r.Grade, r.UpdateCloses), r.Gone
	}
	out.Holes = has[partKey{partCore, ""}]
	for kind, all := range map[string][]*hostingv1.WordPressExtension{partPlugin: out.GetPlugins(), partTheme: out.GetThemes()} {
		for _, e := range all {
			k := partKey{kind, e.GetName()}
			e.Holes, e.Gone = has[k], gone[k]
		}
	}
	return nil
}

var (
	holeUsers = map[holes.Who]hostingv1.WordPressHoleUser{
		holes.Anyone: hostingv1.WordPressHoleUser_WORD_PRESS_HOLE_USER_ANYONE, holes.Account: hostingv1.WordPressHoleUser_WORD_PRESS_HOLE_USER_ACCOUNT,
		holes.Writer: hostingv1.WordPressHoleUser_WORD_PRESS_HOLE_USER_WRITER, holes.Login: hostingv1.WordPressHoleUser_WORD_PRESS_HOLE_USER_LOGIN,
		holes.Admin: hostingv1.WordPressHoleUser_WORD_PRESS_HOLE_USER_ADMINISTRATOR,
	}
	holeUses = map[holes.What]hostingv1.WordPressHoleUse{
		holes.Runs: hostingv1.WordPressHoleUse_WORD_PRESS_HOLE_USE_RUNS, holes.Takes: hostingv1.WordPressHoleUse_WORD_PRESS_HOLE_USE_TAKES,
		holes.Database: hostingv1.WordPressHoleUse_WORD_PRESS_HOLE_USE_DATABASE, holes.Files: hostingv1.WordPressHoleUse_WORD_PRESS_HOLE_USE_FILES,
		holes.Scripts: hostingv1.WordPressHoleUse_WORD_PRESS_HOLE_USE_SCRIPTS, holes.Rights: hostingv1.WordPressHoleUse_WORD_PRESS_HOLE_USE_RIGHTS,
		holes.Sees: hostingv1.WordPressHoleUse_WORD_PRESS_HOLE_USE_SEES, holes.Tricks: hostingv1.WordPressHoleUse_WORD_PRESS_HOLE_USE_TRICKS,
		holes.Calls: hostingv1.WordPressHoleUse_WORD_PRESS_HOLE_USE_CALLS, holes.Leads: hostingv1.WordPressHoleUse_WORD_PRESS_HOLE_USE_LEADS,
	}
)

// holesMessage is what is kept of a part's holes as the API's; nil for none.
func holesMessage(raw []byte, grade int16, closes bool) *hostingv1.WordPressHoles {
	all := holesOf(raw)
	if len(all) == 0 {
		return nil
	}
	out := &hostingv1.WordPressHoles{Grade: hostingv1.WordPressHoleGrade(grade), UpdateCloses: closes}
	for _, h := range all {
		m := &hostingv1.WordPressHole{
			Grade: hostingv1.WordPressHoleGrade(h.Grade), Who: holeUsers[h.Who], Click: h.Click, What: holeUses[h.What], Points: float64(h.Points) / 10, Used: h.Used, //nolint:gosec // 1 to 3
		}
		if h.CVE != "" {
			m.Cve = "CVE-" + h.CVE
		}
		out.Holes = append(out.Holes, m)
	}
	return out
}

// PartName is how people know WordPress itself, a plugin or a theme.
func PartName(kind, folder, title string) string {
	if kind == partCore {
		return "WordPress"
	}
	return cmp.Or(title, folder)
}

// HolesSay is what the worst hole of a part lets somebody do, in a sentence without its end, and how many more there are.
func HolesSay(raw []byte) string {
	all := holesOf(raw)
	if len(all) == 0 {
		return ""
	}
	s := all[0].Says()
	if all[0].CVE == "" {
		s = "WordPress.org says that this version has a hole"
	}
	if all[0].Used {
		s += ". It is known that this is being used"
	}
	switch n := len(all) - 1; {
	case n == 1:
		s += ". There is one more"
	case n > 1:
		s += fmt.Sprintf(". There are %d more", n)
	}
	return s
}

// tellOfHoles writes to those who look after the sites: of holes that anybody can use at once, and of others that have been open for long.
func (s *Service) tellOfHoles(ctx context.Context) error {
	if s.cfg.News == nil {
		return nil
	}
	now := s.cfg.Now()
	return s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		rows, err := q.HolesToTell(ctx, db.HolesToTellParams{OpenBefore: now.Add(-tellOpenAfter), ToldBefore: now.Add(-tellAgainAfter)})
		if err != nil {
			return err
		}
		for i := 0; i < len(rows); {
			j := i
			for j < len(rows) && sameID(rows[i].CustomerID, rows[j].CustomerID) {
				j++
			}
			if err := s.tellOne(ctx, tx, q, rows[i].CustomerID, rows[i:j], now); err != nil {
				return err
			}
			i = j
		}
		return nil
	})
}

// tellOne writes one email to those who look after a customer's sites, about all that is new.
func (s *Service) tellOne(ctx context.Context, tx pgx.Tx, q *db.Queries, customer *uuid.UUID, rows []db.HolesToTellRow, now time.Time) error {
	var urgent, open []db.HolesToTellRow
	for _, r := range rows {
		switch {
		case r.Grade < int16(holes.Now):
			open = append(open, r)
		case r.ClosesItself && r.UpdateCloses && r.OpenSince != nil && now.Sub(*r.OpenSince) < closeWithin:
			// People hear of it once it is closed, or cannot be.
		case slices.ContainsFunc(holesOf(r.Holes), func(h KnownHole) bool { return h.Grade == holes.Now && !slices.Contains(r.Told, h.CVE) }):
			urgent = append(urgent, r)
		}
	}
	for _, mail := range []struct {
		rows []db.HolesToTellRow
		now  bool
	}{{urgent, true}, {open, false}} {
		if len(mail.rows) == 0 {
			continue
		}
		subject, text := s.holeNews(mail.rows, mail.now)
		// If nobody wants to hear of it, it is told all the same: the site's page has it.
		if _, err := s.cfg.News(ctx, tx, q, customer, subject, text); err != nil {
			return err
		}
		for _, r := range mail.rows {
			told := []string{}
			for _, h := range holesOf(r.Holes) {
				told = append(told, h.CVE)
			}
			if err := q.SetHolesTold(ctx, db.SetHolesToldParams{SiteID: r.SiteID, Kind: r.Kind, Folder: r.Folder, Told: told, Now: now}); err != nil {
				return err
			}
		}
	}
	return nil
}

// holeNews is the email about some holes: those that anybody can use, or others that have been open for long.
func (s *Service) holeNews(rows []db.HolesToTellRow, urgent bool) (subject, text string) {
	var b strings.Builder
	sites := 0
	for i, r := range rows {
		if i == 0 || rows[i-1].SiteID != r.SiteID {
			if i > 0 {
				s.siteLink(&b, rows[i-1])
			}
			sites++
			fmt.Fprintf(&b, "%s (%s)\n", r.SiteName, r.ProjectName)
		}
		fmt.Fprintf(&b, "%s %s: %s.\n", PartName(r.Kind, r.Folder, r.Title), r.Version, HolesSay(r.Holes))
		switch {
		case r.UpdateCloses:
			fmt.Fprintf(&b, "Version %s closes it.\n", r.Newest)
		case r.Gone:
			b.WriteString("WordPress.org has taken it away, so no update will come. Take another one that does the same.\n")
		default:
			b.WriteString("No update is there yet that closes it. Turn it off until there is one, if the site can do without.\n")
		}
	}
	s.siteLink(&b, rows[len(rows)-1])
	what := PartName(rows[0].Kind, rows[0].Folder, rows[0].Title)
	if urgent {
		subject = fmt.Sprintf("A hole that anybody can use: %s on %s", what, rows[0].SiteName)
		if sites > 1 {
			subject = fmt.Sprintf("%d of your sites have a hole that anybody can use", sites)
		} else if len(rows) > 1 {
			subject = fmt.Sprintf("%d holes that anybody can use on %s", len(rows), rows[0].SiteName)
		}
		return subject, "Programs look for sites that have these holes, often within a day. Close them today.\n\n" + b.String() +
			"The page of each site has the button for it. The update is tried on a copy first, and only comes to the site if nothing gets worse.\n\n" +
			"You get one email for each hole that anybody can use. All others are on the pages of the sites."
	}
	subject = fmt.Sprintf("Open for more than two weeks: a hole in %s on %s", what, rows[0].SiteName)
	if sites > 1 {
		subject = fmt.Sprintf("%d of your sites have holes that have been open for more than two weeks", sites)
	} else if len(rows) > 1 {
		subject = fmt.Sprintf("Open for more than two weeks: %d holes on %s", len(rows), rows[0].SiteName)
	}
	return subject, "Not everybody can use these holes: they need an account, or somebody who opens a link. But they should not stay open.\n\n" + b.String() +
		"Sites can have their updates made at night, tried on a copy first: under \"Updates of WordPress\" on the page of a site.\n\n" +
		"You get this email once a week, until they are closed."
}

func (s *Service) siteLink(b *strings.Builder, r db.HolesToTellRow) {
	fmt.Fprintf(b, "%s/panel/projects/%s/sites/%s\n\n", s.cfg.PanelURL, r.ProjectID, r.SiteName)
}
