// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/brands"
	"github.com/yacineoualid/innkeeper/internal/hosting/site"
	"github.com/yacineoualid/innkeeper/internal/hosting/zone"
	"github.com/yacineoualid/innkeeper/internal/jobs"
	"github.com/yacineoualid/innkeeper/internal/nodes"
	"github.com/yacineoualid/innkeeper/internal/plans"
	"github.com/yacineoualid/innkeeper/internal/setup"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// What a domain gets here that is registered for a customer (ADR-0053, decision 19): its DNS before
// the registry looks at it, signed from the beginning, and then its site. Nobody is signed in: the
// loop that registers domains asks for all of it.

var (
	errNotTheirs   = connect.NewError(connect.CodeNotFound, "the customer has no such project, or it was removed")
	errIsSuspended = connect.NewError(connect.CodeFailedPrecondition, "this project is suspended")
	errNoSuchSite  = connect.NewError(connect.CodeNotFound, "the project has no such site")
)

// NameServers are the names of the installation's own name servers, as a customer knows them. None if
// it has none.
func (s *Service) NameServers(ctx context.Context, q *db.Queries, customer uuid.UUID) ([]string, error) {
	names, err := setup.NameServers(ctx, q)
	if err != nil || len(names) == 0 {
		return nil, err
	}
	servers, err := q.NameServerNodes(ctx)
	if err != nil || len(servers) == 0 {
		return nil, err
	}
	brand, err := brands.Of(ctx, q, customer)
	if err != nil {
		return nil, err
	}
	all, err := q.BrandNameServers(ctx)
	if err != nil {
		return nil, err
	}
	for _, b := range all {
		if b.ID == brand {
			return b.NameServers, nil
		}
	}
	return names, nil
}

// OwnNameServers are all names by which anybody knows the name servers here.
func (s *Service) OwnNameServers(ctx context.Context, q *db.Queries) ([]string, error) {
	by, err := readOwnServers(ctx, q)
	if errors.Is(err, errNoNameServers) {
		return nil, nil
	}
	return by.names, err
}

// MayRegister says why a domain cannot come to a customer's project, or to one of its sites, before
// anybody pays for it. site is uuid.Nil for none. Nothing is changed. The registry says that nobody
// has the domain, so what others have only entered here does not stand in the way.
func (s *Service) MayRegister(ctx context.Context, customer, project, site uuid.UUID, name string) error {
	// Some of these questions take note of the answer, so all of it is taken back.
	errDone := errors.New("nobody stands in the way")
	err := s.store.TxPgx(ctx, func(_ pgx.Tx, q *db.Queries) error {
		a, err := q.GetHostingAccount(ctx, project)
		if store.IsNotFound(err) || err == nil && (a.RemovedAt != nil || a.LeavingSince != nil || !sameOwner(a.CustomerID, &customer)) {
			return errNotTheirs
		}
		if err != nil {
			return err
		}
		if a.SuspendedAt != nil {
			return errIsSuspended
		}
		if err := s.mayRegisterZone(ctx, q, a, name); err != nil {
			return err
		}
		if site != uuid.Nil {
			if err := s.mayRegisterSite(ctx, q, a, site, name); err != nil {
				return err
			}
		}
		return errDone
	})
	if errors.Is(err, errDone) {
		return nil
	}
	return err
}

// MayHave says why a customer cannot be given a domain that is in the host's account at a registrar, for
// the staff: its name, or one below it, is in a project that is not theirs.
func (s *Service) MayHave(ctx context.Context, q *db.Queries, customer uuid.UUID, name string) error {
	if ours, err := s.ours(ctx, q, name); err != nil {
		return err
	} else if ours {
		return refused("%s is this installation's own", name)
	}
	beside, err := q.DomainsBeside(ctx, db.DomainsBesideParams{Domain: name, Above: []string{}})
	if err != nil {
		return err
	}
	for _, b := range beside {
		switch {
		case b.Removed || sameOwner(b.CustomerID, &customer):
		case b.CustomerID == nil:
			return refused("%s is in your own project %s. Remove it there, or give the project to the customer first", b.Name, b.Project)
		default:
			return refused("%s is in the project %s of %s. If the domain is theirs, give it to them", b.Name, b.Project, *b.Customer)
		}
	}
	return nil
}

