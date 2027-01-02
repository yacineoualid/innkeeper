// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	nodev1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/node/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/edge/edgeapi"
	"github.com/yacineoualid/innkeeper/internal/hosting/site"
	"github.com/yacineoualid/innkeeper/internal/jobs"
	"github.com/yacineoualid/innkeeper/internal/nodes"
	"github.com/yacineoualid/innkeeper/internal/plans"
	"github.com/yacineoualid/innkeeper/internal/setup"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// siteHandler serves innkeeper.hosting.v1.SiteService (ADR-0020). Each
// change publishes EventSiteChanged; a job then places the site in its
// project's server's desired state, where the agent serves it through the
// edge.
type siteHandler struct{ s *Service }

// EventSiteChanged is published when a site is created, changed or removed.
// Its subject is the site's ID.
const EventSiteChanged = "hosting.site_changed"

var errNoSite = connect.NewError(connect.CodeNotFound, "no site has this ID, or it was removed")

func (h siteHandler) ListSites(ctx context.Context, req *hostingv1.ListSitesRequest) (*hostingv1.ListSitesResponse, error) {
	var account *uuid.UUID
	if req.GetProjectId() != "" {
		id, err := uuid.Parse(req.GetProjectId())
		if err != nil {
			return nil, connect.NewError(connect.CodeInvalidArgument, "the project ID is not valid")
		}
		account = &id
	}
	sites, err := h.list(ctx, h.s.store.Queries(), account)
	if err != nil {
		return nil, h.s.fail(ctx, "list sites", err)
	}
	out := &hostingv1.ListSitesResponse{Sites: sites}
	if account != nil {
		if out.Removed, err = h.removed(ctx, *account); err != nil {
			return nil, h.s.fail(ctx, "list removed sites", err)
		}
	}
	return out, nil
}

// list returns the sites, with their domains and DNS records.
func (h siteHandler) list(ctx context.Context, q *db.Queries, account *uuid.UUID) ([]*hostingv1.Site, error) {
	rows, err := q.ListSites(ctx, account)
	if err != nil {
		return nil, err
	}
	ids := make([]uuid.UUID, len(rows))
	for i, r := range rows {
		ids[i] = r.ID
	}
	domains, err := q.ListSiteDomains(ctx, ids)
	if err != nil {
		return nil, err
	}
	bySite := map[uuid.UUID][]db.SiteDomain{}
	for _, d := range domains {
		bySite[d.SiteID] = append(bySite[d.SiteID], d)
	}
	routes, err := q.ListSitePathRoutes(ctx, ids)
	if err != nil {
		return nil, err
	}
	routesBySite := map[uuid.UUID][]*hostingv1.PathRoute{}
	for _, r := range routes {
		m := &hostingv1.PathRoute{Prefix: r.Prefix, Container: containerMessage(r.ContainerAppID, r.ContainerAppName, r.ContainerService, r.ContainerPort)}
		if r.ProcessID != nil && r.ProcessName != nil {
			m.ProcessId, m.ProcessName = r.ProcessID.String(), *r.ProcessName
		}
		routesBySite[r.SiteID] = append(routesBySite[r.SiteID], m)
	}
	ipv4, ipv6, err := setup.PublicAddresses(ctx, q)
	if err != nil {
		return nil, err
	}
	placed, err := q.ListLiveNodeObjects(ctx, site.Kind)
	if err != nil {
		return nil, err
	}
	objects := make(map[uuid.UUID]db.NodeObject, len(placed))
	for _, o := range placed {
		objects[o.ObjectID] = o
	}
	certs, err := edgeCertificates(ctx, q)
	if err != nil {
		return nil, err
	}
	withZone, err := q.DomainsWithZone(ctx, ids)
	if err != nil {
		return nil, err
	}
	zones := make(map[string]db.DomainsWithZoneRow, len(withZone))
	for _, z := range withZone {
		zones[z.Name] = z
	}
	installations, err := h.s.installationsOf(ctx, q, ids)
	if err != nil {
		return nil, err
	}
	faces, err := facesOf(ctx, q, ids)
	if err != nil {
		return nil, err
	}
	out := make([]*hostingv1.Site, len(rows))
	claims := map[uuid.UUID]waits{}
	for i, r := range rows {
		out[i] = siteMessage(r, bySite[r.ID], ipv4, ipv6)
		out[i].DnsRecords = slices.DeleteFunc(out[i].GetDnsRecords(), func(r *hostingv1.DnsRecord) bool { _, here := zones[r.GetName()]; return here })
		out[i].Installation = installations[r.ID]
		out[i].PathRoutes = routesBySite[r.ID]
		out[i].PreviewDomain = previewOf(r.Preview, r.Name, r.AccountName, ipv4)
		p := pictureOf(faces[r.ID], namesOfSite(out[i]))
		out[i].Picture, out[i].Color, out[i].Wordpress = p.kind, p.color, faces[r.ID].Wordpress
		if o, ok := objects[r.ID]; ok {
			out[i].State, out[i].Reason, out[i].Message = siteState(r.Generation, o)
		}
		if _, ok := claims[r.AccountID]; !ok {
			if claims[r.AccountID], err = waiting(ctx, q, r.CustomerID); err != nil {
				return nil, err
			}
		}
		for _, d := range out[i].GetDomains() {
			d.Proof = claims[r.AccountID].proof(d.GetName())
			if z, ok := zones[d.GetName()]; ok {
				d.Zone, d.ZoneUsed, d.ZoneRecords = z.Zone, z.Leads == leadsHere, z.ByItself
			}
			c := certs[r.NodeID][d.GetName()]
			if c == nil {
				c = certs[r.NodeID][edgeapi.Above(d.GetName())]
			}
			if c != nil {
				d.CertificateNotAfter, d.CertificateIssuer = c.GetNotAfter(), c.GetIssuer()
			}
		}
	}
	return out, nil
}

