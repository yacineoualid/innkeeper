// SPDX-License-Identifier: AGPL-3.0-only

package shop

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/identity"
	"github.com/yacineoualid/innkeeper/internal/jobs"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// corrected goes on with an address that somebody had mistyped in their order (ADR-0051,
// decision 20): their bills go to the right one from now on, and what they never got is sent
// again: the confirmation, which the law wants them to have, and the bill. Whoever changes an
// address that was theirs says under Billing details where their bills go.
func (s *Service) corrected(ctx context.Context, e jobs.Event) error {
	if e.Data[identity.AddressWasTheirs] != "" {
		return nil
	}
	user, err := uuid.Parse(e.Subject)
	if err != nil {
		return jobs.GiveUp(err)
	}
	return s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		u, err := q.GetUser(ctx, user)
		if store.IsNotFound(err) {
			return nil
		}
		if err != nil {
			return err
		}
		now, before := s.now(), e.Data[identity.AddressBefore]
		orders, err := q.CorrectAddress(ctx, db.CorrectAddressParams{UserID: user, Before: before, Email: u.Email, Now: now})
		if err != nil {
			return err
		}
		for _, o := range orders {
			if _, err := audit.Append(ctx, q, now, audit.Event{
				Action: audit.ActionBuyerSaved, ActorUserID: &user, TargetType: "customer", TargetID: o.CustomerID.String(),
				Details: map[string]string{"customer": o.Customer, "email": u.Email, "order": o.Number},
			}); err != nil {
				return err
			}
			if err := q.ConfirmOrderAgain(ctx, o.ID); err != nil {
				return err
			}
			if err := s.cfg.Publish(ctx, tx, jobs.Event{Type: eventAccepted, Subject: o.ID.String()}); err != nil {
				return err
			}
			if err := s.cfg.Billing.SendOrderBill(ctx, tx, q, o.InvoiceID); err != nil {
				return err
			}
		}
		return nil
	})
}
