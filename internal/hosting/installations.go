// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"context"
	"errors"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/timestamppb"

	"connectrpc.com/connect/v2"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/hosting/catalog"
	"github.com/yacineoualid/innkeeper/internal/hosting/database"
	"github.com/yacineoualid/innkeeper/internal/hosting/installation"
	"github.com/yacineoualid/innkeeper/internal/hosting/site"
	"github.com/yacineoualid/innkeeper/internal/jobs"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// Apps that the agent installs into a site, such as WordPress (ADR-0027,
// decision 5). An installation is an object on the project's server: it goes
// on after a restart of either side, and is taken off the server once the
// server says that the app is there. What it made, a site, a database and
// its user, is ordinary from then on.

// EventInstallationChanged is published when an installation begins, is
// tried again, or ends. Its subject is the installation's ID.
const EventInstallationChanged = "hosting.app_installation_changed"

// installationAAD binds a sealed database password to its installation.
func installationAAD(id uuid.UUID) []byte { return []byte("app-installation:" + id.String()) }

// checkWordPress checks what people chose for a new WordPress.
func checkWordPress(app catalog.App, w *hostingv1.WordPressSettings) (*agentv1.WordPressInstallation, error) {
	out := &agentv1.WordPressInstallation{
		Title: strings.TrimSpace(w.GetTitle()), Language: w.GetLanguage(),
		AdminUser: w.GetAdminUser(), AdminEmail: w.GetAdminEmail(),
	}
	if out.Language == "" {
		out.Language = app.Languages[0].Code
	}
	var language error
	if !slices.ContainsFunc(app.Languages, func(l catalog.Language) bool { return l.Code == out.GetLanguage() }) {
		language = errors.New("choose a language of the list")
	}
	for _, c := range []struct {
		what string
		err  error
	}{
		{"title", installation.CheckTitle(out.GetTitle())},
		{"language", language},
		{"administrator's name", installation.CheckAdminUser(out.GetAdminUser())},
		{"administrator's e-mail", installation.CheckAdminEmail(out.GetAdminEmail())},
	} {
		if c.err != nil {
			return nil, connect.NewError(connect.CodeInvalidArgument, c.what+": "+c.err.Error())
		}
	}
	return out, nil
}

// installWordPress makes a site and a database for WordPress, and asks the
// project's server to install it: all of it, or nothing.
func (h catalogHandler) installWordPress(ctx context.Context, req *hostingv1.InstallCatalogAppRequest, app catalog.App, p *auth.Principal, accountID uuid.UUID) (*hostingv1.InstallCatalogAppResponse, error) {
	s := h.s
	name := req.GetName()
	if err := site.CheckName(name); err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, "name: "+err.Error())
	}
	domains, err := newDomains(req.GetDomain(), req.GetAddWww(), true)
	if err != nil {
		return nil, err
	}
	w, err := checkWordPress(app, req.GetWordpress())
	if err != nil {
		return nil, err
	}
	sites := siteHandler{s}
	ip, now := auth.PeerAddr(ctx), s.cfg.Now()
	id := uuid.New()
	var created db.Site
	err = s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		a, err := lockProject(ctx, q, accountID)
		if err != nil {
			return err
		}
		address, err := siteAddress(ctx, q, a.Name, name, primaryOf(domains))
		if err != nil {
			return err
		}
		if address == "" {
			return connect.NewError(connect.CodeInvalidArgument, app.Name+" must know its address: enter a domain")
		}
		// The folder of an installation that was given up must be gone first.
		if busy, err := q.AppInstallationOnServer(ctx, db.AppInstallationOnServerParams{AccountID: a.ID, SiteName: name}); err != nil {
			return err
		} else if busy {
			return connect.NewError(connect.CodeAlreadyExists,
				"an installation in a site named "+name+" is still being removed from the server: wait a moment, or choose another name")
		}
		// Closed until the app is there.
		created, err = sites.insert(ctx, tx, q, a, newSite{
			name: name, kind: site.KindPHP, phpVersion: site.DefaultPHPVersion, domains: domains, locked: true,
			catalog: catalogDetail(app), by: p.UserID, ip: ip, now: now,
		})
		if err != nil {
			return err
		}
		database, user, password, err := s.appDatabase(ctx, tx, q, a, name, p.UserID, ip, now)
		if err != nil {
			return err
		}
		sealed, err := containerHandler(h).seal(password, installationAAD(id))
		if err != nil {
			return err
		}
		if err := q.InsertAppInstallation(ctx, db.InsertAppInstallationParams{
			ID: id, AccountID: a.ID, SiteID: created.ID, DatabaseID: database, DatabaseUserID: user, CatalogApp: app.ID,
			Title: w.GetTitle(), Language: w.GetLanguage(), AdminUser: w.GetAdminUser(), AdminEmail: w.GetAdminEmail(),
			PasswordSealed: sealed, CreatedBy: &p.UserID, Now: now,
		}); err != nil {
			return err
		}
		return s.events.Publish(ctx, tx, jobs.Event{Type: EventInstallationChanged, Subject: id.String()})
	})
	if err != nil {
		return nil, s.fail(ctx, "install an app into a site", err)
	}
	m, err := sites.one(ctx, accountID, created.ID)
	if err != nil {
		return nil, err
	}
	return &hostingv1.InstallCatalogAppResponse{Site: m}, nil
}