func siteMessage(r db.ListSitesRow, domains []db.SiteDomain, ipv4, ipv6 string) *hostingv1.Site {
	m := &hostingv1.Site{
		Id:           r.ID.String(),
		ProjectId:    r.AccountID.String(),
		ProjectName:  r.AccountName,
		Name:         r.Name,
		Kind:         kindMessage(r.Kind),
		DocumentRoot: site.DocumentRoot(r.AccountName, r.Name, r.Folder), Folder: r.Folder,
		State:        hostingv1.SiteState_SITE_STATE_WAITING,
		Locked:       r.LockSha256 != nil,
		CacheSeconds: uint32(r.CacheSeconds), //nolint:gosec // 0 to 3600, checked by the database
		CreatedAt:    timestamppb.New(r.CreatedAt),
		PhpVersion:   r.PhpVersion,
		Copy:         siteCopyMessage(r),
		PhpSettings: &hostingv1.PhpSettings{
			MemoryLimitMib:      uint32(r.PhpMemoryLimitMib),      //nolint:gosec // 32 to 4096, checked by the database
			UploadMaxMib:        uint32(r.PhpUploadMaxMib),        //nolint:gosec // 1 to 2048
			MaxExecutionSeconds: uint32(r.PhpMaxExecutionSeconds), //nolint:gosec // 1 to 3600
			DisplayErrors:       r.PhpDisplayErrors,
		},
	}
	if r.AppProcessID != nil && r.AppName != nil {
		m.AppProcessId, m.AppName = r.AppProcessID.String(), *r.AppName
	}
	if c := containerMessage(r.ContainerAppID, r.ContainerAppName, r.ContainerService, r.ContainerPort); c != nil {
		m.AppContainer, m.AppName = c, c.GetAppName()
	}
	for _, d := range domains {
		dm := &hostingv1.Domain{Name: d.Name, Primary: d.IsPrimary}
		if d.RedirectTo != nil {
			dm.RedirectTo = *d.RedirectTo
		}
		m.Domains = append(m.Domains, dm)
		if ipv4 != "" {
			m.DnsRecords = append(m.DnsRecords, &hostingv1.DnsRecord{Name: d.Name, Type: "A", Value: ipv4})
		}
		if ipv6 != "" {
			m.DnsRecords = append(m.DnsRecords, &hostingv1.DnsRecord{Name: d.Name, Type: "AAAA", Value: ipv6})
		}
	}
	return m
}

// siteCopyMessage says of what a site is a copy; nil if it is none.
func siteCopyMessage(r db.ListSitesRow) *hostingv1.SiteCopy {
	if r.CopyOf == nil || r.CopyOfName == nil {
		return nil
	}
	m := &hostingv1.SiteCopy{OfSiteName: *r.CopyOfName}
	if !r.CopyOfGone {
		m.OfSiteId = r.CopyOf.String()
	}
	if r.CopiedAt != nil {
		m.MadeAt = timestamppb.New(*r.CopiedAt)
	}
	return m
}

// one returns a site by ID.
func (h siteHandler) one(ctx context.Context, account, id uuid.UUID) (*hostingv1.Site, error) {
	sites, err := h.list(ctx, h.s.store.Queries(), &account)
	if err != nil {
		return nil, h.s.fail(ctx, "read the site", err)
	}
	for _, s := range sites {
		if s.GetId() == id.String() {
			return s, nil
		}
	}
	return nil, errNoSite
}

func (h siteHandler) CreateSite(ctx context.Context, req *hostingv1.CreateSiteRequest) (*hostingv1.CreateSiteResponse, error) {
	s := h.s
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	accountID, err := uuid.Parse(req.GetProjectId())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, "the project ID is not valid")
	}
	name := req.GetName()
	if err := site.CheckName(name); err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, "site name: "+err.Error())
	}
	folder := site.CleanFolder(name, req.GetFolder())
	if err := site.CheckFolder(folder); err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, "folder: "+err.Error())
	}
	domains, err := newDomains(req.GetDomain(), req.GetAddWww(), true)
	if err != nil {
		return nil, err
	}
	kind, err := kindOf(req.GetKind())
	if err != nil {
		return nil, err
	}
	phpVersion := ""
	if kind == site.KindPHP {
		if phpVersion, err = checkPHPVersion(req.GetPhpVersion(), ""); err != nil {
			return nil, err
		}
	}
	if kind == site.KindApp && req.GetAppProcessId() == "" && req.GetAppContainer() == nil {
		return nil, errNoBackend
	}
	if err := s.claim(ctx, accountID, domainForSite, namesOf(domains)...); err != nil {
		return nil, s.fail(ctx, "see whose a domain is", err)
	}
	ip := auth.PeerAddr(ctx)
	now := s.cfg.Now()
	var created db.Site
	err = s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		a, err := lockProject(ctx, q, accountID)
		if err != nil {
			return err
		}
		var app backend
		if kind == site.KindApp {
			if app, err = siteBackend(ctx, q, accountID, req.GetAppProcessId(), req.GetAppContainer()); err != nil {
				return err
			}
		}
		created, err = h.insert(ctx, tx, q, a, newSite{
			name: name, kind: kind, phpVersion: phpVersion, app: app, folder: folder, domains: domains, besideOthers: req.GetBesideOthers(),
			by: &p.UserID, ip: &ip, now: now,
		})
		return err
	})
	if err != nil {
		return nil, s.fail(ctx, "create site", err)
	}
	m, err := h.one(ctx, accountID, created.ID)
	if err != nil {
		return nil, err
	}
	return &hostingv1.CreateSiteResponse{Site: m}, nil
}

// newSite is a site to make, with checked values.
type newSite struct {
	name, kind, phpVersion string
	// app is what serves an App site.
	app backend
	// folder has its files; empty for the usual one.
	folder  string
	domains []newDomain
	// preview is the address that was made up for it; nil to have one made up.
	preview *string
	// besideOthers takes them although others have some beside them.
	besideOthers bool
	// locked closes the site to visitors from the start.
	locked bool
	// catalog is the app of the catalogue that it is for, for the audit log.
	catalog string
	// copyOf is the site that it is a copy of, and copyAddress that one's host now.
	copyOf      *db.Site
	copyAddress string
	// trying says that the copy is for trying updates: the plan does not count it.
	trying bool
	// by is who makes it, and ip from where; nil if an order does.
	by  *uuid.UUID
	ip  *netip.Addr
	now time.Time
}

