// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"cmp"
	"context"
	"errors"
	"net/netip"
	"slices"
	"strings"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/hosting/account"
	"github.com/yacineoualid/innkeeper/internal/hosting/database"
	"github.com/yacineoualid/innkeeper/internal/hosting/post"
	"github.com/yacineoualid/innkeeper/internal/hosting/process"
	"github.com/yacineoualid/innkeeper/internal/hosting/site"
	"github.com/yacineoualid/innkeeper/internal/hosting/suspend"
	"github.com/yacineoualid/innkeeper/internal/jobs"
	"github.com/yacineoualid/innkeeper/internal/migrate/plan"
	"github.com/yacineoualid/innkeeper/internal/plans"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// Landing is an account of another server that becomes a project here (ADR-0060).
type Landing struct {
	// Node is the server that has the archive, and so gets the project.
	Node uuid.UUID
	// Customer and Plan may be nil, as for any project.
	Customer, Plan *uuid.UUID
	// What is what the project has.
	What *plan.Plan
	By   uuid.UUID
	IP   netip.Addr
	// Arriving says that it comes from a running server, and may be fetched again until
	// EndArriving.
	Arriving bool
}

// Landed is a project that was made for one.
type Landed struct {
	Project db.HostingAccount
	// Sites and Jobs wait for GoLive: the ones are closed to visitors, the others
	// stopped.
	Sites, Jobs []uuid.UUID
	// Boxes are the mailboxes, whose messages are still to come.
	Boxes []LandedBox
}

// LandedBox is a mailbox that was made for one of the old server's.
type LandedBox struct {
	ID      uuid.UUID
	Address string
	plan.Mailbox
}

// suspendedBefore is why a project is suspended that was so on its old server.
const suspendedBefore = "The account was suspended on the server that it comes from."

// Land makes a project with all that a plan names, through the same doors as the
// panel: with its limits, and with an event in the audit log for each part. The
// project is held until ReleaseProject, as its data is still to come.
func (s *Service) Land(ctx context.Context, tx pgx.Tx, q *db.Queries, l Landing) (Landed, error) {
	out := Landed{Sites: []uuid.UUID{}, Jobs: []uuid.UUID{}}
	w, now := l.What, s.cfg.Now()
	if err := w.Check(); err != nil {
		return out, connect.NewError(connect.CodeFailedPrecondition, err.Error())
	}
	if err := cmp.Or(account.CheckName(w.Project), account.CheckOldHome(w.Project, w.OldHome)); err != nil {
		return out, connect.NewError(connect.CodeInvalidArgument, err.Error())
	}
	a, err := s.insertProject(ctx, tx, q, newProject{name: w.Project, node: l.Node, plan: l.Plan, customer: l.Customer}, &l.By, &l.IP, now)
	if err != nil {
		return out, err
	}
	if w.OldHome != "" {
		if a, err = q.SetHomeBefore(ctx, db.SetHomeBeforeParams{ID: a.ID, OldHome: w.OldHome, Now: now}); err != nil {
			return out, err
		}
	}
	if l.Arriving {
		if _, err := q.SetArriving(ctx, db.SetArrivingParams{ID: a.ID, Arriving: true, Now: now}); err != nil {
			return out, err
		}
	}
	// Before anything of it is there, so that its server never sees it without.
	if err := s.HoldProject(ctx, q, a.ID); err != nil {
		return out, err
	}
	out.Project = a
	sites := siteHandler{s}
	for _, x := range w.Sites {
		n := newSite{name: x.Name, kind: site.KindPHP, phpVersion: x.PHP, folder: site.CleanFolder(x.Name, x.Folder), locked: true, by: &l.By, ip: &l.IP, now: now}
		for i, d := range x.Domains {
			// Nothing redirects by itself: a site that wants its www name redirects
			// there, and the two would go in circles.
			n.domains = append(n.domains, newDomain{name: d, primary: i == 0})
		}
		made, err := sites.insert(ctx, tx, q, a, n)
		if err != nil {
			return out, err
		}
		out.Sites = append(out.Sites, made.ID)
	}
	if err := s.landDatabases(ctx, tx, q, a, l); err != nil {
		return out, err
	}
	if len(w.Jobs) > 0 {
		if err := plans.Take(ctx, q, a.ID, map[plans.Kind]int{plans.Jobs: len(w.Jobs)}); err != nil {
			return out, err
		}
	}
	for _, j := range w.Jobs {
		st := settings{command: j.Command, runtimeKind: "none", schedule: j.Schedule, timeZone: j.TimeZone, timeLimit: process.DefaultTimeLimit}
		if j.PHP != "" {
			st.runtimeKind, st.runtimeVersion = "php", j.PHP
		}
		made, err := s.insertProcess(ctx, tx, q, a, newProcess{name: j.Name, kind: process.KindScheduled, settings: st, by: &l.By, ip: &l.IP, now: now})
		if err != nil {
			return out, err
		}
		if err := q.StopNewProcess(ctx, made.ID); err != nil {
			return out, err
		}
		out.Jobs = append(out.Jobs, made.ID)
	}
	for _, k := range w.Keys {
		added, err := q.InsertSshKey(ctx, db.InsertSshKeyParams{AccountID: a.ID, Name: k.Name, Type: k.Type, PublicKey: k.Blob, Fingerprint: k.Fingerprint, CreatedBy: &l.By, Now: now})
		if err != nil {
			return out, err
		}
		if _, err := audit.Append(ctx, q, now, audit.Event{
			Action: audit.ActionSSHKeyAdded, ActorUserID: &l.By, ActorIP: &l.IP, TargetType: "ssh_key", TargetID: added.ID.String(),
			Details: map[string]string{"project": a.Name, "name": k.Name, "type": k.Type, "fingerprint": k.Fingerprint},
		}); err != nil {
			return out, err
		}
	}
	for _, z := range w.Zones {
		if _, err := s.insertZone(ctx, tx, q, a, z.Domain, z.Records, false, &l.By, &l.IP, now); err != nil {
			return out, err
		}
	}
	if len(w.Zones) > 0 {
		s.zoneIsNew()
	}
	if out.Boxes, err = s.landMail(ctx, tx, q, a, l); err != nil {
		return out, err
	}
	for _, x := range w.FTP {
		f, err := q.InsertFtpAccount(ctx, db.InsertFtpAccountParams{AccountID: a.ID, Login: x.Login, Folder: x.Folder, Hash: x.Hash, CreatedBy: &l.By, Now: now})
		if err != nil {
			return out, err
		}
		e := ftpEvent(audit.ActionFTPAccountCreated, f)
		e.ActorUserID, e.ActorIP, e.Details["project"] = &l.By, &l.IP, a.Name
		if _, err := audit.Append(ctx, q, now, e); err != nil {
			return out, err
		}
	}
	if w.Suspended {
		if _, err := s.Suspend(ctx, tx, q, a.ID, suspend.Staff, suspendedBefore, &l.By, now); err != nil {
			return out, err
		}
	}
	return out, nil
}

