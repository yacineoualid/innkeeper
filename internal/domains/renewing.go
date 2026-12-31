// SPDX-License-Identifier: AGPL-3.0-only

package domains

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	domainv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/domain/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/money"
	"github.com/yacineoualid/innkeeper/internal/registrar"
	"github.com/yacineoualid/innkeeper/internal/sales/form"
	"github.com/yacineoualid/innkeeper/internal/sellers"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// Domains that go on for another year (ADR-0053, decisions 23, 24 and 26). What is paid is renewed.
// Nothing at a registrar costs more if it happens twice, and nobody takes it back. So the end from
// which a domain is renewed is written down before the registrar is asked, and no end is asked for
// again once the registrar said yes to it.

const (
	longDay = "2 January 2006"
	// compareEvery is how often Innkeeper compares what is paid with what is registered.
	compareEvery = time.Hour
	// trustFor is how long before its end a domain is renewed that nobody has paid, and warnFor how
	// long before it the staff hear of those that are not renewed.
	trustFor, warnFor = 48 * time.Hour, 10 * 24 * time.Hour
	// aYearOn is by how much the end of a domain is later at least once it was renewed.
	aYearOn = 60 * 24 * time.Hour
	// shownWithin is how long a registrar may show the old end of a domain that it renewed.
	shownWithin = 24 * time.Hour
	// byHandFor is how long before its end the staff can have a domain renewed.
	byHandFor = 60 * 24 * time.Hour
	// aheadFor is how far Innkeeper looks ahead for whether there is enough money at a registrar.
	aheadFor = 30 * 24 * time.Hour
	// listAfter is how old the last look at all domains of an account gets, and mostPages how many
	// pages of its list are read.
	listAfter, mostPages = 20 * time.Hour, 1000
)

// What Innkeeper noticed at a registrar.
const (
	noticedRenewed = "renewed"
	noticedShorter = "shorter"
	noticedItself  = "renews_itself"
)

var (
	errContractEnds = connect.NewError(connect.CodeFailedPrecondition, "the contract of this domain ends, so nobody would pay for another year. Let the contract go on first")
	errLastsLong    = connect.NewError(connect.CodeFailedPrecondition, "this domain lasts for more than two months already")
	errNoNotice     = connect.NewError(connect.CodeFailedPrecondition, "there is no notice about this domain")

	domainNotices = map[string]domainv1.DomainNotice{
		noticedRenewed: domainv1.DomainNotice_DOMAIN_NOTICE_RENEWED, noticedShorter: domainv1.DomainNotice_DOMAIN_NOTICE_SHORTER, noticedItself: domainv1.DomainNotice_DOMAIN_NOTICE_RENEWS_ITSELF,
	}
)

// contracts says how it is with the contracts of domains: of all that are registered, or of some.
func (s *Service) contracts(ctx context.Context, q *db.Queries, ids ...uuid.UUID) (map[uuid.UUID]db.ContractsOfDomainsRow, []db.ContractsOfDomainsRow, error) {
	rows, err := q.ContractsOfDomains(ctx, db.ContractsOfDomainsParams{Ids: ids, Today: s.now()})
	out := make(map[uuid.UUID]db.ContractsOfDomainsRow, len(rows))
	for _, r := range rows {
		out[r.ID] = r
	}
	return out, rows, err
}

// decide says whether a domain is renewed for the next year, and whether it is time for that. unpaid is
// what the host wants to happen to those that nobody has paid.
func decide(c db.ContractsOfDomainsRow, unpaid bool, now time.Time) (is domainv1.DomainRenewal, due bool) {
	billed := c.BillID != uuid.Nil
	switch {
	case !c.GoesOn:
		return domainv1.DomainRenewal_DOMAIN_RENEWAL_ENDS, false
	case c.Paid, c.RenewAnyway != nil && c.RenewAnyway.Equal(c.EndsAt):
		return domainv1.DomainRenewal_DOMAIN_RENEWAL_RENEWS, true
	case unpaid && !c.Owes && c.State != stateOut:
		if is = domainv1.DomainRenewal_DOMAIN_RENEWAL_RENEWS; billed {
			is = domainv1.DomainRenewal_DOMAIN_RENEWAL_TRUSTED
		}
		return is, !now.Before(c.EndsAt.Add(-trustFor))
	case !billed && now.Before(c.EndsAt.Add(-warnFor)):
		return domainv1.DomainRenewal_DOMAIN_RENEWAL_RENEWS, false // its bill is yet to come
	}
	return domainv1.DomainRenewal_DOMAIN_RENEWAL_UNPAID, false
}

