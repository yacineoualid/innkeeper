// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"golang.org/x/net/publicsuffix"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/hosting/account"
	"github.com/yacineoualid/innkeeper/internal/hosting/catalog"
	"github.com/yacineoualid/innkeeper/internal/hosting/installation"
	"github.com/yacineoualid/innkeeper/internal/hosting/site"
	"github.com/yacineoualid/innkeeper/internal/jobs"
	"github.com/yacineoualid/innkeeper/internal/nodes"
	"github.com/yacineoualid/innkeeper/internal/plans"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// Projects that an order makes (ADR-0051, decisions 9, 18, 21 and 23). Nobody is signed in: the
// shop asks for them, once somebody has paid.

const (
	// orderedSite is the name of the site that an order makes. It is in the path of its files.
	orderedSite = "website"
	// visitTimeout is how long a site may take to answer for the first time: its certificate may
	// be on its way.
	visitTimeout = 20 * time.Second
	// prepareTimeout is how long a server may take to say whether it is ready.
	prepareTimeout = 5 * time.Second
)

// Ordered is what somebody ordered a project for.
type Ordered struct {
	// Subscription is what they have now, whose place the project takes.
	Customer, Subscription uuid.UUID
	// WordPress says that the site begins with it. Otherwise it is empty.
	WordPress bool
	// Domain is theirs, and leads here already. Empty for none, or for one that comes later.
	Domain string
	// Title and Email are for WordPress, as are Language, such as "de", and Country.
	Title, Email, Language, Country string
}

// ErrNoPlace says that an order needs no project any more: there is one in its place, or what
// they ordered has ended.
var ErrNoPlace = errors.New("what was ordered has no place for a project")

// MadeSite is what came of it.
type MadeSite struct {
	Project, Site uuid.UUID
	// LeftOut says why the domain is not there, for people. Empty if it is, or if there was none.
	LeftOut string
}

// CheckDomain says what is wrong with a domain that somebody enters for a new site, and returns
// it as it is written.
func (s *Service) CheckDomain(ctx context.Context, q *db.Queries, name string) (string, error) {
	d, err := site.CleanDomain(name)
	if err != nil {
		return "", err
	}
	d = strings.TrimPrefix(d, "www.")
	host, err := s.cfg.panel(ctx, q, d)
	if err != nil {
		s.log.ErrorContext(ctx, "could not check a domain", "error", err)
		return "", errors.New("nobody can say just now whether this domain is free: try it again in a minute")
	}
	if host != "" || isPublicSuffix(d) {
		return "", errors.New("this domain cannot be a site's")
	}
	return d, nil
}

// LeadsHere reports whether a site can be at a domain now: it leads to this installation, and
// nobody has to show that it is the customer's (ADR-0052, decision 17).
func (s *Service) LeadsHere(ctx context.Context, customer uuid.UUID, domain string) (bool, error) {
	domains, err := newDomains(domain, true, true)
	if err != nil {
		return false, nil //nolint:nilerr // the site comes without it, and says why
	}
	if err := s.claimFor(ctx, customer, uuid.Nil, domainForSite, namesOf(domains)...); err != nil {
		return false, err
	}
	if proof, err := s.DomainProof(ctx, s.store.Queries(), customer, domain); err != nil || proof != nil {
		return false, err
	}
	lead, err := s.sitesLead(ctx, []string{domain})
	return err == nil && lead.any && lead.all, nil //nolint:nilerr // who cannot say it says no
}

// DomainProof is what a customer has to put into the DNS of a domain before something is served
// under it. Nil for nothing.
func (s *Service) DomainProof(ctx context.Context, q *db.Queries, customer uuid.UUID, domain string) (*hostingv1.DomainProof, error) {
	waits, err := waiting(ctx, q, &customer)
	if err != nil {
		return nil, err
	}
	return waits.proof(domain), nil
}

