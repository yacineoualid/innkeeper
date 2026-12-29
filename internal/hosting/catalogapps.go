// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"bytes"
	"context"
	"net/netip"
	"slices"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"connectrpc.com/connect/v2"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/hosting/catalog"
	"github.com/yacineoualid/innkeeper/internal/hosting/installation"
	"github.com/yacineoualid/innkeeper/internal/hosting/process"
	"github.com/yacineoualid/innkeeper/internal/hosting/site"
	"github.com/yacineoualid/innkeeper/internal/setup"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// catalogHandler implements innkeeper.hosting.v1.CatalogService (ADR-0027).
type catalogHandler struct{ s *Service }

// diskTimeout is how long the list of apps waits for the server to say how
// much room it has: the list is of use without it.
const diskTimeout = 3 * time.Second

func (h catalogHandler) ListCatalogApps(ctx context.Context, req *hostingv1.ListCatalogAppsRequest) (*hostingv1.ListCatalogAppsResponse, error) {
	q := h.s.store.Queries()
	id, err := containerHandler(h).project(ctx, q, req.GetProjectId())
	if err != nil {
		return nil, err
	}
	res := &hostingv1.ListCatalogAppsResponse{}
	for _, a := range h.s.cfg.Catalog {
		res.Apps = append(res.Apps, &hostingv1.CatalogApp{
			Id: a.ID, Name: a.Name, Summary: a.Summary, Website: a.Website, Licence: a.Licence, Revision: a.Revision,
			MemoryBytes: uint64(a.MemoryMiB) << 20, DiskBytes: uint64(a.DiskMiB) << 20,
			Setup: &hostingv1.CatalogSetup{Path: a.Setup.Path, Text: a.Setup.Text}, Wordpress: wordPressChoices(a), Laravel: laravelChoices(a),
		})
	}
	account, err := q.GetHostingAccount(ctx, id)
	if err != nil {
		return nil, h.s.fail(ctx, "read the project", err)
	}
	resp, err := h.s.ask(ctx, account.NodeID, &agentv1.AgentRequest{
		Body: &agentv1.AgentRequest_ReadDiskSpace{ReadDiskSpace: &agentv1.ReadDiskSpaceRequest{}},
	}, diskTimeout)
	if err == nil {
		res.FreeDiskBytes = resp.GetReadDiskSpace().GetFreeBytes()
	}
	return res, nil
}

// wordPressChoices is what to ask for WordPress; nil for any other app.
func wordPressChoices(a catalog.App) *hostingv1.WordPressChoices {
	if a.Installer != installation.WordPress {
		return nil
	}
	c := &hostingv1.WordPressChoices{}
	for _, l := range a.Languages {
		c.Languages = append(c.Languages, &hostingv1.CatalogLanguage{Code: l.Code, Name: l.Name})
	}
	return c
}

// laravelChoices is what to ask for Laravel; nil for any other app.
func laravelChoices(a catalog.App) *hostingv1.LaravelChoices {
	if a.Installer != installation.Laravel {
		return nil
	}
	return &hostingv1.LaravelChoices{QueueWorkerCommand: installation.LaravelQueueWorker, SchedulerCommand: installation.LaravelScheduler}
}