// insert makes a site. The caller holds the project's lock.
func (h siteHandler) insert(ctx context.Context, tx pgx.Tx, q *db.Queries, a db.HostingAccount, n newSite) (db.Site, error) {
	if !n.trying {
		if err := plans.Take(ctx, q, a.ID, map[plans.Kind]int{plans.Sites: 1}); err != nil {
			return db.Site{}, err
		}
	}
	if n.preview == nil {
		made, err := newPreview(ctx, q, a.CustomerID)
		if err != nil {
			return db.Site{}, err
		}
		n.preview = &made
	}
	created, err := q.InsertSite(ctx, db.InsertSiteParams{
		AccountID: a.ID, Name: n.name, Kind: n.kind, PhpVersion: n.phpVersion, AppProcessID: n.app.process,
		ContainerAppID: n.app.container, ContainerService: n.app.service, ContainerPort: n.app.port,
		Preview: *n.preview, Folder: n.folder, CreatedBy: n.by, Now: n.now,
	})
	if store.IsUniqueViolation(err) {
		return created, connect.NewError(connect.CodeAlreadyExists, "the project already has a site named "+n.name)
	}
	if err != nil {
		return created, err
	}
	if err := h.insertDomains(ctx, tx, q, a, created.ID, n.domains, n.besideOthers, n.now); err != nil {
		return created, err
	}
	details := map[string]string{
		"name": n.name, "project": a.Name, "domains": domainNames(n.domains), "kind": n.kind, "php": n.phpVersion, "app": n.app.name,
	}
	if n.folder != "" {
		details["folder"] = n.folder
	}
	if n.locked {
		if err := h.lock(ctx, q, created.ID, n.now); err != nil {
			return created, err
		}
		details["locked"] = "yes"
	}
	if n.catalog != "" {
		details["catalog"] = n.catalog
	}
	if n.copyOf != nil {
		if err := q.MakeSiteCopy(ctx, db.MakeSiteCopyParams{ID: created.ID, Of: n.copyOf.ID, Address: n.copyAddress}); err != nil {
			return created, err
		}
		details["copy_of"] = n.copyOf.Name
	}
	if n.trying {
		if err := q.MarkSiteForTrying(ctx, created.ID); err != nil {
			return created, err
		}
		details = trying(ctx, details)
	}
	if _, err := audit.Append(ctx, q, n.now, audit.Event{
		Action: audit.ActionSiteCreated, ActorUserID: n.by, ActorIP: n.ip,
		TargetType: "site", TargetID: created.ID.String(), Details: details,
	}); err != nil {
		return created, err
	}
	return created, h.s.events.Publish(ctx, tx, jobs.Event{Type: EventSiteChanged, Subject: created.ID.String()})
}

// mayMove refuses another folder for a site while an app is being installed into it.
func (h siteHandler) mayMove(ctx context.Context, q *db.Queries, id uuid.UUID) error {
	_, err := q.OpenAppInstallationOfSite(ctx, id)
	if store.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	return connect.NewError(connect.CodeFailedPrecondition, "an app is being installed into this site: wait until it is there")
}

func (h siteHandler) AddDomain(ctx context.Context, req *hostingv1.AddDomainRequest) (*hostingv1.AddDomainResponse, error) {
	s := h.s
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	id, err := uuid.Parse(req.GetSiteId())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, "the site ID is not valid")
	}
	if entered, err := newDomains(req.GetDomain(), req.GetAddWww(), false); err != nil {
		return nil, err
	} else if st, err := s.store.Queries().GetSiteForSync(ctx, id); store.IsNotFound(err) {
		return nil, errNoSite
	} else if err != nil {
		return nil, s.fail(ctx, "read the site", err)
	} else if err := s.claim(ctx, st.AccountID, domainForSite, namesOf(entered)...); err != nil {
		return nil, s.fail(ctx, "see whose a domain is", err)
	}
	ip := auth.PeerAddr(ctx)
	now := s.cfg.Now()
	var account uuid.UUID
	err = s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		st, err := lockSite(ctx, q, id)
		if err != nil {
			return err
		}
		account = st.AccountID
		before, err := addressNow(ctx, q, id)
		if err != nil {
			return err
		}
		have, err := q.ListSiteDomains(ctx, []uuid.UUID{id})
		if err != nil {
			return err
		}
		project, err := q.GetHostingAccount(ctx, st.AccountID)
		if err != nil {
			return err
		}
		domains, err := newDomains(req.GetDomain(), req.GetAddWww(), len(have) == 0)
		if err != nil {
			return err
		}
		if len(have) > 0 {
			// Aliases redirect to the primary domain.
			primary := have[0].Name
			for i := range domains {
				if domains[i].redirectTo != "" {
					domains[i].redirectTo = primary
				}
			}
		}
		if err := h.insertDomains(ctx, tx, q, project, id, domains, req.GetBesideOthers(), now); err != nil {
			return err
		}
		if err := q.TouchSite(ctx, db.TouchSiteParams{ID: id, Now: now}); err != nil {
			return err
		}
		_, err = audit.Append(ctx, q, now, audit.Event{
			Action: audit.ActionDomainAdded, ActorUserID: &p.UserID, ActorIP: &ip,
			TargetType: "site", TargetID: id.String(),
			Details: map[string]string{"site": st.Name, "domains": domainNames(domains)},
		})
		if err != nil {
			return err
		}
		if err := (catalogHandler{s}).followAddress(ctx, tx, q, st, before, p.UserID, ip, now); err != nil {
			return err
		}
		return s.events.Publish(ctx, tx, jobs.Event{Type: EventSiteChanged, Subject: id.String()})
	})
	if err != nil {
		return nil, s.fail(ctx, "add a domain", err)
	}
	m, err := h.one(ctx, account, id)
	if err != nil {
		return nil, err
	}
	return &hostingv1.AddDomainResponse{Site: m}, nil
}

