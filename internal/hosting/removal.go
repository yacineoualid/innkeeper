// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/hosting/container"
	"github.com/yacineoualid/innkeeper/internal/jobs"
	"github.com/yacineoualid/innkeeper/internal/nodes"
	"github.com/yacineoualid/innkeeper/internal/plans"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// Projects leave, and can come back (ADR-0028, decision 12). If there is a
// place for backups, a project is backed up a last time before it is removed;
// package backups sees to that, and then calls RemoveProject. For KeptFor, its
// backups and its rows stay, and ReviveProject brings it back.

// KeptFor is how long a removed project can come back.
const KeptFor = 30 * 24 * time.Hour

var errLeaving = connect.NewError(connect.CodeFailedPrecondition,
	"the project is about to be removed, once its last backup is made: keep the project first")

// A key gets lost now and then. So whoever has it must not be able to take what brings a project back.
var (
	errBackupStays = connect.NewError(connect.CodePermissionDenied, "a project that you remove is backed up a last time, and its backups stay for 30 days")
	errHostsStop   = connect.NewError(connect.CodeFailedPrecondition, "your host has suspended this project: until they let it go on, nobody can remove it")
)

var errOnlyPeople = connect.NewError(connect.CodePermissionDenied,
	"a program can remove a project, and not its backups or the last one of them: only people do that")

func (h handler) RemoveAccount(ctx context.Context, req *hostingv1.RemoveAccountRequest) (*hostingv1.RemoveAccountResponse, error) {
	s := h.s
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	id, err := uuid.Parse(req.GetId())
	if err != nil {
		return nil, errNoID
	}
	if p.Program != nil && (req.GetDeleteBackups() || req.GetSkipLastBackup()) {
		return nil, errOnlyPeople
	}
	if plans.Held(ctx) && (req.GetDeleteBackups() || req.GetSkipLastBackup()) {
		return nil, errBackupStays
	}
	ip, waits := auth.PeerAddr(ctx), false
	err = s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		if plans.Held(ctx) {
			// What the staff suspended may have to be looked at first.
			if stopped, err := q.SuspendedByHost(ctx, id); err != nil {
				return err
			} else if stopped {
				return errHostsStop
			}
		}
		waits, err = s.remove(ctx, tx, q, id, req, p.UserID, ip, s.cfg.Now())
		return err
	})
	if err != nil {
		return nil, s.fail(ctx, "remove account", err)
	}
	s.log.InfoContext(ctx, "account removal requested", "account", id, "last_backup", waits)
	s.WakeBackups()
	return &hostingv1.RemoveAccountResponse{Waits: waits}, nil
}

// remove removes a project, or has it wait for its last backup.
func (s *Service) remove(ctx context.Context, tx pgx.Tx, q *db.Queries, id uuid.UUID, req *hostingv1.RemoveAccountRequest, by uuid.UUID, ip netip.Addr, now time.Time) (waits bool, err error) {
	a, err := q.LockHostingAccount(ctx, id)
	if store.IsNotFound(err) || err == nil && a.RemovedAt != nil {
		return false, errNotFound
	}
	if err != nil {
		return false, err
	}
	if waits, err = s.backsUpLast(ctx, q, a, req); err != nil {
		return false, err
	}
	if !waits {
		return false, s.RemoveProject(ctx, tx, q, a.ID, !req.GetDeleteBackups(), &by, &ip)
	}
	if a.LeavingSince != nil {
		return true, nil // it waits already
	}
	if _, err := q.LeaveHostingAccount(ctx, db.LeaveHostingAccountParams{ID: a.ID, LeavingBy: &by, Now: now}); err != nil {
		return false, err
	}
	_, err = audit.Append(ctx, q, now, audit.Event{
		Action: audit.ActionAccountLeaving, ActorUserID: &by, ActorIP: &ip,
		TargetType: "hosting_account", TargetID: a.ID.String(), Details: map[string]string{"name": a.Name},
	})
	return true, err
}

// errNoBackups says that nothing is removed by itself without a last backup.
var errNoBackups = errors.New("there is no place for a last backup")

