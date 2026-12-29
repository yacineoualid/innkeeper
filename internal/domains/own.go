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
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/types/known/timestamppb"

	domainv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/domain/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/registrar"
	"github.com/yacineoualid/innkeeper/internal/sales/form"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// What customers do with the domains that they have (ADR-0053, decisions 20 to 22, and 29).

const (
	// leftFor is how long a domain that moved away stays in the list.
	leftFor = 30 * 24 * time.Hour
	// freshFor is how old what the registrar said may be when somebody opens a domain, and askFor how
	// long they wait for something newer.
	freshFor, askFor = 5 * time.Minute, 15 * time.Second
	// newFor is for how long a registrar may refuse to let a new domain go, as ICANN has it.
	newFor = 60 * 24 * time.Hour
	// saidAgain is how soon the owners are written to again of the same thing.
	saidAgain = 10 * time.Minute
)

var (
	errNotThere     = connect.NewError(connect.CodeFailedPrecondition, "this domain is not registered yet")
	errLeadsAlready = connect.NewError(connect.CodeFailedPrecondition, "it leads there already")
	errNoLock       = connect.NewError(connect.CodeFailedPrecondition, "the registry of this domain has no lock")
	errNothingOpen  = connect.NewError(connect.CodeFailedPrecondition, "nobody has to confirm anything for this domain")
	errOtherTerms   = connect.NewError(connect.CodeAborted, "the agreement with holders is another one by now. Load the page again")
	errNotTheirZone = connect.NewError(connect.CodeFailedPrecondition, "somebody else has the DNS of this domain here. Ask your host")
)

// owned is a domain of a customer, for one of them.
type owned struct {
	db.DomainsOfCustomerRow
	sold     Sold
	contract contract
}

// contract is how it is with that of a domain, and what the host wants for those that nobody paid.
type contract struct {
	db.ContractsOfDomainsRow
	unpaid bool
}

// own finds a domain of a customer.
func (s *Service) own(ctx context.Context, customer, id string) (owned, error) {
	who, err := uuid.Parse(customer)
	if err != nil {
		return owned{}, errNoDomain
	}
	which, err := uuid.Parse(id)
	if err != nil {
		return owned{}, errNoDomain
	}
	q := s.store.Queries()
	rows, err := q.DomainsOfCustomer(ctx, db.DomainsOfCustomerParams{CustomerID: who, ID: &which, Since: s.now().Add(-leftFor)})
	if err != nil {
		return owned{}, err
	}
	if len(rows) != 1 {
		return owned{}, errNoDomain
	}
	out := owned{DomainsOfCustomerRow: rows[0]}
	r, err := q.RegistrarOfDomain(ctx, out.Domain.RegistrarID)
	_, ending := registrar.Cut(out.Domain.Name)
	out.sold = Sold{Registrar: r, Ending: db.DomainEnding{Name: ending, Asks: out.Asks}}
	if err != nil {
		return out, err
	}
	contracts, _, err := s.contracts(ctx, q, which)
	if err != nil {
		return out, err
	}
	out.contract.ContractsOfDomainsRow = contracts[which]
	out.contract.unpaid, err = q.RenewUnpaidDomains(ctx)
	return out, err
}

// there is own for a domain that is registered, with its registrar.
func (s *Service) there(ctx context.Context, customer, id string) (form.Caller, owned, registrar.Registrar, error) {
	by, err := form.CallerOf(ctx)
	if err != nil {
		return by, owned{}, nil, err
	}
	d, err := s.own(ctx, customer, id)
	if err != nil {
		return by, d, nil, err
	}
	switch d.Domain.State {
	case stateActive:
		if d.Domain.GoesBackWhy == goesBackStolen {
			return by, d, nil, errGoesBack
		}
	case stateOut:
		return by, d, nil, errRanOut
	default:
		return by, d, nil, errNotThere
	}
	c, _, wait, err := s.account(ctx, d.Domain)
	if err == nil && wait.problem != "" {
		s.log.WarnContext(ctx, "a customer cannot change a domain", "domain", d.Domain.ID, "problem", wait.problem)
		err = connect.NewError(connect.CodeUnavailable, "this does not work now. Ask your host")
	}
	return by, d, c, err
}

