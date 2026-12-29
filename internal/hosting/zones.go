// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connectproto"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	"github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1/hostingv1connect"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/hosting/zone"
	"github.com/yacineoualid/innkeeper/internal/jobs"
	"github.com/yacineoualid/innkeeper/internal/nodes"
	"github.com/yacineoualid/innkeeper/internal/plans"
	"github.com/yacineoualid/innkeeper/internal/setup"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// EventZoneChanged is published when a zone is created, changed or removed. Its
// subject is the zone's ID.
const EventZoneChanged = "hosting.zone_changed"

const (
	// maxZoneVersions is how many versions of a zone are kept.
	maxZoneVersions = 100
	// roleDNS is the servers' role to answer for zones.
	roleDNS = "dns"
)

var (
	errNoZone        = connect.NewError(connect.CodeNotFound, "no zone has this ID, or it was removed")
	errNoZoneVersion = connect.NewError(connect.CodeNotFound, "this version of the zone is not kept any more")
	errZoneMoved     = connect.NewError(connect.CodeAborted, "somebody else changed this zone meanwhile: look at it again, then make your changes")
	errNoNameServers = connect.NewError(connect.CodeFailedPrecondition,
		"this installation has no name servers yet: their names are entered in Settings, under Server identity")
	errLeadsHere = connect.NewError(connect.CodeFailedPrecondition,
		"this domain leads here already, and was not yours here before. Ask your host to add it: they can see that it is yours")
)

// DomainLookup asks the registries where domains lead; *zone.Lookup does.
type DomainLookup interface {
	Delegation(ctx context.Context, domain string) (zone.Delegation, error)
	// Find looks for a domain's records at its present name servers.
	Find(ctx context.Context, domain string, names []string) (zone.Found, error)
	// Texts returns the texts at a name.
	Texts(ctx context.Context, name string) ([]string, error)
}

// zoneHandler serves innkeeper.hosting.v1.ZoneService (ADR-0036). Each change
// publishes EventZoneChanged; a job then brings the zone to every server with
// the role dns.
type zoneHandler struct{ s *Service }

var _ hostingv1connect.ZoneServiceHandler = zoneHandler{}

// storedRecord is a zone.Record as the database keeps it.
type storedRecord struct {
	Name string `json:"name"`
	Type string `json:"type"`
	TTL  uint32 `json:"ttl"`
	Data string `json:"data"`
}

func storeRecords(records []zone.Record) ([]byte, error) {
	out := make([]storedRecord, len(records))
	for i, r := range records {
		out[i] = storedRecord(r)
	}
	return json.Marshal(out)
}

func readRecords(b []byte) ([]zone.Record, error) {
	var in []storedRecord
	if err := json.Unmarshal(b, &in); err != nil {
		return nil, fmt.Errorf("read a zone's records: %w", err)
	}
	out := make([]zone.Record, len(in))
	for i, r := range in {
		out[i] = zone.Record(r)
	}
	return out, nil
}

func recordMessages(records []zone.Record) []*hostingv1.Record {
	out := make([]*hostingv1.Record, len(records))
	for i, r := range records {
		out[i] = &hostingv1.Record{Name: r.Name, Type: r.Type, Ttl: r.TTL, Data: r.Data}
	}
	return out
}

// checkRecords returns the records of a request as they are kept.
func checkRecords(domain string, in []*hostingv1.Record) ([]zone.Record, error) {
	records := make([]zone.Record, len(in))
	for i, r := range in {
		records[i] = zone.Record{Name: r.GetName(), Type: r.GetType(), TTL: r.GetTtl(), Data: r.GetData()}
	}
	out, bad := zone.Check(domain, records)
	if len(bad) == 0 {
		return out, nil
	}
	detail := &hostingv1.RecordProblems{}
	for _, p := range bad {
		detail.Problems = append(detail.Problems, &hostingv1.RecordProblem{Index: uint32(p.Index), Message: p.Message}) //nolint:gosec // at most 1000
	}
	text := bad[0].Message
	if i := bad[0].Index; i < len(in) {
		text = fmt.Sprintf("%s record of %s: %s", strings.ToUpper(in[i].GetType()), zone.Full(domain, in[i].GetName()), text)
	}
	if len(bad) > 1 {
		text = fmt.Sprintf("%d records are not right. The first is the %s", len(bad), text)
	}
	err := connect.NewError(connect.CodeInvalidArgument, text)
	d, derr := connectproto.NewErrorDetail(detail)
	if derr != nil {
		return nil, err
	}
	return nil, err.WithDetail(d)
}