func (h catalogHandler) InstallCatalogApp(ctx context.Context, req *hostingv1.InstallCatalogAppRequest) (*hostingv1.InstallCatalogAppResponse, error) {
	s := h.s
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	accountID, err := uuid.Parse(req.GetProjectId())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, "the project ID is not valid")
	}
	app, ok := s.cfg.Catalog.Find(req.GetCatalogAppId())
	if !ok {
		return nil, connect.NewError(connect.CodeNotFound, "the catalogue has no such app")
	}
	for other, set := range map[string]bool{installation.WordPress: req.GetWordpress() != nil, installation.Laravel: req.GetLaravel() != nil} {
		if set && app.Installer != other {
			return nil, connect.NewError(connect.CodeInvalidArgument, "these settings are for another app than "+app.Name)
		}
	}
	if app.Installer != "" {
		return h.installIntoSite(ctx, req, app, p, accountID)
	}
	// The site has the stricter rule for its name, but for the last letter.
	name := req.GetName()
	for _, check := range []func(string) error{site.CheckName, process.CheckName} {
		if err := check(name); err != nil {
			return nil, connect.NewError(connect.CodeInvalidArgument, "name: "+err.Error())
		}
	}
	domains, err := newDomains(req.GetDomain(), req.GetAddWww(), true)
	if err != nil {
		return nil, err
	}
	containers, sites := containerHandler{s}, siteHandler{s}
	ip, now := auth.PeerAddr(ctx), s.cfg.Now()
	id := uuid.New()
	var created db.Site
	if err := s.claim(ctx, accountID, domainForSite, namesOf(domains)...); err != nil {
		return nil, s.fail(ctx, "see whose a domain is", err)
	}
	err = s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		a, err := lockProject(ctx, q, accountID)
		if err != nil {
			return err
		}
		// New passwords do not open the data of an app that was there before.
		kept, err := q.ContainerAppVolumesKept(ctx, db.ContainerAppVolumesKeptParams{AccountID: a.ID, Name: name})
		if err != nil {
			return err
		}
		if kept {
			return connect.NewError(connect.CodeFailedPrecondition,
				"an app named "+name+" was removed from this project and its data was kept, which a new installation cannot open: choose another name")
		}
		preview, err := newPreview(ctx, q, a.CustomerID)
		if err != nil {
			return err
		}
		address, err := siteAddress(ctx, q, a.Name, name, preview, primaryOf(domains))
		if err != nil {
			return err
		}
		if address == "" && app.UsesURL() {
			return connect.NewError(connect.CodeInvalidArgument, app.Name+" must know its address: enter a domain")
		}
		if err := containers.insert(ctx, tx, q, a, newApp{
			id: id, name: name, file: app.File, set: app.Values(address, nil), catalog: &app, by: p.UserID, ip: ip, now: now,
		}); err != nil {
			return err
		}
		to, err := siteBackend(ctx, q, a.ID, "", &hostingv1.ContainerBackend{
			AppId: id.String(), Service: app.Serves.Service, ContainerPort: app.Serves.Port,
		})
		if err != nil {
			return err
		}
		// Closed until its owner opens it: the first visitor to a new app
		// becomes its administrator, or its first password is public.
		created, err = sites.insert(ctx, tx, q, a, newSite{
			name: name, kind: site.KindApp, app: to, domains: domains, preview: &preview, locked: true, by: &p.UserID, ip: &ip, now: now,
		})
		return err
	})
	if err != nil {
		return nil, s.fail(ctx, "install an app", err)
	}
	res := &hostingv1.InstallCatalogAppResponse{}
	if res.App, err = containers.one(ctx, accountID, id); err != nil {
		return nil, err
	}
	if res.Site, err = sites.one(ctx, accountID, created.ID); err != nil {
		return nil, err
	}
	return res, nil
}

// siteAddress is where a site is: its primary domain, or else its preview;
// "" if it has neither, as the server's public address is not known.
func siteAddress(ctx context.Context, q *db.Queries, account, name, madeUp, primary string) (string, error) {
	if primary != "" {
		return "https://" + primary, nil
	}
	ipv4, _, err := setup.PublicAddresses(ctx, q)
	if err != nil {
		return "", err
	}
	if preview := previewOf(madeUp, name, account, ipv4); preview != "" {
		return "https://" + preview, nil
	}
	return "", nil
}

// primaryOf is the primary among new domains, or "".
func primaryOf(domains []newDomain) string {
	for _, d := range domains {
		if d.primary {
			return d.name
		}
	}
	return ""
}

// addressNow is where a site is by now.
func addressNow(ctx context.Context, q *db.Queries, id uuid.UUID) (string, error) {
	st, err := q.GetSiteForSync(ctx, id)
	if err != nil {
		return "", err
	}
	domains, err := q.ListSiteDomains(ctx, []uuid.UUID{id})
	if err != nil {
		return "", err
	}
	primary := ""
	for _, d := range domains {
		if d.IsPrimary {
			primary = d.Name
		}
	}
	return siteAddress(ctx, q, st.AccountName, st.Name, st.Preview, primary)
}

// followAddress tells an app from the catalogue that its site moved from the
// address before, such as from its preview to its first domain. An address
// that people gave the app themselves stays. The caller holds the project's
// lock.
func (h catalogHandler) followAddress(ctx context.Context, tx pgx.Tx, q *db.Queries, st db.Site, before string, by uuid.UUID, ip netip.Addr, now time.Time) error {
	if st.ContainerAppID == nil {
		return nil
	}
	after, err := addressNow(ctx, q, st.ID)
	if err != nil || after == "" || after == before {
		return err
	}
	app, err := q.GetContainerApp(ctx, *st.ContainerAppID)
	if err != nil || app.RemovedAt != nil || app.CatalogApp == nil {
		return err
	}
	from, ok := h.s.cfg.Catalog.Find(*app.CatalogApp)
	if !ok {
		return nil
	}
	rows, err := q.ListContainerAppVariables(ctx, app.ID)
	if err != nil {
		return err
	}
	set := from.Values(after, func(name string) bool {
		return !slices.ContainsFunc(rows, func(r db.ContainerAppVariable) bool {
			return r.Name == name && r.Value != nil && *r.Value == before
		})
	})
	if len(set) == 0 {
		return nil
	}
	a, err := lockProject(ctx, q, app.AccountID)
	if err != nil {
		return err
	}
	return containerHandler(h).change(ctx, tx, q, a, app, change{file: app.File, set: set, by: by, ip: ip, now: now})
}