func (h siteHandler) RemoveDomain(ctx context.Context, req *hostingv1.RemoveDomainRequest) (*hostingv1.RemoveDomainResponse, error) {
	s := h.s
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	id, err := uuid.Parse(req.GetSiteId())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, "the site ID is not valid")
	}
	name := strings.ToLower(strings.TrimSpace(req.GetDomain()))
	ip := auth.PeerAddr(ctx)
	now := s.cfg.Now()
	var account uuid.UUID
	err = s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		st, err := lockSite(ctx, q, id)
		if err != nil {
			return err
		}
		account = st.AccountID
		before, err := addressNow(ctx, q, id)
		if err != nil {
			return err
		}
		have, err := q.ListSiteDomains(ctx, []uuid.UUID{id})
		if err != nil {
			return err
		}
		if len(have) > 0 && have[0].Name == name && countPlain(have) > 1 {
			return connect.NewError(connect.CodeFailedPrecondition,
				"this is the site's primary domain: remove its other domains first")
		}
		n, err := q.DeleteSiteDomain(ctx, db.DeleteSiteDomainParams{SiteID: id, Name: name})
		if err != nil {
			return err
		}
		if n == 0 {
			return connect.NewError(connect.CodeNotFound, "the site has no domain "+name)
		}
		if err := q.TouchSite(ctx, db.TouchSiteParams{ID: id, Now: now}); err != nil {
			return err
		}
		_, err = audit.Append(ctx, q, now, audit.Event{
			Action: audit.ActionDomainRemoved, ActorUserID: &p.UserID, ActorIP: &ip,
			TargetType: "site", TargetID: id.String(),
			Details: map[string]string{"site": st.Name, "domain": name},
		})
		if err != nil {
			return err
		}
		if err := (catalogHandler{s}).followAddress(ctx, tx, q, st, before, p.UserID, ip, now); err != nil {
			return err
		}
		return s.events.Publish(ctx, tx, jobs.Event{Type: EventSiteChanged, Subject: id.String()})
	})
	if err != nil {
		return nil, s.fail(ctx, "remove a domain", err)
	}
	m, err := h.one(ctx, account, id)
	if err != nil {
		return nil, err
	}
	return &hostingv1.RemoveDomainResponse{Site: m}, nil
}

func (h siteHandler) RemoveSite(ctx context.Context, req *hostingv1.RemoveSiteRequest) (*hostingv1.RemoveSiteResponse, error) {
	s := h.s
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	id, err := uuid.Parse(req.GetId())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, "the site ID is not valid")
	}
	ip := auth.PeerAddr(ctx)
	now := s.cfg.Now()
	err = s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		if _, err := lockSite(ctx, q, id); err != nil {
			return err
		}
		return h.remove(ctx, tx, q, id, p.UserID, ip, now)
	})
	if err != nil {
		return nil, s.fail(ctx, "remove site", err)
	}
	return &hostingv1.RemoveSiteResponse{}, nil
}

// remove removes a site, and an installation in it that is not done. The
// caller holds the project's lock.
func (h siteHandler) remove(ctx context.Context, tx pgx.Tx, q *db.Queries, id, by uuid.UUID, ip netip.Addr, now time.Time) error {
	had, err := whatSiteHad(ctx, q, id)
	if err != nil {
		return err
	}
	st, err := q.RemoveSite(ctx, db.RemoveSiteParams{ID: id, Now: now, Had: had})
	if store.IsNotFound(err) {
		return errNoSite
	}
	if err != nil {
		return err
	}
	if err := q.DeleteSiteDomains(ctx, id); err != nil {
		return err
	}
	if err := q.DeleteSitePathRoutes(ctx, id); err != nil {
		return err
	}
	if err := h.s.endInstallation(ctx, tx, q, id, by, ip, now); err != nil {
		return err
	}
	if st.CopyOf != nil {
		if err := h.s.removeCopy(ctx, tx, q, id, by, ip, now); err != nil {
			return err
		}
	}
	who, from := actor(by, ip)
	if _, err := audit.Append(ctx, q, now, audit.Event{
		Action: audit.ActionSiteRemoved, ActorUserID: who, ActorIP: from,
		TargetType: "site", TargetID: id.String(), Details: trying(ctx, map[string]string{"name": st.Name}),
	}); err != nil {
		return err
	}
	return h.s.events.Publish(ctx, tx, jobs.Event{Type: EventSiteChanged, Subject: id.String()})
}

// kindMessage is the API's name for a kind from the database.
func kindMessage(kind string) hostingv1.SiteKind {
	switch kind {
	case site.KindPHP:
		return hostingv1.SiteKind_SITE_KIND_PHP
	case site.KindApp:
		return hostingv1.SiteKind_SITE_KIND_APP
	}
	return hostingv1.SiteKind_SITE_KIND_STATIC
}

// kindOf is the database's name for a kind from the API; unspecified is
// static.
func kindOf(k hostingv1.SiteKind) (string, error) {
	switch k {
	case hostingv1.SiteKind_SITE_KIND_UNSPECIFIED, hostingv1.SiteKind_SITE_KIND_STATIC:
		return site.KindStatic, nil
	case hostingv1.SiteKind_SITE_KIND_PHP:
		return site.KindPHP, nil
	case hostingv1.SiteKind_SITE_KIND_APP:
		return site.KindApp, nil
	}
	return "", connect.NewError(connect.CodeInvalidArgument, "choose static files, PHP or an app")
}

// checkPHPVersion returns the version a PHP site gets: the one asked for,
// else the current one, else the default.
func checkPHPVersion(asked, current string) (string, error) {
	v := cmp.Or(asked, current, site.DefaultPHPVersion)
	if _, ok := site.FindPHPVersion(v); !ok {
		return "", connect.NewError(connect.CodeInvalidArgument, site.ErrUnknownPHPVersion.Error())
	}
	return v, nil
}