func zoneMessage(r db.ListZonesRow) *hostingv1.Zone {
	z := r.Zone
	m := withUse(&hostingv1.Zone{
		Id: z.ID.String(), ProjectId: z.AccountID.String(), Name: z.Name, Version: uint32(z.Version), Records: uint32(r.Records), //nolint:gosec // small and positive
		State: hostingv1.ZoneState_ZONE_STATE_APPLYING, CreatedAt: timestamppb.New(z.CreatedAt), UpdatedAt: timestamppb.New(z.UpdatedAt),
	}, z)
	m.Dnssec = dnssecOf(z, r.Dnskey)
	switch {
	case r.Problem != "":
		m.State, m.Message = hostingv1.ZoneState_ZONE_STATE_FAILED, r.Problem
	case r.Servers > 0 && r.Ready >= r.Servers:
		m.State = hostingv1.ZoneState_ZONE_STATE_READY
	}
	return m
}

func (h zoneHandler) one(ctx context.Context, id uuid.UUID) (*hostingv1.Zone, error) {
	rows, err := h.s.store.Queries().ListZones(ctx, db.ListZonesParams{ID: id})
	if err != nil {
		return nil, h.s.fail(ctx, "read a zone", err)
	}
	if len(rows) != 1 {
		return nil, errNoZone
	}
	return zoneMessage(rows[0]), nil
}

func (h zoneHandler) ListZones(ctx context.Context, req *hostingv1.ListZonesRequest) (*hostingv1.ListZonesResponse, error) {
	project, err := uuid.Parse(req.GetProjectId())
	if err != nil {
		return nil, errNoProject
	}
	q := h.s.store.Queries()
	rows, err := q.ListZones(ctx, db.ListZonesParams{AccountID: project})
	if err != nil {
		return nil, h.s.fail(ctx, "list zones", err)
	}
	about, err := aboutServers(ctx, q)
	if err != nil {
		return nil, h.s.fail(ctx, "read the name servers", err)
	}
	brand, err := q.BrandOfProject(ctx, project)
	if err != nil && !store.IsNotFound(err) {
		return nil, h.s.fail(ctx, "read whose brand a project has", err)
	}
	about = about.forBrand(brand)
	out := &hostingv1.ListZonesResponse{}
	if len(about.names) > 0 {
		out.NameServers, out.OneAddress = about.all(), h.s.oneAddress(ctx, about.all())
	}
	for _, z := range rows {
		out.Zones = append(out.Zones, zoneMessage(z))
	}
	removed, err := q.RemovedZones(ctx, db.RemovedZonesParams{AccountID: project, Since: h.s.cfg.Now().Add(-removedZoneFor)})
	if err != nil {
		return nil, h.s.fail(ctx, "list removed zones", err)
	}
	for _, z := range removed {
		out.Removed = append(out.Removed, &hostingv1.RemovedZone{Id: z.ID.String(), Name: z.Name, RemovedAt: timestamppb.New(z.RemovedAt), Records: uint32(max(z.Records, 0))}) //nolint:gosec // at most 1000
	}
	return out, nil
}

func (h zoneHandler) GetZone(ctx context.Context, req *hostingv1.GetZoneRequest) (*hostingv1.GetZoneResponse, error) {
	id, err := uuid.Parse(req.GetZoneId())
	if err != nil {
		return nil, errNoZone
	}
	z, err := h.one(ctx, id)
	if err != nil {
		return nil, err
	}
	records, err := h.version(ctx, h.s.store.Queries(), id, int32(z.GetVersion())) //nolint:gosec // from the database
	if err != nil {
		return nil, err
	}
	out := &hostingv1.GetZoneResponse{Zone: z, Records: recordMessages(records)}
	p, _ := auth.PrincipalFrom(ctx)
	if err := h.addSites(ctx, out, id, z.GetName(), records, p.Can(auth.PermHostingRead)); err != nil {
		return nil, h.s.fail(ctx, "read a zone's sites", err)
	}
	mail, err := mailRecordsOf(ctx, h.s.store.Queries(), id)
	if err != nil {
		return nil, h.s.fail(ctx, "read a zone's records for mail", err)
	}
	out.MailRecords = recordMessages(mail)
	return out, nil
}

