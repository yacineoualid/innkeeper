// SPDX-License-Identifier: AGPL-3.0-only

package customers

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/timestamppb"

	customerv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/customer/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/hosting/suspend"
	"github.com/yacineoualid/innkeeper/internal/plans"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// Who comes through the shop is new for a while (ADR-0052, decisions 9 and 10). What is less for
// them is worked out in package plans.

// growEvery is how often Innkeeper looks who is not new any more.
const growEvery = 10 * time.Minute

// SetCustomerKnown implements the CustomerService.
func (s *Service) SetCustomerKnown(ctx context.Context, req *customerv1.SetCustomerKnownRequest) (*customerv1.SetCustomerKnownResponse, error) {
	by, err := callerOf(ctx)
	if err != nil {
		return nil, err
	}
	id, err := uuid.Parse(req.GetId())
	if err != nil {
		return nil, errNoCustomer
	}
	out := &customerv1.Customer{Id: id.String()}
	err = s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		org, err := q.LockCustomer(ctx, id)
		if store.IsNotFound(err) {
			return errNoCustomer
		}
		if err != nil {
			return err
		}
		out.Name, out.CreatedAt, out.BrandId = org.Name, timestamppb.New(org.CreatedAt), org.BrandID.String()
		p := db.SetCustomerNewParams{ID: id}
		if !req.GetKnown() {
			until := s.cfg.Now().Add(suspend.NewFor)
			p.Until, out.NewUntil = &until, timestamppb.New(until)
		} else if org.NewUntil == nil {
			return nil // somebody was faster
		}
		if err := q.SetCustomerNew(ctx, p); err != nil {
			return err
		}
		action := audit.ActionCustomerKnown
		if !req.GetKnown() {
			action = audit.ActionCustomerNew
		}
		if err := s.record(ctx, q, by, action, "customer", id, map[string]string{"name": org.Name}); err != nil {
			return err
		}
		if (org.NewUntil == nil) == (p.Until == nil) {
			return nil // it is only longer
		}
		return s.projectsChanged(ctx, tx, q, id)
	})
	if err != nil {
		return nil, s.fail(ctx, "say whether a customer is known", err)
	}
	return &customerv1.SetCustomerKnownResponse{Customer: out}, nil
}

// projectsChanged has the servers of a customer's projects learn what they may have now, and of those of a
// reseller's customers, who are new as long as the reseller is.
func (s *Service) projectsChanged(ctx context.Context, tx pgx.Tx, q *db.Queries, customer uuid.UUID) error {
	projects, err := q.LiveProjectsOfCustomer(ctx, &customer)
	if err != nil {
		return err
	}
	below, err := q.ProjectsOfReseller(ctx, customer)
	if err != nil {
		return err
	}
	for _, p := range append(projects, below...) {
		if err := s.projectChanged(ctx, tx, q, p); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) projectChanged(ctx context.Context, tx pgx.Tx, q *db.Queries, project uuid.UUID) error {
	if err := plans.Apply(ctx, q, project, s.cfg.Now()); err != nil {
		return err
	}
	return s.cfg.ProjectChanged(ctx, tx, project)
}

// Run looks until ctx ends who is not new any more.
func (s *Service) Run(ctx context.Context) {
	for {
		if err := s.GrowUp(ctx); err != nil && ctx.Err() == nil {
			s.log.ErrorContext(ctx, "look who is not new any more", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(growEvery):
		}
	}
}

// GrowUp ends the first time of those who have been here long enough, and with whom nothing was
// wrong.
func (s *Service) GrowUp(ctx context.Context) error {
	for {
		n := 0
		err := s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
			grown, err := q.LockGrownUp(ctx, s.cfg.Now())
			if err != nil {
				return err
			}
			n = len(grown)
			var failed []error
			for _, org := range grown {
				if err := q.SetCustomerNew(ctx, db.SetCustomerNewParams{ID: org.ID}); err != nil {
					return err
				}
				if _, err := audit.Append(ctx, q, s.cfg.Now(), audit.Event{Action: audit.ActionCustomerKnown, TargetType: "customer", TargetID: org.ID.String(), Details: map[string]string{"name": org.Name, "by": "time"}}); err != nil {
					return err
				}
				failed = append(failed, s.projectsChanged(ctx, tx, q, org.ID))
			}
			return errors.Join(failed...)
		})
		if err != nil || n == 0 {
			return err
		}
	}
}
