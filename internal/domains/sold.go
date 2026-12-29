// SPDX-License-Identifier: AGPL-3.0-only

package domains

import (
	"context"
	"errors"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/timestamppb"

	domainv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/domain/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/registrar"
	"github.com/yacineoualid/innkeeper/internal/sales/form"
	"github.com/yacineoualid/innkeeper/internal/sellers"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// The staff's list of the domains that were sold.

// lostFor is how long a domain stays in the list that could not be had, or ended.
const lostFor = 30 * 24 * time.Hour

var (
	errNoDomain   = connect.NewError(connect.CodeNotFound, "no domain has this ID")
	errNotWaiting = connect.NewError(connect.CodeFailedPrecondition, "there is nothing to do for this domain now")
	errIsThere    = connect.NewError(connect.CodeFailedPrecondition, "this domain is registered, or on its way at the registry, so its order cannot be given up")
	errOldBooks   = connect.NewError(connect.CodeFailedPrecondition, "this was put back from a backup, and domains wait until somebody has looked at the numbers of the bills, under Sales, Bills")

	domainStates = map[string]domainv1.SoldDomainState{
		stateOrdered: domainv1.SoldDomainState_SOLD_DOMAIN_STATE_ORDERED, stateAsked: domainv1.SoldDomainState_SOLD_DOMAIN_STATE_ASKED, stateActive: domainv1.SoldDomainState_SOLD_DOMAIN_STATE_ACTIVE,
		stateOut:  domainv1.SoldDomainState_SOLD_DOMAIN_STATE_OUT,
		stateBack: domainv1.SoldDomainState_SOLD_DOMAIN_STATE_ORDERED,
		stateLost: domainv1.SoldDomainState_SOLD_DOMAIN_STATE_LOST, stateEnded: domainv1.SoldDomainState_SOLD_DOMAIN_STATE_ENDED,
	}
	domainKeys = map[string]domainv1.DomainKey{
		keyDue: domainv1.DomainKey_DOMAIN_KEY_DUE, keyThere: domainv1.DomainKey_DOMAIN_KEY_THERE, keyRefused: domainv1.DomainKey_DOMAIN_KEY_REFUSED, keyLeaving: domainv1.DomainKey_DOMAIN_KEY_LEAVING,
	}
)

func moment(t *time.Time) *timestamppb.Timestamp {
	if t == nil {
		return nil
	}
	return timestamppb.New(*t)
}

func domainMessage(r db.ListDomainsRow, c db.ContractsOfDomainsRow, unpaid bool, now time.Time) *domainv1.SoldDomain {
	d := r.Domain
	m := &domainv1.SoldDomain{
		Id: d.ID.String(), Name: d.Name, State: domainStates[d.State], CustomerId: d.CustomerID.String(), CustomerName: r.CustomerName, ProjectName: r.ProjectName, NameServers: d.NameServers,
		Registrar: kindMessage(r.RegistrarKind), Trial: r.Trial, OrderedAt: timestamppb.New(d.CreatedAt), RegisteredAt: moment(d.RegisteredAt), EndsAt: moment(d.EndsAt), Problem: d.Problem, Stuck: d.Stuck,
		Key: domainKeys[d.KeyState], HolderEmail: d.HolderEmail, Move: moveMessage(d),
	}
	if d.ProjectID != nil {
		m.ProjectId = d.ProjectID.String()
	}
	if p := registrar.Proof(d.Proof); d.State == stateActive && (p == registrar.ProofOpen || p == registrar.ProofLate) {
		m.ProofBy = moment(d.ProofBy)
	}
	if d.State == stateActive {
		m.Notice = domainNotices[d.Noticed]
	}
	if goesBack(d) {
		m.GoesBackAt = moment(d.GoesBackAt)
	}
	if d.State == stateOut {
		m.BackEarly, m.BackEarlyUntil, m.BackUntil = d.BackEarly, moment(d.BackEarlyUntil), moment(d.BackUntil)
	}
	if c.ID == d.ID {
		m.Renewal, _ = decide(c, unpaid, now)
		if c.BillID != uuid.Nil {
			m.BillId, m.BillNumber = c.BillID.String(), c.BillNumber
		}
	}
	return m
}

// ListSoldDomains implements the SoldDomainService.
func (s *Service) ListSoldDomains(ctx context.Context, _ *domainv1.ListSoldDomainsRequest) (*domainv1.ListSoldDomainsResponse, error) {
	q, now := s.store.Queries(), s.now()
	seller, err := sellers.FirstID(ctx, q)
	if err != nil {
		return nil, s.fail(ctx, "read who sells", err)
	}
	rows, err := q.ListDomains(ctx, db.ListDomainsParams{SellerID: seller, Since: now.Add(-lostFor)})
	if err != nil {
		return nil, s.fail(ctx, "list the domains", err)
	}
	contracts, _, err := s.contracts(ctx, q)
	if err != nil {
		return nil, s.fail(ctx, "read the contracts of domains", err)
	}
	out := &domainv1.ListSoldDomainsResponse{}
	if out.RenewUnpaid, err = renewsUnpaid(ctx, q); err != nil {
		return nil, s.fail(ctx, "read what happens to domains that nobody paid", err)
	}
	for _, r := range rows {
		out.Domains = append(out.Domains, domainMessage(r, contracts[r.Domain.ID], out.GetRenewUnpaid(), now))
	}
	return out, nil
}

// toChange finds a domain with which somebody of the staff is about to do something.
func (s *Service) toChange(ctx context.Context, id string) (form.Caller, db.Domain, error) {
	by, err := form.CallerOf(ctx)
	if err != nil {
		return by, db.Domain{}, err
	}
	q := s.store.Queries()
	if err := form.Open(ctx, q); err != nil {
		return by, db.Domain{}, err
	}
	if held, err := heldAfterRestore(ctx, q); err != nil {
		return by, db.Domain{}, err
	} else if held {
		return by, db.Domain{}, errOldBooks
	}
	parsed, err := uuid.Parse(id)
	if err != nil {
		return by, db.Domain{}, errNoDomain
	}
	d, err := q.GetDomain(ctx, parsed)
	if store.IsNotFound(err) {
		return by, d, errNoDomain
	}
	return by, d, err
}

// RetrySoldDomain implements the SoldDomainService.
func (s *Service) RetrySoldDomain(ctx context.Context, req *domainv1.RetrySoldDomainRequest) (*domainv1.RetrySoldDomainResponse, error) {
	by, d, err := s.toChange(ctx, req.GetId())
	if err != nil {
		return nil, s.fail(ctx, "find a domain", err)
	}
	now := s.now()
	err = s.tx(ctx, func(_ pgx.Tx, q *db.Queries) error {
		n, err := q.RetryDomain(ctx, db.RetryDomainParams{ID: d.ID, Now: now})
		if err != nil {
			return err
		}
		if n == 0 {
			return errNotWaiting
		}
		return by.Record(ctx, q, audit.ActionDomainRetried, "domain", d.ID, now, map[string]string{"domain": d.Name})
	})
	if err != nil {
		return nil, s.fail(ctx, "go on with a domain", err)
	}
	s.Wake()
	return &domainv1.RetrySoldDomainResponse{}, nil
}

// GiveUpSoldDomain implements the SoldDomainService.
func (s *Service) GiveUpSoldDomain(ctx context.Context, req *domainv1.GiveUpSoldDomainRequest) (*domainv1.GiveUpSoldDomainResponse, error) {
	by, d, err := s.toChange(ctx, req.GetId())
	if err != nil {
		return nil, s.fail(ctx, "find a domain", err)
	}
	if d.State == stateOut {
		if err := s.giveUpOut(ctx, d, by); err != nil {
			return nil, s.fail(ctx, "give up a domain that ran out", err)
		}
		return &domainv1.GiveUpSoldDomainResponse{}, nil
	}
	if d.State != stateOrdered && d.State != stateAsked && d.State != stateBack {
		return nil, errIsThere
	}
	if d.AskedAt != nil {
		// It may be there although nobody heard of it.
		if err := s.isNotThere(ctx, d); err != nil {
			return nil, s.fail(ctx, "look for a domain", err)
		}
	}
	if _, err := s.lose(ctx, d.ID, lostGivenUp, &by); err != nil {
		return nil, s.fail(ctx, "give up a domain", err)
	}
	return &domainv1.GiveUpSoldDomainResponse{}, nil
}

func (s *Service) isNotThere(ctx context.Context, d db.Domain) error {
	c, r, wait, err := s.account(ctx, d)
	if err != nil {
		return err
	}
	if wait.problem != "" {
		return connect.NewError(connect.CodeFailedPrecondition, wait.problem)
	}
	at, err := c.Look(ctx, d.Name)
	switch {
	case errors.Is(err, registrar.ErrGone), err == nil && (at.State == registrar.StateFailed || at.State == registrar.StateEnded):
		return nil
	case err == nil:
		return errIsThere
	}
	return whyNot(r.Kind, err)
}

// Step is how far a domain is that somebody ordered.
type Step int

// The steps, in their order. Lost is instead of the last ones.
const (
	StepDNS Step = iota + 1
	StepRegistry
	StepSite
	StepReady
	StepLost
)

// Ordered is a domain of an order, for whoever ordered it.
type Ordered struct {
	Name string
	Step Step
	// Late says that it takes longer than usual, and that the staff know.
	Late      bool
	ProofOpen bool
	LeftOut   string
	// Back says that they had it, and get it back.
	Back bool
	// Brought says that it moves here, WaitsForHolder that an email of the registrar has to be
	// answered, and Needs that somebody has to do something on the domain's page.
	Brought, WaitsForHolder, Needs bool
	// ID and Customer are for the link to that page.
	ID, Customer uuid.UUID
}

// Ordered says how far the domain of an order is. Nil if it has none.
func (s *Service) Ordered(ctx context.Context, q *db.Queries, order uuid.UUID) (*Ordered, error) {
	d, err := q.DomainOfOrder(ctx, order)
	if store.IsNotFound(err) {
		return nil, nil //nolint:nilnil // most orders have none
	}
	if err != nil {
		return nil, err
	}
	out := &Ordered{Name: d.Name, Step: StepRegistry, ProofOpen: d.Proof == string(registrar.ProofOpen), LeftOut: d.LeftOut, Brought: d.Brought, WaitsForHolder: d.Waits == string(registrar.WaitsHolder), Needs: d.Needs != "", ID: d.ID, Customer: d.CustomerID}
	o, err := q.GetOrderDomain(ctx, order)
	if err != nil && !store.IsNotFound(err) {
		return nil, err
	}
	out.Back = o.BackID != nil
	switch {
	case d.State == stateLost, d.State == stateEnded && out.Back:
		out.Step = StepLost
	case d.State == stateOut:
		// Once it is paid. If its contract is over, that did not come true.
		if c, _, err := s.contractOf(ctx, q, d.ID); err != nil {
			return nil, err
		} else if !c.GoesOn {
			out.Step = StepLost
		}
		out.ProofOpen = false
		return out, nil
	case d.ReadyAt != nil:
		out.Step = StepReady
	case d.State == stateActive:
		out.Step = StepSite
	case d.ProjectID == nil && len(d.NameServers) == 0: // its site is not there yet
		out.Step = StepDNS
	case d.ProjectID != nil && d.ZoneID == nil, d.State == stateOrdered && d.ProjectID != nil && d.AskedAt == nil:
		out.Step = StepDNS
	}
	out.Late = out.Step < StepReady && !d.Brought && d.NextAt != nil && s.now().Sub(d.BeganAt) >= lateAfter
	return out, nil
}