// Leave has a project removed once its last backup is made, in the name of Innkeeper itself. The
// caller holds its lock. Without a place for backups, it stays: nothing could bring it back.
func (s *Service) Leave(ctx context.Context, _ pgx.Tx, q *db.Queries, id uuid.UUID, now time.Time) error {
	a, err := q.GetHostingAccount(ctx, id)
	if err != nil {
		return err
	}
	if ok, err := s.backsUpLast(ctx, q, a, &hostingv1.RemoveAccountRequest{}); err != nil {
		return err
	} else if !ok {
		return errNoBackups
	}
	if a.LeavingSince != nil || a.RemovedAt != nil {
		return nil // it waits already
	}
	if _, err := q.LeaveHostingAccount(ctx, db.LeaveHostingAccountParams{ID: id, Now: now}); err != nil {
		return err
	}
	if _, err := audit.Append(ctx, q, now, audit.Event{
		Action: audit.ActionAccountLeaving, TargetType: "hosting_account", TargetID: id.String(), Details: map[string]string{"name": a.Name, "why": "its product has ended"},
	}); err != nil {
		return err
	}
	s.WakeBackups()
	return nil
}

// backsUpLast reports whether a project is to be backed up before it is
// removed: not if somebody chose otherwise, if there is no place for backups or
// no server to make one, or if the project's data is not even there.
func (s *Service) backsUpLast(ctx context.Context, q *db.Queries, a db.HostingAccount, req *hostingv1.RemoveAccountRequest) (bool, error) {
	if req.GetDeleteBackups() || req.GetSkipLastBackup() || a.Held || s.cfg.BackedUp == nil {
		return false, nil
	}
	n, err := q.GetNode(ctx, a.NodeID)
	if err != nil || n.RemovedAt != nil {
		return false, err
	}
	return s.cfg.BackedUp(ctx, q)
}

// WakeBackups has projects that leave backed up now. Call it once they do, after the transaction.
func (s *Service) WakeBackups() {
	if s.cfg.WakeBackups != nil {
		s.cfg.WakeBackups()
	}
}

func (h handler) KeepAccount(ctx context.Context, req *hostingv1.KeepAccountRequest) (*hostingv1.KeepAccountResponse, error) {
	s := h.s
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	id, err := uuid.Parse(req.GetId())
	if err != nil {
		return nil, errNoID
	}
	ip, now := auth.PeerAddr(ctx), s.cfg.Now()
	err = s.store.Tx(ctx, func(q *db.Queries) error {
		a, err := q.LockHostingAccount(ctx, id)
		if store.IsNotFound(err) || err == nil && a.RemovedAt != nil {
			return errNotFound
		}
		if err != nil || a.LeavingSince == nil {
			return err // it stays already
		}
		if _, err := q.StayHostingAccount(ctx, db.StayHostingAccountParams{ID: id, Now: now}); err != nil {
			return err
		}
		_, err = audit.Append(ctx, q, now, audit.Event{
			Action: audit.ActionAccountKept, ActorUserID: &p.UserID, ActorIP: &ip,
			TargetType: "hosting_account", TargetID: id.String(), Details: map[string]string{"name": a.Name},
		})
		return err
	})
	if err != nil {
		return nil, s.fail(ctx, "keep account", err)
	}
	return &hostingv1.KeepAccountResponse{}, nil
}

