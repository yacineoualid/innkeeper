// SPDX-License-Identifier: AGPL-3.0-only

package support

import (
	"context"
	"errors"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	supportv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/support/v1"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/plans"
	"github.com/yacineoualid/innkeeper/internal/sales/form"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// A ticket goes to whoever looks after the customer (ADR-0068, decision 19): a reseller's people answer what
// the reseller's customers ask. The staff read that, and are not counted on. If the customer goes to somebody
// else, so does what is not closed, without the notes.

const (
	deskHost      = "host"
	deskResellers = "resellers"
)

var (
	errTheyAnswer = connect.NewError(connect.CodeFailedPrecondition, "a reseller looks after this customer, and answers here. Write to the reseller, or take the customer over")
	errNotInTeam  = form.Invalid("this person does not answer tickets for this reseller")
	errNotPassed  = connect.NewError(connect.CodeFailedPrecondition, "you are the host: there is nobody to pass this on to")
)

// answers says no to the staff in a ticket that a reseller's people answer: two who answer know nothing of
// each other.
func answers(ctx context.Context, t db.Ticket) error {
	if t.ResellerID != nil && !plans.Held(ctx) {
		return errTheyAnswer
	}
	return nil
}

// desk is whose tickets somebody lists.
func desk(ctx context.Context, q *db.Queries, req *supportv1.ListTicketsRequest) (at string, reseller *uuid.UUID, err error) {
	if req.GetResellerId() != "" {
		id, err := uuid.Parse(req.GetResellerId())
		return "", &id, err
	}
	switch {
	case plans.Held(ctx):
		// They have named a customer of theirs.
		c, err := parseID(req.GetCustomerId())
		if err != nil {
			return "", nil, err
		}
		if reseller, err = plans.Reseller(ctx, q, c); err == nil && reseller == nil {
			err = errNoTicket
		}
		return "", reseller, err
	case req.GetOfResellers():
		return deskResellers, nil, nil
	case req.GetCustomerId() != "":
		return "", nil, nil
	}
	return deskHost, nil, nil
}

func parseID(raw string) (*uuid.UUID, error) {
	if raw == "" {
		return nil, nil
	}
	id, err := uuid.Parse(raw)
	if err != nil {
		return nil, errNotYours
	}
	return &id, nil
}

// arrives has a ticket go to whoever looks after its customer now, if that changed while it was closed.
func arrives(ctx context.Context, q *db.Queries, t *db.Ticket) error {
	if t.CustomerID == nil {
		return nil
	}
	moved, err := q.TicketsGoAlong(ctx, db.TicketsGoAlongParams{CustomerID: *t.CustomerID, ID: &t.ID})
	if err != nil || len(moved) == 0 {
		return err
	}
	*t, err = q.LockTicket(ctx, t.ID)
	return err
}

// beyond adds to a ticket what only matters with resellers.
func beyond(ctx context.Context, q *db.Queries, t db.Ticket, out *supportv1.ReadTicketResponse) error {
	if t.ResellerID != nil {
		people, err := q.PeopleOfReseller(ctx, *t.ResellerID)
		if err != nil {
			return err
		}
		for _, p := range people {
			if auth.ResellerCan(p.Role, auth.PermSupportAnswer) {
				out.Takers = append(out.Takers, &supportv1.TicketTaker{UserId: p.ID.String(), Name: p.Name})
			}
		}
		passed, err := q.PassedOn(ctx, t.ID)
		if err != nil {
			return err
		}
		for _, p := range passed {
			out.PassedOn = append(out.PassedOn, &supportv1.PassedTicket{Id: p.ID.String(), Number: p.Number, State: keyOf(states, p.State)})
		}
	}
	if t.PassedFrom == nil {
		return nil
	}
	from, err := q.PassedFrom(ctx, t.ID)
	if store.IsNotFound(err) {
		return nil
	}
	out.PassedFrom = &supportv1.TicketName{Id: from.ID.String(), Number: from.Number}
	return err
}

// inTeam reports whether somebody answers tickets for a reseller, or with nil for the host.
func inTeam(ctx context.Context, q *db.Queries, reseller *uuid.UUID, user uuid.UUID) error {
	if reseller == nil {
		row, err := q.HostRoleOf(ctx, user)
		if err != nil && !store.IsNotFound(err) {
			return err
		}
		if !(&auth.Principal{Role: row.Role}).Can(auth.PermSupportAnswer) {
			return errNotStaff
		}
		return nil
	}
	role, err := q.RoleInReseller(ctx, db.RoleInResellerParams{ResellerID: *reseller, UserID: user})
	if store.IsNotFound(err) || err == nil && !auth.ResellerCan(role, auth.PermSupportAnswer) {
		return errNotInTeam
	}
	return err
}

// PassTicketOn implements the DeskService (ADR-0068, decision 20).
func (s *Service) PassTicketOn(ctx context.Context, req *supportv1.PassTicketOnRequest) (*supportv1.PassTicketOnResponse, error) {
	p, _, err := staffMember(ctx)
	if err != nil {
		return nil, err
	}
	a := asks{files: req.GetFileIds()}
	if a.row.Topic, err = topicOf(req.GetTopic()); err != nil {
		return nil, err
	}
	if a.row.Subject, err = form.Line("a subject", req.GetSubject(), 1, maxSubject); err != nil {
		return nil, err
	}
	if a.body, err = readText(req.GetText()); err != nil {
		return nil, err
	}
	out := &supportv1.PassTicketOnResponse{}
	err = s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		t, err := locked(ctx, q, req.GetId())
		if err != nil {
			return err
		}
		if t.ResellerID == nil {
			return errNotPassed
		}
		set, err := settingsOf(ctx, q)
		if err != nil {
			return err
		}
		if !set.Offered {
			return errNotOffered
		}
		if ok, _ := s.writes.AllowPerson(p.UserID); !ok {
			return errOften
		}
		a.row.CustomerID, a.row.ProjectID, a.row.About, a.row.PassedFrom = t.ResellerID, t.ProjectID, t.About, &t.ID
		made, err := s.asked(ctx, tx, q, a, p)
		out.Id, out.Number = made.ID.String(), made.Number
		return errors.Join(err, q.SetTicketChanged(ctx, db.SetTicketChangedParams{ID: t.ID, Now: s.cfg.Now()}))
	})
	if err != nil {
		return nil, s.fail(ctx, "pass a ticket on", err)
	}
	return out, nil
}
