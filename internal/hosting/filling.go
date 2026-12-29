// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"context"
	"fmt"
	"net/netip"
	"slices"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/yacineoualid/innkeeper/internal/hosting/account"
	"github.com/yacineoualid/innkeeper/internal/hosting/site"
	"github.com/yacineoualid/innkeeper/internal/migrate/plan"
	"github.com/yacineoualid/innkeeper/internal/plans"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// A customer fills an empty project of theirs with their account of another host (ADR-0066).
// The project stays the same one. What comes goes through the doors of the panel, one thing
// after the other, as what is new on a running server does.

// CustomersBring reports whether customers may bring their sites themselves. They may, unless
// somebody turned it off.
func CustomersBring(ctx context.Context, q *db.Queries) (bool, error) {
	set, err := q.BringSettings(ctx)
	if store.IsNotFound(err) {
		return true, nil
	}
	return set.LetIn, err
}

// InTheWay is what a project has that an account cannot come beside, for people. A single
// site without an app may be there: it gives way.
func InTheWay(ctx context.Context, q *db.Queries, project uuid.UUID) ([]string, error) {
	h, err := q.WhatProjectHas(ctx, project)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, x := range []struct {
		n         int32
		one, many string
	}{
		{h.Installations, "an app of the catalogue", "%d apps of the catalogue"},
		{max(h.Sites-1, 0), "a second site", "%d more sites"},
		{h.Databases, "a database", "%d databases"},
		{h.DatabaseUsers, "a database user", "%d database users"},
		{h.Processes, "a process or a job", "%d processes and jobs"},
		{h.ContainerApps, "a container app", "%d container apps"},
		{h.MailDomains, "a domain with mail", "%d domains with mail"},
		{h.FtpAccounts, "an FTP account", "%d FTP accounts"},
	} {
		switch {
		case x.n == 1:
			out = append(out, x.one)
		case x.n > 1:
			out = append(out, fmt.Sprintf(x.many, x.n))
		}
	}
	return out, nil
}

// ProjectFacts says what an account must fit into that is to fill a project: what it may have
// now, whatever its plan is.
func (s *Service) ProjectFacts(ctx context.Context, q *db.Queries, a db.HostingAccount, f *plan.Facts) error {
	l, err := plans.OfProject(ctx, q, a.ID)
	if err != nil {
		return err
	}
	f.PlanName = "Your plan"
	limitFacts(l, f)
	return nil
}

func limitFacts(l plans.Limits, f *plan.Facts) {
	f.Limits, f.NoSSH = map[plan.Part]uint64{}, !l.Allows(plans.SSH)
	for part, kind := range map[plan.Part]plans.Kind{
		plan.Sites: plans.Sites, plan.DNS: plans.Domains, plan.Databases: plans.Databases, plan.Jobs: plans.Jobs, plan.Mail: plans.Mailboxes, plan.MailDomains: plans.MailDomains,
	} {
		if most, limited := l.Most(kind); limited {
			f.Limits[part] = most
		}
	}
	f.Disk, _ = l.Most(plans.DiskSpace)
}

// Filling is an account that fills a project.
type Filling struct {
	// Project is locked by the caller.
	Project db.HostingAccount
	What    *plan.Plan
	By      uuid.UUID
	IP      netip.Addr
}

// accountComes says that domains come with an account: more at once than somebody enters.
type accountComes struct{}

// ClaimFor sees whose the domains of an account are before a customer's project gets them, as
// if somebody had entered each. It asks the DNS, so it is called before the transaction.
func (s *Service) ClaimFor(ctx context.Context, a db.HostingAccount, what *plan.Plan) error {
	var sites, mail []string
	for _, x := range what.Sites {
		sites = append(sites, x.Domains...)
	}
	for _, x := range what.Mail {
		mail = append(mail, x.Name)
	}
	if err := s.claim(ctx, a.ID, domainForSite, sites...); err != nil {
		return err
	}
	return s.claim(ctx, a.ID, domainForMail, mail...)
}

