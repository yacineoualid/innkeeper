// SPDX-License-Identifier: AGPL-3.0-only

package domains

import (
	"context"
	"errors"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/jackc/pgx/v5"

	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/registrar"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// Domains that go back to their registry before their year is over (ADR-0053, decision 31): a consumer
// withdrew from the contract, or a bank said that the card was stolen. Billing ends the contract, and
// says when the domain goes.

// goesBackStolen is why a domain goes back that was paid with a stolen card. Nobody takes it along.
const goesBackStolen = "stolen"

var errGoesBack = connect.NewError(connect.CodeFailedPrecondition, "nothing can be changed for this domain any more. Ask your host")

// goesBack says whether a domain is to go back. Whoever has the code takes it along.
func goesBack(d db.Domain) bool {
	return d.GoesBackAt != nil && (d.CodeReadAt == nil || d.GoesBackWhy == goesBackStolen)
}

// goesBackIn says how long it still stays then, or that it goes now.
func (s *Service) goesBackIn(d db.Domain) (wait step, now bool) {
	if !goesBack(d) {
		return step{}, false
	}
	in := d.GoesBackAt.Sub(s.now())
	return step{next: max(in, 0)}, in <= 0
}

// givesBack has the registry take a domain back. Some do so only in the first days, or never: then it
// stays until its year is over.
func (s *Service) givesBack(ctx context.Context, d db.Domain, at registrar.Domain, c registrar.Registrar, r db.Registrar) (step, error) {
	if at.Locked {
		// Some registries do not end what is locked.
		if err := c.SetLock(ctx, d.Name, false); errors.Is(err, registrar.ErrLater) {
			return said(r, err)
		}
	}
	err := c.GiveBack(ctx, d.Name)
	switch {
	case err == nil, errors.Is(err, registrar.ErrGone):
		return s.wentBack(ctx, d, true)
	case errors.Is(err, registrar.ErrCannot), errors.Is(err, registrar.ErrRefused):
		s.log.InfoContext(ctx, "a registry does not take a domain back", "domain", d.ID, "why", err)
		return s.wentBack(ctx, d, false)
	}
	return said(r, err)
}

// wentBack writes down that a domain is with its registry again, or that it stays until its end. Its
// owners hear of it, unless they are not whom they said.
func (s *Service) wentBack(ctx context.Context, was db.Domain, gone bool) (step, error) {
	err := s.tx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		d, err := q.LockDomain(ctx, was.ID)
		if err != nil || d.State != stateActive || d.GoesBackAt == nil {
			return err
		}
		now := s.now()
		action, say := audit.ActionDomainWentBack, func(w words) (string, []string) { return w.wentBack(d.Name) }
		if gone {
			err = q.DomainWentBack(ctx, db.DomainWentBackParams{ID: d.ID, Now: now})
		} else {
			err = q.DomainStaysToTheEnd(ctx, d.ID)
			language, wrong := s.cfg.LanguageOf(ctx, q, d.CustomerID)
			if wrong != nil {
				return wrong
			}
			action, say = audit.ActionDomainNotTaken, func(w words) (string, []string) { return w.staysToTheEnd(language, d.Name, d.EndsAt) }
		}
		if err != nil {
			return err
		}
		if _, err := audit.Append(ctx, q, now, audit.Event{Action: action, TargetType: "domain", TargetID: d.ID.String(), Details: map[string]string{"domain": d.Name}}); err != nil {
			return err
		}
		if d.GoesBackWhy == goesBackStolen {
			return nil
		}
		return s.tellOwners(ctx, tx, q, d, say)
	})
	return step{done: true}, err
}

// unwanted is about a domain whose contract was over before it was registered. If the registrar was not
// asked yet, it never is. Otherwise its answer decides whether there is something to give back.
func (s *Service) unwanted(ctx context.Context, d db.Domain) (step, error) {
	if d.AskedAt == nil {
		return s.over(ctx, d)
	}
	c, r, wait, err := s.account(ctx, d)
	if wait.problem != "" || err != nil {
		return wait, err
	}
	at, err := c.Look(ctx, d.Name)
	switch {
	case err == nil && at.State == registrar.StateActive:
		return s.registered(ctx, d)
	case err == nil && at.State == registrar.StateMoving:
		return s.goesOn(d, at), nil
	case err != nil && !errors.Is(err, registrar.ErrGone):
		return said(r, err)
	case s.now().Sub(*d.AskedAt) < unsureFor:
		return step{next: askSoon}, nil // it may come yet, if the answer was lost
	}
	return s.over(ctx, d)
}

// aDayLater is until when a domain stays whose owners locked it again instead of taking it along.
func (s *Service) aDayLater() time.Time { return s.now().Add(24 * time.Hour) }
