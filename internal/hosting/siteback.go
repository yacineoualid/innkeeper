// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/timestamppb"

	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/jobs"
	"github.com/yacineoualid/innkeeper/internal/plans"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// siteKeptFor is for how long a removed site can be put back (ADR-0043, decision 4).
const siteKeptFor = 30 * 24 * time.Hour

// hadSite is what a site had besides its row, kept in sites.had while it is removed.
type hadSite struct {
	Domains []hadDomain `json:"domains,omitempty"` // the primary one first
	Routes  []hadRoute  `json:"routes,omitempty"`
	Closed  bool        `json:"closed,omitempty"`
}

type hadDomain struct {
	Name       string  `json:"name"`
	Primary    bool    `json:"primary,omitempty"`
	RedirectTo *string `json:"redirect_to,omitempty"`
}

type hadRoute struct {
	Prefix    string `json:"prefix"`
	App       string `json:"app"` // its name
	Process   string `json:"process,omitempty"`
	Container string `json:"container,omitempty"`
	Service   string `json:"service,omitempty"`
	Port      uint32 `json:"port,omitempty"`
}

// whatSiteHad returns that of a site which is about to be removed; nothing if its app was
// never installed, as there is no site to put back then. The caller holds the project's lock.
func whatSiteHad(ctx context.Context, q *db.Queries, id uuid.UUID) ([]byte, error) {
	if _, err := q.OpenAppInstallationOfSite(ctx, id); !store.IsNotFound(err) {
		return nil, err
	}
	st, err := q.GetSiteForSync(ctx, id)
	if err != nil {
		return nil, err
	}
	if st.CopyOf != nil {
		return nil, nil // it goes with its files and its database, and can be made again
	}
	had := hadSite{Closed: len(st.LockSha256) > 0}
	domains, err := q.ListSiteDomains(ctx, []uuid.UUID{id})
	if err != nil {
		return nil, err
	}
	for _, d := range domains {
		had.Domains = append(had.Domains, hadDomain{Name: d.Name, Primary: d.IsPrimary, RedirectTo: d.RedirectTo})
	}
	routes, err := q.ListSitePathRoutes(ctx, []uuid.UUID{id})
	if err != nil {
		return nil, err
	}
	for _, r := range routes {
		to := hadRoute{Prefix: r.Prefix}
		if c := containerMessage(r.ContainerAppID, r.ContainerAppName, r.ContainerService, r.ContainerPort); c != nil {
			to.App, to.Container, to.Service, to.Port = c.GetAppName(), c.GetAppId(), c.GetService(), c.GetContainerPort()
		} else if r.ProcessID != nil && r.ProcessName != nil {
			to.App, to.Process = *r.ProcessName, r.ProcessID.String()
		}
		had.Routes = append(had.Routes, to)
	}
	return json.Marshal(had)
}

// removed returns the sites of a project that can be put back.
func (h siteHandler) removed(ctx context.Context, account uuid.UUID) ([]*hostingv1.RemovedSite, error) {
	rows, err := h.s.store.Queries().RemovedSites(ctx, db.RemovedSitesParams{AccountID: account, Since: h.s.cfg.Now().Add(-siteKeptFor)})
	if err != nil {
		return nil, err
	}
	out := make([]*hostingv1.RemovedSite, len(rows))
	for i, r := range rows {
		var had hadSite
		if err := json.Unmarshal(r.Had, &had); err != nil {
			return nil, fmt.Errorf("what the site %s had: %w", r.ID, err)
		}
		out[i] = &hostingv1.RemovedSite{Id: r.ID.String(), Name: r.Name, RemovedAt: timestamppb.New(r.RemovedAt)}
		for _, d := range had.Domains {
			out[i].Domains = append(out[i].Domains, d.Name)
		}
	}
	return out, nil
}

// PutSiteBack brings back a site that was removed on its own, by the same rules that a new
// one keeps. A domain that somebody else has by now does not stop it.
func (h siteHandler) PutSiteBack(ctx context.Context, req *hostingv1.PutSiteBackRequest) (*hostingv1.PutSiteBackResponse, error) {
	s := h.s
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	id, err := uuid.Parse(req.GetSiteId())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, "the site ID is not valid")
	}
	ip, now := auth.PeerAddr(ctx), s.cfg.Now()
	var account uuid.UUID
	var leftOut []string
	err = s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		first, err := q.GetSiteForSync(ctx, id)
		if store.IsNotFound(err) {
			return errNoSite
		}
		if err != nil {
			return err
		}
		a, err := lockProject(ctx, q, first.AccountID)
		if err != nil {
			return err
		}
		account = a.ID
		gone, err := q.LockRemovedSite(ctx, db.LockRemovedSiteParams{ID: id, Since: now.Add(-siteKeptFor)})
		if store.IsNotFound(err) {
			return errNoSite
		}
		if err != nil {
			return err
		}
		var had hadSite
		if err := json.Unmarshal(gone.Had, &had); err != nil {
			return fmt.Errorf("what the site %s had: %w", id, err)
		}
		if err := h.appStillThere(ctx, q, gone); err != nil {
			return err
		}
		if err := plans.Take(ctx, q, a.ID, map[plans.Kind]int{plans.Sites: 1}); err != nil {
			return err
		}
		st, err := q.PutSiteBack(ctx, db.PutSiteBackParams{ID: id, Now: now})
		if store.IsUniqueViolation(err) {
			return connect.NewError(connect.CodeAlreadyExists, "the project has another site named "+gone.Name+" now")
		}
		if err != nil {
			return err
		}
		// Whoever closed it did not mean to open it.
		if had.Closed {
			if err := h.lock(ctx, q, id, now); err != nil {
				return err
			}
		}
		back, without, err := h.domainsStillFree(ctx, q, a, had.Domains)
		if err != nil {
			return err
		}
		if err := h.insertDomains(ctx, tx, q, a, id, back, false, now); err != nil {
			return err
		}
		leftOut = without
		without, err = routesAgain(ctx, q, st, had.Routes, now)
		if err != nil {
			return err
		}
		leftOut = append(leftOut, without...)
		if _, err := audit.Append(ctx, q, now, audit.Event{
			Action: audit.ActionSitePutBack, ActorUserID: &p.UserID, ActorIP: &ip, TargetType: "site", TargetID: id.String(),
			Details: map[string]string{"name": st.Name, "project": a.Name, "domains": domainNames(back)},
		}); err != nil {
			return err
		}
		// An app from the catalogue knows its address.
		primary := ""
		for _, d := range had.Domains {
			if d.Primary {
				primary = d.Name
			}
		}
		before, err := siteAddress(ctx, q, a.Name, st.Name, st.Preview, primary)
		if err != nil {
			return err
		}
		if err := (catalogHandler{s}).followAddress(ctx, tx, q, st, before, p.UserID, ip, now); err != nil {
			return err
		}
		return s.events.Publish(ctx, tx, jobs.Event{Type: EventSiteChanged, Subject: id.String()})
	})
	if err != nil {
		return nil, s.fail(ctx, "put a site back", err)
	}
	m, err := h.one(ctx, account, id)
	if err != nil {
		return nil, err
	}
	return &hostingv1.PutSiteBackResponse{Site: m, LeftOut: leftOut}, nil
}