// compare returns the domains that are to be renewed now, if it is time to look for them. It writes to
// the staff about those that are not renewed, and about registrars where there is too little money. If
// that fails, it is an error, and the domains are renewed all the same.
func (s *Service) compare(ctx context.Context) ([]uuid.UUID, error) {
	now := s.now()
	s.mu.Lock()
	due := now.Sub(s.compared) >= compareEvery
	s.mu.Unlock()
	if !due {
		return nil, nil
	}
	q := s.store.Queries()
	unpaid, err := renewsUnpaid(ctx, q)
	if err != nil {
		return nil, err
	}
	_, all, err := s.contracts(ctx, q)
	if err != nil {
		return nil, err
	}
	var ids []uuid.UUID
	for _, c := range all {
		_, due := decide(c, unpaid, now)
		if c.State == stateOut {
			if due { // it may have been paid just now
				ids = append(ids, c.ID)
			}
			continue
		}
		// One whose end is over is looked at, whatever its contract says.
		if (due || !c.EndsAt.After(now)) && c.NextAt == nil {
			ids = append(ids, c.ID)
		}
	}
	s.mu.Lock()
	s.compared = now
	s.mu.Unlock()
	return ids, errors.Join(q.ForgetCodes(ctx), s.sayEnds(ctx, all, unpaid), s.warn(ctx, all, unpaid), s.checkMoney(ctx, all, unpaid), s.tellNoticed(ctx))
}

// renewing renews a domain for a year if it is time for that. at is how it is at the registrar.
func (s *Service) renewing(ctx context.Context, d db.Domain, at registrar.Domain, c registrar.Registrar, r db.Registrar) (step, error) {
	q, now, ends := s.store.Queries(), s.now(), at.Ends
	if !ends.After(now) {
		return step{}, nil
	}
	if d.RenewFrom != nil && ends.After(d.RenewFrom.Add(aYearOn)) && !same(d.RenewedFrom, *d.RenewFrom) {
		// The answer was lost, and it was a yes.
		if err := s.renewed(ctx, d, *d.RenewFrom); err != nil {
			return step{}, err
		}
	}
	if same(d.RenewedFrom, ends) {
		out := step{next: askRarely}
		if d.RenewAskedAt != nil && now.Sub(*d.RenewAskedAt) > shownWithin {
			out.stuck, out.problem = true, names[r.Kind]+" said that it renewed it, and still shows the old end. Look there whether it did"
		}
		return out, nil
	}
	if _, due, err := s.contractOf(ctx, q, d.ID); err != nil || !due {
		return step{}, err
	}
	if err := q.AskedToRenew(ctx, db.AskedToRenewParams{ID: d.ID, RenewFrom: &ends, Now: now}); err != nil {
		return step{}, err
	}
	switch err := c.Renew(ctx, d.Name, ends); {
	case errors.Is(err, registrar.ErrLater):
		return step{next: askLater, problem: names[r.Kind] + " does not answer"}, nil
	case err != nil && !errors.Is(err, registrar.ErrRenewed):
		if err := q.AskedToRenew(ctx, db.AskedToRenewParams{ID: d.ID, Now: now}); err != nil {
			return step{}, err
		}
		switch {
		case errors.Is(err, registrar.ErrEarly):
			return step{next: 24 * time.Hour}, nil
		case errors.Is(err, registrar.ErrCannot):
			return step{next: askRarely, stuck: true, problem: "it has to be renewed, and " + names[r.Kind] + " does not do that for this ending. Do it there"}, nil
		}
		return said(r, err)
	}
	if err := s.renewed(ctx, d, ends); err != nil {
		return step{}, err
	}
	// Some show the new end a little later.
	at, err := c.Look(ctx, d.Name)
	if err != nil {
		return step{next: askSoon}, nil //nolint:nilerr // it is renewed, and is looked at again
	}
	out := step{}
	if at.Ends.Equal(ends) {
		out.next = askLater
	}
	return out, s.looked(ctx, d.ID, at)
}

