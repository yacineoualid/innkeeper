// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/timestamppb"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/holes"
	"github.com/yacineoualid/innkeeper/internal/hosting/tried"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// Closing known holes, by itself and by hand, and all WordPress sites in one list (ADR-0089, decisions 13 to 18).

const (
	// closeAgainAfter is how long it takes until a site with a hole is looked at again, as when WordPress.org did not offer the
	// update yet.
	closeAgainAfter = 50 * time.Minute
	// maxAtOnce is how many sites one can have updated at once.
	maxAtOnce = 500
)

// TurnOffWordPressPlugins turns plugins off.
func (h wordPressHandler) TurnOffWordPressPlugins(ctx context.Context, req *hostingv1.TurnOffWordPressPluginsRequest) (*hostingv1.TurnOffWordPressPluginsResponse, error) {
	if len(req.GetPlugins()) == 0 {
		return nil, connect.NewError(connect.CodeInvalidArgument, "choose what to turn off")
	}
	st, err := h.phpSite(ctx, req.GetSiteId())
	if err != nil {
		return nil, err
	}
	// The agent checks the names.
	job := &agentv1.StartWordPressJobRequest{Job: &agentv1.StartWordPressJobRequest_TurnOff{TurnOff: &agentv1.WordPressTurnOff{Plugins: req.GetPlugins()}}}
	details := updateDetails(&hostingv1.UpdateWordPressRequest{Plugins: req.GetPlugins()})
	if err := h.start(ctx, st, job, audit.ActionWordPressTurnedOff, details); err != nil {
		return nil, err
	}
	return &hostingv1.TurnOffWordPressPluginsResponse{}, nil
}

// UpdateWordPresses has some sites updated, one after the other on each server.
func (h wordPressHandler) UpdateWordPresses(ctx context.Context, req *hostingv1.UpdateWordPressesRequest) (*hostingv1.UpdateWordPressesResponse, error) {
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	if n := len(req.GetSiteIds()); n == 0 || n > maxAtOnce {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Sprintf("choose sites to update: %d are the most at once", maxAtOnce))
	}
	ids := make([]uuid.UUID, len(req.GetSiteIds()))
	for i, raw := range req.GetSiteIds() {
		id, err := uuid.Parse(raw)
		if err != nil {
			return nil, connect.NewError(connect.CodeInvalidArgument, "the site ID is not valid")
		}
		ids[i] = id
	}
	if _, err := h.s.store.Queries().WantWordPressTries(ctx, db.WantWordPressTriesParams{Ids: ids, WantedBy: &p.UserID, Now: h.s.cfg.Now()}); err != nil {
		return nil, h.s.fail(ctx, "have sites wait for their updates", err)
	}
	h.s.wakeTries()
	return &hostingv1.UpdateWordPressesResponse{}, nil
}

// takeTurns begins with the next site on each server, of those that somebody wants updated.
func (s *Service) takeTurns(ctx context.Context) error {
	next, err := s.store.Queries().SitesWhoseTurnItIs(ctx)
	if err != nil {
		return err
	}
	var errs []error
	for _, t := range next {
		// First of all, so that one that cannot be asked does not keep the others waiting.
		if n, err := s.store.Queries().TakeTurn(ctx, t.ID); err != nil || n == 0 {
			errs = append(errs, err)
			continue
		}
		of := tryFor{}
		if t.TryWantedBy != nil {
			of.by = *t.TryWantedBy
		}
		// Who asks for it by hand wants to hear again what was worse.
		errs = append(errs, s.tryAll(ctx, t.ID, of, func(got *agentv1.ReadWordPressResponse, _ map[string]string) *agentv1.WordPressUpdate {
			return newerThan(got, nil)
		}))
	}
	return errors.Join(errs...)
}

// closeHoles begins to close holes that anybody can use, where somebody wants that done by itself: one site after the other on each
// server, at any time of day.
func (s *Service) closeHoles(ctx context.Context) error {
	q, now := s.store.Queries(), s.cfg.Now()
	sites, err := q.SitesWithHolesToClose(ctx, now.Add(-closeAgainAfter))
	if err != nil {
		return err
	}
	var errs []error
	for _, id := range sites {
		if err := q.SetHolesLookedAt(ctx, db.SetHolesLookedAtParams{ID: id, Now: now}); err != nil {
			return err
		}
		errs = append(errs, s.closeHolesOf(ctx, id))
	}
	return errors.Join(errs...)
}