// version returns the records of a zone's version.
func (h zoneHandler) version(ctx context.Context, q *db.Queries, id uuid.UUID, number int32) ([]zone.Record, error) {
	b, err := q.GetZoneVersion(ctx, db.GetZoneVersionParams{ZoneID: id, Number: number})
	if store.IsNotFound(err) {
		return nil, errNoZoneVersion
	}
	if err != nil {
		return nil, h.s.fail(ctx, "read a zone's version", err)
	}
	return readRecords(b)
}

func (h zoneHandler) CreateZone(ctx context.Context, req *hostingv1.CreateZoneRequest) (*hostingv1.CreateZoneResponse, error) {
	s := h.s
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	project, err := uuid.Parse(req.GetProjectId())
	if err != nil {
		return nil, errNoProject
	}
	name, err := zone.CheckDomain(req.GetName())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, "domain: "+err.Error())
	}
	records, err := checkRecords(name, req.GetRecords())
	if err != nil {
		return nil, err
	}
	if err := h.mayLead(ctx, p, project, name); err != nil {
		return nil, err
	}
	ip, now := auth.PeerAddr(ctx), s.cfg.Now()
	var created db.Zone
	err = s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		a, err := lockProject(ctx, q, project)
		if err != nil {
			return err
		}
		if here, err := s.haveNameServers(ctx, q); err != nil {
			return err
		} else if !here {
			return errNoNameServers
		}
		created, err = s.insertZone(ctx, tx, q, a, name, records, req.GetBesideOthers(), &p.UserID, &ip, now)
		return err
	})
	if err != nil {
		return nil, s.fail(ctx, "create a zone", err)
	}
	s.zoneIsNew()
	z, err := h.one(ctx, created.ID)
	if err != nil {
		return nil, err
	}
	return &hostingv1.CreateZoneResponse{Zone: z}, nil
}

// zoneIsNew wakes who looks where the zones' domains lead.
func (s *Service) zoneIsNew() {
	select {
	case s.newZone <- struct{}{}:
	default: // somebody did already
	}
}

// haveNameServers reports whether zones can be here.
func (s *Service) haveNameServers(ctx context.Context, q *db.Queries) (bool, error) {
	names, err := setup.NameServers(ctx, q)
	if err != nil {
		return false, err
	}
	servers, err := q.NameServerNodes(ctx)
	return len(servers) > 0 && len(names) > 0, err
}

// insertZone makes a zone with records that were checked. The caller holds the
// project's lock.
func (s *Service) insertZone(ctx context.Context, tx pgx.Tx, q *db.Queries, a db.HostingAccount, name string, records []zone.Record, besideOthers bool, by *uuid.UUID, ip *netip.Addr, now time.Time) (db.Zone, error) {
	stored, err := storeRecords(records)
	if err != nil {
		return db.Zone{}, err
	}
	if err := plans.Take(ctx, q, a.ID, map[plans.Kind]int{plans.Zones: 1}); err != nil {
		return db.Zone{}, err
	}
	if _, err := s.mayHaveDomain(ctx, q, a, name, besideOthers, domainForZone); err != nil {
		return db.Zone{}, err
	}
	created, err := q.InsertZone(ctx, db.InsertZoneParams{AccountID: a.ID, Name: name, Serial: serialAt(now), CreatedBy: by, Now: now})
	if store.IsUniqueViolation(err) {
		return created, connect.NewError(connect.CodeAlreadyExists, "the DNS of "+name+" is here already")
	}
	if err != nil {
		return created, err
	}
	if err := q.InsertZoneVersion(ctx, db.InsertZoneVersionParams{
		ZoneID: created.ID, Number: 1, Records: stored, Added: int32(len(records)), CreatedBy: by, Now: now, //nolint:gosec // at most 1000
	}); err != nil {
		return created, err
	}
	if _, err := putByItself(ctx, q, created.ID, name, records); err != nil {
		return created, err
	}
	// Names that were in a zone above are in this one now.
	if err := s.refreshZonesAbove(ctx, tx, q, name); err != nil {
		return created, err
	}
	if _, err := audit.Append(ctx, q, now, audit.Event{
		Action: audit.ActionZoneCreated, ActorUserID: by, ActorIP: ip, TargetType: "zone", TargetID: created.ID.String(),
		Details: map[string]string{"name": name, "project": a.Name, "records": strconv.Itoa(len(records))},
	}); err != nil {
		return created, err
	}
	return created, s.events.Publish(ctx, tx, jobs.Event{Type: EventZoneChanged, Subject: created.ID.String()})
}

