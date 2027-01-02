// SPDX-License-Identifier: AGPL-3.0-only

package shop

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	salesv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/sales/v1"
	shopv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/shop/v1"
	"github.com/yacineoualid/innkeeper/internal/hosting"
	"github.com/yacineoualid/innkeeper/internal/jobs"
	"github.com/yacineoualid/innkeeper/internal/plans"
	"github.com/yacineoualid/innkeeper/internal/setup"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// Once an order is paid, its site is made: the project, the site, WordPress in it, and then a
// first visit, which has the edge get a certificate (ADR-0051, decisions 9, 18, 21 and 23). What
// is done stands in the database, so it goes on after a restart, and what fails is tried again.

// How a site begins, in the database.
const (
	beginsWordPress = "wordpress"
	beginsEmpty     = "empty"
	// beginsBrings is empty, too: they bring the website that they have (ADR-0066).
	beginsBrings = "brings"
)

const (
	// siteLook is how long Innkeeper waits before it looks again at a site that somebody waits
	// for, siteLater once that takes long, and siteRarely once it has for an hour.
	siteLook   = time.Second
	siteLater  = 30 * time.Second
	siteRarely = 10 * time.Minute
	// siteSoon is how long a site may take before Innkeeper looks less often, and siteLate before
	// the staff hear of it.
	siteSoon = 3 * time.Minute
	siteLate = 10 * time.Minute
	// sitesAtOnce is how many are made at the same time.
	sitesAtOnce = 8
	// readyEvery is how often the servers are asked to have ready what new sites need.
	readyEvery = time.Hour
)

// wish is how the site is to begin that an order makes, and the domain that they have.
func (s *Service) wish(ctx context.Context, q *db.Queries, req *shopv1.PlaceOrderRequest, n quote) (begins, domain string, err error) {
	// A domain that is registered with it leads to the site, so there is one.
	if s.cfg.Hosting == nil || req.GetBegins() == shopv1.SiteBegins_SITE_BEGINS_UNSPECIFIED && n.along == nil {
		return "", "", nil
	}
	sites, wordPress, err := planAllows(ctx, q, n.product)
	if err != nil {
		return "", "", err
	}
	switch {
	case !sites:
		return "", "", nil
	case req.GetBegins() == shopv1.SiteBegins_SITE_BEGINS_WORD_PRESS && wordPress:
		begins = beginsWordPress
	case req.GetBegins() == shopv1.SiteBegins_SITE_BEGINS_BRING:
		begins = beginsBrings
	default:
		begins = beginsEmpty
	}
	if strings.TrimSpace(req.GetDomain()) == "" || n.along != nil {
		return begins, "", nil
	}
	if domain, err = s.cfg.Hosting.CheckDomain(ctx, q, req.GetDomain()); err != nil {
		return "", "", noDomain.in(n.prospect.Language)
	}
	return begins, domain, nil
}

// planAllows says whether a product comes with a site, and whether that can have WordPress.
func planAllows(ctx context.Context, q *db.Queries, p db.Product) (sites, wordPress bool, err error) {
	if p.PlanID == nil {
		return false, false, nil
	}
	limits, err := plans.LimitsOfPlans(ctx, q, *p.PlanID)
	if err != nil {
		return false, false, err
	}
	sites, wordPress = hosting.PlanAllows(limits[*p.PlanID])
	return sites, wordPress, nil
}

// wake has the sites made at once for which somebody has just paid.
func (s *Service) wake() {
	select {
	case s.paid <- struct{}{}:
	default:
	}
}

// makeSites makes the sites until ctx ends.
func (s *Service) makeSites(ctx context.Context) {
	if s.cfg.Hosting == nil {
		return
	}
	for {
		wait := every
		if err := s.MakeSites(ctx); err != nil && ctx.Err() == nil {
			s.log.ErrorContext(ctx, "make the sites that were ordered", "error", err)
		} else if next, err := s.store.Queries().NextSiteToMake(ctx); err == nil {
			wait = min(max(next.Sub(s.now()), siteLook/2), every)
		}
		select {
		case <-ctx.Done():
			return
		case <-s.paid:
		case <-time.After(wait):
		}
	}
}

// MakeSites goes one step further with each site whose turn it is.
func (s *Service) MakeSites(ctx context.Context) error {
	if s.cfg.Hosting == nil {
		return nil
	}
	ids, err := s.store.Queries().SitesToMake(ctx, s.now())
	if err != nil {
		return err
	}
	var (
		wg     sync.WaitGroup
		mu     sync.Mutex
		failed []error
		slots  = make(chan struct{}, sitesAtOnce)
	)
	for _, id := range ids {
		slots <- struct{}{}
		wg.Go(func() {
			defer func() { <-slots }()
			if err := s.oneSite(ctx, id); err != nil {
				mu.Lock()
				defer mu.Unlock()
				failed = append(failed, fmt.Errorf("the site of the order %s: %w", id, err))
			}
		})
	}
	wg.Wait()
	return errors.Join(failed...)
}

