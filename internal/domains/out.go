// SPDX-License-Identifier: AGPL-3.0-only

package domains

import (
	"context"
	"errors"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/encoding/protojson"

	domainv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/domain/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/registrar"
	"github.com/yacineoualid/innkeeper/internal/sales/form"
	"github.com/yacineoualid/innkeeper/internal/sales/period"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// Domains that run out (ADR-0053, decision 25). Their owners hear of it a month and a week before, and
// once it has happened. What is paid all the same is had back by itself. For all others, the contract
// ends without a debt once that costs more than a year.

const (
	stateOut = "out"

	// monthBefore and weekBefore are when the owners of a domain hear that it is not renewed.
	monthBefore, weekBefore = 31 * 24 * time.Hour, 7 * 24 * time.Hour
	// outLeeway is how long after its end a domain counts as one that ran out although its registrar
	// lists it as before: some see to that at night.
	outLeeway = 24 * time.Hour
	// outEvery is how often a domain that ran out is looked at.
	outEvery = 6 * time.Hour
	// goneAfter is when a domain is given up that a registrar does not show any more and of which it
	// does not say until when it can be had back. No registry keeps one for longer.
	goneAfter = 90 * 24 * time.Hour
)

var errRanOut = connect.NewError(connect.CodeFailedPrecondition, "this domain has run out. Have it back first")

// window is how a domain that ran out can be had back now.
type window struct {
	// early says that it costs no more than a year, and earlyUntil until when. until is when it is
	// over with it. Nil for what nobody says.
	early             bool
	earlyUntil, until *time.Time
}

// windowOf works out how a domain can be had back that ran out on a day. shown says that the registrar
// still has it: one that does not say for how many days that costs a year alone shows it for as long.
func (s *Service) windowOf(ctx context.Context, q *db.Queries, d db.Domain, ran, by time.Time, shown bool) (window, error) {
	_, ending := registrar.Cut(d.Name)
	e, err := q.EndingOfDomain(ctx, db.EndingOfDomainParams{Name: ending, RegistrarID: d.RegistrarID})
	if err != nil && !store.IsNotFound(err) {
		return window{}, err
	}
	var w window
	add := func(days int32) *time.Time { t := ran.AddDate(0, 0, int(days)); return &t }
	switch {
	case e.EarlyDays > 0:
		w.earlyUntil = add(e.EarlyDays)
		w.early = s.now().Before(*w.earlyUntil)
	case e.RestoreDays == 0:
		w.early = shown
	}
	switch {
	case !by.IsZero():
		w.until = &by
	case e.RestoreDays > 0:
		w.until = add(e.EarlyDays + e.RestoreDays)
	}
	return w, nil
}

// runsOut writes down that a domain ran out on a day, and has its owners hear how they have it back.
func (s *Service) runsOut(ctx context.Context, was db.Domain, ran, by time.Time, shown bool) (step, error) {
	err := s.tx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		if _, err := q.LockCustomer(ctx, was.CustomerID); err != nil && !store.IsNotFound(err) {
			return err
		}
		d, err := q.LockDomain(ctx, was.ID)
		if err != nil || d.State != stateActive {
			return err
		}
		back, err := s.windowOf(ctx, q, d, ran, by, shown)
		if err != nil {
			return err
		}
		// If it was to be renewed, and nobody could do that in time, it is had back for the same.
		c, due, err := s.contractOf(ctx, q, d.ID)
		if err != nil {
			return err
		}
		now := s.now()
		if err := q.DomainRanOut(ctx, db.DomainRanOutParams{ID: d.ID, RanOutAt: ran, Trusted: due && back.early && !c.Paid, BackEarly: back.early, BackEarlyUntil: back.earlyUntil, BackUntil: back.until, Now: now}); err != nil {
			return err
		}
		if _, err := audit.Append(ctx, q, now, audit.Event{Action: audit.ActionDomainRanOut, TargetType: "domain", TargetID: d.ID.String(), Details: map[string]string{"domain": d.Name, "on": ran.UTC().Format(time.DateOnly)}}); err != nil {
			return err
		}
		language, err := s.cfg.LanguageOf(ctx, q, d.CustomerID)
		if err != nil {
			return err
		}
		subject, all := wordsIn(language).out(language, c, back, due, s.cfg.PublicURL)
		_, err = s.cfg.ToCustomer(ctx, tx, q, d.CustomerID, subject, paragraphs(all...))
		return err
	})
	s.Wake()
	return step{done: true}, err
}