// databaseParts are the names to try for a site's database, after the
// project's name: the site's own, then others like it.
func databaseParts(siteName string) []string {
	const longest = 32
	base := strings.ReplaceAll(siteName, "-", "_")
	if database.CheckName(base) != nil { // it begins with a digit
		base = "wp_" + base
	}
	parts := make([]string, 0, 10)
	for n := range 10 {
		suffix := ""
		if n > 0 {
			suffix = "_" + strconv.Itoa(n+1)
		}
		parts = append(parts, base[:min(len(base), longest-len(suffix))]+suffix)
	}
	return parts
}

// appDatabase makes a MariaDB database with a user of the same name, and
// returns their IDs and the user's password. The caller holds the project's
// lock.
func (s *Service) appDatabase(ctx context.Context, tx pgx.Tx, q *db.Queries, a db.HostingAccount, siteName string, by uuid.UUID, ip netip.Addr, now time.Time) (databaseID, userID uuid.UUID, password string, err error) {
	part := ""
	for _, p := range databaseParts(siteName) {
		name := database.FullName(a.Name, p)
		if database.CheckFullName(a.Name, name) != nil {
			continue
		}
		taken, err := q.DatabaseNameTaken(ctx, db.DatabaseNameTakenParams{Engine: database.MariaDB, Name: name})
		if err != nil {
			return uuid.Nil, uuid.Nil, "", err
		}
		if !taken {
			part = p
			break
		}
	}
	if part == "" {
		return uuid.Nil, uuid.Nil, "", connect.NewError(connect.CodeAlreadyExists,
			"the project has too many databases named like the site "+siteName+": choose another name")
	}
	created, err := q.InsertDatabase(ctx, db.InsertDatabaseParams{
		AccountID: a.ID, Engine: database.MariaDB, Name: database.FullName(a.Name, part), CreatedBy: &by, Now: now,
	})
	if err != nil {
		return uuid.Nil, uuid.Nil, "", err
	}
	user, password, err := newUser(ctx, q, a, database.MariaDB, part, by, now)
	if err != nil {
		return uuid.Nil, uuid.Nil, "", err
	}
	err = q.InsertDatabaseGrant(ctx, db.InsertDatabaseGrantParams{UserID: user.ID, DatabaseID: created.ID, Preset: database.PresetAll})
	if err != nil {
		return uuid.Nil, uuid.Nil, "", err
	}
	if _, err := audit.Append(ctx, q, now, audit.Event{
		Action: audit.ActionDatabaseCreated, ActorUserID: &by, ActorIP: &ip, TargetType: "database", TargetID: created.ID.String(),
		Details: map[string]string{"name": created.Name, "engine": database.MariaDB, "project": a.Name, "user": user.Name, "site": siteName},
	}); err != nil {
		return uuid.Nil, uuid.Nil, "", err
	}
	return created.ID, user.ID, password, publishAll(ctx, s.events, tx, []jobs.Event{
		{Type: EventDatabaseChanged, Subject: created.ID.String()},
		{Type: EventDatabaseUserChanged, Subject: user.ID.String()},
	})
}