func (s *Service) closeHolesOf(ctx context.Context, id uuid.UUID) error {
	var failed error
	err := s.tryAll(ctx, id, tryFor{hole: true}, func(got *agentv1.ReadWordPressResponse, known map[string]string) *agentv1.WordPressUpdate {
		// As it is now: tryAll has just kept what it read.
		rows, err := s.store.Queries().WordPressParts(ctx, id)
		if err != nil {
			failed = err
			return nil
		}
		bad := map[partKey]bool{}
		for _, r := range rows {
			bad[partKey{r.Kind, r.Folder}] = r.Grade == int16(holes.Now)
		}
		u := newerThan(got, known)
		if u == nil {
			return nil
		}
		// Nothing but what has such a hole: all else waits for the night, or for somebody.
		keep := func(kind string, names []string) []string {
			return slices.DeleteFunc(names, func(n string) bool { return !bad[partKey{kind, n}] })
		}
		u.Core, u.Plugins, u.Themes, u.Translations = u.GetCore() && bad[partKey{partCore, ""}], keep(partPlugin, u.GetPlugins()), keep(partTheme, u.GetThemes()), false
		if !u.GetCore() && len(u.GetPlugins()) == 0 && len(u.GetThemes()) == 0 {
			return nil
		}
		return u
	})
	return errors.Join(failed, err)
}

// tellOfClosed writes of each hole that was closed by itself, or could not be, as soon as that is known.
func (s *Service) tellOfClosed(ctx context.Context) error {
	if s.cfg.News == nil {
		return nil
	}
	return s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		rows, err := q.TriesToTell(ctx, true)
		if err != nil || len(rows) == 0 {
			return err
		}
		told := make([]uuid.UUID, len(rows))
		for i, t := range rows {
			told[i] = t.ID
			subject, text := s.closedNews(t)
			if text == "" {
				continue
			}
			if _, err := s.cfg.News(ctx, tx, q, t.CustomerID, subject, text); err != nil {
				return err
			}
		}
		return q.SetTriesTold(ctx, db.SetTriesToldParams{Ids: told, Now: s.cfg.Now()})
	})
}

// closedNews is the email about a hole that was to be closed by itself.
func (s *Service) closedNews(t db.TriesToTellRow) (subject, text string) {
	said := tryNews(t.Outcome, t.Message, tried.Of(t.Tried))
	if said == "" {
		return "", "" // somebody stopped it
	}
	subject = "Closed by itself: a hole that anybody could use on " + t.SiteName
	lead := "A plugin, a theme or WordPress itself had a hole that anybody could use. The update that closes it was tried on a copy first, and nothing was worse."
	if t.Outcome != tryUpdated {
		subject = "Still open: a hole that anybody can use on " + t.SiteName
		lead = "A plugin, a theme or WordPress itself has a hole that anybody can use. The update that closes it was tried on a copy, and did not come to the site. " +
			"Look at it today: make the update all the same, or turn the plugin off until there is a better one."
	}
	return subject, fmt.Sprintf("%s\n\n%s (%s)\n%s%s/panel/projects/%s/sites/%s\n\nThe page of the site has the details, and the way back for seven days.",
		lead, t.SiteName, t.ProjectName, said, s.cfg.PanelURL, t.ProjectID, t.SiteName)
}

// GetKnownHoles says how the list is.
func (h wordPressHandler) GetKnownHoles(ctx context.Context, _ *hostingv1.GetKnownHolesRequest) (*hostingv1.GetKnownHolesResponse, error) {
	k, err := h.s.store.Queries().GetKnownHoles(ctx)
	if err != nil {
		return nil, h.s.fail(ctx, "read the list of known holes", err)
	}
	out := &hostingv1.GetKnownHolesResponse{Problem: k.Problem, ClosesEverywhere: k.ClosesEverywhere}
	if k.MadeAt != nil {
		out.MadeAt, out.Old = timestamppb.New(*k.MadeAt), h.s.cfg.Now().Sub(*k.MadeAt) > holes.OldAfter
	}
	return out, nil
}

