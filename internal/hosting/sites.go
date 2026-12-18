// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"context"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/hosting/site"
	"github.com/yacineoualid/innkeeper/internal/setup"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// siteHandler serves innkeeper.hosting.v1.SiteService (ADR-0020). Sites are
// kept here; their servers get them in the next step of slice 2.
type siteHandler struct{ s *Service }

var errNoSite = connect.NewError(connect.CodeNotFound, "no site has this ID, or it was removed")

// siteKindStatic is the kind of static sites in the database.
const siteKindStatic = "static"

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
	return &hostingv1.ListSitesResponse{Sites: sites}, nil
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
	ipv4, ipv6, err := setup.PublicAddresses(ctx, q)
	if err != nil {
		return nil, err
	}
	out := make([]*hostingv1.Site, len(rows))
	for i, r := range rows {
		out[i] = siteMessage(r, bySite[r.ID], ipv4, ipv6)
	}
	return out, nil
}

func siteMessage(r db.ListSitesRow, domains []db.SiteDomain, ipv4, ipv6 string) *hostingv1.Site {
	m := &hostingv1.Site{
		Id:           r.ID.String(),
		ProjectId:    r.AccountID.String(),
		ProjectName:  r.AccountName,
		Name:         r.Name,
		Kind:         hostingv1.SiteKind_SITE_KIND_STATIC,
		DocumentRoot: site.DocumentRoot(r.AccountName, r.Name),
		State:        hostingv1.SiteState_SITE_STATE_WAITING,
		CreatedAt:    timestamppb.New(r.CreatedAt),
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
	domains, err := newDomains(req.GetDomain(), req.GetAddWww(), true)
	if err != nil {
		return nil, err
	}
	ip := auth.PeerAddr(ctx)
	now := s.cfg.Now()
	var created db.Site
	err = s.store.Tx(ctx, func(q *db.Queries) error {
		a, err := q.GetHostingAccount(ctx, accountID)
		if store.IsNotFound(err) || (err == nil && (a.RemovedAt != nil || a.DeletedAt != nil)) {
			return connect.NewError(connect.CodeNotFound, "no project has this ID, or it is being removed")
		}
		if err != nil {
			return err
		}
		created, err = q.InsertSite(ctx, db.InsertSiteParams{
			AccountID: accountID, Name: name, Kind: siteKindStatic, CreatedBy: &p.UserID, Now: now,
		})
		if store.IsUniqueViolation(err) {
			return connect.NewError(connect.CodeAlreadyExists, "the project already has a site named "+name)
		}
		if err != nil {
			return err
		}
		if err := insertDomains(ctx, q, created.ID, domains, now); err != nil {
			return err
		}
		_, err = audit.Append(ctx, q, now, audit.Event{
			Action: audit.ActionSiteCreated, ActorUserID: &p.UserID, ActorIP: &ip,
			TargetType: "site", TargetID: created.ID.String(),
			Details: map[string]string{"name": name, "project": a.Name, "domains": domainNames(domains)},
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
	ip := auth.PeerAddr(ctx)
	now := s.cfg.Now()
	var account uuid.UUID
	err = s.store.Tx(ctx, func(q *db.Queries) error {
		st, err := q.LockSite(ctx, id)
		if store.IsNotFound(err) {
			return errNoSite
		}
		if err != nil {
			return err
		}
		account = st.AccountID
		have, err := q.ListSiteDomains(ctx, []uuid.UUID{id})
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
		if err := insertDomains(ctx, q, id, domains, now); err != nil {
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
		return err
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
	err = s.store.Tx(ctx, func(q *db.Queries) error {
		st, err := q.LockSite(ctx, id)
		if store.IsNotFound(err) {
			return errNoSite
		}
		if err != nil {
			return err
		}
		account = st.AccountID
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
		return err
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
	err = s.store.Tx(ctx, func(q *db.Queries) error {
		st, err := q.RemoveSite(ctx, db.RemoveSiteParams{ID: id, Now: now})
		if store.IsNotFound(err) {
			return errNoSite
		}
		if err != nil {
			return err
		}
		if err := q.DeleteSiteDomains(ctx, id); err != nil {
			return err
		}
		_, err = audit.Append(ctx, q, now, audit.Event{
			Action: audit.ActionSiteRemoved, ActorUserID: &p.UserID, ActorIP: &ip,
			TargetType: "site", TargetID: id.String(), Details: map[string]string{"name": st.Name},
		})
		return err
	})
	if err != nil {
		return nil, s.fail(ctx, "remove site", err)
	}
	return &hostingv1.RemoveSiteResponse{}, nil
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

func insertDomains(ctx context.Context, q *db.Queries, siteID uuid.UUID, domains []newDomain, now time.Time) error {
	for _, d := range domains {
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

func domainNames(ds []newDomain) string {
	names := make([]string, len(ds))
	for i, d := range ds {
		names[i] = d.name
	}
	return strings.Join(names, ",")
}
