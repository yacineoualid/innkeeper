// SPDX-License-Identifier: AGPL-3.0-only

package domains

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/encoding/protojson"

	domainv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/domain/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/registrar"
	"github.com/yacineoualid/innkeeper/internal/sales/form"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// Domains that customers have with another registrar, and move here (ADR-0053, decision 28). The host's
// account pays for a year, as for a new one. What can go wrong is mostly with the customer: the code, or
// a lock at the old provider. So they hear of it, and not the staff.

const (
	// moveHereFor is how long a customer has to get a domain here. After that, they get their money back.
	moveHereFor = 30 * 24 * time.Hour

	needsCode   = "code"
	needsUnlock = "unlock"
	needsAgain  = "again"

	maxCode = 100
)

var (
	errNoMove   = connect.NewError(connect.CodeFailedPrecondition, "this domain is on its way, or here already, so there is nothing to do")
	errNeedCode = connect.NewError(connect.CodeInvalidArgument, "enter the code with which the domain moves. Its present provider has it")
)

func codeAAD(name string) []byte { return []byte("code of " + name) }

// cleanCode is a code as somebody entered it, or empty if it cannot be one.
func cleanCode(text string) string {
	text = strings.TrimSpace(text)
	if len(text) > maxCode || strings.ContainsFunc(text, func(r rune) bool { return unicode.IsSpace(r) || !unicode.IsPrint(r) }) {
		return ""
	}
	return text
}

// bring has a domain move here, unless it is on its way or here already.
func (s *Service) bring(ctx context.Context, d db.Domain, c registrar.Registrar, r db.Registrar, servers []string) (step, error) {
	at, err := c.Look(ctx, d.Name)
	gone := errors.Is(err, registrar.ErrGone)
	switch {
	case err == nil && at.State == registrar.StateActive:
		return s.registered(ctx, d)
	case err == nil && at.State == registrar.StateMoving:
		return s.comes(ctx, d, at)
	case err != nil && !gone:
		return said(r, err)
	case d.State == stateAsked && (!gone || d.Waits != ""):
		// It was on its way, and is not any more.
		return s.needs(ctx, d, needsAgain, at.Why)
	case d.State == stateAsked && s.now().Sub(*d.AskedAt) < unsureFor:
		return step{next: askSoon}, nil // it may be on its way, if the answer was lost
	case s.now().Sub(d.BeganAt) >= moveHereFor:
		return s.lose(ctx, d.ID, lostNotMoved, nil)
	}
	holder := &domainv1.Holder{}
	if err := (protojson.UnmarshalOptions{DiscardUnknown: true}).Unmarshal(d.Holder, holder); err != nil {
		return step{}, err
	}
	language, err := s.cfg.LanguageOf(ctx, s.store.Queries(), d.CustomerID)
	if err != nil {
		return step{}, err
	}
	if d.CodeSealed == nil {
		return s.needs(ctx, d, needsCode, "")
	}
	code, err := s.cfg.Keyring.Open(d.CodeSealed, codeAAD(d.Name))
	if err != nil {
		return step{}, err
	}
	if err := s.writtenDown(ctx, d.ID); err != nil {
		return step{}, err
	}
	at, err = c.Move(ctx, registrar.Order{Name: d.Name, Holder: holderFor(holder, language), NameServers: servers, Code: string(code)})
	switch {
	case err == nil && at.State == registrar.StateActive:
		return s.registered(ctx, d)
	case err == nil:
		return s.comes(ctx, d, at)
	case errors.Is(err, registrar.ErrCode):
		return s.needs(ctx, d, needsCode, "")
	case errors.Is(err, registrar.ErrStays):
		return s.needs(ctx, d, needsUnlock, "")
	case errors.Is(err, registrar.ErrRefused), errors.Is(err, registrar.ErrTaken):
		return s.needs(ctx, d, needsAgain, because(err))
	case errors.Is(err, registrar.ErrCannot), errors.Is(err, registrar.ErrPremium):
		return s.lose(ctx, d.ID, lostCannot, nil)
	}
	return said(r, err)
}

// comes is about a domain that is on its way here. With most endings of three letters and more, the
// old registrar has some days to let it go.
func (s *Service) comes(ctx context.Context, d db.Domain, at registrar.Domain) (step, error) {
	waits := string(at.Waits)
	if waits == "" {
		waits = string(registrar.WaitsRegistry)
	}
	out := s.goesOn(d, at)
	out.problem = "" // the staff can do nothing about it
	return out, s.store.Queries().DomainWaitsFor(ctx, db.DomainWaitsForParams{ID: d.ID, Waits: waits})
}

// needs writes down what whoever ordered has to do before a domain moves. All owners hear of it.
func (s *Service) needs(ctx context.Context, was db.Domain, what, why string) (step, error) {
	err := s.tx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		d, err := q.LockDomain(ctx, was.ID)
		if err != nil || d.State != stateOrdered && d.State != stateAsked || d.Needs != "" {
			return err
		}
		why = strings.TrimSuffix(cut(why), ".")
		by := d.BeganAt.Add(moveHereFor)
		if err := q.DomainNeeds(ctx, db.DomainNeedsParams{ID: d.ID, Needs: what, Why: why, NextAt: by}); err != nil {
			return err
		}
		if _, err := audit.Append(ctx, q, s.now(), audit.Event{Action: audit.ActionDomainMoveStopped, TargetType: "domain", TargetID: d.ID.String(), Details: map[string]string{"domain": d.Name, "needs": what, "why": why}}); err != nil {
			return err
		}
		language, err := s.cfg.LanguageOf(ctx, q, d.CustomerID)
		if err != nil {
			return err
		}
		subject, all := wordsIn(language).needs(language, d.Name, what, why, by, s.cfg.PublicURL+"/panel/domains/"+d.CustomerID.String()+"/"+d.ID.String())
		_, err = s.cfg.ToCustomer(ctx, tx, q, d.CustomerID, subject, paragraphs(all...))
		return err
	})
	return step{done: true}, err
}

