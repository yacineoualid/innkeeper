// SPDX-License-Identifier: AGPL-3.0-only

package oldbilling

import (
	"context"
	"errors"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/domains"
	"github.com/yacineoualid/innkeeper/internal/sales/form"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// The domains of clients (ADR-0071, decisions 22 and 23): the registrar is asked before the step, as it takes its time. If it does not answer,
// the client comes without the domain, and it is tried again.

const (
	// againAfter is how long to wait before a registrar is asked for a domain once more.
	againAfter = 50 * time.Minute
	// mostTried is how many domains are tried in one round.
	mostTried = 500
	// soonDays is how many days ahead the page shows domains that end.
	soonDays = 30
	mostSoon = 50
)

// askRegistrars asks for the domains of a client. A domain that is in no account is in neither answer.
func (s *Service) askRegistrars(ctx context.Context, seller uuid.UUID, client int64) (map[string]domains.There, map[int64]string, error) {
	kept, answers, _, err := s.kept(ctx, s.store.Queries(), seller)
	if err != nil {
		return nil, nil, err
	}
	there, silent := map[string]domains.There{}, map[int64]string{}
	for _, d := range kept.Book.Of(client).Domains {
		if d.Status != "Active" || answers.Things["domain:"+number(d.ID)].Behind {
			continue
		}
		switch x, err := s.cfg.Domains.AskFor(ctx, seller, d.Name); {
		case err == nil:
			there[d.Name] = x
		case errors.Is(err, domains.ErrNotThere):
		case ctx.Err() != nil:
			return nil, nil, ctx.Err()
		default:
			silent[d.ID] = whySilent(err)
		}
	}
	return there, silent, nil
}

func whySilent(err error) string {
	var said *connect.Error
	if errors.As(err, &said) {
		return sentence(said.Message())
	}
	return "Something went wrong with the registrar."
}

// heard puts what the registrars have said in the place of what their lists had. What one did not say stays behind for now.
func (m *mover) heard(is *Here, a *Answers) {
	for _, d := range m.book.Domains {
		x, ok := m.registered[d.Name]
		_, silent := m.silent[d.ID]
		switch _, listed := is.Accounts[d.Name]; {
		case ok:
			is.Accounts[d.Name] = x.Ends.UTC().Truncate(24 * time.Hour)
		case silent && listed:
			if a.Things == nil {
				a.Things = map[string]ThingAnswer{}
			}
			a.Things["domain:"+number(d.ID)] = ThingAnswer{Behind: true}
		default:
			delete(is.Accounts, d.Name)
			delete(m.silent, d.ID)
		}
	}
}

// DomainRound tries again with the domains that did not come with their clients.
func (s *Service) DomainRound(ctx context.Context) error {
	q := s.store.Queries()
	rows, err := q.OldDomainsWaiting(ctx, db.OldDomainsWaitingParams{SellerID: nil, Before: s.now().Add(-againAfter), Most: mostTried})
	if err != nil {
		return err
	}
	for _, r := range rows {
		err := s.carryDomain(ctx, r)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err == nil || errors.Is(err, errNotWaiting) {
			continue
		}
		var said *connect.Error
		if !errors.As(err, &said) {
			s.log.ErrorContext(ctx, "have a domain of another billing program come", "domain", r.Name, "error", err)
		}
		if err := q.OldDomainStays(ctx, db.OldDomainStaysParams{SellerID: r.SellerID, Number: r.Number, Waits: shorter(whySilent(err), mostProblem), Now: s.now()}); err != nil {
			return err
		}
	}
	return nil
}

// carryDomain has one domain come to a customer who is here already.
func (s *Service) carryDomain(ctx context.Context, w db.OldDomainsWaitingRow) error {
	there, err := s.cfg.Domains.AskFor(ctx, w.SellerID, w.Name)
	if err != nil && !errors.Is(err, domains.ErrNotThere) {
		return err
	}
	return s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		if err := form.KeepOpen(ctx, q); err != nil {
			return err
		}
		m := s.mover(tx, q)
		if m.seller, err = q.GetSellerByID(ctx, w.SellerID); err != nil {
			return err
		}
		if _, err := q.LockOldBilling(ctx, w.SellerID); store.IsNotFound(err) {
			return connect.NewError(connect.CodeFailedPrecondition, "what was read of "+itsName+" is gone: give them the domain yourself, under Products and plans → Domains")
		} else if err != nil {
			return err
		}
		if m.row, err = q.LockOldClient(ctx, db.LockOldClientParams{SellerID: w.SellerID, Client: w.Client}); store.IsNotFound(err) || err == nil && (m.row.State != stateHere || m.row.CustomerID == nil) {
			return errNotWaiting
		}
		if err != nil {
			return err
		}
		if m.row.AskedBy == nil {
			return connect.NewError(connect.CodeFailedPrecondition, "whoever asked for this is gone: give them the domain yourself, under Products and plans → Domains")
		}
		m.by.User = *m.row.AskedBy
		contract, err := q.ContractOfDomain(ctx, db.ContractOfDomainParams{Name: w.Name, CustomerID: *m.row.CustomerID})
		if err == nil {
			return came(ctx, q, w, contract) // somebody gave it to them
		}
		if !store.IsNotFound(err) {
			return err
		}
		if there.Name != "" {
			m.registered = map[string]domains.There{w.Name: there}
		}
		if err := m.lookAt(ctx, w); err != nil {
			return err
		}
		if err := m.goods(ctx); err != nil {
			return err
		}
		if m.org, err = q.LockCustomer(ctx, *m.row.CustomerID); err != nil {
			return err
		}
		if err := m.contracts(ctx); err != nil {
			return err
		}
		id := m.subs[m.c.Things[0].key()]
		if err := came(ctx, q, w, id); err != nil {
			return err
		}
		return m.by.Record(ctx, q, audit.ActionOldClientCame, "customer", m.org.ID, m.now, map[string]string{"customer": m.org.Name, "number": number(w.Client), "from": itsName, "domain": w.Name})
	})
}

