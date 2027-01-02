// SPDX-License-Identifier: AGPL-3.0-only

package customers

import (
	"context"

	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	customerv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/customer/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/sales/form"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// mostNote is how long a note on a customer can be.
const mostNote = 2000

// sideOf says whose note somebody reads and writes: that of the host's staff (nil), or that of the reseller who looks
// after the customer. Who may ask at all was looked at before.
func sideOf(by caller, customer db.Organization) *uuid.UUID {
	if by.Role != "" {
		return nil
	}
	return customer.ResellerID
}

// ReadCustomerNote implements the CustomerService.
func (s *Service) ReadCustomerNote(ctx context.Context, req *customerv1.ReadCustomerNoteRequest) (*customerv1.ReadCustomerNoteResponse, error) {
	by, err := callerOf(ctx)
	if err != nil {
		return nil, err
	}
	id, err := uuid.Parse(req.GetCustomerId())
	if err != nil {
		return nil, errNoCustomer
	}
	q := s.store.Queries()
	org, err := q.GetCustomer(ctx, id)
	if store.IsNotFound(err) {
		return nil, errNoCustomer
	}
	if err != nil {
		return nil, s.fail(ctx, "read the note on a customer", err)
	}
	note, err := readNote(ctx, q, org.ID, sideOf(by, org))
	if err != nil {
		return nil, s.fail(ctx, "read the note on a customer", err)
	}
	return &customerv1.ReadCustomerNoteResponse{Note: note}, nil
}

func readNote(ctx context.Context, q *db.Queries, customer uuid.UUID, side *uuid.UUID) (*customerv1.CustomerNote, error) {
	row, err := q.ReadCustomerNote(ctx, db.ReadCustomerNoteParams{CustomerID: customer, ResellerID: side})
	if store.IsNotFound(err) {
		return &customerv1.CustomerNote{}, nil
	}
	if err != nil {
		return nil, err
	}
	return &customerv1.CustomerNote{Text: row.Body, Name: row.Writer, At: timestamppb.New(row.WrittenAt)}, nil
}

// SaveCustomerNote implements the CustomerService. The log says that somebody changed it, and not what it says: it is
// about a person, and has to be gone when it is deleted.
func (s *Service) SaveCustomerNote(ctx context.Context, req *customerv1.SaveCustomerNoteRequest) (*customerv1.SaveCustomerNoteResponse, error) {
	by, err := callerOf(ctx)
	if err != nil {
		return nil, err
	}
	text, err := form.Paragraphs("the note", req.GetText(), mostNote)
	if err != nil {
		return nil, err
	}
	out := &customerv1.SaveCustomerNoteResponse{}
	err = s.store.Tx(ctx, func(q *db.Queries) error {
		org, err := lockCustomer(ctx, q, req.GetCustomerId())
		if err != nil {
			return err
		}
		side := sideOf(by, org)
		was, err := readNote(ctx, q, org.ID, side)
		if err != nil {
			return err
		}
		if out.Note = was; was.GetText() == text {
			return nil
		}
		if text == "" {
			_, err = q.DeleteCustomerNote(ctx, db.DeleteCustomerNoteParams{CustomerID: org.ID, ResellerID: side})
		} else {
			err = q.SaveCustomerNote(ctx, db.SaveCustomerNoteParams{CustomerID: org.ID, ResellerID: side, Body: text, WrittenBy: &by.UserID, Now: s.cfg.Now()})
		}
		if err != nil {
			return err
		}
		if out.Note, err = readNote(ctx, q, org.ID, side); err != nil {
			return err
		}
		return s.record(ctx, q, by, audit.ActionCustomerNoted, "customer", org.ID, nil)
	})
	if err != nil {
		return nil, s.fail(ctx, "change the note on a customer", err)
	}
	return out, nil
}