// landMail makes the domains with mail, their mailboxes and their addresses.
func (s *Service) landMail(ctx context.Context, tx pgx.Tx, q *db.Queries, a db.HostingAccount, l Landing) ([]LandedBox, error) {
	h, now := mailHandler{s}, s.cfg.Now()
	var boxes []LandedBox
	total := 0
	for _, d := range l.What.Mail {
		total += len(d.Boxes)
	}
	if total == 0 && len(l.What.Mail) == 0 {
		return nil, nil
	}
	if err := plans.Take(ctx, q, a.ID, map[plans.Kind]int{plans.MailDomains: len(l.What.Mail), plans.Mailboxes: total}); err != nil {
		return nil, err
	}
	written := func(action, kind, id string, details map[string]string) error {
		details["project"] = a.Name
		_, err := audit.Append(ctx, q, now, audit.Event{Action: action, ActorUserID: &l.By, ActorIP: &l.IP, TargetType: kind, TargetID: id, Details: details})
		return err
	}
	for _, d := range l.What.Mail {
		key := d.Key
		if key == nil {
			k, err := post.NewKey(now)
			if err != nil {
				return nil, err
			}
			key = &k
		}
		id := uuid.New()
		if err := h.insertDomain(ctx, tx, q, a, id, d.Name, *key, l.By, l.IP, now); err != nil {
			return nil, err
		}
		for _, b := range d.Boxes {
			made, err := q.InsertMailbox(ctx, db.InsertMailboxParams{DomainID: id, Name: b.Name, SizeBytes: int64(b.Size), CreatedBy: &l.By, Now: now}) //nolint:gosec // bounded by the plan package
			if err != nil {
				return nil, err
			}
			address := b.Name + "@" + d.Name
			boxes = append(boxes, LandedBox{ID: made.ID, Address: address, Mailbox: b})
			if b.Hash != "" {
				if err := q.InsertMailPassword(ctx, db.InsertMailPasswordParams{MailboxID: made.ID, Name: plan.OldPassword, Hash: b.Hash, CreatedBy: &l.By, Now: now}); err != nil {
					return nil, err
				}
			}
			if err := written(audit.ActionMailboxCreated, "mailbox", made.ID.String(), map[string]string{"address": address}); err != nil {
				return nil, err
			}
		}
		for _, x := range d.Addresses {
			if _, err := q.SaveMailAddress(ctx, db.SaveMailAddressParams{DomainID: id, Name: x.Name, LeadsTo: x.To, CreatedBy: &l.By, Now: now}); err != nil {
				return nil, err
			}
			if err := written(audit.ActionMailAddressSaved, "mail_domain", id.String(), map[string]string{"address": x.Name + "@" + d.Name, "to": strings.Join(x.To, ", ")}); err != nil {
				return nil, err
			}
		}
		if d.Rest != "" {
			if err := q.SetMailRest(ctx, db.SetMailRestParams{ID: id, Rest: d.Rest, Now: now}); err != nil {
				return nil, err
			}
		}
	}
	return boxes, nil
}