// contractOf is how it is with the contract of a domain, and whether it is to be renewed.
func (s *Service) contractOf(ctx context.Context, q *db.Queries, id uuid.UUID) (c db.ContractsOfDomainsRow, due bool, err error) {
	contracts, _, err := s.contracts(ctx, q, id)
	if err != nil {
		return c, false, err
	}
	unpaid, err := q.RenewUnpaidDomains(ctx)
	if err != nil {
		return c, false, err
	}
	c, ok := contracts[id]
	if ok {
		_, due = decide(c, unpaid, s.now())
	}
	return c, due, nil
}

// isOut looks after a domain that ran out: it is had back if somebody pays for it, and given up once
// that is not possible any more.
func (s *Service) isOut(ctx context.Context, d db.Domain) (step, error) {
	c, r, wait, err := s.account(ctx, d)
	if wait.problem != "" || err != nil {
		return wait, err
	}
	now := s.now()
	at, err := c.Look(ctx, d.Name)
	shown := err == nil
	switch {
	case err != nil && !errors.Is(err, registrar.ErrGone):
		return said(r, err)
	case shown && at.State == registrar.StateActive && at.Ends.After(now):
		return s.hadBack(ctx, d, at)
	}
	q := s.store.Queries()
	back, err := s.windowOf(ctx, q, d, *d.RanOutAt, at.RestoreBy, shown)
	if err != nil {
		return step{}, err
	}
	if err := q.DomainStaysOut(ctx, db.DomainStaysOutParams{ID: d.ID, BackEarly: back.early, BackEarlyUntil: back.earlyUntil, BackUntil: back.until, Now: now}); err != nil {
		return step{}, err
	}
	if back.until != nil && now.After(*back.until) || back.until == nil && !shown && now.Sub(*d.RanOutAt) > goneAfter {
		return s.gone(ctx, d)
	}
	contract, due, err := s.contractOf(ctx, q, d.ID)
	switch {
	case err != nil:
		return step{}, err
	case due:
		return s.haveBack(ctx, d, back, contract, c, r)
	case contract.GoesOn && !back.early && !d.BackLate:
		// Nobody owes anything for a year for which it was not registered. Whoever ordered it back for
		// what it costs now has time to pay.
		if err := s.tx(ctx, func(tx pgx.Tx, q *db.Queries) error {
			if _, err := s.endUnrenewed(ctx, tx, q, d); err != nil || !d.BackEarly {
				return err // if it never cost only a year, they have read that already
			}
			return s.tellNotBack(ctx, tx, q, contract, back, false)
		}); err != nil {
			return step{}, err
		}
	}
	return step{next: outEvery}, nil
}

// endUnrenewed ends the contract of a domain that ran out. The bill for the year that was not to be had
// comes back. If they ordered it back, all of that contract does, with the money: once the transaction
// is done, SendBack sends that with the ID.
func (s *Service) endUnrenewed(ctx context.Context, tx pgx.Tx, q *db.Queries, d db.Domain) (*uuid.UUID, error) {
	sub, err := q.GetSubscription(ctx, d.SubscriptionID)
	if err != nil {
		return nil, err
	}
	if sub.EndedAt == nil && sub.StartedAt.After(*d.RanOutAt) {
		unmade, err := s.cfg.TakeBack(ctx, tx, q, d.CustomerID, d.SubscriptionID, func(language string) string { return wordsIn(language).notRenewed(d.Name) })
		if err != nil || unmade == nil {
			return nil, err
		}
		return &unmade.ID, nil
	}
	return nil, s.cfg.EndContract(ctx, tx, q, d.CustomerID, d.SubscriptionID, d.RanOutAt.Add(-aYearOn), func(language string) string { return wordsIn(language).notRenewed(d.Name) })
}

// tellNotBack writes to the owners of a domain that its contract has ended, and how they can still have it
// back.
func (s *Service) tellNotBack(ctx context.Context, tx pgx.Tx, q *db.Queries, c db.ContractsOfDomainsRow, back window, sent bool) error {
	language, err := s.cfg.LanguageOf(ctx, q, c.CustomerID)
	if err != nil {
		return err
	}
	subject, all := wordsIn(language).notHadBack(language, c, back, sent, s.cfg.PublicURL)
	_, err = s.cfg.ToCustomer(ctx, tx, q, c.CustomerID, subject, paragraphs(all...))
	return err
}