// RemoveProject removes a project that the caller has locked, with all that it
// has. With keep, and if it has a backup, it can come back for KeptFor.
// Without, package backups deletes its backups as soon as it is gone.
func (s *Service) RemoveProject(ctx context.Context, tx pgx.Tx, q *db.Queries, id uuid.UUID, keep bool, by *uuid.UUID, ip *netip.Addr) error {
	now := s.cfg.Now()
	stored, err := q.HasBackupRepositories(ctx, id)
	if err != nil {
		return err
	}
	var until *time.Time
	backups := "none"
	if stored {
		usable, err := q.HasBackups(ctx, id)
		if err != nil {
			return err
		}
		if keep = keep && usable; keep {
			end := now.Add(KeptFor)
			until, backups = &end, "kept until "+end.UTC().Format(time.DateOnly)
		} else {
			until, backups = &now, "deleted"
		}
	}
	keep = keep && stored
	a, err := q.RemoveHostingAccount(ctx, db.RemoveHostingAccountParams{ID: id, Now: now, KeptUntil: until})
	if store.IsNotFound(err) {
		return errNotFound
	}
	if err != nil {
		return err
	}
	if _, err := audit.Append(ctx, q, now, audit.Event{
		Action: audit.ActionAccountRemoved, ActorUserID: by, ActorIP: ip,
		TargetType: "hosting_account", TargetID: id.String(),
		Details: map[string]string{"name": a.Name, "uid": strconv.Itoa(int(a.Uid)), "node": a.NodeID.String(), "backups": backups},
	}); err != nil {
		return err
	}
	// Its sites go with it: their routes leave the edge, and others may have
	// their domains.
	if keep {
		if err := q.KeepSiteDomains(ctx, id); err != nil {
			return err
		}
	}
	siteIDs, err := q.RemoveAccountSites(ctx, db.RemoveAccountSitesParams{AccountID: id, Now: now, Keep: keep})
	if err != nil {
		return err
	}
	if err := q.DeleteAccountSiteDomains(ctx, id); err != nil {
		return err
	}
	if err := publishAll(ctx, s.events, tx, changed(EventSiteChanged, siteIDs)); err != nil {
		return err
	}
	// So do its zones (ADR-0036).
	zones, err := q.RemoveAccountZones(ctx, db.RemoveAccountZonesParams{AccountID: id, Now: now})
	if err != nil {
		return err
	}
	if err := publishAll(ctx, s.events, tx, changed(EventZoneChanged, zones)); err != nil {
		return err
	}
	// And its mail (ADR-0037).
	mail, err := q.RemoveAccountMailDomains(ctx, db.RemoveAccountMailDomainsParams{AccountID: id, Now: now})
	if err != nil {
		return err
	}
	if err := publishAll(ctx, s.events, tx, changed(EventMailChanged, mail)); err != nil {
		return err
	}
	// Its databases and their users are dropped too (ADR-0023).
	if err := s.removeAccountDatabases(ctx, tx, q, id, now); err != nil {
		return err
	}
	// And its processes stop (ADR-0025).
	if err := s.removeAccountProcesses(ctx, tx, q, id, now); err != nil {
		return err
	}
	// Its container apps go with their volumes (ADR-0026).
	if err := s.removeAccountInstallations(ctx, tx, q, id, now); err != nil {
		return err
	}
	if err := s.removeAccountContainerApps(ctx, tx, q, id, keep, now); err != nil {
		return err
	}
	return s.events.Publish(ctx, tx, jobs.Event{Type: EventAccountChanged, Subject: id.String()})
}

// changed are the events of a type for some objects.
func changed(event string, ids []uuid.UUID) []jobs.Event {
	out := make([]jobs.Event, 0, len(ids))
	for _, id := range ids {
		out = append(out, jobs.Event{Type: event, Subject: id.String()})
	}
	return out
}