// refusedBy is what a registrar would not do, for whoever asked for it.
func (s *Service) refusedBy(ctx context.Context, doing string, err error) error {
	switch {
	case errors.Is(err, registrar.ErrRefused):
		return connect.NewError(connect.CodeFailedPrecondition, "the registrar does not take this: "+strings.TrimSuffix(because(err), "."))
	case errors.Is(err, registrar.ErrCannot):
		return connect.NewError(connect.CodeFailedPrecondition, "the registry of this domain does not let us do this. Ask your host")
	case errors.Is(err, registrar.ErrLater):
		return connect.NewError(connect.CodeUnavailable, "the registrar does not answer. Try again in a minute")
	case errors.Is(err, registrar.ErrGone), errors.Is(err, registrar.ErrKey), errors.Is(err, registrar.ErrAddress), errors.Is(err, registrar.ErrMoney):
		s.log.WarnContext(ctx, "a customer cannot change a domain", "doing", doing, "problem", err)
		return connect.NewError(connect.CodeUnavailable, "this does not work now. Ask your host")
	}
	return s.fail(ctx, doing, err)
}

func (s *Service) ownMessage(r db.DomainsOfCustomerRow, c contract) *domainv1.OwnDomain {
	d, now := r.Domain, s.now()
	m := &domainv1.OwnDomain{
		Id: d.ID.String(), Name: d.Name, State: domainv1.OwnDomainState_OWN_DOMAIN_STATE_COMING, Leads: targetMessage(presentTarget(d), r.ProjectName),
		EndsAt: moment(d.EndsAt), RegisteredAt: moment(d.RegisteredAt), Locked: d.Locked, Lockable: d.Lockable, Key: domainKeys[d.KeyState], CodeReadAt: moment(d.CodeReadAt),
	}
	switch d.State {
	case stateEnded:
		switch m.State = domainv1.OwnDomainState_OWN_DOMAIN_STATE_GONE; d.EndedWhy {
		case "left":
			m.State, m.LeftAt = domainv1.OwnDomainState_OWN_DOMAIN_STATE_LEFT, moment(d.EndedAt)
		case "went_back":
			m.State, m.LeftAt = domainv1.OwnDomainState_OWN_DOMAIN_STATE_WENT_BACK, moment(d.EndedAt)
		}
		return m
	case stateOut:
		m.State, m.BackEarly, m.BackEarlyUntil, m.BackUntil = domainv1.OwnDomainState_OWN_DOMAIN_STATE_OUT, d.BackEarly, moment(d.BackEarlyUntil), moment(d.BackUntil)
		_, due := decide(c.ContractsOfDomainsRow, c.unpaid, now)
		m.ComesBack, m.Late = c.ID == d.ID && due, d.Stuck
		if m.Renewal, _ = decide(c.ContractsOfDomainsRow, c.unpaid, now); c.GoesOn && c.BillID != uuid.Nil {
			m.BillId, m.PayBy = c.BillID.String(), moment(c.DueOn)
		}
		return m
	case stateActive:
		m.State = domainv1.OwnDomainState_OWN_DOMAIN_STATE_THERE
		if goesBack(d) && d.GoesBackWhy != goesBackStolen {
			m.GoesBackAt = moment(d.GoesBackAt)
		}
	default:
		if m.Move = moveMessage(d); m.Move == nil {
			m.Late = d.NextAt != nil && now.Sub(d.BeganAt) >= lateAfter
		}
		return m
	}
	if c.ID == d.ID {
		if c.ContractEndedAt == nil {
			m.SubscriptionId = d.SubscriptionID.String()
		}
		m.Renewal, _ = decide(c.ContractsOfDomainsRow, c.unpaid, now)
		switch {
		case m.GetRenewal() == domainv1.DomainRenewal_DOMAIN_RENEWAL_ENDS:
			if m.ContractEndsOn = moment(c.ContractEndsOn); c.ContractEndedAt != nil {
				m.ContractEndsOn = moment(c.ContractEndedAt)
			}
		case c.BillID != uuid.Nil:
			m.BillId, m.PayBy = c.BillID.String(), moment(c.DueOn)
		}
	}
	m.Nowhere = r.Nowhere && d.ReadyAt != nil && d.LeadSince == nil
	switch registrar.Proof(d.Proof) {
	case registrar.ProofOpen:
		m.Proof, m.ProofBy, m.HolderEmail = domainv1.HolderProof_HOLDER_PROOF_OPEN, moment(d.ProofBy), d.HolderEmail
	case registrar.ProofLate:
		m.Proof, m.HolderEmail = domainv1.HolderProof_HOLDER_PROOF_LATE, d.HolderEmail
	}
	if d.LeadSince != nil {
		m.To, m.ToSince, m.Late = targetMessage(wantedTarget(d), r.LeadProjectName), moment(d.LeadSince), d.Stuck
		if d.LeadProjectID == nil && (d.KeyState == keyLeaving || d.KeyState == keyThere || d.KeyState == keyDue) {
			by := d.LeadSince.Add(signedFor)
			if r.SignersSeenAt != nil && d.KeyState == keyLeaving {
				by = r.SignersSeenAt.Add(signedFor)
			}
			m.ToBy = timestamppb.New(by)
		}
	}
	// The rule is ICANN's, and countries have their own.
	if _, ending := registrar.Cut(d.Name); len(ending) > 2 && d.RegisteredAt != nil && now.Sub(*d.RegisteredAt) < newFor {
		m.StaysUntil = timestamppb.New(d.RegisteredAt.Add(newFor))
	}
	return m
}