// MakeOrdered makes the project and the site for an order. It is in the caller's transaction, so
// there is all of it, or nothing.
func (s *Service) MakeOrdered(ctx context.Context, tx pgx.Tx, q *db.Queries, o Ordered, now time.Time) (MadeSite, error) {
	var out MadeSite
	rows, err := q.ListProductPlaces(ctx, o.Customer)
	if err != nil {
		return out, err
	}
	i := slices.IndexFunc(rows, func(r db.ListProductPlacesRow) bool { return r.ID == o.Subscription })
	if i < 0 {
		return out, ErrNoPlace
	}
	place := rows[i]
	if place.ProjectID != nil {
		out.Project = *place.ProjectID
		return out, ErrNoPlace
	}
	if out, err = s.makeWithSite(ctx, tx, q, newProject{plan: &place.Plan.ID, customer: &o.Customer, subscription: &o.Subscription}, o, nil, nil, now); err != nil {
		return out, err
	}
	s.log.InfoContext(ctx, "an order made a project", "account", out.Project, "site", out.Site)
	return out, nil
}

// makeWithSite makes a project, whose name comes from its domain, and a first site in it.
func (s *Service) makeWithSite(ctx context.Context, tx pgx.Tx, q *db.Queries, n newProject, o Ordered, by *uuid.UUID, ip *netip.Addr, now time.Time) (MadeSite, error) {
	var out MadeSite
	var err error
	if n.name, err = orderedName(ctx, q, o.Domain); err != nil {
		return out, err
	}
	a, err := s.insertProject(ctx, tx, q, n, by, ip, now)
	if err != nil {
		return out, err
	}
	out.Project = a.ID
	var domains []newDomain
	if o.Domain != "" {
		if domains, out.LeftOut, err = s.orderedDomains(ctx, q, a, o.Domain, true); err != nil {
			return out, err
		}
	}
	var st db.Site
	if app, ok := s.wordPress(); ok && o.WordPress {
		w, err := checkWordPress(app, &hostingv1.WordPressSettings{Title: o.Title, Language: wordPressLanguage(app, o.Language, o.Country), AdminUser: a.Name, AdminEmail: o.Email})
		if err != nil {
			return out, err
		}
		st, err = catalogHandler{s}.install(ctx, tx, q, a, newInstallation{name: orderedSite, app: app, domains: domains, wordPress: w, now: now})
		if err != nil {
			return out, err
		}
	} else {
		st, err = siteHandler{s}.insert(ctx, tx, q, a, newSite{name: orderedSite, kind: site.KindPHP, phpVersion: site.DefaultPHPVersion, domains: domains, now: now})
		if err != nil {
			return out, err
		}
	}
	out.Site = st.ID
	return out, nil
}

// orderedDomains are a domain with its www., if a project may have them. Otherwise leftOut says
// why not.
func (s *Service) orderedDomains(ctx context.Context, q *db.Queries, a db.HostingAccount, domain string, primary bool) (domains []newDomain, leftOut string, err error) {
	domains, err = newDomains(domain, true, primary)
	if err != nil {
		return nil, refusalText(err), nil //nolint:nilerr // the site comes without it
	}
	names := make([]string, len(domains))
	for i, d := range domains {
		names[i] = d.name
		if _, err := (siteHandler{s}).freeDomain(ctx, q, a, d.name, false); isRefusal(err) {
			return nil, refusalText(err), nil
		} else if err != nil {
			return nil, "", err
		}
	}
	used, err := q.DomainsInUse(ctx, names)
	if err != nil {
		return nil, "", err
	}
	if len(used) > 0 {
		return nil, used[0] + " already belongs to a site", nil
	}
	return domains, "", nil
}