// ours reports whether a registered domain can be nobody's here: it has the panel, or anybody can
// have a name below it.
func (s *Service) ours(ctx context.Context, q *db.Queries, name string) (bool, error) {
	host, err := s.cfg.panel(ctx, q, name)
	return host != "" || isPublicSuffix(name) || s.cfg.abovePanel(name), err
}

func refused(format string, args ...any) error {
	return connect.NewError(connect.CodeFailedPrecondition, fmt.Sprintf(format, args...))
}

// mayRegisterZone says why the DNS of a domain that is registered for a project's customer cannot be
// in the project.
func (s *Service) mayRegisterZone(ctx context.Context, q *db.Queries, a db.HostingAccount, name string) error {
	if ours, err := s.ours(ctx, q, name); err != nil {
		return err
	} else if ours {
		return refused("%s cannot be a project's", name)
	}
	if err := keptForNewSites(ctx, q, a, name); err != nil {
		return err
	}
	beside, err := q.DomainsBeside(ctx, db.DomainsBesideParams{Domain: name, Above: []string{}})
	if err != nil {
		return err
	}
	here := false
	for _, b := range beside {
		switch {
		case b.Removed:
		case sameOwner(a.CustomerID, b.CustomerID):
			if b.Kind == domainForZone && b.Name == name {
				if here = b.Project == a.Name; !here {
					return refused("the DNS of %s is in the project %s: choose that one", name, b.Project)
				}
			}
		case b.CustomerID == nil:
			return refused("the host has %s in a project. Ask them", b.Name)
		case b.Kind == domainForMail:
			// Their mailboxes would get what is written to the new holder, or lose what they have.
			return refused("somebody else has mail for %s here. Ask your host", b.Name)
		}
	}
	if here {
		return nil
	}
	if names, err := s.NameServers(ctx, q, uuid.Nil); err != nil {
		return err
	} else if len(names) == 0 {
		return errNoNameServers
	}
	return plans.Take(ctx, q, a.ID, map[plans.Kind]int{plans.Zones: 1})
}

func (s *Service) mayRegisterSite(ctx context.Context, q *db.Queries, a db.HostingAccount, id uuid.UUID, name string) error {
	st, err := lockSite(ctx, q, id)
	if isRefusal(err) || err == nil && st.AccountID != a.ID {
		return errNoSuchSite
	}
	if err != nil {
		return err
	}
	has, err := q.SiteOfDomain(ctx, name)
	switch {
	case store.IsNotFound(err):
	case err != nil:
		return err
	case has.ID == id:
		return nil // it waits for its domain
	case sameOwner(a.CustomerID, has.CustomerID):
		return refused("%s belongs to the site %s of the project %s", name, has.Name, has.Project)
	}
	if _, err := newDomains(name, true, false); err != nil {
		return err
	}
	return plans.TakeDomains(ctx, q, a, 1, false, s.cfg.Now())
}