func same(a *time.Time, b time.Time) bool { return a != nil && a.Equal(b) }

// renewed writes down that a domain goes on for a year from an end.
func (s *Service) renewed(ctx context.Context, d db.Domain, from time.Time) error {
	return s.tx(ctx, func(_ pgx.Tx, q *db.Queries) error {
		now, err := q.LockDomain(ctx, d.ID)
		if err != nil || same(now.RenewedFrom, from) {
			return err
		}
		if err := q.DomainRenewed(ctx, db.DomainRenewedParams{ID: d.ID, RenewedFrom: from}); err != nil {
			return err
		}
		_, err = audit.Append(ctx, q, s.now(), audit.Event{Action: audit.ActionDomainRenewed, TargetType: "domain", TargetID: d.ID.String(), Details: map[string]string{"domain": d.Name, "from": from.UTC().Format(time.DateOnly)}})
		return err
	})
}

// notice is what is to be said to the staff about a domain that is not as it was, and that Innkeeper
// did not change. What was noticed before stays until somebody has looked at it.
func notice(d db.Domain, at registrar.Domain) string {
	known := d.EndsAt != nil && !at.Ends.IsZero()
	switch {
	case at.RenewsItself:
		return noticedItself
	case known && at.Ends.After(d.EndsAt.Add(aYearOn)) && !same(d.RenewFrom, *d.EndsAt):
		return noticedRenewed
	case known && at.Ends.Before(d.EndsAt.Add(-trustFor)):
		return noticedShorter
	case d.Noticed == noticedItself:
		return "" // somebody turned it off
	}
	return d.Noticed
}

// LookAtAll compares all domains with the lists of the registrars, once a day. Those that are not
// there, or not as they were, are looked at one by one. Those that nobody has here are written down.
func (s *Service) LookAtAll(ctx context.Context) error {
	q := s.store.Queries()
	if held, err := heldAfterRestore(ctx, q); err != nil || held {
		return err
	}
	all, err := registrarsOf(ctx, q)
	if err != nil {
		return err
	}
	for _, r := range all {
		if r.ListedAt != nil && s.now().Sub(*r.ListedAt) < listAfter {
			continue
		}
		if e := s.lookAtAllOf(ctx, r); e != nil {
			err = errors.Join(err, fmt.Errorf("%s: %w", names[r.Kind], e))
		}
	}
	s.Wake()
	return err
}

func (s *Service) lookAtAllOf(ctx context.Context, r db.Registrar) error {
	c, err := s.registrarOf(r)
	if err != nil {
		return err
	}
	// First what is known here: what is registered while the list is read is not missing in it.
	q := s.store.Queries()
	known, err := q.DomainsAt(ctx, r.ID)
	if err != nil {
		return err
	}
	there := map[string]registrar.Domain{}
	for page, more := 0, true; more; page++ {
		if page == mostPages {
			return errors.New("the list of domains does not end")
		}
		var some []registrar.Domain
		if some, more, err = c.List(ctx, page); err != nil {
			return err
		}
		for _, d := range some {
			there[d.Name] = d
		}
	}
	now := s.now()
	for _, d := range known {
		at, ok := there[d.Name]
		ok = ok && at.State == registrar.StateActive && !at.Ends.IsZero()
		if !ok || d.Locked && !at.Locked && d.UnlockedAt == nil {
			if err := q.LookAtDomain(ctx, db.LookAtDomainParams{ID: d.ID, Now: now}); err != nil {
				return err
			}
		}
		if !ok {
			continue
		}
		p := db.DomainListedParams{ID: d.ID, EndsAt: at.Ends, Locked: at.Locked, Noticed: notice(d, at)}
		if same(d.EndsAt, at.Ends) && d.Locked == at.Locked && d.Noticed == p.Noticed {
			continue
		}
		if err := q.DomainListed(ctx, p); err != nil {
			return err
		}
	}
	if err := s.saveUnsold(ctx, r.ID, there); err != nil {
		return err
	}
	return q.RegistrarListed(ctx, db.RegistrarListedParams{ID: r.ID, Now: now})
}