// removedZoneFor is for how long a removed zone's domain goes on being its
// owner's, even while it leads here.
const removedZoneFor = 30 * 24 * time.Hour

// mayLead refuses a customer a domain that leads here already, unless it was
// theirs here lately. Whoever has a domain may tell the registrar first and the
// panel second, or leave and forget about it. The first to add such a domain
// would get its mail and its certificates (ADR-0036, decision 12). Staff look for
// themselves.
func (h zoneHandler) mayLead(ctx context.Context, p *auth.Principal, project uuid.UUID, name string) error {
	if p.Can(auth.PermProjectsManage) {
		return nil
	}
	a, err := h.s.store.Queries().GetHostingAccount(ctx, project)
	if store.IsNotFound(err) {
		return errNoProject
	}
	if err != nil {
		return h.s.fail(ctx, "read a project", err)
	}
	return h.s.mayLeadFor(ctx, a.CustomerID, name)
}

// mayLeadFor is mayLead for a customer.
func (s *Service) mayLeadFor(ctx context.Context, customer *uuid.UUID, name string) error {
	q := s.store.Queries()
	last, err := q.LastOwnerOfZone(ctx, db.LastOwnerOfZoneParams{Name: name, Since: s.cfg.Now().Add(-removedZoneFor)})
	switch {
	case err == nil && sameOwner(last.CustomerID, customer):
		return nil
	case err == nil:
		// Somebody else's until lately. If it does not lead here, it is free.
	case !store.IsNotFound(err):
		return s.fail(ctx, "read who had a zone", err)
	}
	_, own, err := s.delegation(ctx, q, name)
	if err != nil {
		return s.registryFail(ctx, name, err)
	}
	if own > 0 {
		return errLeadsHere
	}
	return nil
}

// publicAddresses are the server's own, from setup.
func publicAddresses(ctx context.Context, q *db.Queries) ([]netip.Addr, error) {
	ipv4, ipv6, err := setup.PublicAddresses(ctx, q)
	if err != nil {
		return nil, err
	}
	var out []netip.Addr
	for _, a := range []string{ipv4, ipv6} {
		if ip, err := netip.ParseAddr(a); err == nil {
			out = append(out, ip.Unmap())
		}
	}
	return out, nil
}

// serialAt is the number of a version that is made now. It is a time, so it grows
// also if Innkeeper's database is an older copy.
func serialAt(now time.Time) int64 { return min(max(now.Unix(), 1), math.MaxUint32) }

// lockZone locks a zone's project, which can be changed, and the zone.
func lockZone(ctx context.Context, q *db.Queries, id uuid.UUID) (db.Zone, db.HostingAccount, error) {
	z, err := q.GetZone(ctx, id)
	if store.IsNotFound(err) || err == nil && z.RemovedAt != nil {
		return z, db.HostingAccount{}, errNoZone
	}
	if err != nil {
		return z, db.HostingAccount{}, err
	}
	a, err := lockProject(ctx, q, z.AccountID)
	if err != nil {
		return z, a, err
	}
	z, err = q.LockZone(ctx, id)
	if store.IsNotFound(err) || err == nil && z.RemovedAt != nil {
		return z, a, errNoZone
	}
	return z, a, err
}

func (h zoneHandler) SaveRecords(ctx context.Context, req *hostingv1.SaveRecordsRequest) (*hostingv1.SaveRecordsResponse, error) {
	z, err := h.changeRecords(ctx, req.GetZoneId(), req.GetOf(), func(z db.Zone, _ []zone.Record) ([]zone.Record, error) {
		if z.Version != int32(min(req.GetVersion(), math.MaxInt32)) { //nolint:gosec // bounded
			return nil, errZoneMoved
		}
		return checkRecords(z.Name, req.GetRecords())
	})
	if err != nil {
		return nil, err
	}
	return &hostingv1.SaveRecordsResponse{Zone: z}, nil
}