// RegisteredZone makes the DNS of a domain that is about to be registered or to move here, in a
// project. It is signed from the beginning, so that its key can go to the registry as soon as the
// domain is there. records are those of RecordsToBring, or nil for none. If the project has it
// already, it is that one, as it is. If somebody else has it here who does not have the
// domain, there is none yet: call it again after DomainRegistered. An error for people is a
// *connect.Error.
func (s *Service) RegisteredZone(ctx context.Context, tx pgx.Tx, q *db.Queries, project uuid.UUID, name string, records []byte, now time.Time) (id *uuid.UUID, made bool, err error) {
	a, err := lockProject(ctx, q, project)
	if err != nil {
		return nil, false, err
	}
	if err := q.LockDomains(ctx); err != nil {
		return nil, false, err
	}
	if err := s.mayRegisterZone(ctx, q, a, name); err != nil {
		return nil, false, err
	}
	z, err := q.ZoneNamed(ctx, name)
	switch {
	case store.IsNotFound(err):
		if z, err = s.insertRegisteredZone(ctx, tx, q, a, name, records, now); err != nil {
			return nil, false, err
		}
		made = true
	case err != nil:
		return nil, false, err
	case z.AccountID != a.ID:
		return nil, false, nil
	}
	if z.Signing != signingOn {
		if err := s.signRegistered(ctx, q, z, now); err != nil {
			return nil, false, err
		}
	}
	if err := s.events.Publish(ctx, tx, jobs.Event{Type: EventZoneChanged, Subject: z.ID.String()}); err != nil {
		return nil, false, err
	}
	select {
	case s.newZone <- struct{}{}:
	default: // somebody did already
	}
	return &z.ID, made, nil
}

func (s *Service) insertRegisteredZone(ctx context.Context, tx pgx.Tx, q *db.Queries, a db.HostingAccount, name string, stored []byte, now time.Time) (db.Zone, error) {
	var records []zone.Record
	var err error
	if stored == nil {
		stored, err = storeRecords(nil)
	} else {
		records, err = readRecords(stored)
	}
	if err != nil {
		return db.Zone{}, err
	}
	z, err := q.InsertZone(ctx, db.InsertZoneParams{AccountID: a.ID, Name: name, Serial: serialAt(now), Now: now})
	if err != nil {
		return z, err
	}
	if err := q.InsertZoneVersion(ctx, db.InsertZoneVersionParams{ZoneID: z.ID, Number: 1, Records: stored, Added: int32(len(records)), Now: now}); err != nil { //nolint:gosec // at most 1000
		return z, err
	}
	if _, err := putByItself(ctx, q, z.ID, name, records); err != nil {
		return z, err
	}
	if err := s.refreshZonesAbove(ctx, tx, q, name); err != nil {
		return z, err
	}
	_, err = audit.Append(ctx, q, now, audit.Event{
		Action: audit.ActionZoneCreated, TargetType: "zone", TargetID: z.ID.String(), Details: map[string]string{"name": name, "project": a.Name, "records": strconv.Itoa(len(records))},
	})
	return z, err
}

// signRegistered signs a zone, with the key that it has if it was signed before.
func (s *Service) signRegistered(ctx context.Context, q *db.Queries, z db.Zone, now time.Time) error {
	if z.Signing == "" {
		k, err := zone.NewKey(z.Name)
		if err != nil {
			return err
		}
		sealed, err := containerHandler{s}.seal(k.Private, zoneKeyAAD(z.ID))
		if err != nil {
			return err
		}
		if err := q.InsertZoneKey(ctx, db.InsertZoneKeyParams{ZoneID: z.ID, Dnskey: k.Public, Private: sealed, Now: now}); err != nil {
			return err
		}
	}
	if _, err := q.SetZoneSigning(ctx, db.SetZoneSigningParams{ID: z.ID, Signing: signingOn, Serial: serialAt(now), Now: now}); err != nil {
		return err
	}
	_, err := audit.Append(ctx, q, now, audit.Event{Action: audit.ActionZoneSigned, TargetType: "zone", TargetID: z.ID.String(), Details: map[string]string{"name": z.Name}})
	return err
}

// ZoneNow is how the DNS of a registered domain is.
type ZoneNow struct {
	// Gone says that somebody removed it.
	Gone bool
	// Ready says that every name server answers for it. Problem is what one of them says.
	Ready   bool
	Problem string
	// Key is the data of its DNSKEY record. Empty if it is not signed, or not to be any more.
	Key string
	// Signed says that it is signed, also while somebody may still have its key.
	Signed bool
}