var moveNeeds = map[string]domainv1.MoveNeeds{
	needsCode: domainv1.MoveNeeds_MOVE_NEEDS_CODE, needsUnlock: domainv1.MoveNeeds_MOVE_NEEDS_UNLOCK, needsAgain: domainv1.MoveNeeds_MOVE_NEEDS_AGAIN,
}

// moveMessage is how far a domain is that moves here. Nil for any other, and once it is here.
func moveMessage(d db.Domain) *domainv1.DomainMove {
	if !d.Brought || d.State != stateOrdered && d.State != stateAsked {
		return nil
	}
	return &domainv1.DomainMove{
		Needs: moveNeeds[d.Needs], Why: d.NeedsWhy, OnItsWay: d.Waits != "", WaitsForHolder: d.Waits == string(registrar.WaitsHolder), Until: timestamppb.New(d.BeganAt.Add(moveHereFor)),
	}
}

func targetMessage(t target, project string) *domainv1.DomainTarget {
	m := &domainv1.DomainTarget{ProjectName: project, NameServers: t.servers}
	if t.project != nil {
		m.ProjectId = t.project.String()
	}
	return m
}

// again is a domain as it is after a change.
func (s *Service) again(ctx context.Context, d owned) (*domainv1.OwnDomain, error) {
	now, err := s.own(ctx, d.Domain.CustomerID.String(), d.Domain.ID.String())
	if err != nil {
		return nil, s.fail(ctx, "read a domain", err)
	}
	return s.ownMessage(now.DomainsOfCustomerRow, now.contract), nil
}