// landDatabases makes the databases, and the users with the passwords that are
// known. The others get one that nobody knows, until KeepPassword.
func (s *Service) landDatabases(ctx context.Context, tx pgx.Tx, q *db.Queries, a db.HostingAccount, l Landing) error {
	now := s.cfg.Now()
	ids := map[string]uuid.UUID{}
	var events []jobs.Event
	for _, d := range l.What.Databases {
		made, err := insertDatabase(ctx, q, a, d.Engine, d.Name, &l.By, now)
		if err != nil {
			return err
		}
		ids[d.Name] = made.ID
		if _, err := audit.Append(ctx, q, now, audit.Event{
			Action: audit.ActionDatabaseCreated, ActorUserID: &l.By, ActorIP: &l.IP, TargetType: "database", TargetID: made.ID.String(),
			Details: map[string]string{"name": d.Name, "engine": d.Engine, "project": a.Name},
		}); err != nil {
			return err
		}
		events = append(events, jobs.Event{Type: EventDatabaseChanged, Subject: made.ID.String()})
	}
	for _, u := range l.What.Users {
		verifier := u.Verifier
		if verifier == "" {
			var err error
			if verifier, err = database.Verifier(database.MariaDB, database.GeneratePassword()); err != nil {
				return err
			}
		}
		made, err := insertUser(ctx, q, a, database.MariaDB, u.Name, verifier, &l.By, now)
		if err != nil {
			return err
		}
		var grants []grantRow
		for name, preset := range u.Grants {
			grants = append(grants, grantRow{database: ids[name], name: name, preset: preset})
		}
		slices.SortFunc(grants, func(a, b grantRow) int { return strings.Compare(a.name, b.name) })
		if err := insertGrants(ctx, q, made.ID, grants); err != nil {
			return err
		}
		if _, err := audit.Append(ctx, q, now, audit.Event{
			Action: audit.ActionDatabaseUserCreated, ActorUserID: &l.By, ActorIP: &l.IP, TargetType: "database_user", TargetID: made.ID.String(),
			Details: map[string]string{"name": u.Name, "engine": database.MariaDB, "project": a.Name, "grants": grantDetails(grants)},
		}); err != nil {
			return err
		}
		events = append(events, jobs.Event{Type: EventDatabaseUserChanged, Subject: made.ID.String()})
	}
	return publishAll(ctx, s.events, tx, events)
}

// KeepPassword gives a MariaDB user the password that it had on its old server,
// as MariaDB keeps it. A user that is gone meanwhile is nobody's business.
func (s *Service) KeepPassword(ctx context.Context, tx pgx.Tx, q *db.Queries, project uuid.UUID, name, verifier string) error {
	if err := database.CheckVerifier(database.MariaDB, verifier); err != nil {
		return err
	}
	users, err := q.ListDatabaseUsers(ctx, project)
	if err != nil {
		return err
	}
	for _, u := range users {
		if u.Engine != database.MariaDB || u.Name != name {
			continue
		}
		if _, err := q.SetDatabaseUserVerifier(ctx, db.SetDatabaseUserVerifierParams{ID: u.ID, Verifier: verifier, Now: s.cfg.Now()}); err != nil {
			return err
		}
		return s.events.Publish(ctx, tx, jobs.Event{Type: EventDatabaseUserChanged, Subject: u.ID.String()})
	}
	return nil
}