func (h siteHandler) UpdateSite(ctx context.Context, req *hostingv1.UpdateSiteRequest) (*hostingv1.UpdateSiteResponse, error) {
	s := h.s
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	id, err := uuid.Parse(req.GetId())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, "the site ID is not valid")
	}
	kind, err := kindOf(req.GetKind())
	if err != nil {
		return nil, err
	}
	ip := auth.PeerAddr(ctx)
	now := s.cfg.Now()
	var updated db.Site
	err = s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		st, err := lockSite(ctx, q, id)
		if err != nil {
			return err
		}
		version := st.PhpVersion
		var app backend
		if kind == site.KindApp {
			processID, container := req.GetAppProcessId(), req.GetAppContainer()
			switch { // neither: the current one stays
			case processID != "" || container != nil:
			case st.AppProcessID != nil:
				processID = st.AppProcessID.String()
			case st.ContainerAppID != nil && st.ContainerService != nil:
				container = &hostingv1.ContainerBackend{
					AppId: st.ContainerAppID.String(), Service: *st.ContainerService, ContainerPort: uint32(st.ContainerPort.Int32), //nolint:gosec // 1 to 65535
				}
			}
			if app, err = siteBackend(ctx, q, st.AccountID, processID, container); err != nil {
				return err
			}
		}
		settings := site.PHPSettings{
			MemoryLimitMiB: int(st.PhpMemoryLimitMib), UploadMaxMiB: int(st.PhpUploadMaxMib),
			MaxExecutionSeconds: int(st.PhpMaxExecutionSeconds), DisplayErrors: st.PhpDisplayErrors,
		}
		if kind == site.KindPHP {
			if version, err = checkPHPVersion(req.GetPhpVersion(), st.PhpVersion); err != nil {
				return err
			}
			if ps := req.GetPhpSettings(); ps != nil {
				settings = site.PHPSettings{
					MemoryLimitMiB: int(ps.GetMemoryLimitMib()), UploadMaxMiB: int(ps.GetUploadMaxMib()),
					MaxExecutionSeconds: int(ps.GetMaxExecutionSeconds()), DisplayErrors: ps.GetDisplayErrors(),
				}
				if err := settings.Check(); err != nil {
					return connect.NewError(connect.CodeInvalidArgument, "PHP settings: "+err.Error())
				}
			}
		}
		updated, err = q.UpdateSiteStack(ctx, db.UpdateSiteStackParams{
			ID: id, Kind: kind, PhpVersion: version, AppProcessID: app.process,
			ContainerAppID: app.container, ContainerService: app.service, ContainerPort: app.port,
			PhpMemoryLimitMib: int32(settings.MemoryLimitMiB), PhpUploadMaxMib: int32(settings.UploadMaxMiB), //nolint:gosec // checked above
			PhpMaxExecutionSeconds: int32(settings.MaxExecutionSeconds), PhpDisplayErrors: settings.DisplayErrors, //nolint:gosec // checked above
			Now: now,
		})
		if err != nil {
			return err
		}
		details := map[string]string{"name": st.Name, "kind": kind}
		if req.Folder != nil {
			folder := site.CleanFolder(st.Name, req.GetFolder())
			if err := site.CheckFolder(folder); err != nil {
				return connect.NewError(connect.CodeInvalidArgument, "folder: "+err.Error())
			}
			if folder != st.Folder {
				if st.CopyOf != nil {
					return connect.NewError(connect.CodeFailedPrecondition, "a copy stays in its own folder, where the server holds back its mail and jobs")
				}
				if err := h.mayMove(ctx, q, id); err != nil {
					return err
				}
				if err := q.SetSiteFolder(ctx, db.SetSiteFolderParams{ID: id, Folder: folder, Now: now}); err != nil {
					return err
				}
				details["folder"] = cmp.Or(folder, "the usual one")
			}
		}
		if kind == site.KindApp {
			details["app"] = app.name
		}
		if kind == site.KindPHP {
			details["php"] = version
			details["settings"] = fmt.Sprintf("memory %d MiB, upload %d MiB, %d s, errors shown %t",
				settings.MemoryLimitMiB, settings.UploadMaxMiB, settings.MaxExecutionSeconds, settings.DisplayErrors)
		}
		_, err = audit.Append(ctx, q, now, audit.Event{
			Action: audit.ActionSiteUpdated, ActorUserID: &p.UserID, ActorIP: &ip,
			TargetType: "site", TargetID: id.String(), Details: details,
		})
		if err != nil {
			return err
		}
		return s.events.Publish(ctx, tx, jobs.Event{Type: EventSiteChanged, Subject: id.String()})
	})
	if err != nil {
		return nil, s.fail(ctx, "change site", err)
	}
	m, err := h.one(ctx, updated.AccountID, id)
	if err != nil {
		return nil, err
	}
	return &hostingv1.UpdateSiteResponse{Site: m}, nil
}

func (h siteHandler) ListPhpVersions(context.Context, *hostingv1.ListPhpVersionsRequest) (*hostingv1.ListPhpVersionsResponse, error) {
	now := h.s.cfg.Now()
	res := &hostingv1.ListPhpVersionsResponse{}
	for _, v := range site.PHPVersions {
		res.Versions = append(res.Versions, &hostingv1.PhpVersion{
			Version:              v.Version,
			SecuritySupportUntil: timestamppb.New(v.SecurityUntil),
			SecuritySupported:    v.SecuritySupported(now),
			IsDefault:            v.Version == site.DefaultPHPVersion,
		})
	}
	return res, nil
}

// newDomain is a domain to add.
type newDomain struct {
	name       string
	primary    bool
	redirectTo string
}