// waitsForThem is about a domain that does not move before its owners have done something. They have
// some weeks for that.
func (s *Service) waitsForThem(ctx context.Context, d db.Domain) (step, error) {
	left := d.BeganAt.Add(moveHereFor).Sub(s.now())
	if left <= 0 {
		return s.lose(ctx, d.ID, lostNotMoved, nil)
	}
	return step{next: left}, nil
}

// brought finds a domain that waits for its owners.
func (s *Service) brought(ctx context.Context, customer, id string) (form.Caller, owned, error) {
	by, err := form.CallerOf(ctx)
	if err != nil {
		return by, owned{}, err
	}
	d, err := s.own(ctx, customer, id)
	if err == nil && (d.Domain.State != stateOrdered || d.Domain.Needs == "") {
		err = errNoMove
	}
	return by, d, err
}

// MoveOwnDomainAgain implements the OwnDomainService.
func (s *Service) MoveOwnDomainAgain(ctx context.Context, req *domainv1.MoveOwnDomainAgainRequest) (*domainv1.MoveOwnDomainAgainResponse, error) {
	by, d, err := s.brought(ctx, req.GetCustomerId(), req.GetId())
	if err != nil {
		return nil, s.fail(ctx, "find a domain that moves here", err)
	}
	p := db.MoveDomainAgainParams{ID: d.Domain.ID, Now: s.now()}
	if code := cleanCode(req.GetCode()); code != "" {
		if p.CodeSealed, err = s.cfg.Keyring.Seal([]byte(code), codeAAD(d.Domain.Name)); err != nil {
			return nil, s.fail(ctx, "seal a code", err)
		}
	} else if req.GetCode() != "" || d.Domain.Needs == needsCode {
		return nil, errNeedCode
	}
	err = s.tx(ctx, func(_ pgx.Tx, q *db.Queries) error {
		is, err := q.LockDomain(ctx, d.Domain.ID)
		if err != nil {
			return err
		}
		if is.State != stateOrdered || is.Needs == "" {
			return errNoMove
		}
		if err := q.MoveDomainAgain(ctx, p); err != nil {
			return err
		}
		return by.Record(ctx, q, audit.ActionDomainMoveAgain, "domain", is.ID, p.Now, map[string]string{"domain": is.Name})
	})
	if err != nil {
		return nil, s.fail(ctx, "have a domain move again", err)
	}
	s.Wake()
	out, err := s.again(ctx, d)
	return &domainv1.MoveOwnDomainAgainResponse{Domain: out}, err
}

// StopOwnMove implements the OwnDomainService.
func (s *Service) StopOwnMove(ctx context.Context, req *domainv1.StopOwnMoveRequest) (*domainv1.StopOwnMoveResponse, error) {
	by, d, err := s.brought(ctx, req.GetCustomerId(), req.GetId())
	if err == nil {
		err = s.isNotThere(ctx, d.Domain)
	}
	if err != nil {
		return nil, s.fail(ctx, "find a domain that moves here", err)
	}
	if _, err := s.lose(ctx, d.Domain.ID, lostStays, &by); err != nil {
		return nil, s.fail(ctx, "leave a domain where it is", err)
	}
	return &domainv1.StopOwnMoveResponse{}, nil
}

// Movable is what somebody wants to know before they move a domain here.
type Movable struct {
	Wanted
	// Servers are its name servers now, Here says that they are the installation's, and Signed that its
	// registry has a key of its DNS: with other name servers, nobody would find it.
	Servers      []string
	Here, Signed bool
	// Project is the one of the customer that has its DNS already. Nil for none.
	Project *uuid.UUID
}

// LookAtMove says whether a domain can be moved here, and where it leads. An error for them is a
// *OrderError.
func (s *Service) LookAtMove(ctx context.Context, q *db.Queries, seller, customer uuid.UUID, staff bool, name string, may func() error) (Movable, error) {
	w, err := s.Want(ctx, q, seller, staff, name, true, may)
	if err != nil || s.cfg.Hosting == nil {
		return Movable{Wanted: w}, err
	}
	out := Movable{Wanted: w}
	if out.Servers, out.Here, out.Signed, err = s.cfg.Hosting.LeadsNow(ctx, w.Name); err != nil {
		s.log.InfoContext(ctx, "nobody says where a domain leads that is to move here", "error", err)
		return out, fault(NobodyKnows)
	}
	out.Project, err = s.cfg.Hosting.HasZone(ctx, s.store.Queries(), customer, w.Name)
	return out, err
}

// whereBrought is where for a domain that they have already.
func (s *Service) whereBrought(ctx context.Context, customer uuid.UUID, w Wish, want Wanted) (Wanted, error) {
	if want.Code = cleanCode(w.Code); want.Code == "" {
		return want, fault(NoCode)
	}
	if w.Project == "" {
		return elsewhere(w, want)
	}
	want, err := s.where(ctx, customer, w, want)
	if err != nil {
		return want, err
	}
	_, here, signed, err := s.cfg.Hosting.LeadsNow(ctx, want.Name)
	if err != nil {
		return want, fault(NobodyKnows)
	}
	if signed && !here {
		return want, fault(Signed)
	}
	records, err := s.cfg.Hosting.RecordsToBring(want.Name, w.Records)
	var refused *connect.Error
	if errors.As(err, &refused) {
		return want, &OrderError{Kind: NoPlace, Text: strings.TrimSuffix(refused.Message(), ".")}
	}
	want.Records = records
	return want, err
}