// GoLive opens the sites of a project that landed to visitors, and starts its
// jobs: those that still wait for that. The caller has the project's lock.
func (s *Service) GoLive(ctx context.Context, tx pgx.Tx, q *db.Queries, landed Landed, by uuid.UUID, ip netip.Addr) error {
	now := s.cfg.Now()
	for _, id := range landed.Sites {
		st, err := lockSite(ctx, q, id)
		if errors.Is(err, errNoSite) || err == nil && st.LockSha256 == nil {
			continue
		}
		if err != nil {
			return err
		}
		if err := q.SetSiteLock(ctx, db.SetSiteLockParams{ID: id, Now: now}); err != nil {
			return err
		}
		if _, err := audit.Append(ctx, q, now, audit.Event{
			Action: audit.ActionSiteUnlocked, ActorUserID: &by, ActorIP: &ip, TargetType: "site", TargetID: id.String(), Details: map[string]string{"name": st.Name},
		}); err != nil {
			return err
		}
		if err := s.events.Publish(ctx, tx, jobs.Event{Type: EventSiteChanged, Subject: id.String()}); err != nil {
			return err
		}
	}
	for _, id := range landed.Jobs {
		pr, err := q.GetProcess(ctx, id)
		if store.IsNotFound(err) || err == nil && (pr.RemovedAt != nil || !pr.Stopped) {
			continue
		}
		if err != nil {
			return err
		}
		if _, err := q.SetProcessStopped(ctx, db.SetProcessStoppedParams{ID: id, Stopped: false, Now: now}); err != nil {
			return err
		}
		if _, err := audit.Append(ctx, q, now, audit.Event{
			Action: audit.ActionProcessStarted, ActorUserID: &by, ActorIP: &ip, TargetType: "process", TargetID: id.String(),
			Details: map[string]string{"project": landed.Project.Name, "name": pr.Name},
		}); err != nil {
			return err
		}
		if err := s.events.Publish(ctx, tx, jobs.Event{Type: EventProcessChanged, Subject: id.String()}); err != nil {
			return err
		}
	}
	return nil
}

// EndArriving has a project's server fetch nothing more for it from the one that it comes
// from.
func (s *Service) EndArriving(ctx context.Context, tx pgx.Tx, q *db.Queries, id uuid.UUID) error {
	n, err := q.SetArriving(ctx, db.SetArrivingParams{ID: id, Now: s.cfg.Now()})
	if err != nil || n == 0 {
		return err
	}
	return s.events.Publish(ctx, tx, jobs.Event{Type: EventAccountChanged, Subject: id.String()})
}

// NoMailOn is why a server can have no mail, or empty.
func (s *Service) NoMailOn(ctx context.Context, q *db.Queries, node uuid.UUID) (string, error) {
	_, why, err := mailServerOf(ctx, q, node)
	return why, err
}

// WhatStands is why a domain of an account cannot come into a project of a
// customer, nil for the host's own, as a sentence without its dot; empty if
// nothing stands in the way. For its mail, it is another question than for a site.
func (s *Service) WhatStands(ctx context.Context, q *db.Queries, customer *uuid.UUID, domain string, forMail bool) (string, error) {
	use := domainForSite
	if forMail {
		use = domainForMail
	}
	if s.cfg.panels(domain) {
		return "It belongs to Innkeeper's own address, " + s.cfg.PanelHost, nil
	}
	if customer != nil && isPublicSuffix(domain) {
		return "Anybody can have a name below it", nil
	}
	beside, err := q.DomainsBeside(ctx, db.DomainsBesideParams{Domain: domain, Above: namesAbove(domain)})
	if err != nil {
		return "", err
	}
	for _, b := range beside {
		switch {
		case b.Name == domain && !b.Removed && b.Kind == use:
			return "The project " + b.Project + " has it", nil
		case sameOwner(customer, b.CustomerID):
		case b.Above:
			return "It is below " + b.Name + ", which the project " + b.Project + " of somebody else has", nil
		case b.Name == domain:
			return "The project " + b.Project + " of somebody else has it", nil
		default:
			return "The project " + b.Project + " of somebody else has " + b.Name + ", which is below it", nil
		}
	}
	return "", nil
}

// HaveNameServers reports whether the DNS of a domain can be here.
func (s *Service) HaveNameServers(ctx context.Context, q *db.Queries) (bool, error) {
	return s.haveNameServers(ctx, q)
}

// PlanFacts says of a plan what an account must fit into. Without one, a project
// has the usual limits, which count nothing.
func (s *Service) PlanFacts(ctx context.Context, q *db.Queries, id *uuid.UUID, f *plan.Facts) error {
	if id == nil {
		return nil
	}
	p, l, err := plans.OfPlan(ctx, q, *id)
	if err != nil {
		return err
	}
	f.PlanName, f.Limits, f.NoSSH = p.Name, map[plan.Part]uint64{}, !l.Allows(plans.SSH)
	for part, kind := range map[plan.Part]plans.Kind{
		plan.Sites: plans.Sites, plan.DNS: plans.Domains, plan.Databases: plans.Databases, plan.Jobs: plans.Jobs, plan.Mail: plans.Mailboxes, plan.MailDomains: plans.MailDomains,
	} {
		if most, limited := l.Most(kind); limited {
			f.Limits[part] = most
		}
	}
	f.Disk, _ = l.Most(plans.DiskSpace)
	return nil
}
