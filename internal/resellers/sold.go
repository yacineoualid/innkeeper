// SPDX-License-Identifier: AGPL-3.0-only

package resellers

import (
	"context"
	"fmt"
	"net/netip"
	"slices"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/hosting/suspend"
	"github.com/yacineoualid/innkeeper/internal/plans"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// A product can be a plan for resellers (ADR-0068, decision 16): whoever has it is a reseller with that
// plan, and stops being one with it.

var (
	errSoldTwice  = connect.NewError(connect.CodeFailedPrecondition, "they are a reseller by another product already: change that one")
	errSold       = connect.NewError(connect.CodeFailedPrecondition, "they are a reseller by a product: change or end that, under What they have")
	errPlanIsSold = connect.NewError(connect.CodeFailedPrecondition, "a product comes with this plan: remove that first, or give it another one")
)

// Sold is a customer who has a product with a plan for resellers from now on, and who gave it to them: nil
// for Innkeeper itself.
type Sold struct {
	Customer           db.Organization
	Plan, Subscription uuid.UUID
	By                 *uuid.UUID
	IP                 *netip.Addr
}

// MaySell says no to a second product with a plan for resellers for somebody. The caller holds the customer.
func (s *Service) MaySell(ctx context.Context, q *db.Queries, customer db.Organization) error {
	if customer.ResellerID != nil {
		return errHasOne
	}
	living, err := q.ResellerHasProduct(ctx, customer.ID)
	if err == nil && living {
		err = errSoldTwice
	}
	return err
}

// Sell makes a customer a reseller by a product, or gives one the plan that comes with it. The caller holds
// the customer, and has asked MaySell.
func (s *Service) Sell(ctx context.Context, tx pgx.Tx, q *db.Queries, w Sold, now time.Time) error {
	plan, err := q.KeepResellerPlan(ctx, w.Plan)
	if err != nil {
		return fmt.Errorf("read the plan of a product for resellers: %w", err)
	}
	details := map[string]string{"name": w.Customer.Name, "plan": plan.Name, "by": "product"}
	action, id := audit.ActionResellerMade, w.Customer.ID
	switch _, err := q.LockResellerToCount(ctx, id); {
	case store.IsNotFound(err):
		if err := q.InsertReseller(ctx, db.InsertResellerParams{ID: id, PlanID: plan.ID, Now: now}); err != nil {
			return err
		}
	case err != nil:
		return err
	default:
		was, err := plans.NumbersOf(ctx, q, id, false)
		if err != nil {
			return err
		}
		if action = audit.ActionResellerPlan; was.Plan != nil {
			details["was"] = was.Plan.Name
		}
		if was.Plan == nil || was.Plan.ID != plan.ID {
			if err := q.SetPlanOfReseller(ctx, db.SetPlanOfResellerParams{ID: id, PlanID: plan.ID}); err != nil {
				return err
			}
			if err := s.applyTo(ctx, tx, q, id); err != nil {
				return err
			}
		}
	}
	if err := q.SetProductOfReseller(ctx, db.SetProductOfResellerParams{ID: id, SubscriptionID: &w.Subscription}); err != nil {
		return err
	}
	if _, err := audit.Append(ctx, q, now, audit.Event{Action: action, ActorUserID: w.By, ActorIP: w.IP, TargetType: "customer", TargetID: id.String(), Details: details}); err != nil {
		return err
	}
	// One whose product had ended begins again.
	return s.StopFor(ctx, tx, q, id, StopEnded, "", now)
}

// Unsell is about a product that has ended by which somebody was a reseller. Without customers, they are none
// any more. With some, they change nothing until these are somebody else's, and the staff hear of it. The
// caller holds the customer. It returns how many customers there are.
func (s *Service) Unsell(ctx context.Context, tx pgx.Tx, q *db.Queries, w Sold, now time.Time) (int64, error) {
	by, err := q.ProductOfReseller(ctx, w.Customer.ID)
	if store.IsNotFound(err) || err == nil && (by == nil || *by != w.Subscription) {
		return 0, nil // they are one by something else, or none
	}
	if err != nil {
		return 0, err
	}
	r, err := q.LockResellerToEnd(ctx, w.Customer.ID)
	if err != nil {
		return 0, err
	}
	n, err := q.CustomersOfReseller(ctx, r.OrganizationID)
	if err != nil {
		return 0, err
	}
	selling, err := q.SellsToSomebody(ctx, r.OrganizationID)
	if err != nil {
		return 0, err
	}
	if n == 0 && !selling {
		if err := noMore(ctx, q, r.OrganizationID, now); err != nil {
			return 0, err
		}
		_, err := audit.Append(ctx, q, now, audit.Event{Action: audit.ActionResellerEnded, ActorUserID: w.By, ActorIP: w.IP, TargetType: "customer", TargetID: r.OrganizationID.String(), Details: map[string]string{"name": r.Name}})
		return 0, err
	}
	if err := q.SetProductOfReseller(ctx, db.SetProductOfResellerParams{ID: r.OrganizationID}); err != nil {
		return n, err
	}
	if err := s.StopFor(ctx, tx, q, r.OrganizationID, StopEnded, endedReason, now); err != nil || s.cfg.Tell == nil {
		return n, err
	}
	has := fmt.Sprintf("%d customers", n)
	switch n {
	case 0:
		has = "somebody who is ordering from them"
	case 1:
		has = "a customer"
	}
	return n, s.cfg.Tell(ctx, tx, q, "Innkeeper: "+r.Name+" is no reseller any more, and still has "+has,
		fmt.Sprintf("The product by which %s was a reseller has ended. They still have %s. The projects go on, and %s can change nothing any more.\n\nSay who looks after these customers now: you, or another reseller. You choose them in the list of customers:\n\n%s/console/customers\n", r.Name, has, r.Name, s.cfg.PublicURL))
}

// SuspendBelow suspends what a reseller's customers have, for as long as something stops the reseller: a
// stolen card has paid for it. It is for new ones, who have little.
func (s *Service) SuspendBelow(ctx context.Context, tx pgx.Tx, q *db.Queries, reseller uuid.UUID, reason string, now time.Time) error {
	below, err := q.ProjectsBelow(ctx, db.ProjectsBelowParams{ResellerID: reseller})
	if err != nil {
		return err
	}
	return s.setAbove(ctx, tx, q, below, reason, now)
}

func (s *Service) setAbove(ctx context.Context, tx pgx.Tx, q *db.Queries, projects []uuid.UUID, reason string, now time.Time) error {
	if s.cfg.Suspend == nil {
		return nil
	}
	for _, id := range projects {
		if _, err := q.LockHostingAccount(ctx, id); err != nil {
			return err
		}
		if _, err := s.cfg.Suspend(ctx, tx, q, id, suspend.Above, reason, nil, now); err != nil {
			return err
		}
	}
	return nil
}

// endedReason is what the people of a reseller read whose product has ended.
const endedReason = "Your contract as a reseller has ended. The projects of your customers go on for now. Talk to your host about who looks after them."

// StopFor stops a reseller for something that Innkeeper sees itself, or without a reason lets them go on. Once
// nothing stops them any more, what was suspended because of them goes on, too.
func (s *Service) StopFor(ctx context.Context, tx pgx.Tx, q *db.Queries, reseller uuid.UUID, stop Stop, reason string, now time.Time) error {
	was, err := q.ListResellerStops(ctx, reseller)
	if err != nil {
		return err
	}
	if stands := slices.ContainsFunc(was, func(w db.ListResellerStopsRow) bool { return Stop(w.Kind) == stop }); stands == (reason != "") {
		return nil
	}
	free, err := s.SetStopped(ctx, q, reseller, Because{Stop: stop, Reason: reason}, now)
	if err != nil || !free || reason != "" {
		return err
	}
	below, err := q.ProjectsBelow(ctx, db.ProjectsBelowParams{ResellerID: reseller, Stopped: true})
	if err != nil {
		return err
	}
	return s.setAbove(ctx, tx, q, below, "", now)
}