// ListOwnDomains implements the OwnDomainService.
func (s *Service) ListOwnDomains(ctx context.Context, req *domainv1.ListOwnDomainsRequest) (*domainv1.ListOwnDomainsResponse, error) {
	customer, err := uuid.Parse(req.GetCustomerId())
	if err != nil {
		return nil, errNoDomain
	}
	q := s.store.Queries()
	rows, err := q.DomainsOfCustomer(ctx, db.DomainsOfCustomerParams{CustomerID: customer, Since: s.now().Add(-leftFor)})
	if err != nil {
		return nil, s.fail(ctx, "list a customer's domains", err)
	}
	ids := make([]uuid.UUID, len(rows))
	for i, r := range rows {
		ids[i] = r.Domain.ID
	}
	contracts, _, err := s.contracts(ctx, q, ids...)
	if err != nil {
		return nil, s.fail(ctx, "read the contracts of domains", err)
	}
	unpaid, err := q.RenewUnpaidDomains(ctx)
	if err != nil {
		return nil, s.fail(ctx, "read what happens to domains that nobody paid", err)
	}
	out := &domainv1.ListOwnDomainsResponse{}
	for _, r := range rows {
		out.Domains = append(out.Domains, s.ownMessage(r, contract{contracts[r.Domain.ID], unpaid}))
	}
	return out, nil
}

// ReadOwnDomain implements the OwnDomainService.
func (s *Service) ReadOwnDomain(ctx context.Context, req *domainv1.ReadOwnDomainRequest) (*domainv1.ReadOwnDomainResponse, error) {
	d, err := s.own(ctx, req.GetCustomerId(), req.GetId())
	if err != nil {
		return nil, s.fail(ctx, "read a domain", err)
	}
	if d.Domain.State == stateActive && (d.Domain.LookedAt == nil || s.now().Sub(*d.Domain.LookedAt) >= freshFor) {
		s.lookNow(ctx, d.Domain)
		if d, err = s.own(ctx, req.GetCustomerId(), req.GetId()); err != nil {
			return nil, s.fail(ctx, "read a domain", err)
		}
	}
	q := s.store.Queries()
	language, err := s.cfg.LanguageOf(ctx, q, d.Domain.CustomerID)
	if err != nil {
		return nil, s.fail(ctx, "read a customer's language", err)
	}
	here, err := s.LeadsHere(ctx, q)
	if err != nil {
		return nil, s.fail(ctx, "read the name servers", err)
	}
	holder := &domainv1.Holder{}
	if err := (protojson.UnmarshalOptions{DiscardUnknown: true}).Unmarshal(d.Domain.Holder, holder); err != nil {
		return nil, s.fail(ctx, "read a holder", err)
	}
	return &domainv1.ReadOwnDomainResponse{
		Domain: s.ownMessage(d.DomainsOfCustomerRow, d.contract), Holder: holder, Asks: d.sold.Asks(), Agreement: AgreementText(language, d.Domain.Name, d.sold),
		Registrar: AgreementFor(d.sold.Registrar.Kind, d.sold.Ending.Name, language).Registrar, LeadsHere: here,
	}, nil
}

// lookNow asks the registrar how a domain is. Without an answer, what it said last holds.
func (s *Service) lookNow(ctx context.Context, d db.Domain) {
	ctx, cancel := context.WithTimeout(ctx, askFor)
	defer cancel()
	c, _, wait, err := s.account(ctx, d)
	if err != nil || wait.problem != "" {
		return
	}
	at, err := c.Look(ctx, d.Name)
	if err == nil && at.State == registrar.StateActive {
		err = s.looked(ctx, d.ID, at)
	}
	if err != nil {
		s.log.InfoContext(ctx, "a registrar did not say how a domain is", "domain", d.ID, "error", err)
	}
}