// oneSite goes one step further with the site of an order.
func (s *Service) oneSite(ctx context.Context, id uuid.UUID) error {
	o, err := s.store.Queries().GetOrder(ctx, id)
	if err != nil || o.State != orderAccepted || o.SiteReadyAt != nil {
		return err
	}
	problem, failed := "", false
	if o.SiteID == nil {
		err = s.makeSite(ctx, o)
	} else {
		problem, failed, err = s.followSite(ctx, o)
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		problem, failed = oneLine(err.Error(), 300), true
	}
	return errors.Join(err, s.waitForSite(ctx, o, problem, failed))
}

// waitForSite writes down when to look again, less soon at what failed, and has the staff hear of
// a site for which somebody has waited too long.
func (s *Service) waitForSite(ctx context.Context, o db.Order, problem string, failed bool) error {
	return s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		o, err := q.LockOrder(ctx, o.ID)
		if err != nil || o.SiteReadyAt != nil || o.PaidAt == nil {
			return err
		}
		now := s.now()
		waited, again := now.Sub(*o.PaidAt), siteLook
		switch {
		case waited > time.Hour:
			again = siteRarely
		case waited > siteSoon || failed:
			again = siteLater
		}
		if err := q.OrderedSiteWaits(ctx, db.OrderedSiteWaitsParams{ID: o.ID, Problem: problem, Next: now.Add(again)}); err != nil {
			return err
		}
		if waited < siteLate || o.SiteToldAt != nil {
			return nil
		}
		if err := q.OrderedSiteTold(ctx, db.OrderedSiteToldParams{ID: o.ID, Now: now}); err != nil {
			return err
		}
		why := "Innkeeper does not know why."
		if problem != "" {
			why = "This keeps it: " + problem
		}
		return s.cfg.Billing.Tell(ctx, tx, q, o.SellerID, "A customer waits for the site of the order "+o.Number,
			fmt.Sprintf("The order %s was paid %d minutes ago, and its site is not there yet. %s\n\nInnkeeper goes on trying. The customer reads that it takes longer, and that you know of it. The orders: %s/console/sales/orders\n", o.Number, int(waited.Minutes()), why, s.cfg.PublicURL))
	})
}

// makeSite makes the project and the site, all in one transaction.
func (s *Service) makeSite(ctx context.Context, o db.Order) error {
	b, err := buyerOf(o)
	if err != nil {
		return err
	}
	here := false
	if o.Domain != "" {
		if here, err = s.cfg.Hosting.LeadsHere(ctx, o.CustomerID, o.Domain); err != nil {
			return err
		}
	}
	err = s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		if _, err := q.LockCustomer(ctx, o.CustomerID); err != nil && !store.IsNotFound(err) {
			return err
		}
		o, err := q.LockOrder(ctx, o.ID)
		if err != nil || o.State != orderAccepted || o.SiteID != nil || o.SiteReadyAt != nil {
			return err // somebody was faster
		}
		if o.SubscriptionID == nil {
			return q.OrderedSiteReady(ctx, db.OrderedSiteReadyParams{ID: o.ID, Now: s.now()})
		}
		name, err := nameOf(ctx, q, o.ID)
		if err != nil {
			return err
		}
		want := hosting.Ordered{Customer: o.CustomerID, Subscription: *o.SubscriptionID, WordPress: o.Begins == beginsWordPress, Title: titleOf(o, name, b), Email: b.GetEmail(), Language: o.Language, Country: b.GetAddress().GetCountry()}
		if here {
			want.Domain = o.Domain
		}
		made, err := s.cfg.Hosting.MakeOrdered(ctx, tx, q, want, s.now())
		if errors.Is(err, hosting.ErrNoPlace) {
			// There is a project already, or what they ordered has ended. Nobody waits for a site.
			if err := s.placeDomain(ctx, q, o, name, made.Project, nil); err != nil {
				return err
			}
			return q.OrderedSiteReady(ctx, db.OrderedSiteReadyParams{ID: o.ID, Now: s.now()})
		}
		if err != nil {
			return err
		}
		if err := s.placeDomain(ctx, q, o, name, made.Project, &made.Site); err != nil {
			return err
		}
		return q.OrderedSiteMade(ctx, db.OrderedSiteMadeParams{ID: o.ID, SiteID: made.Site, DomainLeftOut: made.LeftOut, AtDomain: here && made.LeftOut == "", Now: s.now()})
	})
	if err == nil && s.cfg.Domains != nil {
		s.cfg.Domains.Wake()
	}
	return err
}