// newDomains checks a domain and returns it, with its www. alias if asked
// for. The alias redirects to the domain; a caller that already has a
// primary domain points it there instead. An empty domain is none.
func newDomains(name string, addWWW, primary bool) ([]newDomain, error) {
	if strings.TrimSpace(name) == "" {
		if addWWW {
			return nil, connect.NewError(connect.CodeInvalidArgument, "enter a domain to add www. to")
		}
		if primary {
			return nil, nil
		}
		return nil, connect.NewError(connect.CodeInvalidArgument, "enter a domain, such as example.com")
	}
	if below, ok := site.AllBelow(strings.TrimSpace(name)); ok {
		d, err := site.CleanDomain(below)
		switch {
		case err != nil:
			return nil, connect.NewError(connect.CodeInvalidArgument, err.Error())
		case primary:
			return nil, connect.NewError(connect.CodeInvalidArgument, "a site's first domain is a single one, such as "+d+": add that first, and then *."+d)
		case addWWW:
			return nil, connect.NewError(connect.CodeInvalidArgument, "*."+d+" has all names below "+d+" already: leave www. out")
		}
		return []newDomain{{name: "*." + d}}, nil
	}
	d, err := site.CleanDomain(name)
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err.Error())
	}
	out := []newDomain{{name: d, primary: primary}}
	if w := site.WWW(d); addWWW && w != "" {
		out = append(out, newDomain{name: w, redirectTo: d})
	}
	return out, nil
}