// giveUpOut ends the contract of a domain that ran out, as one of the staff does not want to have it
// back for what that costs. Its owners can still order that.
func (s *Service) giveUpOut(ctx context.Context, was db.Domain, by form.Caller) error {
	var back *uuid.UUID
	err := s.tx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		if _, err := q.LockCustomer(ctx, was.CustomerID); err != nil && !store.IsNotFound(err) {
			return err
		}
		d, err := q.LockDomain(ctx, was.ID)
		if err != nil {
			return err
		}
		c, _, err := s.contractOf(ctx, q, d.ID)
		if err != nil {
			return err
		}
		if d.State != stateOut || !c.GoesOn {
			return errNotWaiting
		}
		if back, err = s.endUnrenewed(ctx, tx, q, d); err != nil {
			return err
		}
		if err := q.DomainGoesOn(ctx, db.DomainGoesOnParams{ID: d.ID, Now: s.now()}); err != nil {
			return err
		}
		if err := s.tellNotBack(ctx, tx, q, c, window{early: d.BackEarly, earlyUntil: d.BackEarlyUntil, until: d.BackUntil}, back != nil); err != nil {
			return err
		}
		return by.Record(ctx, q, audit.ActionDomainGivenUp, "domain", d.ID, s.now(), map[string]string{"domain": d.Name})
	})
	return errors.Join(err, s.sendBack(ctx, back))
}

func (s *Service) sendBack(ctx context.Context, id *uuid.UUID) error {
	if id == nil {
		return nil
	}
	return s.cfg.SendBack(ctx, *id)
}

// haveBack gets a domain back that is paid. Once that costs more than a year, the staff decide.
func (s *Service) haveBack(ctx context.Context, d db.Domain, back window, contract db.ContractsOfDomainsRow, c registrar.Registrar, r db.Registrar) (step, error) {
	q, now, name, ran := s.store.Queries(), s.now(), names[r.Kind], *d.RanOutAt
	if same(d.RenewedFrom, ran) {
		out := step{next: askLater}
		if d.RenewAskedAt != nil && now.Sub(*d.RenewAskedAt) > shownWithin {
			out = step{next: askRarely, stuck: true, problem: name + " said that it got it back, and still shows the old end. Look there whether it did"}
		}
		return out, nil
	}
	if wanted := contract.RenewAnyway != nil && contract.RenewAnyway.Equal(contract.EndsAt); !back.early && !wanted && !d.BackLate {
		return step{next: outEvery, stuck: true, problem: "it ran out on " + ran.UTC().Format(longDay) + " although it is paid, and getting it back costs you more than a year by now. Have it back all the same, or end its contract"}, nil
	}
	if err := q.AskedToRenew(ctx, db.AskedToRenewParams{ID: d.ID, RenewFrom: &ran, Now: now}); err != nil {
		return step{}, err
	}
	switch err := c.Restore(ctx, d.Name, back.early); {
	case errors.Is(err, registrar.ErrLater):
		return step{next: askLater, problem: name + " does not answer"}, nil
	case errors.Is(err, registrar.ErrGone), errors.Is(err, registrar.ErrCannot):
		return step{next: outEvery, stuck: true, problem: name + " does not get it back: " + because(err)}, nil
	case err != nil:
		return said(r, err)
	}
	if err := q.DomainRenewed(ctx, db.DomainRenewedParams{ID: d.ID, RenewedFrom: ran}); err != nil {
		return step{}, err
	}
	at, err := c.Look(ctx, d.Name)
	if err != nil || at.State != registrar.StateActive || !at.Ends.After(now) {
		return step{next: askSoon}, nil //nolint:nilerr // it is back, and is looked at again
	}
	return s.hadBack(ctx, d, at)
}

// hadBack writes down that a domain is there again, whoever got it back. It leads where it led: the
// registrar gave it other name servers when it ran out.
func (s *Service) hadBack(ctx context.Context, was db.Domain, at registrar.Domain) (step, error) {
	err := s.tx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		d, err := q.LockDomain(ctx, was.ID)
		if err != nil || d.State != stateOut {
			return err
		}
		now := s.now()
		nowhere, err := q.ItsProjectIsGone(ctx, d.ID)
		if err != nil {
			return err
		}
		if err := q.DomainIsBack(ctx, db.DomainIsBackParams{ID: d.ID, EndsAt: at.Ends, Nowhere: nowhere, Now: now}); err != nil {
			return err
		}
		if err := q.FeeIsPaid(ctx, d.SubscriptionID); err != nil {
			return err
		}
		if _, err := audit.Append(ctx, q, now, audit.Event{Action: audit.ActionDomainBack, TargetType: "domain", TargetID: d.ID.String(), Details: map[string]string{"domain": d.Name, "until": at.Ends.UTC().Format(time.DateOnly)}}); err != nil {
			return err
		}
		language, err := s.cfg.LanguageOf(ctx, q, d.CustomerID)
		if err != nil {
			return err
		}
		return s.tellOwners(ctx, tx, q, d, func(w words) (string, []string) { return w.isBack(language, d.Name, at.Ends, nowhere) })
	})
	s.Wake()
	return step{done: true}, err
}