// ReviveProject brings back a removed project that is kept and that the caller
// has locked, on its server and as it was. It is held until ReleaseProject:
// nothing of it runs, as its data is not there. leftOut says what did not come
// back, as sentences.
func (s *Service) ReviveProject(ctx context.Context, tx pgx.Tx, q *db.Queries, gone db.HostingAccount) (a db.HostingAccount, leftOut []string, err error) {
	now := s.cfg.Now()
	if gone.RemovedAt == nil || gone.KeptUntil == nil {
		return gone, nil, errNoProject
	}
	at := *gone.RemovedAt
	if removed, err := nodes.LockNode(ctx, q, gone.NodeID); err != nil {
		return gone, nil, err
	} else if removed {
		return gone, nil, connect.NewError(connect.CodeFailedPrecondition, "the project's server is not here any more")
	}
	if err := otherIDs(ctx, q, gone); err != nil {
		return gone, nil, err
	}
	if err := otherPorts(ctx, q, gone); err != nil {
		return gone, nil, err
	}
	if err := q.LeaveLostSubscription(ctx, gone.ID); err != nil {
		return gone, nil, err
	}
	a, err = q.ReviveHostingAccount(ctx, db.ReviveHostingAccountParams{ID: gone.ID, Now: now})
	if store.IsUniqueViolation(err) {
		return gone, nil, connect.NewError(connect.CodeFailedPrecondition, "another project is named "+gone.Name+" now")
	}
	if err != nil {
		return gone, nil, err
	}
	if err := q.EndedAnew(ctx, db.EndedAnewParams{AccountID: a.ID, Now: now}); err != nil {
		return gone, nil, err
	}
	// Its plan may have changed meanwhile.
	if err := plans.Apply(ctx, q, a.ID, now); err != nil {
		return gone, nil, err
	}
	events := []jobs.Event{{Type: EventAccountChanged, Subject: a.ID.String()}}
	databases, err := q.ReviveDatabases(ctx, db.ReviveDatabasesParams{AccountID: a.ID, RemovedAt: at, Now: now})
	if err != nil {
		return a, nil, err
	}
	users, err := q.ReviveDatabaseUsers(ctx, db.ReviveDatabaseUsersParams{AccountID: a.ID, RemovedAt: at, Now: now})
	if err != nil {
		return a, nil, err
	}
	processes, err := q.ReviveProcesses(ctx, db.ReviveProcessesParams{AccountID: a.ID, RemovedAt: at, Now: now})
	if err != nil {
		return a, nil, err
	}
	events = append(events, changed(EventDatabaseChanged, databases)...)
	events = append(events, changed(EventDatabaseUserChanged, users)...)
	events = append(events, changed(EventProcessChanged, processes)...)
	apps, err := q.ReviveContainerApps(ctx, db.ReviveContainerAppsParams{AccountID: a.ID, RemovedAt: at, Now: now})
	if err != nil {
		return a, nil, err
	}
	for _, app := range apps {
		if err := portsAgain(ctx, q, app); err != nil {
			return a, nil, err
		}
		events = append(events, jobs.Event{Type: EventContainerAppChanged, Subject: app.ID.String()})
	}
	sites, err := q.ReviveSites(ctx, db.ReviveSitesParams{AccountID: a.ID, RemovedAt: at, Now: now})
	if err != nil {
		return a, nil, err
	}
	names := map[uuid.UUID]string{}
	for _, st := range sites {
		names[st.ID] = st.Name
		events = append(events, jobs.Event{Type: EventSiteChanged, Subject: st.ID.String()})
	}
	if leftOut, err = s.domainsAgain(ctx, q, a.ID, names); err != nil {
		return a, nil, err
	}
	zones, err := q.ReviveZones(ctx, db.ReviveZonesParams{AccountID: a.ID, RemovedAt: at, Serial: serialAt(now), Now: now})
	if err != nil {
		return a, nil, err
	}
	events = append(events, changed(EventZoneChanged, zones)...)
	missing, err := q.ZonesLeftOut(ctx, db.ZonesLeftOutParams{AccountID: a.ID, RemovedAt: at})
	if err != nil {
		return a, nil, err
	}
	for _, name := range missing {
		leftOut = append(leftOut, "The DNS of "+name+" stays as it is: somebody else has it here now.")
	}
	mail, err := q.ReviveMailDomains(ctx, db.ReviveMailDomainsParams{AccountID: a.ID, RemovedAt: at, Now: now})
	if err != nil {
		return a, nil, err
	}
	events = append(events, changed(EventMailChanged, mail)...)
	if missing, err = q.MailDomainsLeftOut(ctx, db.MailDomainsLeftOutParams{AccountID: a.ID, RemovedAt: at}); err != nil {
		return a, nil, err
	}
	for _, name := range missing {
		leftOut = append(leftOut, "The mail of "+name+" does not come back: somebody else has it here now.")
	}
	return a, leftOut, publishAll(ctx, s.events, tx, events)
}

// otherIDs gives a project that comes back another range of IDs for its
// containers, if a project of its server has the one that it had.
func otherIDs(ctx context.Context, q *db.Queries, a db.HostingAccount) error {
	if !a.ContainerIds.Valid {
		return nil
	}
	used, err := q.UsedContainerIDs(ctx, a.NodeID)
	if err != nil || !slices.Contains(used, a.ContainerIds.Int32) {
		return err
	}
	free := lowestFree(used, 0)
	if free >= container.IDRanges {
		return errNoIDsLeft
	}
	return q.SetContainerIDs(ctx, db.SetContainerIDsParams{ID: a.ID, ContainerIds: free})
}

// otherPorts gives the web apps of a project that comes back other ports of the
// server, where something else has theirs.
func otherPorts(ctx context.Context, q *db.Queries, a db.HostingAccount) error {
	had, err := q.RemovedProcessPorts(ctx, db.RemovedProcessPortsParams{AccountID: a.ID, RemovedAt: *a.RemovedAt})
	if err != nil || len(had) == 0 {
		return err
	}
	used, err := q.UsedPorts(ctx, a.NodeID)
	if err != nil {
		return err
	}
	var taken []uuid.UUID
	own := map[int32]bool{}
	for _, p := range had {
		if slices.Contains(used, p.Port) {
			taken = append(taken, p.ID)
		} else {
			own[p.Port] = true
		}
	}
	if len(taken) == 0 {
		return nil
	}
	free, err := freePorts(ctx, q, a.NodeID, len(taken)+len(own))
	if err != nil {
		return err
	}
	free = slices.DeleteFunc(free, func(p int32) bool { return own[p] })
	for i, id := range taken {
		if err := q.SetProcessPort(ctx, db.SetProcessPortParams{ID: id, Port: free[i]}); err != nil {
			return err
		}
	}
	return nil
}