// AddOrderedDomain gives a site the domain that somebody entered with their order, which does not
// lead here yet. leftOut says why it cannot have it.
func (s *Service) AddOrderedDomain(ctx context.Context, tx pgx.Tx, q *db.Queries, id uuid.UUID, domain string, now time.Time) (leftOut string, err error) {
	st, err := lockSite(ctx, q, id)
	if err != nil {
		return "", err
	}
	a, err := q.GetHostingAccount(ctx, st.AccountID)
	if err != nil {
		return "", err
	}
	have, err := q.ListSiteDomains(ctx, []uuid.UUID{id})
	if err != nil || len(have) > 0 {
		return "", err // somebody added one meanwhile
	}
	domains, leftOut, err := s.orderedDomains(ctx, q, a, domain, true)
	if err != nil || leftOut != "" {
		return leftOut, err
	}
	if err := (siteHandler{s}).insertDomains(ctx, tx, q, a, id, domains, false, now); isRefusal(err) {
		return refusalText(err), nil
	} else if err != nil {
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

func (s *Service) wordPress() (catalog.App, bool) {
	app, ok := s.cfg.Catalog.Find("wordpress")
	return app, ok && app.Installer == installation.WordPress
}

// wordPressLanguage is the language of a new WordPress: that of the shop, as it is spoken in the
// country if WordPress has that.
func wordPressLanguage(app catalog.App, language, country string) string {
	usual := map[string]string{"en": "en_US", "de": "de_DE"}[language]
	for _, code := range []string{language + "_" + country, usual} {
		if slices.ContainsFunc(app.Languages, func(l catalog.Language) bool { return l.Code == code }) {
			return code
		}
	}
	return "" // the first of the catalogue
}

// orderedName finds a name for a project: like the domain, or two made-up words.
func orderedName(ctx context.Context, q *db.Queries, domain string) (string, error) {
	base := nameLike(domain)
	for try := range 200 {
		name := base
		switch {
		case base == "" || try > 100:
			kind, thing := site.MadeUp(false)
			name = kind + thing
		case try > 0:
			more := strconv.Itoa(try + 1)
			name = base[:min(len(base), 16-len(more))] + more
		}
		if account.CheckName(name) != nil {
			continue // too long, or kept for the system
		}
		if taken, err := q.ProjectNameTaken(ctx, name); err != nil {
			return "", err
		} else if !taken {
			return name, nil
		}
	}
	return "", errors.New("no name is left for a new project")
}

// nameLike makes a project's name of a domain: annasbakery of www.annas-bakery.co.uk. Empty if
// nothing of it is left.
func nameLike(domain string) string {
	if domain == "" {
		return ""
	}
	if own, err := publicsuffix.EffectiveTLDPlusOne(domain); err == nil {
		domain = own
	}
	label, _, _ := strings.Cut(domain, ".")
	if strings.HasPrefix(label, "xn--") {
		return "" // it would be gibberish
	}
	name := strings.TrimLeft(strings.ReplaceAll(label, "-", ""), "0123456789")
	name = name[:min(len(name), 16)]
	if len(name) < 3 {
		return ""
	}
	return name
}

// OrderedStep is how far a site is that an order made.
type OrderedStep int

// The steps, in the order in which they are done.
const (
	StepProject OrderedStep = iota
	StepSite
	StepApp
	// StepAnswer is all that a server says of itself: whether the site answers visitors, SiteAnswers says.
	StepAnswer
)

// OrderedState is how a site is that an order made.
type OrderedState struct {
	Step OrderedStep
	// Problem is what keeps it from going on, for the staff.
	Problem string
	// Address is the one that Innkeeper gave it, such as https://quiet-otter.sites.example.com.
	// Empty if it has none.
	Address string
	// Project is its project's name, and ProjectID that one's ID.
	Project   string
	ProjectID uuid.UUID
	// Gone says that the site or the project was removed.
	Gone bool
	// Failed is an installation that takes RetryOrdered to go on; nil for none.
	Failed *uuid.UUID
	node   uuid.UUID
}

// OrderedState says how far a site is that an order made.
func (s *Service) OrderedState(ctx context.Context, q *db.Queries, id uuid.UUID) (OrderedState, error) {
	r, err := q.OrderedSite(ctx, id)
	if store.IsNotFound(err) {
		return OrderedState{Gone: true}, nil
	}
	if err != nil {
		return OrderedState{}, err
	}
	out := OrderedState{Project: r.Project, ProjectID: r.AccountID, Gone: r.Gone, node: r.NodeID}
	if r.Gone {
		return out, nil
	}
	if out.Address, err = siteAddress(ctx, q, r.Project, r.Name, r.Preview, ""); err != nil {
		return out, err
	}
	// What is there for now may still say that something of it is wrong.
	there := func(seen bool, state string) bool { return seen && (state == "ready" || state == "degraded") }
	said := func(seen bool, state, message string) string {
		if seen && state == "failed" {
			return cmp.Or(message, "it failed")
		}
		return ""
	}
	switch {
	case !there(r.ProjectSeen, r.ProjectState):
		out.Problem = said(r.ProjectSeen, r.ProjectState, r.ProjectMessage)
	case !there(r.SiteSeen, r.SiteState):
		out.Step, out.Problem = StepSite, said(r.SiteSeen, r.SiteState, r.SiteMessage)
	case r.InstallationID != nil:
		out.Step, out.Problem = StepApp, said(r.InstallationSeen, r.InstallationState, r.InstallationMessage)
		if out.Problem != "" {
			out.Failed = r.InstallationID
		}
	default:
		out.Step = StepAnswer
	}
	return out, nil
}

// RetryOrdered begins an installation again that failed.
func (s *Service) RetryOrdered(ctx context.Context, o OrderedState, now time.Time) error {
	if o.Failed == nil {
		return nil
	}
	return s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		if err := q.RetryAppInstallation(ctx, db.RetryAppInstallationParams{ID: *o.Failed, Now: now}); err != nil {
			return err
		}
		return s.events.Publish(ctx, tx, jobs.Event{Type: EventInstallationChanged, Subject: o.Failed.String()})
	})
}

