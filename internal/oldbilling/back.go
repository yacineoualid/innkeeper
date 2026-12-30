// SPDX-License-Identifier: AGPL-3.0-only

package oldbilling

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	oldbillingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/oldbilling/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/customers"
	"github.com/yacineoualid/innkeeper/internal/hosting/suspend"
	"github.com/yacineoualid/innkeeper/internal/sales/form"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// The way back of one client (ADR-0071, decisions 24 and 25): as long as nothing has happened with them here.

// TakeOldClientBack implements the OldBillingService.
func (s *Service) TakeOldClientBack(ctx context.Context, req *oldbillingv1.TakeOldClientBackRequest) (*oldbillingv1.TakeOldClientBackResponse, error) {
	by, err := form.CallerOf(ctx)
	if err != nil {
		return nil, err
	}
	err = s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		if err := form.KeepOpen(ctx, q); err != nil {
			return err
		}
		seller, err := asked(ctx, q)
		if err != nil {
			return err
		}
		return s.back(ctx, tx, q, by, seller.ID, int64(min(req.GetNumber(), 1<<62)), s.now()) //nolint:gosec // cut off
	})
	if err != nil {
		return nil, s.fail(ctx, "take a client back", err)
	}
	return &oldbillingv1.TakeOldClientBackResponse{}, nil
}

func (s *Service) back(ctx context.Context, tx pgx.Tx, q *db.Queries, by form.Caller, seller uuid.UUID, client int64, now time.Time) error {
	row, err := q.LockOldClient(ctx, db.LockOldClientParams{SellerID: seller, Client: client})
	if store.IsNotFound(err) || err == nil && row.State != stateHere {
		return connect.NewError(connect.CodeNotFound, "this client is not here")
	}
	if err != nil {
		return err
	}
	if row.CustomerID == nil {
		return connect.NewError(connect.CodeFailedPrecondition, "the customer that they became was removed: there is nothing to take back")
	}
	org, err := q.LockCustomer(ctx, *row.CustomerID)
	if err != nil {
		return err
	}
	things, err := q.ListOldMoved(ctx, db.ListOldMovedParams{SellerID: seller, Client: client})
	if err != nil {
		return err
	}
	var subs []uuid.UUID
	var projects []wasProject
	hads := map[uuid.UUID]wasProject{}
	for _, t := range things {
		if t.Kind == "bill" || t.Waits != "" {
			continue
		}
		if t.SubscriptionID == nil {
			return happened(org.Name, "what they had was changed")
		}
		subs = append(subs, *t.SubscriptionID)
		if len(t.Was) > 0 {
			var was wasProject
			if err := json.Unmarshal(t.Was, &was); err != nil {
				return err
			}
			hads[*t.SubscriptionID] = was
			if !slices.ContainsFunc(projects, func(x wasProject) bool { return x.Project == was.Project }) {
				projects = append(projects, was)
			}
		}
	}
	if err := since(ctx, q, org, *row.CameAt, subs); err != nil {
		return err
	}
	if err := s.cfg.Billing.TakeOpeningsBack(ctx, q, org.ID, by.User, now); err != nil {
		return err
	}
	if err := q.NotStoppedAnyMore(ctx, org.ID); err != nil {
		return err
	}
	for _, id := range subs {
		// A domain goes with its contract.
		if err := q.UnsoldAgain(ctx, db.UnsoldAgainParams{SubscriptionID: id, Now: now}); err != nil {
			return err
		}
		if err := s.cfg.Sales.Unbring(ctx, tx, q, by, org, id, hads[id].Had, now); err != nil {
			return err
		}
	}
	for _, was := range projects {
		if err := s.giveBack(ctx, tx, q, by, was, org.ID, now); err != nil {
			return err
		}
	}
	if row.WayID != nil {
		if err := s.cfg.Billing.LeaveWay(ctx, q, org.ID, *row.WayID); err != nil {
			return err
		}
	}
	if row.MadeBuyer {
		if err := q.DeleteBuyer(ctx, db.DeleteBuyerParams{CustomerID: org.ID, Since: *row.CameAt}); err != nil {
			return err
		}
	}
	// First of all: what they can come back to is not the customer's any more, who may be gone below.
	if err := q.ForgetOldMoved(ctx, db.ForgetOldMovedParams{SellerID: seller, Client: client}); err != nil {
		return err
	}
	if err := q.OldClientWentBack(ctx, db.OldClientWentBackParams{SellerID: seller, Client: client}); err != nil {
		return err
	}
	if row.MadeCustomer {
		left, err := customers.WhatIsLeft(ctx, q, org.ID)
		if err != nil {
			return err
		}
		if !left.Nothing() {
			return happened(org.Name, "they have got something else here")
		}
		if err := customers.Close(ctx, q, org.ID); err != nil {
			return err
		}
		if err := by.Record(ctx, q, audit.ActionCustomerRemoved, "customer", org.ID, now, map[string]string{"name": org.Name}); err != nil {
			return err
		}
	}
	return by.Record(ctx, q, audit.ActionOldClientWentBack, "customer", org.ID, now, map[string]string{"customer": org.Name, "number": number(client), "to": itsName})
}