// Fill makes in an empty project what an account has. The project is held until
// ReleaseProject, as the data is still to come. hadDomain is what the site was called that gave
// way: empty for one without a domain, and nil if there was no site. What a door refuses is in Changes, and does not hold up the rest.
func (s *Service) Fill(ctx context.Context, tx pgx.Tx, q *db.Queries, f Filling) (out Arrived, hadDomain *string, err error) {
	w, a, now := f.What, f.Project, s.cfg.Now()
	if err := w.Check(); err != nil {
		return out, nil, connect.NewError(connect.CodeFailedPrecondition, err.Error())
	}
	if err := account.CheckOldHome(a.Name, w.OldHome); err != nil {
		return out, nil, connect.NewError(connect.CodeInvalidArgument, err.Error())
	}
	way, err := InTheWay(ctx, q, a.ID)
	if err != nil {
		return out, nil, err
	}
	if len(way) > 0 {
		return out, nil, ErrInTheWay(way)
	}
	if n, err := q.LeavesProject(ctx, a.ID); err != nil {
		return out, nil, err
	} else if n > 0 {
		return out, nil, connect.NewError(connect.CodeFailedPrecondition, "the server still removes what was in this project: try it again in a minute")
	}
	first, err := q.FirstSiteOf(ctx, a.ID)
	if err != nil {
		return out, nil, err
	}
	if first.There {
		hadDomain = &first.Domain
	}
	if err := s.removeSites(ctx, tx, q, a.ID, f.By, f.IP, now); err != nil {
		return out, nil, err
	}
	// Before anything of it is there, so that its server never sees it without.
	if err := s.HoldProject(ctx, q, a.ID); err != nil {
		return out, nil, err
	}
	// It is not known here whether it was suspended there, and nobody's business.
	what := *w
	what.Suspended = false
	had := &plan.Had{}
	had.Lines = what.Lines // which people have read
	out, err = s.KeepUp(context.WithValue(ctx, accountComes{}, true), tx, q, Arrival{Project: a, Had: had, Now: &what, By: &f.By, IP: f.IP})
	out.Changes = slices.DeleteFunc(out.Changes, func(c plan.Change) bool { return c.News != plan.Refused })
	return out, hadDomain, err
}

// ErrInTheWay says what has to go before.
func ErrInTheWay(way []string) error {
	return connect.NewError(connect.CodeFailedPrecondition, "the project has to be empty for that, and has "+listed(way)+": remove that first, or take another project")
}

// listed is a list for people.
func listed(x []string) string {
	switch len(x) {
	case 0:
		return "nothing"
	case 1:
		return x[0]
	}
	out := ""
	for i, s := range x {
		switch i {
		case 0:
			out = s
		case len(x) - 1:
			out += " and " + s
		default:
			out += ", " + s
		}
	}
	return out
}

func (s *Service) removeSites(ctx context.Context, tx pgx.Tx, q *db.Queries, project, by uuid.UUID, ip netip.Addr, now time.Time) error {
	sites, err := q.ListSites(ctx, &project)
	if err != nil {
		return err
	}
	for _, x := range sites {
		if err := (siteHandler{s}).remove(ctx, tx, q, x.ID, by, ip, now); err != nil {
			return err
		}
	}
	return nil
}