func (h catalogHandler) RetryInstallation(ctx context.Context, req *hostingv1.RetryInstallationRequest) (*hostingv1.RetryInstallationResponse, error) {
	s := h.s
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	siteID, err := uuid.Parse(req.GetSiteId())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, "the site ID is not valid")
	}
	ip, now := auth.PeerAddr(ctx), s.cfg.Now()
	var account uuid.UUID
	err = s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		st, err := lockSite(ctx, q, siteID)
		if err != nil {
			return err
		}
		account = st.AccountID
		i, err := q.OpenAppInstallationOfSite(ctx, siteID)
		if store.IsNotFound(err) {
			return connect.NewError(connect.CodeFailedPrecondition, "no app is being installed into this site")
		}
		if err != nil {
			return err
		}
		if err := q.RetryAppInstallation(ctx, db.RetryAppInstallationParams{ID: i.ID, Now: now}); err != nil {
			return err
		}
		if _, err := audit.Append(ctx, q, now, audit.Event{
			Action: audit.ActionAppInstallRetried, ActorUserID: &p.UserID, ActorIP: &ip, TargetType: "site", TargetID: siteID.String(),
			Details: map[string]string{"name": st.Name, "app": i.CatalogApp},
		}); err != nil {
			return err
		}
		return s.events.Publish(ctx, tx, jobs.Event{Type: EventInstallationChanged, Subject: i.ID.String()})
	})
	if err != nil {
		return nil, s.fail(ctx, "try an installation again", err)
	}
	m, err := siteHandler(h).one(ctx, account, siteID)
	if err != nil {
		return nil, err
	}
	return &hostingv1.RetryInstallationResponse{Site: m}, nil
}

// syncInstallation places an installation on its project's server, or takes
// it off once it has ended.
func (s *Service) syncInstallation(ctx context.Context, e jobs.Event) error {
	id, ok := parseID(e.Subject)
	if !ok {
		s.log.WarnContext(ctx, "ignored an installation event without an ID", "subject", e.Subject)
		return nil
	}
	return s.syncObject(ctx, installation.Kind, id, func(q *db.Queries) (placement, error) {
		i, err := q.GetAppInstallation(ctx, id)
		if err != nil {
			return placement{}, err
		}
		o := placement{
			node: i.NodeID, generation: i.Generation, removed: i.FinishedAt != nil || i.RemovedAt != nil, deleted: i.DeletedAt != nil,
			markDeleted: func() error {
				return q.MarkAppInstallationDeleted(ctx, db.MarkAppInstallationDeletedParams{ID: id, Now: s.cfg.Now()})
			},
			// The server needs no password to clean up.
			tombstone: func(last *agentv1.DesiredObject) {
				if spec := last.GetAppInstallation(); spec != nil {
					spec.DatabasePassword = nil
				}
			},
		}
		if o.removed || o.deleted {
			return o, nil
		}
		// As it is now: the site may have got a domain since.
		address, err := addressNow(ctx, q, i.SiteID)
		if err != nil {
			return placement{}, err
		}
		o.spec = &agentv1.DesiredObject{Spec: &agentv1.DesiredObject_AppInstallation{AppInstallation: &agentv1.AppInstallationSpec{
			Account: i.AccountName, Uid: uint32(i.Uid), Site: i.SiteName, PhpVersion: i.PhpVersion, //nolint:gosec // UIDs are in the account range
			Database: i.DatabaseName, DatabaseUser: i.DatabaseUserName,
			DatabasePassword: &agentv1.SealedValue{Sealed: i.PasswordSealed, Aad: installationAAD(id)},
			Url:              address,
			App: &agentv1.AppInstallationSpec_Wordpress{Wordpress: &agentv1.WordPressInstallation{
				Title: i.Title, Language: i.Language, AdminUser: i.AdminUser, AdminEmail: i.AdminEmail,
			}},
		}}}
		return o, nil
	})
}

// installationFinished runs when a server says that an app is in its site:
// the password is forgotten, the site opens to visitors, and the
// installation leaves the server.
func (s *Service) installationFinished(ctx context.Context, tx pgx.Tx, q *db.Queries, id uuid.UUID, now time.Time) error {
	i, err := q.GetAppInstallation(ctx, id)
	if store.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	// The site first, as whatever changes a site does.
	st, err := q.LockSite(ctx, i.SiteID)
	if store.IsNotFound(err) {
		return nil // removed: that ended the installation too
	}
	if err != nil {
		return err
	}
	if _, err := q.FinishAppInstallation(ctx, db.FinishAppInstallationParams{ID: id, Now: now}); store.IsNotFound(err) {
		return nil // the server said so before
	} else if err != nil {
		return err
	}
	events := []jobs.Event{{Type: EventInstallationChanged, Subject: id.String()}}
	if st.LockSha256 != nil {
		if err := q.SetSiteLock(ctx, db.SetSiteLockParams{ID: st.ID, Now: now}); err != nil {
			return err
		}
		events = append(events, jobs.Event{Type: EventSiteChanged, Subject: st.ID.String()})
	}
	if _, err := audit.Append(ctx, q, now, audit.Event{
		Action: audit.ActionAppInstalled, TargetType: "site", TargetID: st.ID.String(),
		Details: map[string]string{"name": st.Name, "project": i.AccountName, "app": i.CatalogApp},
	}); err != nil {
		return err
	}
	return publishAll(ctx, s.events, tx, events)
}