// changeRecords makes a new version of a zone: of what change says, given the records of the newest.
// With of, they are those of that version.
func (h zoneHandler) changeRecords(ctx context.Context, zoneID string, of uint32, change func(z db.Zone, before []zone.Record) ([]zone.Record, error)) (*hostingv1.Zone, error) {
	s := h.s
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	id, err := uuid.Parse(zoneID)
	if err != nil {
		return nil, errNoZone
	}
	ip := auth.PeerAddr(ctx)
	err = s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		z, a, err := lockZone(ctx, q, id)
		if err != nil {
			return err
		}
		before, err := h.version(ctx, q, id, z.Version)
		if err != nil {
			return err
		}
		records, err := change(z, before)
		if err != nil {
			return err
		}
		added, removed := difference(before, records)
		if added+removed == 0 {
			return nil
		}
		details := map[string]string{"name": z.Name, "project": a.Name}
		var back pgtype.Int4
		if of > 0 {
			back = pgtype.Int4{Int32: int32(min(of, math.MaxInt32)), Valid: true} //nolint:gosec // bounded
			if _, err := h.version(ctx, q, id, back.Int32); err != nil {
				return err
			}
			details["of_version"] = strconv.Itoa(int(back.Int32))
		}
		return s.saveVersion(ctx, tx, q, z, records, added, removed, back, &p.UserID, &ip, details)
	})
	if err != nil {
		return nil, s.fail(ctx, "save a zone's records", err)
	}
	return h.one(ctx, id)
}

// oneName returns a record's name as it is kept. Programs that ask for certificates know whole names,
// and often without the dot that says so: that would be a name nobody meant.
func oneName(domain, name string) (string, error) {
	name, err := zone.Name(domain, name)
	if err != nil {
		return "", connect.NewError(connect.CodeInvalidArgument, err.Error())
	}
	if name == domain || strings.HasSuffix(name, "."+domain) {
		return "", connect.NewError(connect.CodeInvalidArgument, fmt.Sprintf("a whole name has a dot at its end: write %s., or leave out %s", name, domain))
	}
	return name, nil
}

// AddRecord adds one, beside those that are there.
func (h zoneHandler) AddRecord(ctx context.Context, req *hostingv1.AddRecordRequest) (*hostingv1.AddRecordResponse, error) {
	z, err := h.changeRecords(ctx, req.GetZoneId(), 0, func(z db.Zone, before []zone.Record) ([]zone.Record, error) {
		if _, err := oneName(z.Name, req.GetRecord().GetName()); err != nil {
			return nil, err
		}
		// By itself first: what is wrong with it is said of it, and not of the 40th.
		one, err := checkRecords(z.Name, []*hostingv1.Record{req.GetRecord()})
		if err != nil {
			return nil, err
		}
		all := make([]*hostingv1.Record, 0, len(before)+1)
		for _, r := range before {
			if r.Name == one[0].Name && r.Type == one[0].Type {
				if req.GetRecord().GetTtl() == 0 {
					one[0].TTL = r.TTL
				}
				if r.Data == one[0].Data {
					continue // it is there, and only for how long others remember it can be new
				}
			}
			all = append(all, &hostingv1.Record{Name: r.Name, Type: r.Type, Ttl: r.TTL, Data: r.Data})
		}
		return checkRecords(z.Name, append(all, &hostingv1.Record{Name: one[0].Name, Type: one[0].Type, Ttl: one[0].TTL, Data: one[0].Data}))
	})
	if err != nil {
		return nil, err
	}
	return &hostingv1.AddRecordResponse{Zone: z}, nil
}

// RemoveRecord takes some out.
func (h zoneHandler) RemoveRecord(ctx context.Context, req *hostingv1.RemoveRecordRequest) (*hostingv1.RemoveRecordResponse, error) {
	if req.GetName() == "" || req.GetType() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "say of which name and type: the domain itself is @")
	}
	out := &hostingv1.RemoveRecordResponse{}
	z, err := h.changeRecords(ctx, req.GetZoneId(), 0, func(z db.Zone, before []zone.Record) ([]zone.Record, error) {
		name, err := oneName(z.Name, req.GetName())
		if err != nil {
			return nil, err
		}
		wanted := zone.Record{Name: name, Type: strings.ToUpper(strings.TrimSpace(req.GetType()))}
		if req.GetData() != "" {
			one, err := checkRecords(z.Name, []*hostingv1.Record{{Name: req.GetName(), Type: req.GetType(), Data: req.GetData()}})
			if err != nil {
				return nil, err
			}
			wanted.Data = one[0].Data
		}
		var after []zone.Record
		for _, r := range before {
			if r.Name == wanted.Name && r.Type == wanted.Type && (wanted.Data == "" || r.Data == wanted.Data) {
				out.Removed++
				continue
			}
			after = append(after, r)
		}
		return after, nil
	})
	if err != nil {
		return nil, err
	}
	out.Zone = z
	return out, nil
}