// warn writes to the staff about the domains that end soon and are not renewed, once for each end.
func (s *Service) warn(ctx context.Context, all []db.ContractsOfDomainsRow, unpaid bool) error {
	now := s.now()
	var ids []uuid.UUID
	var lines []string
	for _, c := range all {
		is, due := decide(c, unpaid, now)
		if c.State != stateActive {
			continue
		}
		if left := c.EndsAt.Sub(now); due || left > warnFor || left <= 0 || same(c.WarnedOf, c.EndsAt) {
			continue
		}
		bill := "nobody has billed the next year"
		if c.BillID != uuid.Nil {
			bill = c.BillNumber + " is not paid"
		}
		why := "its contract ends"
		switch is {
		case domainv1.DomainRenewal_DOMAIN_RENEWAL_RENEWS, domainv1.DomainRenewal_DOMAIN_RENEWAL_TRUSTED:
			why = bill + ". Innkeeper renews it all the same, two days before it ends"
		case domainv1.DomainRenewal_DOMAIN_RENEWAL_UNPAID:
			if why = bill; c.Owes {
				why += ", and they owe you something else, too"
			}
			why += ". It runs out, unless they pay, or you have it renewed"
		}
		ids, lines = append(ids, c.ID), append(lines, "- "+c.Name+" of "+c.CustomerName+", until "+c.EndsAt.UTC().Format(longDay)+": "+why+".")
	}
	if len(ids) == 0 || s.cfg.Tell == nil {
		return nil
	}
	subject := "The domain of a customer ends soon"
	if len(ids) > 1 {
		subject = fmt.Sprintf("%d domains of customers end soon", len(ids))
	}
	return s.tx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		if err := q.WarnedOfDomains(ctx, ids); err != nil {
			return err
		}
		_, err := s.cfg.Tell(ctx, tx, q, subject, "These end within ten days, and are not renewed yet:\n\n"+strings.Join(lines, "\n")+"\n\nYou find them here: "+s.cfg.PublicURL+"/console/sales/domains\n")
		return err
	})
}

// need is what has to be renewed at a registrar soon.
type need struct {
	domains int
	// sum is nil if nothing is known of what that costs.
	sum *money.Amount
	// first is when the first of them ends.
	first time.Time
}

// needs adds up what has to be renewed within a month, by registrar.
func needs(all []db.ContractsOfDomainsRow, unpaid bool, now time.Time) (map[uuid.UUID]need, error) {
	out := map[uuid.UUID]need{}
	for _, c := range all {
		if is, _ := decide(c, unpaid, now); c.State != stateActive || is != domainv1.DomainRenewal_DOMAIN_RENEWAL_RENEWS && is != domainv1.DomainRenewal_DOMAIN_RENEWAL_TRUSTED || c.EndsAt.Sub(now) > aheadFor || !c.EndsAt.After(now) {
			continue
		}
		n := out[c.RegistrarID]
		n.domains++
		if n.first.IsZero() || c.EndsAt.Before(n.first) {
			n.first = c.EndsAt
		}
		if c.CostCurrency != nil && c.CostRenew.Valid {
			a, err := money.New(c.CostRenew.Int64, *c.CostCurrency)
			if err == nil && n.sum != nil {
				a, err = a.Add(*n.sum)
			}
			if err != nil {
				return nil, err
			}
			n.sum = &a
		}
		out[c.RegistrarID] = n
	}
	return out, nil
}

