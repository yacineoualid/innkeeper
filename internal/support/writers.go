// SPDX-License-Identifier: AGPL-3.0-only

package support

import (
	"context"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	supportv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/support/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/sales/form"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// maxWriters is to how many addresses without an account the answers in a ticket go.
const maxWriters = 10

// SetTicketCustomer implements the DeskService.
func (s *Service) SetTicketCustomer(ctx context.Context, req *supportv1.SetTicketCustomerRequest) (*supportv1.SetTicketCustomerResponse, error) {
	by, err := form.CallerOf(ctx)
	if err != nil {
		return nil, err
	}
	customer, err := uuid.Parse(req.GetCustomerId())
	if err != nil {
		return nil, form.Invalid("choose a customer")
	}
	err = s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		t, err := locked(ctx, q, req.GetId())
		if err != nil {
			return err
		}
		if t.CustomerID != nil {
			// The one before may have read it already.
			return connect.NewError(connect.CodeFailedPrecondition, "this ticket has a customer already")
		}
		c, err := q.GetCustomer(ctx, customer)
		if store.IsNotFound(err) {
			return form.Invalid("there is no such customer")
		} else if err != nil {
			return err
		}
		h, err := s.host(ctx, q, &customer)
		if err != nil {
			return err
		}
		if err := q.SetTicketOwner(ctx, db.SetTicketOwnerParams{ID: t.ID, CustomerID: customer, Language: h.Language}); err != nil {
			return err
		}
		// What those have written to whom the answers go, the customer reads from now on.
		writers, err := q.TicketWriters(ctx, t.ID)
		if err != nil {
			return err
		}
		for _, w := range writers {
			if err := q.ShowMessagesOf(ctx, db.ShowMessagesOfParams{TicketID: t.ID, Sender: w.Email}); err != nil {
				return err
			}
		}
		people, err := q.WritersToPeople(ctx, t.ID)
		if err != nil {
			return err
		}
		if len(people) > 0 {
			if err := q.SetTicketAskedBy(ctx, db.SetTicketAskedByParams{ID: t.ID, UserID: people[0].UserID}); err != nil {
				return err
			}
		}
		if c.ResellerID != nil {
			if err := s.goesTo(ctx, tx, q, t.ID, c); err != nil {
				return err
			}
		}
		return by.Record(ctx, q, audit.ActionTicketCustomerSet, "ticket", t.ID, s.cfg.Now(), map[string]string{"number": t.Number, "customer": customer.String()})
	})
	if err != nil {
		return nil, s.fail(ctx, "say whose a ticket is", err)
	}
	return &supportv1.SetTicketCustomerResponse{}, nil
}

// goesTo has a ticket go to the reseller who looks after its customer, and tells them.
func (s *Service) goesTo(ctx context.Context, tx pgx.Tx, q *db.Queries, id uuid.UUID, c db.Organization) error {
	t, err := q.LockTicket(ctx, id)
	if err != nil {
		return err
	}
	if err := arrives(ctx, q, &t); err != nil {
		return err
	}
	m, err := q.FirstTicketMessage(ctx, id)
	if err != nil || t.State == stateClosed {
		return err
	}
	return s.tellStaff(ctx, tx, q, news{ticket: t, isNew: true, customer: c.Name, name: m.Name, body: m.Body, sender: m.Sender})
}

// AddTicketWriter implements the DeskService.
func (s *Service) AddTicketWriter(ctx context.Context, req *supportv1.AddTicketWriterRequest) (*supportv1.AddTicketWriterResponse, error) {
	address, err := readAddress(req.GetAddress())
	if err != nil {
		return nil, err
	}
	err = s.store.Tx(ctx, func(q *db.Queries) error {
		t, err := locked(ctx, q, req.GetId())
		if err != nil {
			return err
		}
		if err := q.ShowMessagesOf(ctx, db.ShowMessagesOfParams{TicketID: t.ID, Sender: address}); err != nil {
			return err
		}
		// Somebody who reads the ticket in their panel stays one with an account.
		p, err := personAt(ctx, q, address, &t.ID)
		if err != nil {
			return err
		}
		name := ""
		if p != nil {
			if p.Reads {
				return q.AddTicketPerson(ctx, db.AddTicketPersonParams{TicketID: t.ID, UserID: p.ID})
			}
			name = p.Name
		}
		writers, err := q.TicketWriters(ctx, t.ID)
		if err != nil {
			return err
		}
		if len(writers) >= maxWriters {
			return connect.NewError(connect.CodeResourceExhausted, "ten addresses in a ticket are the most")
		}
		return q.AddTicketWriter(ctx, db.AddTicketWriterParams{TicketID: t.ID, Email: address, Name: name, Now: s.cfg.Now()})
	})
	if err != nil {
		return nil, s.fail(ctx, "add an address to a ticket", err)
	}
	return &supportv1.AddTicketWriterResponse{}, nil
}

// RemoveTicketWriter implements the DeskService.
func (s *Service) RemoveTicketWriter(ctx context.Context, req *supportv1.RemoveTicketWriterRequest) (*supportv1.RemoveTicketWriterResponse, error) {
	err := s.store.Tx(ctx, func(q *db.Queries) error {
		t, err := locked(ctx, q, req.GetId())
		if err != nil {
			return err
		}
		return q.RemoveTicketWriter(ctx, db.RemoveTicketWriterParams{TicketID: t.ID, Email: req.GetAddress()})
	})
	if err != nil {
		return nil, s.fail(ctx, "remove an address from a ticket", err)
	}
	return &supportv1.RemoveTicketWriterResponse{}, nil
}