// saveVersion makes records the newest version of a zone that the caller has
// locked, and has the name servers get it.
func (s *Service) saveVersion(ctx context.Context, tx pgx.Tx, q *db.Queries, z db.Zone, records []zone.Record, added, removed int, of pgtype.Int4, by *uuid.UUID, ip *netip.Addr, details map[string]string) error {
	stored, err := storeRecords(records)
	if err != nil {
		return err
	}
	now, number := s.cfg.Now(), z.Version+1
	if err := q.InsertZoneVersion(ctx, db.InsertZoneVersionParams{
		ZoneID: z.ID, Number: number, Records: stored, Added: int32(added), Removed: int32(removed), BroughtBack: of, CreatedBy: by, Now: now, //nolint:gosec // at most 1000
	}); err != nil {
		return err
	}
	if _, err := putByItself(ctx, q, z.ID, z.Name, records); err != nil {
		return err
	}
	if _, err := q.ChangeZone(ctx, db.ChangeZoneParams{ID: z.ID, Version: number, Serial: serialAt(now), Now: now}); err != nil {
		return err
	}
	if err := q.DeleteOldZoneVersions(ctx, db.DeleteOldZoneVersionsParams{ZoneID: z.ID, UpTo: number - maxZoneVersions}); err != nil {
		return err
	}
	details["version"], details["added"], details["removed"] = strconv.Itoa(int(number)), strconv.Itoa(added), strconv.Itoa(removed)
	if _, err := audit.Append(ctx, q, now, audit.Event{
		Action: audit.ActionZoneChanged, ActorUserID: by, ActorIP: ip, TargetType: "zone", TargetID: z.ID.String(), Details: details,
	}); err != nil {
		return err
	}
	return s.events.Publish(ctx, tx, jobs.Event{Type: EventZoneChanged, Subject: z.ID.String()})
}

// difference counts the records that are only in one of two versions. A record
// with another TTL is another one.
func difference(before, after []zone.Record) (added, removed int) {
	had := map[zone.Record]bool{}
	for _, r := range before {
		had[r] = true
	}
	for _, r := range after {
		if had[r] {
			delete(had, r)
		} else {
			added++
		}
	}
	return added, len(had)
}

func (h zoneHandler) ListZoneVersions(ctx context.Context, req *hostingv1.ListZoneVersionsRequest) (*hostingv1.ListZoneVersionsResponse, error) {
	id, err := uuid.Parse(req.GetZoneId())
	if err != nil {
		return nil, errNoZone
	}
	rows, err := h.s.store.Queries().ListZoneVersions(ctx, id)
	if err != nil {
		return nil, h.s.fail(ctx, "list a zone's versions", err)
	}
	out := &hostingv1.ListZoneVersionsResponse{}
	for _, v := range rows {
		m := &hostingv1.ZoneVersion{
			Number: uint32(v.Number), CreatedAt: timestamppb.New(v.CreatedAt), By: v.By, Records: uint32(v.Records), Added: uint32(v.Added), Removed: uint32(v.Removed), //nolint:gosec // small and positive
		}
		if v.BroughtBack.Valid {
			m.Of = uint32(v.BroughtBack.Int32) //nolint:gosec // as above
		}
		out.Versions = append(out.Versions, m)
	}
	return out, nil
}

func (h zoneHandler) GetZoneVersion(ctx context.Context, req *hostingv1.GetZoneVersionRequest) (*hostingv1.GetZoneVersionResponse, error) {
	id, err := uuid.Parse(req.GetZoneId())
	if err != nil {
		return nil, errNoZone
	}
	records, err := h.version(ctx, h.s.store.Queries(), id, int32(min(req.GetNumber(), math.MaxInt32))) //nolint:gosec // bounded
	if err != nil {
		return nil, err
	}
	return &hostingv1.GetZoneVersionResponse{Records: recordMessages(records)}, nil
}