// renewsSoon is what has to be renewed within a month, by registrar.
func (s *Service) renewsSoon(ctx context.Context, q *db.Queries) (map[uuid.UUID]need, error) {
	unpaid, err := renewsUnpaid(ctx, q)
	if err != nil {
		return nil, err
	}
	_, all, err := s.contracts(ctx, q)
	if err != nil {
		return nil, err
	}
	return needs(all, unpaid, s.now())
}

// Low is a registrar at which there is less money than what has to be renewed within a month costs.
type Low struct {
	ID        uuid.UUID
	Registrar string
	// There is what is in the account, and Costs what the domains cost, the first of which ends at First.
	There, Costs money.Amount
	Domains      int
	First        time.Time
}

// LowMoney returns the registrars at which the money does not reach.
func (s *Service) LowMoney(ctx context.Context) ([]Low, error) {
	q := s.store.Queries()
	registrars, err := registrarsOf(ctx, q)
	if err != nil || len(registrars) == 0 {
		return nil, err
	}
	need, err := s.renewsSoon(ctx, q)
	if err != nil {
		return nil, err
	}
	var out []Low
	for _, r := range registrars {
		n := need[r.ID]
		if n.sum == nil || n.sum.Currency() != r.Currency || n.sum.Units() <= r.Balance {
			continue
		}
		there, err := money.New(r.Balance, r.Currency)
		if err != nil {
			return nil, err
		}
		out = append(out, Low{ID: r.ID, Registrar: names[r.Kind], There: there, Costs: *n.sum, Domains: n.domains, First: n.first})
	}
	return out, nil
}

// checkMoney writes to the staff if the money at a registrar does not reach for what has to be renewed
// within a month.
func (s *Service) checkMoney(ctx context.Context, all []db.ContractsOfDomainsRow, unpaid bool) error {
	now := s.now()
	need, err := needs(all, unpaid, now)
	if err != nil {
		return err
	}
	registrars, err := registrarsOf(ctx, s.store.Queries())
	if err != nil {
		return err
	}
	for _, r := range registrars {
		n := need[r.ID]
		low := n.sum != nil && n.sum.Currency() == r.Currency && n.sum.Units() > r.Balance
		if low == (r.LowToldAt != nil) || s.cfg.Tell == nil {
			continue
		}
		if err := s.tx(ctx, func(tx pgx.Tx, q *db.Queries) error {
			if !low {
				return q.ToldOfLowBalance(ctx, db.ToldOfLowBalanceParams{ID: r.ID})
			}
			if err := q.ToldOfLowBalance(ctx, db.ToldOfLowBalanceParams{ID: r.ID, ToldAt: &now}); err != nil {
				return err
			}
			there, err := money.New(r.Balance, r.Currency)
			if err != nil {
				return err
			}
			_, err = s.cfg.Tell(ctx, tx, q, "Put money into your account at "+names[r.Kind], fmt.Sprintf(
				"Within 30 days, domains have to be renewed at %s for %s. There are %s in your account. What cannot be renewed stops working, and new domains wait.\n\nYou see it here: %s/console/sales/domains\n", names[r.Kind], n.sum, there, s.cfg.PublicURL))
			return err
		}); err != nil {
			return err
		}
	}
	return nil
}

// tellNoticed writes to the staff what Innkeeper noticed at the registrars, once.
func (s *Service) tellNoticed(ctx context.Context) error {
	if s.cfg.Tell == nil {
		return nil
	}
	return s.tx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		all, err := q.DomainsNoticed(ctx)
		if err != nil || len(all) == 0 {
			return err
		}
		lines := make([]string, len(all))
		for i, d := range all {
			until := ""
			if d.EndsAt != nil {
				until = " It is registered until " + d.EndsAt.UTC().Format(longDay) + "."
			}
			lines[i] = "- " + d.Name + " of " + d.CustomerName + ": " + map[string]string{
				noticedRenewed: "somebody renewed it at " + names[d.Kind] + ".", noticedShorter: "it ends earlier than before.",
				noticedItself: names[d.Kind] + " renews it by itself, whoever pays. Turn that off there.",
			}[d.Noticed] + until
		}
		if err := q.ToldOfNoticed(ctx, s.now()); err != nil {
			return err
		}
		_, err = s.cfg.Tell(ctx, tx, q, "Something changed at your registrar", "Innkeeper noticed this, and did not do it:\n\n"+strings.Join(lines, "\n")+"\n\nYou find it here: "+s.cfg.PublicURL+"/console/sales/domains\n")
		return err
	})
}