// ZoneNow says how the DNS of a registered domain is.
func (s *Service) ZoneNow(ctx context.Context, q *db.Queries, id uuid.UUID) (ZoneNow, error) {
	rows, err := q.ListZones(ctx, db.ListZonesParams{ID: id})
	if err != nil || len(rows) != 1 {
		return ZoneNow{Gone: err == nil}, err
	}
	r := rows[0]
	out := ZoneNow{Ready: r.Problem == "" && r.Servers > 0 && r.Ready >= r.Servers, Problem: r.Problem}
	out.Signed = r.Zone.Signing != ""
	if r.Zone.Signing == signingOn {
		out.Key = r.Dnskey
	}
	return out, nil
}

// LeaveSigning is about the DNS of a domain whose key is being taken from the registry. It stays
// signed until everybody has forgotten that: ZoneNow says so.
func (s *Service) LeaveSigning(ctx context.Context, tx pgx.Tx, q *db.Queries, id uuid.UUID, now time.Time) error {
	z, err := q.LockZone(ctx, id)
	if store.IsNotFound(err) || err == nil && (z.RemovedAt != nil || z.Signing != signingOn) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := q.ZoneLeavesSigning(ctx, db.ZoneLeavesSigningParams{ID: id, Now: now}); err != nil {
		return err
	}
	if _, err := audit.Append(ctx, q, now, audit.Event{Action: audit.ActionZoneLeaving, TargetType: "zone", TargetID: id.String(), Details: map[string]string{"name": z.Name}}); err != nil {
		return err
	}
	return s.events.Publish(ctx, tx, jobs.Event{Type: EventZoneChanged, Subject: id.String()})
}

// UnsignRegistered takes the signatures away from the DNS of a domain whose key the registry did
// not take: nobody believes that it is signed.
func (s *Service) UnsignRegistered(ctx context.Context, tx pgx.Tx, q *db.Queries, id uuid.UUID, now time.Time) error {
	z, err := q.LockZone(ctx, id)
	if store.IsNotFound(err) || err == nil && (z.RemovedAt != nil || z.Signing != signingOn || !forgotten(z, now)) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := q.DeleteZoneKey(ctx, id); err != nil {
		return err
	}
	if _, err := q.SetZoneSigning(ctx, db.SetZoneSigningParams{ID: id, Signing: "", Serial: unsignedSerial(z, now), Now: now}); err != nil {
		return err
	}
	if _, err := audit.Append(ctx, q, now, audit.Event{Action: audit.ActionZoneUnsigned, TargetType: "zone", TargetID: id.String(), Details: map[string]string{"name": z.Name}}); err != nil {
		return err
	}
	return s.events.Publish(ctx, tx, jobs.Event{Type: EventZoneChanged, Subject: id.String()})
}

// DropRegisteredZone removes the DNS that was made for a domain that could not be registered,
// unless somebody changed it since.
func (s *Service) DropRegisteredZone(ctx context.Context, tx pgx.Tx, q *db.Queries, id uuid.UUID, now time.Time) error {
	z, err := q.LockZone(ctx, id)
	if store.IsNotFound(err) || err == nil && (z.RemovedAt != nil || z.Version != 1) {
		return nil
	}
	if err != nil {
		return err
	}
	a, err := q.GetHostingAccount(ctx, z.AccountID)
	if err != nil {
		return err
	}
	return s.removeZone(ctx, tx, q, z, a.Name, now)
}

// DomainRegistered writes down that a domain is a customer's, as it was registered here for them.
// Whatever others had entered at the name, or below it, goes: nobody had the domain. They hear of it.
func (s *Service) DomainRegistered(ctx context.Context, tx pgx.Tx, q *db.Queries, customer uuid.UUID, name string, now time.Time) error {
	if err := q.LockDomains(ctx); err != nil {
		return err
	}
	if err := s.takeFromOthers(ctx, tx, q, customer, name, now); err != nil {
		return err
	}
	was, err := q.GetClaim(ctx, db.GetClaimParams{CustomerID: customer, Name: name})
	if err != nil && !store.IsNotFound(err) {
		return err
	}
	if err := q.RegisteredClaim(ctx, db.RegisteredClaimParams{CustomerID: customer, Name: name, Word: strings.ToLower(rand.Text()), Now: now}); err != nil {
		return err
	}
	c := db.DomainClaim{CustomerID: customer, Name: name, State: claimProven, Proof: proofRegistered}
	if err := s.proven(ctx, q, c, nil, nil, now); err != nil || was.State != claimWaits {
		return err
	}
	return s.claimChanged(ctx, tx, q, c)
}