// SiteAnswers has the site's own server visit it at an address. problem is what is wrong, empty
// if it answers.
func (s *Service) SiteAnswers(ctx context.Context, o OrderedState, address string) (problem string, err error) {
	host := strings.TrimPrefix(address, "https://")
	resp, err := s.ask(ctx, o.node, &agentv1.AgentRequest{Body: &agentv1.AgentRequest_VisitSite{VisitSite: &agentv1.VisitSiteRequest{Host: host}}}, visitTimeout)
	if err != nil {
		return "", err
	}
	if e := resp.GetError(); e != nil {
		return "", errors.New(e.GetMessage())
	}
	return resp.GetVisitSite().GetProblem(), nil
}

// PrepareForSites has the servers for sites install what new ones need, before there are any.
// waits says what is not there yet, for people. Empty if all is.
func (s *Service) PrepareForSites(ctx context.Context) (waits string, err error) {
	servers, err := s.webServers(ctx, s.store.Queries())
	if err != nil {
		return "", err
	}
	for _, sv := range servers {
		if !sv.online {
			continue // new sites go to one that answers
		}
		says, err := s.prepareForSites(ctx, sv.ID)
		if err != nil {
			return "", err
		}
		waits = cmp.Or(waits, says)
	}
	return waits, nil
}

func (s *Service) prepareForSites(ctx context.Context, node uuid.UUID) (waits string, err error) {
	resp, err := s.ask(ctx, node, &agentv1.AgentRequest{Body: &agentv1.AgentRequest_PrepareForSites{
		PrepareForSites: &agentv1.PrepareForSitesRequest{PhpVersion: site.DefaultPHPVersion},
	}}, prepareTimeout)
	switch {
	case errors.Is(err, nodes.ErrOffline):
		return "", nil
	case err != nil:
		return "", err
	}
	if e := resp.GetError(); e != nil {
		return "", errors.New(e.GetMessage())
	}
	switch p := resp.GetPrepareForSites(); {
	case p.GetReady():
		return "", nil
	case p.GetProblem() != "":
		return fmt.Sprintf("What new sites need could not be installed: %s. It is tried again.", strings.TrimSuffix(p.GetProblem(), ".")), nil
	}
	return "PHP, MariaDB and the tool that installs WordPress are on their way.", nil
}

// PlanAllows says how a site can begin that somebody has with a plan.
func PlanAllows(l plans.Limits) (sites, wordPress bool) {
	sites = l.Allows(plans.Sites)
	return sites, sites && l.Allows(plans.Databases)
}