func came(ctx context.Context, q *db.Queries, w db.OldDomainsWaitingRow, contract uuid.UUID) error {
	n, err := q.OldDomainCame(ctx, db.OldDomainCameParams{SellerID: w.SellerID, Number: w.Number, SubscriptionID: contract})
	if err == nil && n == 0 {
		return errNotWaiting
	}
	return err
}

// lookAt works out what becomes of one domain of somebody who is here.
func (m *mover) lookAt(ctx context.Context, w db.OldDomainsWaitingRow) error {
	kept, answers, _, err := m.s.kept(ctx, m.q, m.seller.ID)
	if err != nil {
		return err
	}
	is, err := here(ctx, m.q, m.seller, kept.Book, m.now)
	if err != nil {
		return err
	}
	// As if they came now.
	delete(is.Moved, w.Client)
	m.book = kept.Book.Of(w.Client)
	m.heard(&is, &answers)
	r, err := Look(m.book, kept.Findings, is, answers)
	if err != nil {
		return err
	}
	if len(r.Clients) == 0 {
		return connect.NewError(connect.CodeFailedPrecondition, "the database that was read last does not have it any more: give it to them yourself, under Products and plans → Domains")
	}
	c := r.Clients[0]
	m.c, m.kinds = &Client{Number: c.Number, Currency: c.Currency}, map[string]*Kind{}
	for _, t := range c.Things {
		if t.What != "domain" || number(t.Number) != w.Number {
			continue
		}
		if t.Word == Decide || t.Word == Behind {
			return connect.NewError(connect.CodeFailedPrecondition, t.Text)
		}
		m.c.Things = []*Thing{t}
		for i, x := range c.from {
			if x == t {
				m.c.from, m.c.contracts = append(m.c.from, t), append(m.c.contracts, c.contracts[i])
			}
		}
		return nil
	}
	return connect.NewError(connect.CodeFailedPrecondition, "the database that was read last does not have it any more: give it to them yourself, under Products and plans → Domains")
}