func happened(name string, what ...string) error {
	return connect.NewError(connect.CodeFailedPrecondition, name+" cannot go back: since they came, "+strings.Join(what, ", and ")+". End what they have here yourself")
}

// since sees that nothing has happened with a customer since they came.
func since(ctx context.Context, q *db.Queries, org db.Organization, came time.Time, brought []uuid.UUID) error {
	h, err := q.HappenedSinceCame(ctx, db.HappenedSinceCameParams{CustomerID: org.ID, Since: came, Brought: brought})
	if err != nil {
		return err
	}
	var what []string
	for _, x := range []struct {
		is   bool
		text string
	}{
		{h.Billed, "a bill was written"},
		{h.Paying, "somebody has begun to pay"},
		{h.Wrote, "they have written to you"},
		{h.CameIn, "somebody of them has signed in"},
		{h.Changed, "what they have was changed"},
		{h.HasCustomers, "they have customers of their own"},
		{h.Renewed, "a domain was renewed, or is about to be"},
	} {
		if x.is {
			what = append(what, x.text)
		}
	}
	if len(what) > 0 {
		return happened(org.Name, what...)
	}
	return nil
}

// giveBack has a project be whose it was, and look after it who did.
func (s *Service) giveBack(ctx context.Context, tx pgx.Tx, q *db.Queries, by form.Caller, was wasProject, from uuid.UUID, now time.Time) error {
	a, err := q.LockHostingAccount(ctx, was.Project)
	if store.IsNotFound(err) || err == nil && a.RemovedAt != nil {
		return nil // it is gone, and nobody can have it back
	}
	if err != nil {
		return err
	}
	if was.Customer == nil || *was.Customer != from {
		var to *db.Organization
		if was.Customer != nil {
			org, err := q.LockCustomer(ctx, *was.Customer)
			if err == nil {
				to = &org
			} else if !store.IsNotFound(err) {
				return err
			}
		}
		if err := s.cfg.Move(ctx, tx, q, &auth.Principal{UserID: by.User}, a.ID, to); err != nil {
			return with(a.Name, err)
		}
	}
	if was.Program == nil {
		return nil
	}
	n, err := q.GiveBackElsewhere(ctx, db.GiveBackElsewhereParams{ProjectID: a.ID, ProgramID: *was.Program, Number: was.Number, ClientNumber: was.Client, CreatedAt: was.Created, GivenAt: was.GivenAt, GivenBy: was.GivenBy})
	if err != nil || !was.Stopped {
		return err
	}
	kind := suspend.Elsewhere
	if n == 0 {
		kind = suspend.Staff // the itsName is gone, too
	}
	if _, err := s.cfg.Suspend(ctx, tx, q, a.ID, kind, was.Why, &by.User, now); err != nil {
		return err
	}
	if was.Instead != "" && was.Instead != kind {
		_, err = s.cfg.Suspend(ctx, tx, q, a.ID, was.Instead, "", &by.User, now)
	}
	return err
}
