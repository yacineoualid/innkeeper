// SPDX-License-Identifier: AGPL-3.0-only

package billing

import (
	"context"
	"errors"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/yacineoualid/innkeeper/internal/billing/paper"
	"github.com/yacineoualid/innkeeper/internal/brands"
	"github.com/yacineoualid/innkeeper/internal/hosting/suspend"
	"github.com/yacineoualid/innkeeper/internal/sales/form"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// TakeOver ends today what a customer has from the reseller who sells to them, as somebody else looks after them
// from now on, at another brand (ADR-0069, decision 20). Their websites go on without a contract. What is billed
// already stays as it is: whether the reseller gives a part of it back is between these two, and nobody writes
// papers in the reseller's name. The caller holds the customer, whose projects are these.
func (s *Service) TakeOver(ctx context.Context, tx pgx.Tx, q *db.Queries, org db.Organization, projects []uuid.UUID, brand uuid.UUID, by form.Caller) error {
	h, err := s.having(ctx, q, org)
	if c := connect.CodeOf(err); err != nil && c != connect.CodeFailedPrecondition && c != connect.CodeNotFound {
		return err
	}
	if err == nil {
		if len(h.all) > 0 {
			x := end{on: &h.today, how: howStaff, by: &by, keepProject: true, keepMoney: true, silent: true}
			if err := s.endNow(ctx, tx, q, h, h.all, &x); err != nil {
				return err
			}
		}
		next, err := q.SellerOfBrand(ctx, brand)
		if err != nil {
			return err
		}
		if next, err = brands.Seller(ctx, q, next, brand); err != nil {
			return err
		}
		letter := paper.TakenOver{Language: languageOf(h.deal, h.set), Was: hostName(h.deal.Seller), Host: hostName(next)}
		for _, r := range h.all {
			letter.What = append(letter.What, describe(r))
		}
		subject, text := letter.Letter()
		if _, err := s.write(ctx, tx, q, org.ID, subject, text); err != nil {
			return err
		}
	}
	// Whoever comes next decides about what a bank said of their card.
	if err := errors.Join(q.WarningsToReseller(ctx, projects), q.ForgetWarnings(ctx, projects)); err != nil || s.cfg.Suspend == nil {
		return err
	}
	// No bill of the reseller's keeps their websites from going on, also none that they wrote in another program.
	for _, p := range projects {
		for _, kind := range []suspend.Kind{suspend.Unpaid, suspend.Ended, suspend.Elsewhere} {
			if _, err := s.cfg.Suspend(ctx, tx, q, p, kind, "", &by.User, s.now()); err != nil {
				return err
			}
		}
	}
	return nil
}