// gone is about a domain that nobody had back in time. The registry has it again.
func (s *Service) gone(ctx context.Context, was db.Domain) (step, error) {
	var back *uuid.UUID
	err := s.tx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		if _, err := q.LockCustomer(ctx, was.CustomerID); err != nil && !store.IsNotFound(err) {
			return err
		}
		d, err := q.LockDomain(ctx, was.ID)
		if err != nil || d.State != stateOut {
			return err
		}
		now := s.now()
		if err := q.DomainGone(ctx, db.DomainGoneParams{ID: d.ID, Now: now}); err != nil {
			return err
		}
		if back, err = s.endUnrenewed(ctx, tx, q, d); err != nil {
			return err
		}
		if _, err := audit.Append(ctx, q, now, audit.Event{Action: audit.ActionDomainGone, TargetType: "domain", TargetID: d.ID.String(), Details: map[string]string{"domain": d.Name}}); err != nil {
			return err
		}
		language, err := s.cfg.LanguageOf(ctx, q, d.CustomerID)
		if err != nil {
			return err
		}
		subject, all := wordsIn(language).over(language, d.Name, *d.RanOutAt, back != nil)
		_, err = s.cfg.ToCustomer(ctx, tx, q, d.CustomerID, subject, paragraphs(all...))
		return err
	})
	return step{done: true}, errors.Join(err, s.sendBack(ctx, back))
}

// sayEnds writes to the owners of domains that are not renewed: a month before, if their contract ends,
// and a week before also if they have not paid. One that fails does not keep the others from it.
func (s *Service) sayEnds(ctx context.Context, all []db.ContractsOfDomainsRow, unpaid bool) error {
	now := s.now()
	var failed []error
	for _, c := range all {
		left := c.EndsAt.Sub(now)
		if c.State != stateActive || left <= 0 || left > monthBefore {
			continue
		}
		is, _ := decide(c, unpaid, now)
		week := left <= weekBefore
		switch {
		case is == domainv1.DomainRenewal_DOMAIN_RENEWAL_ENDS:
		case is == domainv1.DomainRenewal_DOMAIN_RENEWAL_UNPAID && week && c.BillID != uuid.Nil:
			// A month before, they got the bill.
		default:
			continue
		}
		if week && same(c.SaidWeekOf, c.EndsAt) || !week && same(c.SaidMonthOf, c.EndsAt) {
			continue
		}
		failed = append(failed, s.tx(ctx, func(tx pgx.Tx, q *db.Queries) error {
			language, err := s.cfg.LanguageOf(ctx, q, c.CustomerID)
			if err != nil {
				return err
			}
			subject, text := wordsIn(language).ends(language, c, s.cfg.PublicURL)
			if _, err := s.cfg.ToCustomer(ctx, tx, q, c.CustomerID, subject, paragraphs(text...)); err != nil {
				return err
			}
			return q.SaidEnd(ctx, db.SaidEndParams{ID: c.ID, Week: week})
		}))
	}
	return errors.Join(failed...)
}