// portsAgain gives a container app that comes back ports of the server, as
// others may have those that it had.
func portsAgain(ctx context.Context, q *db.Queries, app db.ContainerApp) error {
	spec := &agentv1.ContainerAppSpec{}
	if err := proto.Unmarshal(app.Services, spec); err != nil {
		return fmt.Errorf("the services of container app %s: %w", app.ID, err)
	}
	if err := givePorts(ctx, q, app.NodeID, app.ID, spec.GetServices()); err != nil {
		return err
	}
	services, err := proto.Marshal(spec)
	if err != nil {
		return err
	}
	return q.SetContainerAppServices(ctx, db.SetContainerAppServicesParams{ID: app.ID, Services: services})
}

// domainsAgain gives the sites of a project that comes back their domains, but
// for those that other sites have now, or the panel. sites are their names.
func (s *Service) domainsAgain(ctx context.Context, q *db.Queries, account uuid.UUID, sites map[uuid.UUID]string) ([]string, error) {
	rows, err := q.RemovedSiteDomains(ctx, account)
	if err != nil {
		return nil, err
	}
	panels, err := s.cfg.panelHosts(ctx, q)
	if err != nil {
		return nil, err
	}
	bySite := map[uuid.UUID][]db.RemovedSiteDomainsRow{}
	lost := map[string]bool{}
	for _, r := range rows {
		r.Taken = r.Taken || atOrBelow(panels, r.Name) != ""
		if _, back := sites[r.SiteID]; back {
			bySite[r.SiteID] = append(bySite[r.SiteID], r)
			lost[r.Name] = r.Taken
		}
	}
	var out []string
	for id, domains := range bySite {
		var gone []string
		domains = slices.DeleteFunc(domains, func(d db.RemovedSiteDomainsRow) bool {
			// An alias goes with the domain that it leads to.
			leaves := d.Taken || d.RedirectTo != nil && lost[*d.RedirectTo]
			if leaves {
				gone = append(gone, d.Name)
			}
			return leaves
		})
		primary := slices.IndexFunc(domains, func(d db.RemovedSiteDomainsRow) bool { return d.IsPrimary })
		if primary < 0 {
			primary = slices.IndexFunc(domains, func(d db.RemovedSiteDomainsRow) bool { return d.RedirectTo == nil })
		}
		for i, d := range domains {
			if err := q.InsertSiteDomain(ctx, db.InsertSiteDomainParams{Name: d.Name, SiteID: id, IsPrimary: i == primary, RedirectTo: d.RedirectTo, Now: d.CreatedAt}); err != nil {
				return nil, err
			}
		}
		switch len(gone) {
		case 0:
		case 1:
			out = append(out, fmt.Sprintf("The site %s came back without %s: that domain is in use by now.", sites[id], gone[0]))
		default:
			out = append(out, fmt.Sprintf("The site %s came back without %s: these domains are in use by now.", sites[id], strings.Join(gone, ", ")))
		}
	}
	slices.Sort(out)
	return out, q.DeleteRemovedSiteDomains(ctx, account)
}

// HoldProject says that the data of a project is not on its server and is still
// to come back, as after its server was lost: nothing of it runs until
// ReleaseProject. Its server hears of it at once, not from a job a moment later,
// so that it never sees the project without that.
func (s *Service) HoldProject(ctx context.Context, q *db.Queries, id uuid.UUID) error {
	a, err := q.HoldHostingAccount(ctx, db.HoldHostingAccountParams{ID: id, Now: s.cfg.Now()})
	if err != nil {
		return fmt.Errorf("hold the project %s: %w", id, err)
	}
	spec, err := accountSpec(ctx, q, a)
	if err != nil {
		return err
	}
	if _, err := nodes.LockNode(ctx, q, a.NodeID); err != nil {
		return err
	}
	// Its data must wait until the server has its databases and apps again.
	if err := q.ForgetProjectReports(ctx, db.ForgetProjectReportsParams{NodeID: a.NodeID, AccountID: id}); err != nil {
		return fmt.Errorf("forget what the server said of the project %s: %w", id, err)
	}
	_, err = nodes.Put(ctx, q, a.NodeID, nodes.Object{Kind: nodes.KindAccount, ID: id, Generation: a.Generation, Spec: spec})
	return err
}

// ReleaseProject has a held project run, and reports whether it was held.
func (s *Service) ReleaseProject(ctx context.Context, tx pgx.Tx, q *db.Queries, id uuid.UUID) (bool, error) {
	n, err := q.ReleaseHostingAccount(ctx, db.ReleaseHostingAccountParams{ID: id, Now: s.cfg.Now()})
	if err != nil || n == 0 {
		return false, err
	}
	return true, s.events.Publish(ctx, tx, jobs.Event{Type: EventAccountChanged, Subject: id.String()})
}