func (h zoneHandler) RemoveZone(ctx context.Context, req *hostingv1.RemoveZoneRequest) (*hostingv1.RemoveZoneResponse, error) {
	s := h.s
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	id, err := uuid.Parse(req.GetZoneId())
	if err != nil {
		return nil, errNoZone
	}
	ip, now := auth.PeerAddr(ctx), s.cfg.Now()
	err = s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		z, a, err := lockZone(ctx, q, id)
		if err != nil {
			return err
		}
		if (z.Leads == leadsHere || z.Leads == leadsPartly) && len(z.FoundSigners) > 0 {
			return errStillSigned
		}
		if _, err := q.RemoveZone(ctx, db.RemoveZoneParams{ID: id, Now: now}); err != nil {
			return err
		}
		if err := s.refreshZonesAbove(ctx, tx, q, z.Name); err != nil {
			return err
		}
		if _, err := audit.Append(ctx, q, now, audit.Event{
			Action: audit.ActionZoneRemoved, ActorUserID: &p.UserID, ActorIP: &ip, TargetType: "zone", TargetID: id.String(),
			Details: map[string]string{"name": z.Name, "project": a.Name},
		}); err != nil {
			return err
		}
		if err := s.events.Publish(ctx, tx, jobs.Event{Type: EventZoneLeads, Subject: id.String()}); err != nil {
			return err
		}
		return s.events.Publish(ctx, tx, jobs.Event{Type: EventZoneChanged, Subject: id.String()})
	})
	if err != nil {
		return nil, s.fail(ctx, "remove a zone", err)
	}
	return &hostingv1.RemoveZoneResponse{}, nil
}

// PutZoneBack adds a removed zone again, with the records that it had. It is a new zone,
// for which all is asked that is asked for a new one: its domain may be somebody else's by
// now.
func (h zoneHandler) PutZoneBack(ctx context.Context, req *hostingv1.PutZoneBackRequest) (*hostingv1.PutZoneBackResponse, error) {
	id, err := uuid.Parse(req.GetZoneId())
	if err != nil {
		return nil, errNoZone
	}
	q := h.s.store.Queries()
	z, err := q.GetZone(ctx, id)
	if store.IsNotFound(err) || err == nil && (z.RemovedAt == nil || h.s.cfg.Now().Sub(*z.RemovedAt) > removedZoneFor) {
		return nil, errNoZone
	}
	if err != nil {
		return nil, h.s.fail(ctx, "read a removed zone", err)
	}
	records, err := h.version(ctx, q, id, z.Version)
	if err != nil {
		return nil, err
	}
	made, err := h.CreateZone(ctx, &hostingv1.CreateZoneRequest{ProjectId: z.AccountID.String(), Name: z.Name, Records: recordMessages(records), BesideOthers: req.GetBesideOthers()})
	if err != nil {
		return nil, err
	}
	return &hostingv1.PutZoneBackResponse{Zone: made.GetZone()}, nil
}

// syncZone brings a zone to every name server, and takes it from those that are
// none any more, or from all once it is removed.
func (s *Service) syncZone(ctx context.Context, e jobs.Event) error {
	id, ok := parseID(e.Subject)
	if !ok {
		s.log.WarnContext(ctx, "ignored a zone event without an ID", "subject", e.Subject)
		return nil
	}
	q := s.store.Queries()
	servers, err := q.NameServerNodes(ctx)
	if err != nil {
		return err
	}
	have, err := q.NodesWithZone(ctx, id)
	if err != nil {
		return err
	}
	for _, node := range slices.Compact(slices.SortedFunc(slices.Values(slices.Concat(servers, have)), func(a, b uuid.UUID) int { return strings.Compare(a.String(), b.String()) })) {
		if err := s.placeZones(ctx, node, id); err != nil {
			return err
		}
	}
	// One that never reached a server is gone at once.
	return q.MarkZoneDeleted(ctx, db.MarkZoneDeletedParams{ID: id, Now: s.cfg.Now()})
}