// installationDeleted runs when the server confirms that nothing of an
// installation is left on it.
func (s *Service) installationDeleted(ctx context.Context, q *db.Queries, id uuid.UUID, now time.Time) error {
	return q.MarkAppInstallationDeleted(ctx, db.MarkAppInstallationDeletedParams{ID: id, Now: now})
}

// endInstallation gives up the installation in a site that is being removed,
// if it is not done, with the database that was made for it. The caller holds
// the project's lock.
func (s *Service) endInstallation(ctx context.Context, tx pgx.Tx, q *db.Queries, siteID, by uuid.UUID, ip netip.Addr, now time.Time) error {
	i, err := q.OpenAppInstallationOfSite(ctx, siteID)
	if store.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := q.RemoveAppInstallation(ctx, db.RemoveAppInstallationParams{ID: i.ID, Now: now}); err != nil {
		return err
	}
	if err := s.events.Publish(ctx, tx, jobs.Event{Type: EventInstallationChanged, Subject: i.ID.String()}); err != nil {
		return err
	}
	// Someone may have removed either by hand already.
	if err := s.removeDatabase(ctx, tx, q, i.DatabaseID, by, ip, now); err != nil && !errors.Is(err, errNoDatabase) {
		return err
	}
	u, err := q.RemoveDatabaseUser(ctx, db.RemoveDatabaseUserParams{ID: i.DatabaseUserID, Now: now})
	if store.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if _, err := audit.Append(ctx, q, now, audit.Event{
		Action: audit.ActionDatabaseUserRemoved, ActorUserID: &by, ActorIP: &ip, TargetType: "database_user", TargetID: u.ID.String(),
		Details: map[string]string{"name": u.Name, "engine": u.Engine},
	}); err != nil {
		return err
	}
	return s.events.Publish(ctx, tx, jobs.Event{Type: EventDatabaseUserChanged, Subject: u.ID.String()})
}

// removeAccountInstallations gives up the installations of an account that
// is being removed, in its transaction.
func (s *Service) removeAccountInstallations(ctx context.Context, tx pgx.Tx, q *db.Queries, accountID uuid.UUID, now time.Time) error {
	ids, err := q.RemoveAccountAppInstallations(ctx, db.RemoveAccountAppInstallationsParams{AccountID: accountID, Now: now})
	if err != nil {
		return err
	}
	events := make([]jobs.Event, 0, len(ids))
	for _, id := range ids {
		events = append(events, jobs.Event{Type: EventInstallationChanged, Subject: id.String()})
	}
	return publishAll(ctx, s.events, tx, events)
}

// installationsOf are the installations of some sites that are not done.
func (s *Service) installationsOf(ctx context.Context, q *db.Queries, sites []uuid.UUID) (map[uuid.UUID]*hostingv1.SiteInstallation, error) {
	rows, err := q.ListOpenAppInstallations(ctx, sites)
	if err != nil {
		return nil, err
	}
	out := make(map[uuid.UUID]*hostingv1.SiteInstallation, len(rows))
	for _, r := range rows {
		m := &hostingv1.SiteInstallation{
			AppName: r.CatalogApp, State: hostingv1.InstallationState_INSTALLATION_STATE_WAITING, StartedAt: timestamppb.New(r.CreatedAt),
		}
		if a, ok := s.cfg.Catalog.Find(r.CatalogApp); ok {
			m.AppName = a.Name
		}
		if r.ObservedGeneration == r.Generation {
			switch r.State {
			case "progressing", "ready":
				m.State, m.Message = hostingv1.InstallationState_INSTALLATION_STATE_RUNNING, r.Message
			case "failed":
				m.State, m.Message = hostingv1.InstallationState_INSTALLATION_STATE_FAILED, r.Message
			}
		}
		out[r.SiteID] = m
	}
	return out, nil
}
