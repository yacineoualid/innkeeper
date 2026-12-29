// SPDX-License-Identifier: AGPL-3.0-only

package customers

import (
	"context"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	customerv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/customer/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// Staff look at the panel as a customer sees it (ADR-0034, decisions 17 and
// 18). What a look allows is in package auth: here is how one begins and ends,
// and what the customer reads of it.

const (
	// lookFor is how long a look lasts, if nobody ends it before.
	lookFor = time.Hour
	// looksKept is how long customers see that somebody looked. The audit log
	// has it for good.
	looksKept = 90 * 24 * time.Hour

	minReason, maxReason = 3, 200
)

var errReason = connect.NewError(connect.CodeInvalidArgument, "say why, in 3 to 200 characters: the customer can read it")

func checkReason(s string) (string, error) {
	s = strings.TrimSpace(s)
	if n := utf8.RuneCountInString(s); !utf8.ValidString(s) || n < minReason || n > maxReason ||
		strings.ContainsFunc(s, func(r rune) bool { return !unicode.IsPrint(r) }) {
		return "", errReason
	}
	return s, nil
}

// BeginLook implements the CustomerService.
func (s *Service) BeginLook(ctx context.Context, req *customerv1.BeginLookRequest) (*customerv1.BeginLookResponse, error) {
	by, err := callerOf(ctx)
	if err != nil {
		return nil, err
	}
	reason, err := checkReason(req.GetReason())
	if err != nil {
		return nil, err
	}
	out, err := s.look(ctx, by, req.GetCustomerId(), nil, reason, lookFor)
	if err == nil && s.cfg.Face != nil {
		var id uuid.UUID
		if id, err = uuid.Parse(req.GetCustomerId()); err == nil {
			out.Face, err = s.cfg.Face(ctx, s.store.Queries(), id)
		}
	}
	if err != nil {
		return nil, s.fail(ctx, "begin to look as a customer", err)
	}
	return &customerv1.BeginLookResponse{Look: out}, nil
}

// LookAt begins a look for whoever calls, for something that Innkeeper does for them, and
// returns its ID. With a project, it is a look at that one only, as somebody sees it who is let
// into no other. End it with EndLook. The customer reads of it, as of every look.
func (s *Service) LookAt(ctx context.Context, customer uuid.UUID, project *uuid.UUID, reason string, atMost time.Duration) (string, error) {
	by, err := callerOf(ctx)
	if err != nil {
		return "", err
	}
	if reason, err = checkReason(reason); err != nil {
		return "", err
	}
	out, err := s.look(ctx, by, customer.String(), project, reason, atMost)
	return out.GetId(), err
}

func (s *Service) look(ctx context.Context, by caller, customer string, project *uuid.UUID, reason string, atMost time.Duration) (*customerv1.Look, error) {
	now := s.cfg.Now()
	out := &customerv1.Look{Name: by.Name, Reason: reason, BeganAt: timestamppb.New(now), EndsAt: timestamppb.New(now.Add(atMost))}
	err := s.store.Tx(ctx, func(q *db.Queries) error {
		org, err := lockCustomer(ctx, q, customer)
		if err != nil {
			return err
		}
		if err := q.DeleteOldLooks(ctx, now.Add(-looksKept)); err != nil {
			return err
		}
		id, err := q.BeginLook(ctx, db.BeginLookParams{
			CustomerID: org.ID, ProjectID: project, UserID: &by.UserID, UserName: by.Name, SessionID: by.SessionID, Reason: reason, Now: now, EndsAt: now.Add(atMost),
		})
		if err != nil {
			return err
		}
		out.Id = id.String()
		return s.record(ctx, q, by, audit.ActionLookBegan, "customer", org.ID, map[string]string{"name": org.Name, "reason": reason})
	})
	return out, err
}

// EndLook implements the CustomerService.
func (s *Service) EndLook(ctx context.Context, req *customerv1.EndLookRequest) (*customerv1.EndLookResponse, error) {
	by, err := callerOf(ctx)
	if err != nil {
		return nil, err
	}
	id, err := uuid.Parse(req.GetId())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, "the look's ID is not valid")
	}
	err = s.store.Tx(ctx, func(q *db.Queries) error {
		customer, err := q.EndLook(ctx, db.EndLookParams{ID: id, UserID: &by.UserID, Now: s.cfg.Now()})
		if store.IsNotFound(err) {
			return nil // it is over already
		}
		if err != nil {
			return err
		}
		return s.record(ctx, q, by, audit.ActionLookEnded, "customer", customer, nil)
	})
	if err != nil {
		return nil, s.fail(ctx, "end a look", err)
	}
	return &customerv1.EndLookResponse{}, nil
}

// ListLooks implements the PeopleService.
func (s *Service) ListLooks(ctx context.Context, req *customerv1.ListLooksRequest) (*customerv1.ListLooksResponse, error) {
	q := s.store.Queries()
	at, err := where(ctx, q, req.GetCustomerId(), "", false)
	if err != nil {
		return nil, s.fail(ctx, "read a customer", err)
	}
	rows, err := q.ListLooks(ctx, db.ListLooksParams{CustomerID: at.org.ID, Since: s.cfg.Now().Add(-looksKept)})
	if err != nil {
		return nil, s.fail(ctx, "list who looked", err)
	}
	out := &customerv1.ListLooksResponse{}
	for _, r := range rows {
		out.Looks = append(out.Looks, &customerv1.Look{
			Id: r.ID.String(), Name: r.UserName, Reason: r.Reason, BeganAt: timestamppb.New(r.BeganAt), EndsAt: timestamppb.New(r.EndsAt),
		})
	}
	return out, nil
}