// placeDomain has the domain of an order lead to what was made for it. Without a project, nobody can
// have it, and the money for it goes back.
func (s *Service) placeDomain(ctx context.Context, q *db.Queries, o db.Order, name string, project uuid.UUID, site *uuid.UUID) error {
	switch {
	case name == "" || s.cfg.Domains == nil:
		return nil
	case project == uuid.Nil:
		return s.cfg.Domains.NoPlace(ctx, q, o.ID, s.now())
	}
	return s.cfg.Domains.Place(ctx, q, o.ID, project, site, o.Begins == beginsWordPress, s.now())
}

// titleOf is what a new WordPress is called. name is the domain that is registered for it.
func titleOf(o db.Order, name string, b *salesv1.Buyer) string {
	switch {
	case o.Domain != "":
		return o.Domain
	case name != "":
		return name
	case b.GetFirm():
		return b.GetName()
	case o.Language == "de":
		return "Meine Website"
	}
	return "My website"
}

// followSite sees how far a site is. Once it answers a visitor, it is ready.
func (s *Service) followSite(ctx context.Context, o db.Order) (problem string, failed bool, err error) {
	st, err := s.cfg.Hosting.OrderedState(ctx, s.store.Queries(), *o.SiteID)
	if err != nil {
		return "", false, err
	}
	switch {
	case st.Gone:
		return "", false, s.siteReady(ctx, o, false)
	case st.Failed != nil:
		return st.Problem, true, s.cfg.Hosting.RetryOrdered(ctx, st, s.now())
	case st.Step != hosting.StepAnswer:
		return st.Problem, false, nil
	}
	if problem, err = s.cfg.Hosting.SiteAnswers(ctx, st, addressOf(o, st)); err != nil || problem != "" {
		return problem, false, err
	}
	return "", false, s.siteReady(ctx, o, true)
}

// addressOf is where the site of an order is.
func addressOf(o db.Order, st hosting.OrderedState) string {
	if o.AtDomain {
		return "https://" + o.Domain
	}
	return st.Address
}

// siteReady ends the wait for a site. If it is there, it gets the domain that they entered, and
// whoever ordered hears of it.
func (s *Service) siteReady(ctx context.Context, o db.Order, there bool) error {
	return s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		o, err := q.LockOrder(ctx, o.ID)
		if err != nil || o.SiteReadyAt != nil {
			return err
		}
		leftOut := o.DomainLeftOut
		if there && o.Domain != "" && leftOut == "" {
			if leftOut, err = s.cfg.Hosting.AddOrderedDomain(ctx, tx, q, *o.SiteID, o.Domain, s.now()); err != nil {
				return err
			}
		}
		if err := q.OrderedSiteReady(ctx, db.OrderedSiteReadyParams{ID: o.ID, DomainLeftOut: leftOut, Now: s.now()}); err != nil || !there {
			return err
		}
		if leftOut != "" {
			if err := s.cfg.Billing.Tell(ctx, tx, q, o.SellerID, "The domain of the order "+o.Number+" could not be added",
				fmt.Sprintf("Whoever placed the order %s entered the domain %s, and their site did not get it: %s.\n\nThe site is there without it. If the domain is theirs, add it to the site yourself.\n", o.Number, o.Domain, strings.TrimSuffix(leftOut, "."))); err != nil {
				return err
			}
		}
		return s.cfg.Publish(ctx, tx, jobs.Event{Type: eventReady, Subject: o.ID.String()})
	})
}

// readyText is the email that says that a site is there. Empty if it is gone again.
func (s *Service) readyText(ctx context.Context, q *db.Queries, o db.Order, w letters) (string, error) {
	if o.SiteID == nil || s.cfg.Hosting == nil {
		return "", nil
	}
	st, err := s.cfg.Hosting.OrderedState(ctx, q, *o.SiteID)
	if err != nil || st.Gone {
		return "", err
	}
	if o.Begins == beginsBrings {
		// Their domain leads to the old site, and that is right until the new one is there.
		return paragraphs(fmt.Sprintf(w.bring, s.cfg.PublicURL+"/panel/projects/"+st.ProjectID.String()+"/bring"), w.bringDomain), nil
	}
	all := []string{fmt.Sprintf(w.ready, addressOf(o, st))}
	if o.Begins == beginsWordPress {
		all = append(all, w.readyWordPress)
	}
	records, err := s.records(ctx, q, o)
	if err != nil {
		return "", err
	}
	switch {
	case o.DomainLeftOut != "":
		all = append(all, fmt.Sprintf(w.domainNot, o.Domain))
	case len(records) > 0:
		var lines []string
		for _, r := range records {
			lines = append(lines, r.GetName()+"  "+r.GetType()+"  "+r.GetValue())
		}
		then := w.domainWait
		if o.Begins == beginsWordPress {
			then = w.domainMove // its content has the address in it
		}
		all = append(all, fmt.Sprintf(w.domain, o.Domain, strings.Join(lines, "\n"), then))
		if records[0].GetType() == recordOfProof {
			all = append(all, w.domainProof)
		}
	}
	return paragraphs(append(all, fmt.Sprintf(w.panel, s.cfg.PublicURL+"/panel"))...), nil
}