// Unfill takes out of a project all that Fill has put into it since a time, as somebody gave it
// up. The caller has the project locked. It is held until Renew, as its files are still there.
func (s *Service) Unfill(ctx context.Context, tx pgx.Tx, q *db.Queries, f Filling, since time.Time) error {
	id, now := f.Project.ID, s.cfg.Now()
	if err := s.HoldProject(ctx, q, id); err != nil {
		return err
	}
	if err := s.removeSites(ctx, tx, q, id, f.By, f.IP, now); err != nil {
		return err
	}
	zones, err := q.RemoveZonesSince(ctx, db.RemoveZonesSinceParams{AccountID: id, Since: since, Now: now})
	if err != nil {
		return err
	}
	if err := publishAll(ctx, s.events, tx, changed(EventZoneChanged, zones)); err != nil {
		return err
	}
	mail, err := q.RemoveAccountMailDomains(ctx, db.RemoveAccountMailDomainsParams{AccountID: id, Now: now})
	if err != nil {
		return err
	}
	if err := publishAll(ctx, s.events, tx, changed(EventMailChanged, mail)); err != nil {
		return err
	}
	if err := s.removeAccountDatabases(ctx, tx, q, id, now); err != nil {
		return err
	}
	if err := s.removeAccountProcesses(ctx, tx, q, id, now); err != nil {
		return err
	}
	if err := q.DeleteFtpAccountsOf(ctx, id); err != nil {
		return err
	}
	if err := q.DeleteKeysSince(ctx, db.DeleteKeysSinceParams{AccountID: id, Since: since}); err != nil {
		return err
	}
	return sshKeyHandler{s}.accountChanged(ctx, tx, q, id, now)
}

// Renew lets a project go that was emptied, with a site as it began with, for the domain that it
// had. Without one, it had no site, and gets none.
func (s *Service) Renew(ctx context.Context, tx pgx.Tx, q *db.Queries, a db.HostingAccount, domain *string) error {
	now := s.cfg.Now()
	if _, err := s.ReleaseProject(ctx, tx, q, a.ID); err != nil || domain == nil {
		return err
	}
	var domains []newDomain
	if *domain != "" {
		var err error
		if domains, _, err = s.orderedDomains(ctx, q, a, *domain, true); err != nil {
			return err
		}
	}
	_, err := siteHandler{s}.insert(ctx, tx, q, a, newSite{name: orderedSite, kind: site.KindPHP, phpVersion: site.DefaultPHPVersion, domains: domains, now: now})
	return err
}

// LeadsTo is where a domain leads that comes with an account that somebody brings: the addresses
// of its old host, as the public DNS has them. Nobody asks the archive for that. None if it leads
// nowhere, and here if it leads to this installation or to the project's server.
func (s *Service) LeadsTo(ctx context.Context, node uuid.UUID, domain string) (at []netip.Addr, here bool, err error) {
	q := s.store.Queries()
	own, err := publicAddresses(ctx, q)
	if err != nil {
		return nil, false, err
	}
	servers, err := AddressesOf(ctx, q, node)
	if err != nil {
		return nil, false, err
	}
	own = append(own, servers...)
	ctx, cancel := context.WithTimeout(ctx, dnsTimeout)
	defer cancel()
	found, err := s.cfg.Resolver.LookupNetIP(ctx, "ip", domain)
	if err != nil && !absent(err) {
		return nil, false, err
	}
	for _, a := range found {
		a = a.Unmap()
		here = here || slices.Contains(own, a)
		at = append(at, a)
	}
	return at, here, nil
}

// OldEnds are what an old server is known by that nobody has connected: where the domains lead
// that came from it, and the names that their mail goes to, as far as these lead there, too.
func (s *Service) OldEnds(ctx context.Context, node uuid.UUID, domains []string) (addresses []netip.Addr, hosts []string) {
	add := func(all []netip.Addr) {
		for _, a := range all {
			if !slices.Contains(addresses, a) {
				addresses = append(addresses, a)
			}
		}
	}
	for _, d := range domains {
		if at, here, err := s.LeadsTo(ctx, node, d); err == nil && !here {
			add(at)
		}
	}
	for _, d := range domains {
		ctx, cancel := context.WithTimeout(ctx, dnsTimeout)
		mx, err := s.cfg.MX.LookupMX(ctx, d)
		cancel()
		if err != nil {
			continue
		}
		for _, r := range mx {
			host := strings.ToLower(strings.TrimSuffix(r.Host, "."))
			at, here, err := s.LeadsTo(ctx, node, host)
			there := err == nil && !here && slices.ContainsFunc(at, func(a netip.Addr) bool { return slices.Contains(addresses, a) })
			if there && !slices.Contains(hosts, host) {
				hosts = append(hosts, host)
			}
		}
	}
	return addresses, hosts
}
