// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"context"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/timestamppb"

	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/hosting/zone"
	"github.com/yacineoualid/innkeeper/internal/jobs"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// EventZoneLeads is published when a zone's domain leads here now, does not any
// more, or is no longer a zone here. Its subject is the zone's ID.
const EventZoneLeads = "hosting.zone_leads"

// How a zone's domain leads here, in the database.
const (
	leadsNotYet   = "not_yet"
	leadsHere     = "used"
	leadsPartly   = "partly"
	leadsNoLonger = "no_longer"
)

var zoneUses = map[string]hostingv1.ZoneUse{
	leadsNotYet: hostingv1.ZoneUse_ZONE_USE_NOT_YET, leadsHere: hostingv1.ZoneUse_ZONE_USE_USED,
	leadsPartly: hostingv1.ZoneUse_ZONE_USE_PARTLY, leadsNoLonger: hostingv1.ZoneUse_ZONE_USE_NO_LONGER,
}

const (
	// zonesLookEvery is how often Innkeeper sees which zones it has to look at,
	// and zonesAtOnce how many it asks about at the same time.
	zonesLookEvery = time.Minute
	zonesAtOnce    = 8
	// A zone is looked at every hour, and more often while somebody waits for it.
	zoneLookAfter    = time.Hour
	zoneNewLookAfter = 10 * time.Minute
	zoneNewFor       = 48 * time.Hour
	// lookAgainAfter is how soon somebody can have a zone looked at again.
	lookAgainAfter = 5 * time.Second
	// findsAtOnce is how many domains' records are looked for at the same time.
	// Each is up to 600 questions to others.
	findsAtOnce = 4
	findTimeout = 25 * time.Second
)

// own reports whether a name server is one of the installation's, by its name or
// by its address: somebody may have given it another name of their own.
func (s *Service) own(ctx context.Context, by ownServers, server string) bool {
	if slices.Contains(by.names, server) {
		return true
	}
	ctx, cancel := context.WithTimeout(ctx, dnsTimeout)
	defer cancel()
	found, err := s.cfg.Resolver.LookupNetIP(ctx, "ip", server)
	return err == nil && slices.ContainsFunc(found, func(a netip.Addr) bool { return slices.Contains(by.addresses, a.Unmap()) })
}

// delegation asks the registry where a domain leads, and says how many of its
// name servers are the installation's.
func (s *Service) delegation(ctx context.Context, q *db.Queries, name string) (zone.Delegation, int, error) {
	by, err := readOwnServers(ctx, q)
	if err != nil {
		return zone.Delegation{}, 0, err
	}
	d, err := s.cfg.Domains.Delegation(ctx, name)
	if err != nil {
		return d, 0, err
	}
	own := 0
	for _, server := range d.Servers {
		if s.own(ctx, by, server) {
			own++
		}
	}
	return d, own, nil
}

// mayAskAt says which name servers Innkeeper asks: those that the whole internet
// reaches, and in a network of one's own, where the installation's own address
// is private, others there as well.
func (s *Service) mayAskAt(a netip.Addr) bool {
	ctx, cancel := context.WithTimeout(context.Background(), dnsTimeout)
	defer cancel()
	return s.reachable(ctx, a)
}

func (s *Service) reachable(ctx context.Context, a netip.Addr) bool {
	if zone.Public(a) {
		return true
	}
	if !a.IsPrivate() {
		return false
	}
	own, err := publicAddresses(ctx, s.store.Queries())
	return err == nil && slices.ContainsFunc(own, netip.Addr.IsPrivate)
}

// lookAtZone asks the registry about a zone and keeps what it says.
func (s *Service) lookAtZone(ctx context.Context, id uuid.UUID, name, before string) error {
	q := s.store.Queries()
	d, own, err := s.delegation(ctx, q, name)
	if err != nil {
		if ctx.Err() == nil {
			if err := q.ZoneLookFailed(ctx, db.ZoneLookFailedParams{ID: id, Now: s.cfg.Now()}); err != nil {
				return err
			}
		}
		return err
	}
	leads := leadsNotYet
	switch {
	case own > 0 && own == len(d.Servers):
		leads = leadsHere
	case own > 0:
		leads = leadsPartly
	case before != "" && before != leadsNotYet:
		leads = leadsNoLonger
	}
	return s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		n, err := q.ZoneLookedAt(ctx, db.ZoneLookedAtParams{
			ID: id, Leads: leads, FoundServers: nonNil(d.Servers), FoundSigners: nonNil(d.Signers), Now: s.cfg.Now(),
		})
		if err != nil || n == 0 {
			return err
		}
		if err := s.endSigning(ctx, tx, q, id); err != nil || leads == before {
			return err
		}
		return s.events.Publish(ctx, tx, jobs.Event{Type: EventZoneLeads, Subject: id.String()})
	})
}

