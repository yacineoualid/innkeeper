// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"cmp"
	"context"
	"errors"
	"net/netip"
	"slices"
	"strings"
	"time"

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
	d := lander{s: s, a: a, by: &l.By, ip: l.IP, now: now}
	for _, x := range w.Sites {
		id, err := d.site(ctx, tx, q, x)
		if err != nil {
			return out, err
		}
		out.Sites = append(out.Sites, id)
	}
	databases := map[string]uuid.UUID{}
	for _, x := range w.Databases {
		if databases[x.Name], err = d.database(ctx, tx, q, x); err != nil {
			return out, err
		}
	}
	for _, x := range w.Users {
		if err := d.user(ctx, tx, q, x, databases); err != nil {
			return out, err
		}
	}
	for _, x := range w.Jobs {
		id, err := d.job(ctx, tx, q, x)
		if err != nil {
			return out, err
		}
		out.Jobs = append(out.Jobs, id)
	}
	for _, x := range w.Keys {
		if err := d.key(ctx, q, x); err != nil {
			return out, err
		}
	}
	for _, x := range w.Zones {
		if _, err := s.insertZone(ctx, tx, q, a, x.Domain, x.Records, false, d.by, &d.ip, now); err != nil {
			return out, err
		}
	}
	if len(w.Zones) > 0 {
		s.zoneIsNew()
	}
	for _, x := range w.Mail {
		id, err := d.mailDomain(ctx, tx, q, x)
		if err != nil {
			return out, err
		}
		for _, b := range x.Boxes {
			made, err := d.mailbox(ctx, q, id, x.Name, b)
			if err != nil {
				return out, err
			}
			out.Boxes = append(out.Boxes, made)
		}
		for _, to := range x.Addresses {
			if err := d.address(ctx, q, id, x.Name, to); err != nil {
				return out, err
			}
		}
		if x.Rest != "" {
			if err := q.SetMailRest(ctx, db.SetMailRestParams{ID: id, Rest: x.Rest, Now: now}); err != nil {
				return out, err
			}
		}
	}
	for _, x := range w.FTP {
		if err := d.ftp(ctx, q, x); err != nil {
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

// lander makes in a project what an account has, one thing after the other, each through
// the door that the panel uses, with its limit and its event in the audit log.
type lander struct {
	s *Service
	a db.HostingAccount
	// by is who wanted the move; nil if they are no longer here.
	by  *uuid.UUID
	ip  netip.Addr
	now time.Time
}

func (d lander) written(ctx context.Context, q *db.Queries, action, kind string, id uuid.UUID, details map[string]string) error {
	details["project"] = d.a.Name
	_, err := audit.Append(ctx, q, d.now, audit.Event{Action: action, ActorUserID: d.by, ActorIP: &d.ip, TargetType: kind, TargetID: id.String(), Details: details})
	return err
}

func (d lander) site(ctx context.Context, tx pgx.Tx, q *db.Queries, x plan.Site) (uuid.UUID, error) {
	n := newSite{name: x.Name, kind: site.KindPHP, phpVersion: x.PHP, folder: site.CleanFolder(x.Name, x.Folder), locked: true, by: d.by, ip: &d.ip, now: d.now}
	for i, name := range x.Domains {
		// Nothing redirects by itself: a site that wants its www name redirects
		// there, and the two would go in circles.
		n.domains = append(n.domains, newDomain{name: name, primary: i == 0})
	}
	made, err := siteHandler{d.s}.insert(ctx, tx, q, d.a, n)
	return made.ID, err
}

func (d lander) job(ctx context.Context, tx pgx.Tx, q *db.Queries, j plan.Job) (uuid.UUID, error) {
	if err := plans.Take(ctx, q, d.a.ID, map[plans.Kind]int{plans.Jobs: 1}); err != nil {
		return uuid.Nil, err
	}
	st := settings{command: j.Command, runtimeKind: "none", schedule: j.Schedule, timeZone: j.TimeZone, timeLimit: process.DefaultTimeLimit}
	if j.PHP != "" {
		st.runtimeKind, st.runtimeVersion = "php", j.PHP
	}
	made, err := d.s.insertProcess(ctx, tx, q, d.a, newProcess{name: j.Name, kind: process.KindScheduled, settings: st, by: d.by, ip: &d.ip, now: d.now})
	if err != nil {
		return uuid.Nil, err
	}
	return made.ID, q.StopNewProcess(ctx, made.ID)
}

func (d lander) key(ctx context.Context, q *db.Queries, k plan.Key) error {
	added, err := q.InsertSshKey(ctx, db.InsertSshKeyParams{AccountID: d.a.ID, Name: k.Name, Type: k.Type, PublicKey: k.Blob, Fingerprint: k.Fingerprint, CreatedBy: d.by, Now: d.now})
	if err != nil {
		return err
	}
	return d.written(ctx, q, audit.ActionSSHKeyAdded, "ssh_key", added.ID, map[string]string{"name": k.Name, "type": k.Type, "fingerprint": k.Fingerprint})
}

func (d lander) ftp(ctx context.Context, q *db.Queries, x plan.FTPLogin) error {
	f, err := q.InsertFtpAccount(ctx, db.InsertFtpAccountParams{AccountID: d.a.ID, Login: x.Login, Folder: x.Folder, Hash: x.Hash, CreatedBy: d.by, Now: d.now})
	if err != nil {
		return err
	}
	return d.ftpWritten(ctx, q, audit.ActionFTPAccountCreated, f)
}

func (d lander) ftpWritten(ctx context.Context, q *db.Queries, action string, f db.FtpAccount) error {
	e := ftpEvent(action, f)
	e.ActorUserID, e.ActorIP, e.Details["project"] = d.by, &d.ip, d.a.Name
	_, err := audit.Append(ctx, q, d.now, e)
	return err
}

// mailDomain makes a domain with mail, and nothing in it.
func (d lander) mailDomain(ctx context.Context, tx pgx.Tx, q *db.Queries, x plan.MailDomain) (uuid.UUID, error) {
	id := uuid.New()
	if err := plans.Take(ctx, q, d.a.ID, map[plans.Kind]int{plans.MailDomains: 1}); err != nil {
		return id, err
	}
	key := x.Key
	if key == nil {
		k, err := post.NewKey(d.now)
		if err != nil {
			return id, err
		}
		key = &k
	}
	return id, mailHandler{d.s}.insertDomain(ctx, tx, q, d.a, id, x.Name, *key, d.by, d.ip, d.now)
}

func (d lander) mailbox(ctx context.Context, q *db.Queries, domain uuid.UUID, in string, b plan.Mailbox) (LandedBox, error) {
	out := LandedBox{Address: b.Name + "@" + in, Mailbox: b}
	if err := plans.Take(ctx, q, d.a.ID, map[plans.Kind]int{plans.Mailboxes: 1}); err != nil {
		return out, err
	}
	made, err := q.InsertMailbox(ctx, db.InsertMailboxParams{DomainID: domain, Name: b.Name, SizeBytes: int64(b.Size), CreatedBy: d.by, Now: d.now}) //nolint:gosec // bounded by the plan package
	if err != nil {
		return out, err
	}
	out.ID = made.ID
	if b.Hash != "" {
		if err := q.InsertMailPassword(ctx, db.InsertMailPasswordParams{MailboxID: made.ID, Name: plan.OldPassword, Hash: b.Hash, CreatedBy: d.by, Now: d.now}); err != nil {
			return out, err
		}
	}
	return out, d.written(ctx, q, audit.ActionMailboxCreated, "mailbox", made.ID, map[string]string{"address": out.Address})
}

func (d lander) address(ctx context.Context, q *db.Queries, domain uuid.UUID, in string, x plan.MailAddress) error {
	if _, err := q.SaveMailAddress(ctx, db.SaveMailAddressParams{DomainID: domain, Name: x.Name, LeadsTo: x.To, CreatedBy: d.by, Now: d.now}); err != nil {
		return err
	}
	return d.written(ctx, q, audit.ActionMailAddressSaved, "mail_domain", domain, map[string]string{"address": x.Name + "@" + in, "to": strings.Join(x.To, ", ")})
}

func (d lander) database(ctx context.Context, tx pgx.Tx, q *db.Queries, x plan.Database) (uuid.UUID, error) {
	made, err := insertDatabase(ctx, q, d.a, x.Engine, x.Name, d.by, d.now)
	if err != nil {
		return uuid.Nil, err
	}
	if err := d.written(ctx, q, audit.ActionDatabaseCreated, "database", made.ID, map[string]string{"name": x.Name, "engine": x.Engine}); err != nil {
		return uuid.Nil, err
	}
	return made.ID, d.s.events.Publish(ctx, tx, jobs.Event{Type: EventDatabaseChanged, Subject: made.ID.String()})
}

// user makes a database user. One whose password is not known gets one that nobody
// knows, until KeepPassword.
func (d lander) user(ctx context.Context, tx pgx.Tx, q *db.Queries, u plan.User, databases map[string]uuid.UUID) error {
	verifier := u.Verifier
	if verifier == "" {
		var err error
		if verifier, err = database.Verifier(database.MariaDB, database.GeneratePassword()); err != nil {
			return err
		}
	}
	made, err := insertUser(ctx, q, d.a, database.MariaDB, u.Name, verifier, d.by, d.now)
	if err != nil {
		return err
	}
	grants := grantsOf(u, databases)
	if err := insertGrants(ctx, q, made.ID, grants); err != nil {
		return err
	}
	if err := d.written(ctx, q, audit.ActionDatabaseUserCreated, "database_user", made.ID, map[string]string{"name": u.Name, "engine": database.MariaDB, "grants": grantDetails(grants)}); err != nil {
		return err
	}
	return d.s.events.Publish(ctx, tx, jobs.Event{Type: EventDatabaseUserChanged, Subject: made.ID.String()})
}

// grantsOf are a user's rights to those databases that are here.
func grantsOf(u plan.User, databases map[string]uuid.UUID) []grantRow {
	var grants []grantRow
	for name, preset := range u.Grants {
		if id, here := databases[name]; here {
			grants = append(grants, grantRow{database: id, name: name, preset: preset})
		}
	}
	slices.SortFunc(grants, func(a, b grantRow) int { return strings.Compare(a.name, b.name) })
	return grants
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
func (s *Service) GoLive(ctx context.Context, tx pgx.Tx, q *db.Queries, landed Landed, by *uuid.UUID, ip *netip.Addr) error {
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
			Action: audit.ActionSiteUnlocked, ActorUserID: by, ActorIP: ip, TargetType: "site", TargetID: id.String(), Details: map[string]string{"name": st.Name},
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
			Action: audit.ActionProcessStarted, ActorUserID: by, ActorIP: ip, TargetType: "process", TargetID: id.String(),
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

// CloseAgain takes GoLive back, as the server that the project came from serves its account
// again (ADR-0064, decision 24): its sites are closed to visitors, and its jobs stop. What was
// written into it stays, until somebody has it overwritten.
func (s *Service) CloseAgain(ctx context.Context, tx pgx.Tx, q *db.Queries, landed Landed, by *uuid.UUID, ip *netip.Addr) error {
	now := s.cfg.Now()
	for _, id := range landed.Sites {
		st, err := lockSite(ctx, q, id)
		if errors.Is(err, errNoSite) || err == nil && st.LockSha256 != nil {
			continue
		}
		if err != nil {
			return err
		}
		if err := (siteHandler{s}).lock(ctx, q, id, now); err != nil {
			return err
		}
		if _, err := audit.Append(ctx, q, now, audit.Event{
			Action: audit.ActionSiteLocked, ActorUserID: by, ActorIP: ip, TargetType: "site", TargetID: id.String(), Details: map[string]string{"name": st.Name},
		}); err != nil {
			return err
		}
		if err := s.events.Publish(ctx, tx, jobs.Event{Type: EventSiteChanged, Subject: id.String()}); err != nil {
			return err
		}
	}
	for _, id := range landed.Jobs {
		pr, err := q.GetProcess(ctx, id)
		if store.IsNotFound(err) || err == nil && (pr.RemovedAt != nil || pr.Stopped) {
			continue
		}
		if err != nil {
			return err
		}
		if _, err := q.SetProcessStopped(ctx, db.SetProcessStoppedParams{ID: id, Stopped: true, Now: now}); err != nil {
			return err
		}
		if _, err := audit.Append(ctx, q, now, audit.Event{
			Action: audit.ActionProcessStopped, ActorUserID: by, ActorIP: ip, TargetType: "process", TargetID: id.String(),
			Details: map[string]string{"project": landed.Project.Name, "name": pr.Name},
		}); err != nil {
			return err
		}
		if err := s.events.Publish(ctx, tx, jobs.Event{Type: EventProcessChanged, Subject: id.String()}); err != nil {
			return err
		}
	}
	if err := s.LeadFrom(ctx, tx, q, landed.Project.ID, nil, nil); err != nil {
		return err
	}
	return s.setArriving(ctx, tx, q, landed.Project.ID, true)
}

// EndArriving has a project's server fetch nothing more for it from the one that it comes
// from.
func (s *Service) EndArriving(ctx context.Context, tx pgx.Tx, q *db.Queries, id uuid.UUID) error {
	return s.setArriving(ctx, tx, q, id, false)
}

func (s *Service) setArriving(ctx context.Context, tx pgx.Tx, q *db.Queries, id uuid.UUID, arriving bool) error {
	n, err := q.SetArriving(ctx, db.SetArrivingParams{ID: id, Arriving: arriving, Now: s.cfg.Now()})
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

// Comer is where the domains of an account are to come.
type Comer struct {
	// Customer is whose project it is; nil for the host's own.
	Customer *uuid.UUID
	// Project is the one that is filled, whose own site gives way; empty for a new one.
	Project string
	// Quiet says that the customer reads it, who is not told what others here have.
	Quiet bool
}

// WhatStands is why a domain of an account cannot come into a project, as a sentence without
// its dot; empty if nothing stands in the way. For its mail, it is another question than for a
// site.
func (s *Service) WhatStands(ctx context.Context, q *db.Queries, to Comer, domain string, forMail bool) (string, error) {
	customer := to.Customer
	use := domainForSite
	if forMail {
		use = domainForMail
	}
	if host, err := s.cfg.panel(ctx, q, domain); err != nil {
		return "", err
	} else if host != "" {
		return "It belongs to the panel's own address, " + host, nil
	}
	if customer != nil && isPublicSuffix(domain) {
		return "Anybody can have a name below it", nil
	}
	beside, err := q.DomainsBeside(ctx, db.DomainsBesideParams{Domain: domain, Above: namesAbove(domain)})
	if err != nil {
		return "", err
	}
	for _, b := range beside {
		if b.Project == to.Project && !b.Removed {
			continue
		}
		has := b.Name == domain && !b.Removed && b.Kind == use
		if to.Quiet {
			switch own := sameOwner(customer, b.CustomerID); {
			case has && own:
				return "Your project " + b.Project + " has it: take it from there first", nil
			case !own:
				return "Somebody else here has it, or a name beside it: ask your host if it is yours", nil
			}
			continue
		}
		switch {
		case has:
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
	f.PlanName = p.Name
	limitFacts(l, f)
	return nil
}