// appStillThere refuses an App site whose app was removed after it.
func (h siteHandler) appStillThere(ctx context.Context, q *db.Queries, st db.Site) error {
	var err error
	switch {
	case st.AppProcessID != nil:
		_, err = webApp(ctx, q, st.AccountID, st.AppProcessID.String())
	case st.ContainerAppID != nil && st.ContainerService != nil:
		_, err = containerBackend(ctx, q, st.AccountID, &hostingv1.ContainerBackend{
			AppId: st.ContainerAppID.String(), Service: *st.ContainerService, ContainerPort: uint32(st.ContainerPort.Int32), //nolint:gosec // a port
		})
	}
	if isRefusal(err) {
		return connect.NewError(connect.CodeFailedPrecondition, "the app that "+st.Name+" showed is gone: add a site for the app that is to answer instead")
	}
	return err
}

// domainsStillFree returns those of the domains that the project may have, with the first
// that no other leads to as the primary one, and says why the others are left out.
func (h siteHandler) domainsStillFree(ctx context.Context, q *db.Queries, a db.HostingAccount, had []hadDomain) (back []newDomain, leftOut []string, err error) {
	names := make([]string, len(had))
	for i, d := range had {
		names[i] = d.Name
	}
	if err := q.LockDomains(ctx); err != nil {
		return nil, nil, err
	}
	used, err := q.DomainsInUse(ctx, names)
	if err != nil {
		return nil, nil, err
	}
	lost := map[string]bool{}
	for _, d := range had {
		why := ""
		if slices.Contains(used, d.Name) {
			why = "another site has it now"
		} else if _, err := h.freeDomain(ctx, q, a, d.Name, false); isRefusal(err) {
			why = refusalText(err)
		} else if err != nil {
			return nil, nil, err
		}
		if why != "" {
			lost[d.Name] = true
			leftOut = append(leftOut, d.Name+" did not come back: "+why+".")
		}
	}
	for _, d := range had {
		to := ""
		if d.RedirectTo != nil {
			to = *d.RedirectTo
		}
		switch {
		case lost[d.Name]:
		case lost[to]:
			leftOut = append(leftOut, d.Name+" did not come back: it led to "+to+".")
		default:
			back = append(back, newDomain{name: d.Name, primary: d.Primary, redirectTo: to})
		}
	}
	if i := slices.IndexFunc(back, func(d newDomain) bool { return d.redirectTo == "" }); i >= 0 && !slices.ContainsFunc(back, func(d newDomain) bool { return d.primary }) {
		back[i].primary = true
	}
	return back, leftOut, nil
}

// routesAgain gives a site its path routes back, to the apps that are still there.
func routesAgain(ctx context.Context, q *db.Queries, st db.Site, had []hadRoute, now time.Time) (leftOut []string, err error) {
	for _, r := range had {
		var c *hostingv1.ContainerBackend
		if r.Container != "" {
			c = &hostingv1.ContainerBackend{AppId: r.Container, Service: r.Service, ContainerPort: r.Port}
		}
		app, err := siteBackend(ctx, q, st.AccountID, r.Process, c)
		if isRefusal(err) {
			leftOut = append(leftOut, "The path "+r.Prefix+" did not come back: the app "+r.App+", to which it led, is gone.")
			continue
		}
		if err != nil {
			return nil, err
		}
		if err := q.InsertSitePathRoute(ctx, db.InsertSitePathRouteParams{
			SiteID: st.ID, Prefix: r.Prefix, ProcessID: app.process, ContainerAppID: app.container,
			ContainerService: app.service, ContainerPort: app.port, Now: now,
		}); err != nil {
			return nil, err
		}
	}
	return leftOut, nil
}

// isRefusal reports whether an error is an answer to the caller, and not a fault.
func isRefusal(err error) bool {
	var refused *connect.Error
	return errors.As(err, &refused)
}

func refusalText(err error) string {
	var refused *connect.Error
	if !errors.As(err, &refused) {
		return err.Error()
	}
	return strings.TrimSuffix(refused.Message(), ".")
}