func nonNil(list []string) []string {
	if list == nil {
		return []string{}
	}
	return list
}

// watchZones looks at every zone from time to time, until ctx ends.
func (s *Service) watchZones(ctx context.Context) {
	t := time.NewTicker(zonesLookEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-s.newZone:
		}
		// Servers come and go, and get other addresses.
		if err := s.refreshNameServers(ctx); err != nil && ctx.Err() == nil {
			s.log.WarnContext(ctx, "could not look at the name servers", "error", err)
		}
		if err := s.lookAtZones(ctx); err != nil && ctx.Err() == nil {
			s.log.WarnContext(ctx, "could not look where the zones' domains lead", "error", err)
		}
	}
}

func (s *Service) lookAtZones(ctx context.Context) error {
	now := s.cfg.Now()
	list, err := s.store.Queries().ZonesToLookAt(ctx, db.ZonesToLookAtParams{
		Before: now.Add(-zoneLookAfter), Soon: now.Add(-zoneNewLookAfter), NewSince: now.Add(-zoneNewFor),
	})
	if err != nil {
		return err
	}
	var wg sync.WaitGroup
	places := make(chan struct{}, zonesAtOnce)
	for _, z := range list {
		places <- struct{}{}
		wg.Go(func() {
			defer func() { <-places }()
			if err := s.lookAtZone(ctx, z.ID, z.Name, z.Leads); err != nil && ctx.Err() == nil {
				s.log.DebugContext(ctx, "could not ask the registry where a domain leads", "domain", z.Name, "error", err)
			}
		})
	}
	wg.Wait()
	return nil
}

func (h zoneHandler) LookAtZone(ctx context.Context, req *hostingv1.LookAtZoneRequest) (*hostingv1.LookAtZoneResponse, error) {
	id, err := uuid.Parse(req.GetZoneId())
	if err != nil {
		return nil, errNoZone
	}
	s, q := h.s, h.s.store.Queries()
	z, err := q.GetZone(ctx, id)
	if store.IsNotFound(err) || err == nil && z.RemovedAt != nil {
		return nil, errNoZone
	}
	if err != nil {
		return nil, s.fail(ctx, "read a zone", err)
	}
	if z.LookedAt == nil || !s.cfg.Now().Before(z.LookedAt.Add(lookAgainAfter)) {
		if err := s.lookAtZone(ctx, id, z.Name, z.Leads); err != nil {
			return nil, s.registryFail(ctx, z.Name, err)
		}
	}
	m, err := h.one(ctx, id)
	if err != nil {
		return nil, err
	}
	return &hostingv1.LookAtZoneResponse{Zone: m}, nil
}

// registryFail says that nobody said where a domain leads.
func (s *Service) registryFail(ctx context.Context, name string, err error) error {
	if connect.CodeOf(err) == connect.CodeFailedPrecondition {
		return err
	}
	s.log.WarnContext(ctx, "could not ask the registry where a domain leads", "domain", name, "error", err)
	return connect.NewError(connect.CodeFailedPrecondition, "the registry did not say where "+name+" leads: try again in a minute")
}

func (h zoneHandler) FindRecords(ctx context.Context, req *hostingv1.FindRecordsRequest) (*hostingv1.FindRecordsResponse, error) {
	s, q := h.s, h.s.store.Queries()
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	project, err := uuid.Parse(req.GetProjectId())
	if err != nil {
		return nil, errNoProject
	}
	name, err := zone.CheckDomain(req.GetDomain())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, "domain: "+err.Error())
	}
	a, err := q.GetHostingAccount(ctx, project)
	if store.IsNotFound(err) {
		return nil, errNoProject
	}
	if err != nil {
		return nil, s.fail(ctx, "read a project", err)
	}
	if _, err := s.mayHaveDomain(ctx, q, a, name, req.GetBesideOthers(), domainForZone); err != nil {
		return nil, s.fail(ctx, "see whose a domain is", err)
	}
	if err := h.mayLead(ctx, p, project, name); err != nil {
		return nil, err
	}
	// What the project's own sites are called is worth a question.
	sites, err := q.SiteNamesIn(ctx, db.SiteNamesInParams{AccountID: project, Domain: name})
	if err != nil {
		return nil, s.fail(ctx, "read a project's domains", err)
	}
	var names []string
	for _, d := range sites {
		if n, ok := zone.Relative(name, d); ok {
			names = append(names, n)
		}
	}
	select {
	case s.finds <- struct{}{}:
		defer func() { <-s.finds }()
	case <-ctx.Done():
		return nil, connect.NewError(connect.CodeDeadlineExceeded, "too many people look for their records at the moment: try again in a minute")
	}
	by, err := readOwnServers(ctx, q)
	if err != nil {
		return nil, s.fail(ctx, "read the name servers", err)
	}
	ctx, cancel := context.WithTimeout(ctx, findTimeout)
	defer cancel()
	found, err := s.cfg.Domains.Find(ctx, name, names)
	out := &hostingv1.FindRecordsResponse{Domain: name, NameServers: found.Servers, RegistrySigned: len(found.Signers) > 0}
	if err != nil && len(found.Servers) == 0 {
		return nil, s.registryFail(ctx, name, err)
	}
	out.Records, out.LeftOut, out.Incomplete = recordMessages(found.Records), found.LeftOut, err != nil || found.Silent > 0
	for _, server := range found.Servers {
		out.LeadsHere = out.LeadsHere || s.own(ctx, by, server)
	}
	return out, nil
}