// SetClosingHoles has holes closed on all sites, or ends that.
func (h wordPressHandler) SetClosingHoles(ctx context.Context, req *hostingv1.SetClosingHolesRequest) (*hostingv1.SetClosingHolesResponse, error) {
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	ip := auth.PeerAddr(ctx)
	err := h.s.store.Tx(ctx, func(q *db.Queries) error {
		n, err := q.SetClosingHoles(ctx, req.GetClosesEverywhere())
		if err != nil || n == 0 {
			return err
		}
		_, err = audit.Append(ctx, q, h.s.cfg.Now(), audit.Event{
			Action: audit.ActionClosingHoles, ActorUserID: &p.UserID, ActorIP: &ip, Details: map[string]string{"everywhere": map[bool]string{true: "on", false: "off"}[req.GetClosesEverywhere()]},
		})
		return err
	})
	if err != nil {
		return nil, h.s.fail(ctx, "change whether holes are closed by themselves", err)
	}
	h.s.wakeTries()
	return &hostingv1.SetClosingHolesResponse{}, nil
}

// ListWordPresses returns the WordPress sites that somebody sees.
func (h wordPressHandler) ListWordPresses(ctx context.Context, req *hostingv1.ListWordPressesRequest) (*hostingv1.ListWordPressesResponse, error) {
	s := h.s
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	var of *uuid.UUID
	if req.GetResellerId() != "" {
		id, err := uuid.Parse(req.GetResellerId())
		if err != nil {
			return nil, connect.NewError(connect.CodeNotFound, "no reseller has this ID")
		}
		of = &id
	}
	search := strings.ToLower(strings.TrimSpace(req.GetSearch()))
	if len(search) > 200 {
		return nil, connect.NewError(connect.CodeInvalidArgument, "search for fewer words")
	}
	q := s.store.Queries()
	var projects []db.ListHostingAccountsRow
	var err error
	if p.Can(auth.PermHostingRead) {
		projects, err = q.ListHostingAccounts(ctx, db.ListHostingAccountsParams{Person: p.UserID, ResellerID: of})
	} else {
		projects, err = projectsSeenBy(ctx, q, p, of)
	}
	if err != nil {
		return nil, s.fail(ctx, "list the projects whose sites somebody sees", err)
	}
	ids, whose := make([]uuid.UUID, len(projects)), map[uuid.UUID]db.ListHostingAccountsRow{}
	for i, a := range projects {
		ids[i], whose[a.ID] = a.ID, a
	}
	rows, err := q.WordPressesOf(ctx, db.WordPressesOfParams{Projects: ids, Search: search})
	if err != nil {
		return nil, s.fail(ctx, "list the WordPress sites", err)
	}
	out := &hostingv1.ListWordPressesResponse{Sites: make([]*hostingv1.WordPressSite, len(rows))}
	at, sites := map[uuid.UUID]*hostingv1.WordPressSite{}, make([]uuid.UUID, len(rows))
	for i, r := range rows {
		a := whose[r.AccountID]
		x := &hostingv1.WordPressSite{
			SiteId: r.ID.String(), Site: r.Name, ProjectId: a.ID.String(), Project: a.Name, Version: r.Version, Updates: uint32(r.Updates), Grade: hostingv1.WordPressHoleGrade(r.Grade), //nolint:gosec // small
			ReadAt: timestamppb.New(r.ReadAt), Waits: r.TryWantedAt != nil, Updating: r.Updating, CanChange: slices.Contains(permissionsIn(a, p), auth.PermHostingManage),
		}
		out.Sites[i], at[r.ID], sites[i], out.Total = x, x, r.ID, uint32(r.Total) //nolint:gosec // small
	}
	parts, err := q.PartsOfWordPresses(ctx, db.PartsOfWordPressesParams{Sites: sites, Search: search})
	if err != nil {
		return nil, s.fail(ctx, "list what the WordPress sites are made of", err)
	}
	for _, r := range parts {
		active := boolOf(r.Active)
		at[r.SiteID].Parts = append(at[r.SiteID].Parts, &hostingv1.WordPressPart{
			Kind: triedKinds[r.Kind], Name: r.Folder, Title: PartName(r.Kind, r.Folder, r.Title), Version: r.Version, NewVersion: r.Newest, Holes: holesMessage(r.Holes, r.Grade, r.UpdateCloses),
			Gone: r.Gone, Off: active != nil && !*active,
		})
	}
	k, err := q.GetKnownHoles(ctx)
	if err != nil && !store.IsNotFound(err) {
		return nil, s.fail(ctx, "read the list of known holes", err)
	}
	if k.MadeAt != nil {
		out.HolesKnownAt = timestamppb.New(*k.MadeAt)
	}
	return out, nil
}