func (s *Service) takeFromOthers(ctx context.Context, tx pgx.Tx, q *db.Queries, customer uuid.UUID, name string, now time.Time) error {
	beside, err := q.DomainsBeside(ctx, db.DomainsBesideParams{Domain: name, Above: []string{}})
	if err != nil {
		return err
	}
	for _, b := range beside {
		if b.Removed || b.CustomerID == nil || *b.CustomerID == customer {
			continue
		}
		switch b.Kind {
		case domainForSite:
			err = s.takeDomain(ctx, tx, q, b.Name, takenByRegistry, now)
		case domainForZone:
			err = s.takeZone(ctx, tx, q, b, now)
		}
		if err != nil {
			return err
		}
	}
	return q.ForgetClaimsOfOthers(ctx, db.ForgetClaimsOfOthersParams{CustomerID: customer, Name: name})
}

// takeZone takes the DNS of a domain from somebody who does not have it, and writes to them.
func (s *Service) takeZone(ctx context.Context, tx pgx.Tx, q *db.Queries, b db.DomainsBesideRow, now time.Time) error {
	z, err := q.ZoneNamed(ctx, b.Name)
	if store.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := s.removeZone(ctx, tx, q, z, b.Project, now); err != nil || s.cfg.Tell == nil {
		return err
	}
	_, err = s.cfg.Tell(ctx, tx, q, *b.CustomerID, "The DNS of "+b.Name+" is not in your project "+b.Project+" any more",
		fmt.Sprintf("Your project %s had the DNS of %s. %s\n\nIf the domain is yours, tell your host.\n", b.Project, b.Name, takenByRegistry))
	return err
}

// removeZone removes a zone of a project, for nobody who is signed in.
func (s *Service) removeZone(ctx context.Context, tx pgx.Tx, q *db.Queries, z db.Zone, project string, now time.Time) error {
	if _, err := q.RemoveZone(ctx, db.RemoveZoneParams{ID: z.ID, Now: now}); err != nil {
		return err
	}
	if err := s.refreshZonesAbove(ctx, tx, q, z.Name); err != nil {
		return err
	}
	if _, err := audit.Append(ctx, q, now, audit.Event{Action: audit.ActionZoneRemoved, TargetType: "zone", TargetID: z.ID.String(), Details: map[string]string{"name": z.Name, "project": project}}); err != nil {
		return err
	}
	return s.events.Publish(ctx, tx, jobs.Event{Type: EventZoneChanged, Subject: z.ID.String()})
}

// AddRegisteredDomain has a site answer at a domain that was registered for it, and at its www.
// leftOut says why it cannot.
func (s *Service) AddRegisteredDomain(ctx context.Context, tx pgx.Tx, q *db.Queries, id uuid.UUID, name string, now time.Time) (leftOut string, err error) {
	st, err := lockSite(ctx, q, id)
	if isRefusal(err) {
		return refusalText(err), nil
	}
	if err != nil {
		return "", err
	}
	a, err := q.GetHostingAccount(ctx, st.AccountID)
	if err != nil {
		return "", err
	}
	have, err := q.ListSiteDomains(ctx, []uuid.UUID{id})
	if err != nil || slices.ContainsFunc(have, func(d db.SiteDomain) bool { return d.Name == name }) {
		return "", err
	}
	domains, err := newDomains(name, true, len(have) == 0)
	if err != nil {
		return refusalText(err), nil //nolint:nilerr // the domain is there without the site
	}
	// What is refused half-way must not leave the other half.
	sub, err := tx.Begin(ctx)
	if err != nil {
		return "", err
	}
	if err := (siteHandler{s}).insertDomains(ctx, sub, q.WithTx(sub), a, id, domains, false, now); err != nil {
		if back := sub.Rollback(ctx); back != nil {
			return "", back
		}
		if isRefusal(err) {
			return refusalText(err), nil
		}
		return "", err
	}
	if err := sub.Commit(ctx); err != nil {
		return "", err
	}
	if err := q.TouchSite(ctx, db.TouchSiteParams{ID: id, Now: now}); err != nil {
		return "", err
	}
	if _, err := audit.Append(ctx, q, now, audit.Event{
		Action: audit.ActionDomainAdded, TargetType: "site", TargetID: id.String(), Details: map[string]string{"site": st.Name, "project": a.Name, "domains": domainNames(domains)},
	}); err != nil {
		return "", err
	}
	return "", s.events.Publish(ctx, tx, jobs.Event{Type: EventSiteChanged, Subject: id.String()})
}