// LeadOwnDomain implements the OwnDomainService.
func (s *Service) LeadOwnDomain(ctx context.Context, req *domainv1.LeadOwnDomainRequest) (*domainv1.LeadOwnDomainResponse, error) {
	by, d, _, err := s.there(ctx, req.GetCustomerId(), req.GetId())
	if err != nil {
		return nil, s.fail(ctx, "find a domain", err)
	}
	// Nobody is asked whether the name is free, and the holder stays.
	want, err := s.where(ctx, d.Domain.CustomerID, Wish{Project: req.GetProjectId(), NameServers: req.GetNameServers()}, Wanted{Name: d.Domain.Name, Sold: d.sold})
	if err != nil {
		return nil, s.fail(ctx, "look at where a domain is to lead", Say("en", d.Domain.Name, err))
	}
	to := target{want.Project, want.NameServers}
	if d.Domain.ReadyAt == nil {
		return nil, errNotThere
	}
	now := s.now()
	err = s.tx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		is, err := q.LockDomain(ctx, d.Domain.ID)
		if err != nil {
			return err
		}
		if is.State != stateActive {
			return errNotThere
		}
		if is.LeadSince == nil && to.is(presentTarget(is)) && !d.Nowhere || is.LeadSince != nil && to.is(wantedTarget(is)) {
			return errLeadsAlready
		}
		name, err := s.targetName(ctx, q, to)
		if err != nil {
			return err
		}
		if err := q.LeadDomain(ctx, db.LeadDomainParams{ID: is.ID, ProjectID: to.project, Servers: append([]string{}, to.servers...), Now: now}); err != nil {
			return err
		}
		if err := by.Record(ctx, q, audit.ActionDomainToLead, "domain", is.ID, now, map[string]string{"domain": is.Name, "to": name}); err != nil {
			return err
		}
		if to.is(presentTarget(is)) && !d.Nowhere {
			return s.tellChange(ctx, tx, q, is, by, func(w words) (string, []string) { return w.back(is.Name, w.place(to, name)) })
		}
		signed := to.project == nil && is.ProjectID != nil && is.KeyState != keyNone && is.KeyState != keyRefused
		return s.tellChange(ctx, tx, q, is, by, func(w words) (string, []string) { return w.toLead(is.Name, w.place(to, name), signed) })
	})
	if err != nil {
		return nil, s.fail(ctx, "have a domain lead elsewhere", err)
	}
	s.Wake()
	out, err := s.again(ctx, d)
	return &domainv1.LeadOwnDomainResponse{Domain: out}, err
}

// ChangeOwnHolder implements the OwnDomainService.
func (s *Service) ChangeOwnHolder(ctx context.Context, req *domainv1.ChangeOwnHolderRequest) (*domainv1.ChangeOwnHolderResponse, error) {
	by, err := form.CallerOf(ctx)
	if err != nil {
		return nil, err
	}
	d, err := s.own(ctx, req.GetCustomerId(), req.GetId())
	if err != nil {
		return nil, s.fail(ctx, "find a domain", err)
	}
	// While the registry has the order, nobody knows whose it is there.
	if d.Domain.State != stateActive && d.Domain.State != stateOrdered {
		return nil, errNotThere
	}
	language, err := s.cfg.LanguageOf(ctx, s.store.Queries(), d.Domain.CustomerID)
	if err != nil {
		return nil, s.fail(ctx, "read a customer's language", err)
	}
	if req.GetAgreed() != AgreementText(language, d.Domain.Name, d.sold) {
		return nil, errOtherTerms
	}
	want, err := s.CheckHolder(Wanted{Name: d.Domain.Name, Sold: d.sold}, req.GetHolder(), language)
	if err != nil {
		return nil, s.fail(ctx, "look at the holder of a domain", Say("en", d.Domain.Name, err))
	}
	if d.Domain.State == stateActive {
		_, _, c, err := s.there(ctx, req.GetCustomerId(), req.GetId())
		if err != nil {
			return nil, s.fail(ctx, "find a domain", err)
		}
		if err := c.SetHolder(ctx, d.Domain.Name, holderFor(want.Holder, language)); err != nil {
			return nil, s.refusedBy(ctx, "change the holder of a domain", err)
		}
	}
	holder, err := protojson.Marshal(want.Holder)
	if err != nil {
		return nil, s.fail(ctx, "keep the holder of a domain", err)
	}
	now := s.now()
	err = s.tx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		is, err := q.LockDomain(ctx, d.Domain.ID)
		if err != nil {
			return err
		}
		if is.State != d.Domain.State {
			return errNotThere // it went on meanwhile
		}
		if err := q.SetDomainHolder(ctx, db.SetDomainHolderParams{ID: is.ID, Holder: holder, Agreed: req.GetAgreed(), Now: now}); err != nil {
			return err
		}
		if is.State == stateOrdered && is.NextAt != nil {
			if err := q.DomainGoesOn(ctx, db.DomainGoesOnParams{ID: is.ID, Now: now}); err != nil {
				return err
			}
		}
		if err := by.Record(ctx, q, audit.ActionDomainHolder, "domain", is.ID, now, map[string]string{"domain": is.Name}); err != nil {
			return err
		}
		return s.tellChange(ctx, tx, q, is, by, func(w words) (string, []string) { return w.holder(is.Name, nameOf(want.Holder)) })
	})
	if err != nil {
		return nil, s.fail(ctx, "keep the holder of a domain", err)
	}
	if d.Domain.State == stateActive {
		s.lookNow(ctx, d.Domain) // whether they have to confirm it
	}
	s.Wake()
	out, err := s.again(ctx, d)
	return &domainv1.ChangeOwnHolderResponse{Domain: out}, err
}