// recordOfProof is the type of the record that shows that a domain is theirs.
const recordOfProof = "TXT"

// records are what has to be in the DNS of the domain that they have. None if the site is at it
// already, or did not get it.
func (s *Service) records(ctx context.Context, q *db.Queries, o db.Order) ([]*shopv1.DomainRecord, error) {
	if o.Domain == "" || o.DomainLeftOut != "" || o.AtDomain {
		return nil, nil
	}
	ipv4, ipv6, err := setup.PublicAddresses(ctx, q)
	if err != nil {
		return nil, err
	}
	var out []*shopv1.DomainRecord
	proof, err := s.cfg.Hosting.DomainProof(ctx, q, o.CustomerID, o.Domain)
	if err != nil {
		return nil, err
	}
	if proof != nil {
		out = append(out, &shopv1.DomainRecord{Name: proof.GetRecordName(), Type: recordOfProof, Value: proof.GetRecordValue()})
	}
	for _, name := range []string{o.Domain, "www." + o.Domain} {
		if ipv4 != "" {
			out = append(out, &shopv1.DomainRecord{Name: name, Type: "A", Value: ipv4})
		}
		if ipv6 != "" {
			out = append(out, &shopv1.DomainRecord{Name: name, Type: "AAAA", Value: ipv6})
		}
	}
	return out, nil
}

var siteSteps = map[hosting.OrderedStep]shopv1.SiteStep{
	hosting.StepProject: shopv1.SiteStep_SITE_STEP_PROJECT, hosting.StepSite: shopv1.SiteStep_SITE_STEP_SITE,
	hosting.StepApp: shopv1.SiteStep_SITE_STEP_APP, hosting.StepAnswer: shopv1.SiteStep_SITE_STEP_ANSWER,
}

// orderedSite is the site of an order for whoever placed it. Nil if there is none.
func (s *Service) orderedSite(ctx context.Context, q *db.Queries, o db.Order) (*shopv1.OrderedSite, error) {
	if o.Begins == "" || s.cfg.Hosting == nil || o.State != orderAccepted && o.State != orderWaiting {
		return nil, nil //nolint:nilnil // nothing is made
	}
	out := &shopv1.OrderedSite{Begins: shopv1.SiteBegins_SITE_BEGINS_EMPTY, Domain: o.Domain, DomainLeftOut: o.DomainLeftOut != "", Step: shopv1.SiteStep_SITE_STEP_MONEY}
	switch o.Begins {
	case beginsWordPress:
		out.Begins = shopv1.SiteBegins_SITE_BEGINS_WORD_PRESS
	case beginsBrings:
		out.Begins = shopv1.SiteBegins_SITE_BEGINS_BRING
	}
	if o.State == orderWaiting {
		return out, nil
	}
	out.Step = shopv1.SiteStep_SITE_STEP_PROJECT
	out.Late = o.SiteToldAt != nil && o.SiteReadyAt == nil
	if o.SiteID == nil {
		if o.SiteReadyAt != nil {
			return nil, nil //nolint:nilnil // there was a project already
		}
		return out, nil
	}
	st, err := s.cfg.Hosting.OrderedState(ctx, q, *o.SiteID)
	if err != nil {
		return nil, err
	}
	if st.Gone {
		return nil, nil //nolint:nilnil // it is gone again
	}
	out.Step = siteSteps[st.Step]
	if o.SiteReadyAt == nil {
		return out, nil
	}
	out.Step, out.Address = shopv1.SiteStep_SITE_STEP_READY, addressOf(o, st)
	if o.Begins == beginsBrings {
		out.ProjectId = st.ProjectID.String()
		return out, nil
	}
	out.Records, err = s.records(ctx, q, o)
	return out, err
}

// getReady has the servers get ready for new sites, as long as the shop is open.
func (s *Service) getReady(ctx context.Context, q *db.Queries) error {
	now := s.now()
	if s.cfg.Hosting == nil || now.Sub(time.Unix(s.prepared.Load(), 0)) < readyEvery {
		return nil
	}
	if open, err := q.AnyShopOpen(ctx); err != nil || !open {
		return err
	}
	if _, err := s.cfg.Hosting.PrepareForSites(ctx); err != nil {
		return fmt.Errorf("have the servers get ready for new sites: %w", err)
	}
	s.prepared.Store(now.Unix())
	return nil
}