// MoveToRegistered has the WordPress of a site move from the address that Innkeeper gave it to a
// domain that was registered for it, once a visitor would see it there. It is asked again until over,
// which says that nothing is left to do: WordPress is there, or somebody has done something else
// with it.
func (s *Service) MoveToRegistered(ctx context.Context, id uuid.UUID, name string) (over bool, err error) {
	q := s.store.Queries()
	st, err := q.GetSiteForSync(ctx, id)
	if store.IsNotFound(err) || err == nil && (st.RemovedAt != nil || st.Kind != site.KindPHP) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	hosts, err := hostsOf(ctx, q, st)
	if err != nil {
		return false, err
	}
	if hosts.preview == "" || !slices.Contains(hosts.domains, name) {
		return true, nil // somebody took one of them away
	}
	// Each visit has the edge ask for a certificate. An authority that does not find the domain yet
	// counts that as a failure, and takes only a few of them in an hour.
	if _, own, err := s.delegation(ctx, q, name); err != nil || own == 0 {
		return false, cmp.Or(err, errors.New("the registry does not say yet that it leads here"))
	}
	to := "https://" + name
	problem, err := s.SiteAnswers(ctx, OrderedState{node: st.NodeID}, to)
	if err != nil {
		return false, err
	}
	if problem != "" {
		return false, errors.New(problem)
	}
	ask := func(what string, r *agentv1.AgentRequest) (*agentv1.AgentResponse, error) {
		resp, err := s.ask(ctx, st.NodeID, r, nodes.MaxRequestTimeout)
		return resp, s.askError(ctx, what, resp, err)
	}
	resp, err := ask("ask the server for a new WordPress", &agentv1.AgentRequest{Body: &agentv1.AgentRequest_ReadWordpress{
		ReadWordpress: &agentv1.ReadWordPressRequest{Account: st.AccountName, Site: st.Name},
	}})
	if err != nil {
		return false, err
	}
	got := resp.GetReadWordpress()
	if got.GetPreparing() || got.GetError() != "" {
		return false, errors.New("its WordPress cannot be read yet")
	}
	if at, err := url.Parse(got.GetHome()); got.GetAbsent() || err != nil || !strings.EqualFold(at.Host, hosts.preview) {
		return true, nil //nolint:nilerr // it is not where Innkeeper put it
	}
	if _, err := ask("ask the server to move a new WordPress", &agentv1.AgentRequest{Body: &agentv1.AgentRequest_StartWordpressJob{StartWordpressJob: &agentv1.StartWordPressJobRequest{
		Account: st.AccountName, Site: st.Name, Job: &agentv1.StartWordPressJobRequest_Move{Move: &agentv1.WordPressMove{Url: to}},
	}}}); err != nil {
		return false, err
	}
	// Whether it came of it shows the next look.
	return false, s.store.Tx(ctx, func(q *db.Queries) error {
		_, err := audit.Append(ctx, q, s.cfg.Now(), audit.Event{
			Action: audit.ActionWordPressMoved, TargetType: "site", TargetID: id.String(), Details: map[string]string{"name": st.Name, "domain": name},
		})
		return err
	})
}