// nameOf is what people call a holder.
func nameOf(h *domainv1.Holder) string {
	if h.GetFirm() != "" {
		return h.GetFirm()
	}
	return strings.TrimSpace(h.GetFirstName() + " " + h.GetLastName())
}

// RemindOwnHolder implements the OwnDomainService.
func (s *Service) RemindOwnHolder(ctx context.Context, req *domainv1.RemindOwnHolderRequest) (*domainv1.RemindOwnHolderResponse, error) {
	_, d, c, err := s.there(ctx, req.GetCustomerId(), req.GetId())
	if err != nil {
		return nil, s.fail(ctx, "find a domain", err)
	}
	at, err := c.Look(ctx, d.Domain.Name)
	if err != nil {
		return nil, s.refusedBy(ctx, "look at a domain", err)
	}
	if err := s.looked(ctx, d.Domain.ID, at); err != nil {
		return nil, s.fail(ctx, "keep how a domain is", err)
	}
	if at.Proof != registrar.ProofOpen && at.Proof != registrar.ProofLate {
		return nil, errNothingOpen
	}
	if err := c.Remind(ctx, at); err != nil {
		return nil, s.refusedBy(ctx, "have a holder reminded", err)
	}
	return &domainv1.RemindOwnHolderResponse{}, nil
}

// LockOwnDomain implements the OwnDomainService.
func (s *Service) LockOwnDomain(ctx context.Context, req *domainv1.LockOwnDomainRequest) (*domainv1.LockOwnDomainResponse, error) {
	by, d, c, err := s.there(ctx, req.GetCustomerId(), req.GetId())
	if err != nil {
		return nil, s.fail(ctx, "find a domain", err)
	}
	at, err := c.Look(ctx, d.Domain.Name)
	if err != nil {
		return nil, s.refusedBy(ctx, "look at a domain", err)
	}
	if !at.Lockable && at.Locked != req.GetLocked() {
		return nil, errNoLock
	}
	if !req.GetLocked() {
		// First it is written down and said, so that no lock goes without anybody knowing.
		if err := s.unlocks(ctx, by, d.Domain, false); err != nil {
			return nil, s.fail(ctx, "unlock a domain", err)
		}
	}
	if at.Locked != req.GetLocked() {
		if err := c.SetLock(ctx, d.Domain.Name, req.GetLocked()); err != nil {
			return nil, s.refusedBy(ctx, "lock a domain", err)
		}
		at.Locked = req.GetLocked()
	}
	if err := s.looked(ctx, d.Domain.ID, at); err != nil {
		return nil, s.fail(ctx, "keep how a domain is", err)
	}
	if req.GetLocked() {
		now := s.now()
		if err := s.tx(ctx, func(_ pgx.Tx, q *db.Queries) error {
			if err := q.SetDomainLock(ctx, db.SetDomainLockParams{ID: d.Domain.ID}); err != nil {
				return err
			}
			if err := q.DomainGoesBackLater(ctx, db.DomainGoesBackLaterParams{ID: d.Domain.ID, At: s.aDayLater(), Now: now}); err != nil {
				return err
			}
			return by.Record(ctx, q, audit.ActionDomainLocked, "domain", d.Domain.ID, now, map[string]string{"domain": d.Domain.Name})
		}); err != nil {
			return nil, s.fail(ctx, "lock a domain", err)
		}
	}
	out, err := s.again(ctx, d)
	return &domainv1.LockOwnDomainResponse{Domain: out}, err
}