// SyncZones brings all zones to a server that connects, or takes them from it if
// it lost the role.
func (s *Service) SyncZones(ctx context.Context, node uuid.UUID) error {
	q := s.store.Queries()
	want, err := q.ZoneIDs(ctx)
	if err != nil {
		return err
	}
	have, err := q.ZonesOnNode(ctx, node)
	if err != nil {
		return err
	}
	return s.placeZones(ctx, node, slices.Concat(want, have)...)
}

// placeZones brings the desired state of a server up to date for some zones. It
// reads each under the server's lock, so that a late or repeated call changes
// nothing.
func (s *Service) placeZones(ctx context.Context, node uuid.UUID, ids ...uuid.UUID) error {
	changed := false
	err := s.store.Tx(ctx, func(q *db.Queries) error {
		removed, err := nodes.LockNode(ctx, q, node)
		if err != nil || removed {
			return err
		}
		n, err := q.GetNode(ctx, node)
		if err != nil {
			return err
		}
		about, err := aboutServers(ctx, q)
		if err != nil {
			return err
		}
		for _, id := range ids {
			put, err := s.placeZone(ctx, q, node, slices.Contains(n.Roles, roleDNS), id, about)
			if err != nil {
				return fmt.Errorf("zone %s: %w", id, err)
			}
			changed = changed || put
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("bring zones to server %s: %w", node, err)
	}
	if changed {
		s.nodes.Notify(node)
	}
	return nil
}

func (s *Service) placeZone(ctx context.Context, q *db.Queries, node uuid.UUID, answers bool, id uuid.UUID, about nameServers) (bool, error) {
	z, err := q.GetZone(ctx, id)
	if err != nil && !store.IsNotFound(err) {
		return false, err
	}
	row, rerr := q.GetNodeObject(ctx, db.GetNodeObjectParams{NodeID: node, Kind: zone.Kind, ObjectID: id})
	if rerr != nil && !store.IsNotFound(rerr) {
		return false, rerr
	}
	placed := rerr == nil
	if err != nil || z.RemovedAt != nil || !answers {
		if !placed || row.Deleted {
			return false, nil
		}
		last := &agentv1.DesiredObject{}
		if err := proto.Unmarshal(row.Spec, last); err != nil {
			return false, err
		}
		return nodes.Put(ctx, q, node, nodes.Object{Kind: zone.Kind, ID: id, Generation: max(row.Generation+1, z.Generation), Deleted: true, Spec: last})
	}
	b, err := q.GetZoneVersion(ctx, db.GetZoneVersionParams{ZoneID: id, Number: z.Version})
	if err != nil {
		return false, err
	}
	records, err := readRecords(b)
	if err != nil {
		return false, err
	}
	names, err := q.ZoneSites(ctx, id)
	if err != nil {
		return false, err
	}
	for _, n := range names {
		records = append(records, about.leadHere(z.Name, n.Name)...)
	}
	mail, err := mailRecordsOf(ctx, q, id)
	if err != nil {
		return false, err
	}
	records = slices.Concat(records, mail)
	wanted, err := q.ZoneChallenges(ctx, id)
	if err != nil {
		return false, err
	}
	for _, c := range wanted {
		if name, ok := zone.Relative(z.Name, c.Name); ok {
			records = append(records, zone.Record{Name: name, Type: "TXT", TTL: zone.MinTTL, Data: c.Value})
		}
	}
	brand, err := q.BrandOfProject(ctx, z.AccountID)
	if err != nil {
		return false, err
	}
	spec := about.forBrand(brand).spec(z.Name, records, z.Serial)
	if spec.Key, err = zoneKey(ctx, q, z); err != nil {
		return false, err
	}
	want, generation := &agentv1.DesiredObject{Spec: &agentv1.DesiredObject_Zone{Zone: spec}}, z.Generation
	if placed {
		have := &agentv1.DesiredObject{}
		if err := proto.Unmarshal(row.Spec, have); err != nil {
			return false, err
		}
		if row.Deleted || !proto.Equal(have, want) {
			// A server that lost the role and has it again is ahead of the zone.
			generation = max(generation, row.Generation+1)
		}
	}
	return nodes.Put(ctx, q, node, nodes.Object{Kind: zone.Kind, ID: id, Generation: generation, Spec: want})
}

func (s *Service) zoneDeleted(ctx context.Context, q *db.Queries, id uuid.UUID, now time.Time) error {
	return q.MarkZoneDeleted(ctx, db.MarkZoneDeletedParams{ID: id, Now: now})
}