// RenewSoldDomain implements the SoldDomainService.
func (s *Service) RenewSoldDomain(ctx context.Context, req *domainv1.RenewSoldDomainRequest) (*domainv1.RenewSoldDomainResponse, error) {
	by, d, err := s.toChange(ctx, req.GetId())
	if err != nil {
		return nil, s.fail(ctx, "find a domain", err)
	}
	now := s.now()
	err = s.tx(ctx, func(_ pgx.Tx, q *db.Queries) error {
		if d, err = q.LockDomain(ctx, d.ID); err != nil {
			return err
		}
		contracts, _, err := s.contracts(ctx, q, d.ID)
		if err != nil {
			return err
		}
		c, ok := contracts[d.ID]
		switch {
		case !ok:
			return errNotThere
		case !c.GoesOn:
			return errContractEnds
		case c.EndsAt.Sub(now) > byHandFor:
			return errLastsLong
		}
		if _, err := q.RenewDomainAnyway(ctx, db.RenewDomainAnywayParams{ID: d.ID, Now: now}); err != nil {
			return err
		}
		return by.Record(ctx, q, audit.ActionDomainRenewAsked, "domain", d.ID, now, map[string]string{"domain": d.Name, "from": c.EndsAt.UTC().Format(time.DateOnly)})
	})
	if err != nil {
		return nil, s.fail(ctx, "have a domain renewed", err)
	}
	s.Wake()
	return &domainv1.RenewSoldDomainResponse{}, nil
}

// SeenSoldDomain implements the SoldDomainService.
func (s *Service) SeenSoldDomain(ctx context.Context, req *domainv1.SeenSoldDomainRequest) (*domainv1.SeenSoldDomainResponse, error) {
	by, d, err := s.toChange(ctx, req.GetId())
	if err != nil {
		return nil, s.fail(ctx, "find a domain", err)
	}
	err = s.tx(ctx, func(_ pgx.Tx, q *db.Queries) error {
		if n, err := q.SeenDomain(ctx, d.ID); err != nil {
			return err
		} else if n == 0 {
			return errNoNotice
		}
		return by.Record(ctx, q, audit.ActionDomainSeen, "domain", d.ID, s.now(), map[string]string{"domain": d.Name, "notice": d.Noticed})
	})
	if err != nil {
		return nil, s.fail(ctx, "take a notice away", err)
	}
	return &domainv1.SeenSoldDomainResponse{}, nil
}

// SaveDomainRenewal implements the SoldDomainService.
func (s *Service) SaveDomainRenewal(ctx context.Context, req *domainv1.SaveDomainRenewalRequest) (*domainv1.SaveDomainRenewalResponse, error) {
	by, err := form.CallerOf(ctx)
	if err != nil {
		return nil, err
	}
	err = s.tx(ctx, func(_ pgx.Tx, q *db.Queries) error {
		if err := form.KeepOpen(ctx, q); err != nil {
			return err
		}
		seller, err := sellers.FirstID(ctx, q)
		if err != nil {
			return err
		}
		if err := q.SaveRenewUnpaidDomains(ctx, db.SaveRenewUnpaidDomainsParams{SellerID: seller, Unpaid: req.GetRenewUnpaid()}); err != nil {
			return err
		}
		return by.Record(ctx, q, audit.ActionDomainRenewals, "seller", seller, s.now(), map[string]string{"renew_unpaid": fmt.Sprint(req.GetRenewUnpaid())})
	})
	if err != nil {
		return nil, s.fail(ctx, "save what happens to domains that nobody paid", err)
	}
	return &domainv1.SaveDomainRenewalResponse{}, nil
}