func (h zoneHandler) ReadZoneFile(_ context.Context, req *hostingv1.ReadZoneFileRequest) (*hostingv1.ReadZoneFileResponse, error) {
	name, err := zone.CheckDomain(req.GetDomain())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, "domain: "+err.Error())
	}
	records, left, err := zone.ReadFile(name, req.GetFile())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err.Error())
	}
	return &hostingv1.ReadZoneFileResponse{Records: recordMessages(records), LeftOut: left}, nil
}

func (h zoneHandler) WriteZoneFile(ctx context.Context, req *hostingv1.WriteZoneFileRequest) (*hostingv1.WriteZoneFileResponse, error) {
	id, err := uuid.Parse(req.GetZoneId())
	if err != nil {
		return nil, errNoZone
	}
	q := h.s.store.Queries()
	z, err := q.GetZone(ctx, id)
	if store.IsNotFound(err) || err == nil && z.RemovedAt != nil {
		return nil, errNoZone
	}
	if err != nil {
		return nil, h.s.fail(ctx, "read a zone", err)
	}
	records, err := h.version(ctx, q, id, z.Version)
	if err != nil {
		return nil, err
	}
	about, err := aboutServers(ctx, q)
	if err != nil {
		return nil, h.s.fail(ctx, "read the name servers", err)
	}
	names, err := q.ZoneSites(ctx, id)
	if err != nil {
		return nil, h.s.fail(ctx, "read a zone's sites", err)
	}
	for _, n := range names {
		records = append(records, about.leadHere(z.Name, n.Name)...)
	}
	mail, err := mailRecordsOf(ctx, q, id)
	if err != nil {
		return nil, h.s.fail(ctx, "read a zone's records for mail", err)
	}
	brand, err := q.BrandOfProject(ctx, z.AccountID)
	if err != nil {
		return nil, h.s.fail(ctx, "read whose brand a project has", err)
	}
	about = about.forBrand(brand)
	records = slices.Concat(records, mail)
	records = slices.Concat(records, about.glue(z.Name, records))
	return &hostingv1.WriteZoneFileResponse{File: zone.WriteFile(z.Name, records, zone.Servers{Names: about.all()}, uint32(z.Serial))}, nil //nolint:gosec // bounded by the database
}

// withUse adds to a zone's message what the registry said.
func withUse(m *hostingv1.Zone, z db.Zone) *hostingv1.Zone {
	m.Use, m.FoundServers, m.RegistrySigned = zoneUses[z.Leads], z.FoundServers, len(z.FoundSigners) > 0
	if z.LookedAt != nil && !z.LookedAt.IsZero() {
		m.LookedAt = timestamppb.New(*z.LookedAt)
	}
	return m
}

// addressesOf remembers for a while what the name servers' names lead to: every
// look at a project's zones asks.
type addressesOf struct {
	mu    sync.Mutex
	names string
	until time.Time
	one   bool
}

const addressesFor = 10 * time.Minute

// oneAddress reports whether all name servers are the same server, by what their
// names lead to. While that is not known, they are taken to be: there is one
// server with zones.
func (s *Service) oneAddress(ctx context.Context, names []string) bool {
	k := &s.nameServers
	k.mu.Lock()
	defer k.mu.Unlock()
	if key, now := strings.Join(names, " "), s.cfg.Now(); k.names != key || now.After(k.until) {
		k.names, k.until, k.one = key, now.Add(addressesFor), s.askOneAddress(ctx, names)
	}
	return k.one
}

func (s *Service) askOneAddress(ctx context.Context, names []string) bool {
	seen := map[netip.Addr]bool{}
	for _, n := range names {
		c, cancel := context.WithTimeout(ctx, dnsTimeout)
		found, err := s.cfg.Resolver.LookupNetIP(c, "ip4", strings.TrimSuffix(n, "."))
		cancel()
		if err != nil {
			continue
		}
		for _, a := range found {
			seen[a.Unmap()] = true
		}
	}
	return len(seen) < 2
}