func (h siteHandler) insertDomains(ctx context.Context, tx pgx.Tx, q *db.Queries, a db.HostingAccount, siteID uuid.UUID, domains []newDomain, besideOthers bool, now time.Time) error {
	more := 0
	for _, d := range domains {
		www := slices.ContainsFunc(domains, func(o newDomain) bool { return site.WWW(o.name) == d.name })
		if d.redirectTo == "" && !www {
			more++
		}
	}
	p, _ := auth.PrincipalFrom(ctx)
	if err := plans.TakeDomains(ctx, q, a, more, p != nil && p.Can(auth.PermProjectsManage) || ctx.Value(accountComes{}) != nil, now); err != nil {
		return err
	}
	for _, d := range domains {
		if take, err := h.freeDomain(ctx, q, a, d.name, besideOthers); err != nil {
			return err
		} else if take {
			if err := h.s.takeDomain(ctx, tx, q, d.name, takenByRecord, now); err != nil {
				return err
			}
		}
		if err := h.s.claimed(ctx, q, a, d.name, domainForSite, now); err != nil {
			return err
		}
		var to *string
		if d.redirectTo != "" {
			to = &d.redirectTo
		}
		err := q.InsertSiteDomain(ctx, db.InsertSiteDomainParams{
			Name: d.name, SiteID: siteID, IsPrimary: d.primary, RedirectTo: to, Now: now,
		})
		if store.IsUniqueViolation(err) {
			return connect.NewError(connect.CodeAlreadyExists, d.name+" already belongs to a site")
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// freeDomain refuses a domain that a site of the project may not have, but for one that
// another site has: adding it says so. take says that it has to be taken from there.
func (h siteHandler) freeDomain(ctx context.Context, q *db.Queries, a db.HostingAccount, name string, besideOthers bool) (take bool, err error) {
	if host, err := h.s.cfg.panel(ctx, q, name); err != nil {
		return false, err
	} else if host != "" {
		return false, connect.NewError(connect.CodeInvalidArgument, name+" belongs to the panel's own address, "+host+": choose another domain")
	}
	if take, err = h.s.mayHaveDomain(ctx, q, a, name, besideOthers, domainForSite); err != nil {
		return false, err
	}
	if below, ok := site.AllBelow(name); ok {
		// Its certificate takes a record in the domain's DNS.
		_, err := q.ZoneForNames(ctx, db.ZoneForNamesParams{Name: name, CustomerID: a.CustomerID})
		if store.IsNotFound(err) {
			return false, connect.NewError(connect.CodeFailedPrecondition, name+" needs the DNS of "+below+", or of the domain above it, to be here: add that domain in the section Domains first")
		}
		return take, err
	}
	return take, nil
}

// countPlain counts the domains that are not redirecting aliases.
func countPlain(ds []db.SiteDomain) int {
	n := 0
	for _, d := range ds {
		if d.RedirectTo == nil {
			n++
		}
	}
	return n
}

func domainNames(ds []newDomain) string { return strings.Join(namesOf(ds), ",") }

func namesOf(ds []newDomain) []string {
	names := make([]string, len(ds))
	for i, d := range ds {
		names[i] = d.name
	}
	return names
}

// siteState works out a placed site's state from what its server reported.
func siteState(generation int64, o db.NodeObject) (hostingv1.SiteState, string, string) {
	if o.ObservedGeneration < generation {
		return hostingv1.SiteState_SITE_STATE_APPLYING, "", ""
	}
	switch o.State {
	case "ready":
		return hostingv1.SiteState_SITE_STATE_READY, "", ""
	case "degraded":
		return hostingv1.SiteState_SITE_STATE_DEGRADED, o.Reason, o.Message
	case "failed":
		return hostingv1.SiteState_SITE_STATE_FAILED, o.Reason, o.Message
	}
	return hostingv1.SiteState_SITE_STATE_APPLYING, "", ""
}

// syncSite writes a site's spec into its project's server's desired state,
// or a tombstone once it is removed, and wakes the server's stream. It reads
// the site as it is now, under the server's lock, so a repeated or late
// event changes nothing (ADR-0013).
func (s *Service) syncSite(ctx context.Context, e jobs.Event) error {
	id, ok := parseID(e.Subject)
	if !ok {
		s.log.WarnContext(ctx, "ignored a site event without a site ID", "subject", e.Subject)
		return nil
	}
	first, err := s.store.Queries().GetSiteForSync(ctx, id)
	if store.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	changed := false
	err = s.store.Tx(ctx, func(q *db.Queries) error {
		removed, err := nodes.LockNode(ctx, q, first.NodeID)
		if err != nil || removed {
			return err
		}
		st, err := q.GetSiteForSync(ctx, id)
		if err != nil {
			return err
		}
		obj := nodes.Object{Kind: site.Kind, ID: st.ID, Generation: st.Generation}
		if st.RemovedAt != nil {
			row, err := q.GetNodeObject(ctx, db.GetNodeObjectParams{NodeID: st.NodeID, Kind: site.Kind, ObjectID: st.ID})
			if store.IsNotFound(err) {
				return nil // never placed: nothing to take off
			}
			if err != nil {
				return err
			}
			last := &agentv1.DesiredObject{}
			if err := proto.Unmarshal(row.Spec, last); err != nil {
				return err
			}
			obj.Deleted, obj.Spec = true, last
		} else {
			domains, err := q.ListSiteDomains(ctx, []uuid.UUID{st.ID})
			if err != nil {
				return err
			}
			spec := &agentv1.SiteSpec{
				Account: st.AccountName, Uid: uint32(st.Uid), Name: st.Name, Kind: st.Kind, //nolint:gosec // UIDs are in the account range
				DocumentRoot: site.DocumentRoot(st.AccountName, st.Name, st.Folder), LockSha256: st.LockSha256, Unwatched: !st.Watched, UnlimitedSignIns: !st.SignInsLimited,
			}
			if spec.Rules, err = rulesSpec(st.Rules); err != nil {
				return err
			}
			if st.CopyOf != nil && st.CopyOfName != nil {
				spec.Copy = &agentv1.SiteCopySpec{OfSite: *st.CopyOfName, Address: st.CopyAddress}
				if st.CopiedAt != nil {
					spec.Copy.MadeAt = timestamppb.New(*st.CopiedAt)
				}
			}
			if st.Kind != site.KindStatic {
				spec.PageCacheSeconds = uint32(st.CacheSeconds) //nolint:gosec // 0 to 3600
			}
			if st.Kind == site.KindApp {
				spec.AppPort = serverPort(st.AppPort, st.ContainerAppPort)
			}
			routes, err := q.ListSitePathRoutes(ctx, []uuid.UUID{st.ID})
			if err != nil {
				return err
			}
			for _, r := range routes {
				if port := serverPort(r.Port, r.ContainerAppPort); port != 0 {
					spec.PathRoutes = append(spec.PathRoutes, &agentv1.SitePathRoute{Prefix: r.Prefix, Port: port})
				}
			}
			if st.Kind == site.KindPHP {
				spec.Php = &agentv1.PhpSpec{
					Version:             st.PhpVersion,
					MemoryLimitMib:      uint32(st.PhpMemoryLimitMib),      //nolint:gosec // 32 to 4096, checked by the database
					UploadMaxMib:        uint32(st.PhpUploadMaxMib),        //nolint:gosec // 1 to 2048
					MaxExecutionSeconds: uint32(st.PhpMaxExecutionSeconds), //nolint:gosec // 1 to 3600
					DisplayErrors:       st.PhpDisplayErrors,
				}
			}
			a, err := q.GetHostingAccount(ctx, st.AccountID)
			if err != nil {
				return err
			}
			spec.LedFrom = addressTexts(a.LedFrom)
			waits, err := waiting(ctx, q, a.CustomerID)
			if err != nil {
				return err
			}
			for _, d := range domains {
				if waits.of(d.Name) != nil {
					continue // nobody has shown that it is theirs
				}
				sd := &agentv1.SiteDomain{Name: d.Name}
				if d.RedirectTo != nil {
					sd.RedirectTo = *d.RedirectTo
				}
				spec.Domains = append(spec.Domains, sd)
			}
			ipv4, _, err := setup.PublicAddresses(ctx, q)
			if err != nil {
				return err
			}
			if p := previewOf(st.Preview, st.Name, st.AccountName, ipv4); p != "" {
				spec.Domains = append(spec.Domains, &agentv1.SiteDomain{Name: p, Unlisted: st.Preview != ""})
			}
			obj.Spec = &agentv1.DesiredObject{Spec: &agentv1.DesiredObject_Site{Site: spec}}
		}
		changed, err = nodes.Put(ctx, q, st.NodeID, obj)
		return err
	})
	if err != nil {
		return err
	}
	if changed {
		s.nodes.Notify(first.NodeID)
	}
	return nil
}

// edgeCertificates returns the certificates each server's edge last
// reported, by server and host.
func edgeCertificates(ctx context.Context, q *db.Queries) (map[uuid.UUID]map[string]*nodev1.EdgeCertificate, error) {
	edges, err := q.ListLiveNodeObjects(ctx, edgeapi.Kind)
	if err != nil {
		return nil, err
	}
	out := make(map[uuid.UUID]map[string]*nodev1.EdgeCertificate, len(edges))
	for _, e := range edges {
		r := &agentv1.EdgeReport{}
		if len(e.Report) == 0 || proto.Unmarshal(e.Report, r) != nil {
			continue
		}
		m := make(map[string]*nodev1.EdgeCertificate, len(r.GetCertificates()))
		for _, c := range r.GetCertificates() {
			if old := m[c.GetHost()]; old == nil || c.GetNotAfter().AsTime().After(old.GetNotAfter().AsTime()) {
				m[c.GetHost()] = c
			}
		}
		out[e.NodeID] = m
	}
	return out, nil
}

// syncAllSites places every site again, after setup's answers changed: the
// server's public address names their previews.
func (s *Service) syncAllSites(ctx context.Context, _ jobs.Event) error {
	rows, err := s.store.Queries().ListSites(ctx, nil)
	if err != nil {
		return err
	}
	for _, r := range rows {
		if err := s.syncSite(ctx, jobs.Event{Type: EventSiteChanged, Subject: r.ID.String()}); err != nil {
			return err
		}
	}
	return nil
}

// dnsTimeout bounds the lookups of one domain.
const dnsTimeout = 5 * time.Second

func (h siteHandler) CheckDomains(ctx context.Context, req *hostingv1.CheckDomainsRequest) (*hostingv1.CheckDomainsResponse, error) {
	id, err := uuid.Parse(req.GetSiteId())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, "the site ID is not valid")
	}
	q := h.s.store.Queries()
	st, err := q.GetSiteForSync(ctx, id)
	if store.IsNotFound(err) || (err == nil && st.RemovedAt != nil) {
		return nil, errNoSite
	}
	if err != nil {
		return nil, h.s.fail(ctx, "read the site", err)
	}
	domains, err := q.ListSiteDomains(ctx, []uuid.UUID{id})
	if err != nil {
		return nil, h.s.fail(ctx, "read the domains", err)
	}
	ipv4, ipv6, err := setup.PublicAddresses(ctx, q)
	if err != nil {
		return nil, h.s.fail(ctx, "read the public addresses", err)
	}
	want := map[netip.Addr]bool{}
	for _, a := range []string{ipv4, ipv6} {
		if ip, err := netip.ParseAddr(a); err == nil {
			want[ip.Unmap()] = true
		}
	}
	// The lookups run together, so a site with many domains takes as long
	// as its slowest one.
	res := &hostingv1.CheckDomainsResponse{Checks: make([]*hostingv1.DomainCheck, len(domains))}
	var wg sync.WaitGroup
	for i, d := range domains {
		wg.Go(func() { res.Checks[i] = h.checkDomain(ctx, d.Name, want) })
	}
	wg.Wait()
	return res, nil
}

// lookupFailed is what the problem of a domain begins with if the DNS did not say where it leads.
const lookupFailed = "the lookup failed: "

// checkDomain looks up a domain: it points here if it resolves to at least
// one address and every address is one of the server's.
func (h siteHandler) checkDomain(ctx context.Context, name string, want map[netip.Addr]bool) *hostingv1.DomainCheck {
	host := name
	if below, ok := site.AllBelow(name); ok {
		host = "innkeeper-looks." + below
	}
	c := &hostingv1.DomainCheck{Name: name}
	ctx, cancel := context.WithTimeout(ctx, dnsTimeout)
	defer cancel()
	addrs, err := h.s.cfg.Resolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		var dnsErr *net.DNSError
		if errors.As(err, &dnsErr) && dnsErr.IsNotFound {
			c.Problem = "it has no A or AAAA record yet"
		} else {
			c.Problem = lookupFailed + err.Error()
		}
		return c
	}
	c.PointsHere = len(addrs) > 0 && len(want) > 0
	for _, a := range addrs {
		c.Addresses = append(c.Addresses, a.Unmap().String())
		if !want[a.Unmap()] {
			c.PointsHere = false
		}
	}
	return c
}