func (h catalogHandler) UpgradeCatalogApp(ctx context.Context, req *hostingv1.UpgradeCatalogAppRequest) (*hostingv1.UpgradeCatalogAppResponse, error) {
	s := h.s
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	ip, now := auth.PeerAddr(ctx), s.cfg.Now()
	containers := containerHandler{s}
	var app db.GetContainerAppRow
	err := s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		var a db.HostingAccount
		var err error
		if app, a, err = lockContainerApp(ctx, q, req.GetId()); err != nil {
			return err
		}
		if app.CatalogApp == nil || !app.CatalogRevision.Valid {
			return connect.NewError(connect.CodeFailedPrecondition, app.Name+" is not from the catalogue")
		}
		from, ok := s.cfg.Catalog.Find(*app.CatalogApp)
		if !ok || int64(from.Revision) <= int64(app.CatalogRevision.Int32) {
			return connect.NewError(connect.CodeFailedPrecondition, "the catalogue has no newer file for "+app.Name)
		}
		if from.Revision != req.GetRevision() {
			return connect.NewError(connect.CodeFailedPrecondition, "the catalogue has another file than the one shown; reload the page")
		}
		if !bytes.Equal(catalog.Digest(app.File), app.CatalogFileSha256) {
			return connect.NewError(connect.CodeFailedPrecondition,
				"the file of "+app.Name+" was changed by hand, which the catalogue's would undo: change it by hand again")
		}
		rows, err := q.ListContainerAppVariables(ctx, app.ID)
		if err != nil {
			return err
		}
		have := map[string]bool{}
		for _, r := range rows {
			have[r.Name] = true
		}
		address := ""
		if ids, err := q.AppSitesOfContainerApp(ctx, app.ID); err != nil {
			return err
		} else if len(ids) > 0 {
			if address, err = addressNow(ctx, q, ids[0]); err != nil {
				return err
			}
		}
		set := from.Values(address, func(name string) bool { return have[name] })
		if address == "" && slices.ContainsFunc(set, func(v *hostingv1.VariableInput) bool { return !v.GetSecret() }) {
			return connect.NewError(connect.CodeFailedPrecondition, "the new file must know the app's address: make a site that leads to it first")
		}
		return containers.change(ctx, tx, q, a, app, change{file: from.File, set: set, catalog: &from, by: p.UserID, ip: ip, now: now})
	})
	if err != nil {
		return nil, s.fail(ctx, "upgrade an app", err)
	}
	m, err := containers.one(ctx, app.AccountID, app.ID)
	if err != nil {
		return nil, err
	}
	return &hostingv1.UpgradeCatalogAppResponse{App: m}, nil
}

func catalogParams(id uuid.UUID, a catalog.App) db.SetContainerAppCatalogParams {
	return db.SetContainerAppCatalogParams{
		ID: id, CatalogApp: a.ID, CatalogRevision: int32(a.Revision), CatalogFileSha256: catalog.Digest(a.File), //nolint:gosec // a small number
	}
}

// catalogDetail is an app of the catalogue in the audit log.
func catalogDetail(a catalog.App) string {
	return a.ID + ", revision " + strconv.FormatUint(uint64(a.Revision), 10)
}

// catalogOrigin is where in the catalogue an app comes from, and whether
// there is a newer file; nil for an app that was made by hand.
func (s *Service) catalogOrigin(r db.ListContainerAppsRow) *hostingv1.CatalogOrigin {
	if r.CatalogApp == nil || !r.CatalogRevision.Valid {
		return nil
	}
	revision := uint32(r.CatalogRevision.Int32) //nolint:gosec // positive, checked by the database
	o := &hostingv1.CatalogOrigin{
		AppId: *r.CatalogApp, Name: *r.CatalogApp, Revision: revision,
		Changed: !bytes.Equal(catalog.Digest(r.File), r.CatalogFileSha256),
	}
	a, ok := s.cfg.Catalog.Find(*r.CatalogApp)
	if !ok {
		return o
	}
	o.Name, o.SetupPath, o.SetupText = a.Name, a.Setup.Path, a.Setup.Text
	if a.Revision > revision {
		o.Upgrade = &hostingv1.CatalogUpgrade{Revision: a.Revision, Notes: a.Notes, File: a.File}
	}
	return o
}