// Back is what somebody orders who wants a domain back that ran out: at the price of a year, and once
// the registry wants more for it, with the host's price for that. until is the first day of the year
// after. An error for them is a *OrderError.
func (s *Service) Back(ctx context.Context, q *db.Queries, customer uuid.UUID, id, currency string) (w Wanted, price db.GetPriceOfProductRow, until time.Time, err error) {
	which, err := uuid.Parse(id)
	if err != nil {
		return w, price, until, errNoDomain
	}
	d, err := q.GetDomain(ctx, which)
	if store.IsNotFound(err) || err == nil && d.CustomerID != customer {
		return w, price, until, errNoDomain
	}
	if err != nil {
		return w, price, until, err
	}
	w = Wanted{Name: d.Name, Project: d.ProjectID, Site: d.SiteID, NameServers: d.NameServers, Back: &d.ID, BackLate: !d.BackEarly, Holder: &domainv1.Holder{}}
	c, _, err := s.contractOf(ctx, q, d.ID)
	if err != nil {
		return w, price, until, err
	}
	if d.State != stateOut || c.GoesOn {
		return w, price, until, fault(NotOut)
	}
	if w.Nowhere, err = q.ItsProjectIsGone(ctx, d.ID); err != nil {
		return w, price, until, err
	}
	if err := (protojson.UnmarshalOptions{DiscardUnknown: true}).Unmarshal(d.Holder, w.Holder); err != nil {
		return w, price, until, err
	}
	_, ending := registrar.Cut(d.Name)
	e, err := q.EndingToHaveBack(ctx, ending)
	if store.IsNotFound(err) {
		return w, price, until, fault(NoWayBack)
	}
	if err != nil {
		return w, price, until, err
	}
	r, err := q.RegistrarOfDomain(ctx, d.RegistrarID)
	if err != nil {
		return w, price, until, err
	}
	w.Sold = Sold{Ending: e.DomainEnding, Product: e.Product, Registrar: r}
	price.Product = e.Product
	price.ProductPrice, err = s.priceBack(ctx, q, e.Product.ID, currency, w.BackLate)
	return w, price, yearAfter(*d.EndsAt), err
}

// yearAfter is the first day after the year for which a domain is renewed from an end.
func yearAfter(ends time.Time) time.Time {
	day := ends.UTC()
	return time.Date(day.Year()+1, day.Month(), day.Day(), 0, 0, 0, 0, time.UTC)
}

// BackUntil is the first day after the first period of an order that gets a domain back: the year at the
// registry began when it ran out. Nil for any other order.
func (s *Service) BackUntil(ctx context.Context, q *db.Queries, order uuid.UUID) (*time.Time, error) {
	o, err := q.GetOrderDomain(ctx, order)
	if err != nil || o.BackID == nil {
		return nil, err
	}
	d, err := q.GetDomain(ctx, *o.BackID)
	if err != nil {
		return nil, err
	}
	until := yearAfter(*d.EndsAt)
	return &until, nil
}

// priceBack is the price of a year, with what the host takes for getting a domain back if that costs
// more.
func (s *Service) priceBack(ctx context.Context, q *db.Queries, product uuid.UUID, currency string, late bool) (db.ProductPrice, error) {
	all, err := q.ListOfferedPrices(ctx, []uuid.UUID{product})
	if err != nil {
		return db.ProductPrice{}, err
	}
	var year, once *db.ProductPrice
	for i, p := range all {
		switch {
		case p.Currency != currency:
		case period.Period(p.Period) == period.Year:
			year = &all[i]
		case period.Period(p.Period) == period.Once:
			once = &all[i]
		}
	}
	switch {
	case year == nil, late && (once == nil || once.TaxIncluded != year.TaxIncluded):
		return db.ProductPrice{}, fault(NoWayBack)
	case !late:
		return *year, nil
	}
	p := db.PriceWithFeeParams{ProductID: product, Currency: currency, Period: year.Period, Amount: year.Amount, Setup: once.Amount, TaxIncluded: year.TaxIncluded}
	had, err := q.PriceWithFee(ctx, p)
	if !store.IsNotFound(err) {
		return had, err
	}
	return q.InsertPriceWithFee(ctx, db.InsertPriceWithFeeParams{ProductID: p.ProductID, Currency: p.Currency, Period: p.Period, Amount: p.Amount, Setup: p.Setup, TaxIncluded: p.TaxIncluded, Now: s.now()})
}

// startBack gives a domain that ran out another contract. It is had back once that is paid.
func (s *Service) startBack(ctx context.Context, q *db.Queries, o db.OrderDomain, customer, subscription uuid.UUID, now time.Time) error {
	d, err := q.LockDomain(ctx, *o.BackID)
	if err != nil {
		return err
	}
	c, _, err := s.contractOf(ctx, q, d.ID)
	switch {
	case err != nil:
		return err
	case d.CustomerID != customer || d.State != stateOut || c.GoesOn:
		return fault(NotOut)
	case !d.BackEarly && !o.BackLate:
		return fault(TooLate)
	}
	return q.DomainWantedBack(ctx, db.DomainWantedBackParams{ID: d.ID, SubscriptionID: subscription, OrderID: &o.OrderID, BackLate: o.BackLate, Now: now})
}