func (h siteHandler) AddPathRoute(ctx context.Context, req *hostingv1.AddPathRouteRequest) (*hostingv1.AddPathRouteResponse, error) {
	s := h.s
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	id, err := uuid.Parse(req.GetSiteId())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, "the site ID is not valid")
	}
	prefix := strings.TrimSpace(req.GetPrefix())
	if err := site.CheckPathPrefix(prefix); err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err.Error())
	}
	ip := auth.PeerAddr(ctx)
	now := s.cfg.Now()
	var account uuid.UUID
	err = s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		st, err := lockSite(ctx, q, id)
		if err != nil {
			return err
		}
		account = st.AccountID
		app, err := siteBackend(ctx, q, st.AccountID, req.GetProcessId(), req.GetContainer())
		if err != nil {
			return err
		}
		if n, err := q.CountSitePathRoutes(ctx, id); err != nil {
			return err
		} else if n >= site.MaxPathRoutes {
			return connect.NewError(connect.CodeResourceExhausted,
				fmt.Sprintf("a site can have %d path routes: remove one first", site.MaxPathRoutes))
		}
		err = q.InsertSitePathRoute(ctx, db.InsertSitePathRouteParams{
			SiteID: id, Prefix: prefix, ProcessID: app.process,
			ContainerAppID: app.container, ContainerService: app.service, ContainerPort: app.port, Now: now,
		})
		if store.IsUniqueViolation(err) {
			return connect.NewError(connect.CodeAlreadyExists, "the site sends "+prefix+" to an app already: remove that route first")
		}
		if err != nil {
			return err
		}
		if err := q.TouchSite(ctx, db.TouchSiteParams{ID: id, Now: now}); err != nil {
			return err
		}
		_, err = audit.Append(ctx, q, now, audit.Event{
			Action: audit.ActionPathRouteAdded, ActorUserID: &p.UserID, ActorIP: &ip,
			TargetType: "site", TargetID: id.String(),
			Details: map[string]string{"site": st.Name, "prefix": prefix, "app": app.name},
		})
		if err != nil {
			return err
		}
		return s.events.Publish(ctx, tx, jobs.Event{Type: EventSiteChanged, Subject: id.String()})
	})
	if err != nil {
		return nil, s.fail(ctx, "add a path route", err)
	}
	m, err := h.one(ctx, account, id)
	if err != nil {
		return nil, err
	}
	return &hostingv1.AddPathRouteResponse{Site: m}, nil
}

func (h siteHandler) RemovePathRoute(ctx context.Context, req *hostingv1.RemovePathRouteRequest) (*hostingv1.RemovePathRouteResponse, error) {
	s := h.s
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	id, err := uuid.Parse(req.GetSiteId())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, "the site ID is not valid")
	}
	prefix := strings.TrimSpace(req.GetPrefix())
	ip := auth.PeerAddr(ctx)
	now := s.cfg.Now()
	var account uuid.UUID
	err = s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		st, err := q.LockSite(ctx, id)
		if store.IsNotFound(err) {
			return errNoSite
		}
		if err != nil {
			return err
		}
		account = st.AccountID
		n, err := q.DeleteSitePathRoute(ctx, db.DeleteSitePathRouteParams{SiteID: id, Prefix: prefix})
		if err != nil {
			return err
		}
		if n == 0 {
			return connect.NewError(connect.CodeNotFound, "the site has no path route "+prefix)
		}
		if err := q.TouchSite(ctx, db.TouchSiteParams{ID: id, Now: now}); err != nil {
			return err
		}
		_, err = audit.Append(ctx, q, now, audit.Event{
			Action: audit.ActionPathRouteRemoved, ActorUserID: &p.UserID, ActorIP: &ip,
			TargetType: "site", TargetID: id.String(),
			Details: map[string]string{"site": st.Name, "prefix": prefix},
		})
		if err != nil {
			return err
		}
		return s.events.Publish(ctx, tx, jobs.Event{Type: EventSiteChanged, Subject: id.String()})
	})
	if err != nil {
		return nil, s.fail(ctx, "remove a path route", err)
	}
	m, err := h.one(ctx, account, id)
	if err != nil {
		return nil, err
	}
	return &hostingv1.RemovePathRouteResponse{Site: m}, nil
}