// unlocks writes down that a domain is to have no lock, and with code also that somebody gets the
// code to move it. All owners hear of it.
func (s *Service) unlocks(ctx context.Context, by form.Caller, d db.Domain, code bool) error {
	now := s.now()
	return s.tx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		is, err := q.LockDomain(ctx, d.ID)
		if err != nil {
			return err
		}
		if is.State != stateActive {
			return errNotThere
		}
		said, action := is.UnlockedAt, audit.ActionDomainUnlocked
		say := func(w words) (string, []string) { return w.unlocked(is.Name) }
		if code {
			said, action = is.CodeReadAt, audit.ActionDomainCode
			say = func(w words) (string, []string) { return w.code(is.Name) }
			err = q.DomainCodeRead(ctx, db.DomainCodeReadParams{ID: d.ID, Now: now, NextAt: now.Add(askRarely)})
		} else {
			err = q.SetDomainLock(ctx, db.SetDomainLockParams{ID: d.ID, UnlockedAt: &now})
		}
		if err != nil {
			return err
		}
		if err := by.Record(ctx, q, action, "domain", d.ID, now, map[string]string{"domain": is.Name}); err != nil {
			return err
		}
		if said != nil && now.Sub(*said) < saidAgain {
			return nil
		}
		return s.tellChange(ctx, tx, q, is, by, say)
	})
}

// ReadMovingCode implements the OwnDomainService.
func (s *Service) ReadMovingCode(ctx context.Context, req *domainv1.ReadMovingCodeRequest) (*domainv1.ReadMovingCodeResponse, error) {
	by, d, c, err := s.there(ctx, req.GetCustomerId(), req.GetId())
	if err != nil {
		return nil, s.fail(ctx, "find a domain", err)
	}
	at, err := c.Look(ctx, d.Domain.Name)
	if err != nil {
		return nil, s.refusedBy(ctx, "look at a domain", err)
	}
	// Written down and said first: nobody gets a code of which the owners do not hear.
	if err := s.unlocks(ctx, by, d.Domain, true); err != nil {
		return nil, s.fail(ctx, "have a domain move away", err)
	}
	if at.Locked && at.Lockable {
		if err := c.SetLock(ctx, d.Domain.Name, false); err != nil {
			return nil, s.refusedBy(ctx, "unlock a domain", err)
		}
		at.Locked = false
	}
	if err := s.looked(ctx, d.Domain.ID, at); err != nil {
		return nil, s.fail(ctx, "keep how a domain is", err)
	}
	code, err := c.Code(ctx, d.Domain.Name)
	if err != nil {
		return nil, s.refusedBy(ctx, "get the code of a domain", err)
	}
	out, err := s.again(ctx, d)
	return &domainv1.ReadMovingCodeResponse{Code: code, Domain: out}, err
}

// tellChange is tellOwners about something that one of them, or somebody of the staff, has done.
func (s *Service) tellChange(ctx context.Context, tx pgx.Tx, q *db.Queries, d db.Domain, by form.Caller, say func(w words) (string, []string)) error {
	u, err := q.GetUser(ctx, by.User)
	if err != nil {
		return fmt.Errorf("find who changed a domain: %w", err)
	}
	return s.tellOwners(ctx, tx, q, d, func(w words) (string, []string) {
		subject, all := say(w)
		return subject, append(all, w.asked(u.Name, s.now()))
	})
}
