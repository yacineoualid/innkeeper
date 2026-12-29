// SPDX-License-Identifier: AGPL-3.0-only

// Package resellers is about customers who have customers (ADR-0068): who is one, and whose a customer
// is. What a reseller's people may do is in package auth, and where in package access.
package resellers

import (
	"context"
	"errors"
	"log/slog"
	"net/netip"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/timestamppb"

	brandv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/brand/v1"
	resellerv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/reseller/v1"
	"github.com/yacineoualid/innkeeper/gen/go/innkeeper/reseller/v1/resellerv1connect"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/customers"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// mostGiven is how many customers can be given to somebody at a time.
const mostGiven = 200

// Config configures the service.
type Config struct {
	// Now is the clock; nil means time.Now.
	Now func() time.Time
	// Brand has a customer belong to a brand, and its people with it, as brands.Service.Give does.
	Brand func(ctx context.Context, tx pgx.Tx, q *db.Queries, org db.Organization, to uuid.UUID) (*brandv1.NewPasskeys, error)
}

// Service serves innkeeper.reseller.v1.ResellerService.
type Service struct {
	store *store.Store
	cfg   Config
	log   *slog.Logger
}

var _ resellerv1connect.ResellerServiceHandler = (*Service)(nil)

// New returns the service.
func New(st *store.Store, cfg Config, log *slog.Logger) *Service {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	return &Service{store: st, cfg: cfg, log: log}
}

// Register adds the service to the web API's server.
func (s *Service) Register(server *connect.Server) {
	resellerv1connect.RegisterResellerServiceHandler(server, s)
}

var (
	errNoCustomer = connect.NewError(connect.CodeNotFound, "no customer has this ID")
	errNoReseller = connect.NewError(connect.CodeNotFound, "no reseller has this ID")
	errHasOne     = connect.NewError(connect.CodeFailedPrecondition, "a reseller looks after this customer: only your own customers can be resellers")
	errIsOne      = connect.NewError(connect.CodeAlreadyExists, "this customer is a reseller already")
	errHasThem    = connect.NewError(connect.CodeFailedPrecondition, "this reseller still has customers: give them to somebody else first")
	errTooMany    = connect.NewError(connect.CodeInvalidArgument, "choose between 1 and 200 customers")
)

func (s *Service) fail(ctx context.Context, doing string, err error) error {
	var known *connect.Error
	if errors.As(err, &known) {
		return err
	}
	s.log.ErrorContext(ctx, "could not "+doing, "error", err)
	return connect.NewError(connect.CodeInternal, "something went wrong; the control plane's log says what")
}

type caller struct {
	id uuid.UUID
	ip netip.Addr
}

func callerOf(ctx context.Context) (caller, error) {
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return caller{}, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	return caller{p.UserID, auth.PeerAddr(ctx)}, nil
}

func (s *Service) record(ctx context.Context, q *db.Queries, by caller, action string, customer uuid.UUID, details map[string]string) error {
	_, err := audit.Append(ctx, q, s.cfg.Now(), audit.Event{
		Action: action, ActorUserID: &by.id, ActorIP: &by.ip, TargetType: "customer", TargetID: customer.String(), Details: details,
	})
	return err
}

// ListResellers implements the ResellerService.
func (s *Service) ListResellers(ctx context.Context, _ *resellerv1.ListResellersRequest) (*resellerv1.ListResellersResponse, error) {
	rows, err := s.store.Queries().ListResellers(ctx)
	if err != nil {
		return nil, s.fail(ctx, "list the resellers", err)
	}
	out := &resellerv1.ListResellersResponse{}
	for _, r := range rows {
		out.Resellers = append(out.Resellers, &resellerv1.Reseller{Id: r.ID.String(), Name: r.Name, Since: timestamppb.New(r.Since), Customers: r.Customers, Projects: r.Projects})
	}
	return out, nil
}

// MakeReseller implements the ResellerService.
func (s *Service) MakeReseller(ctx context.Context, req *resellerv1.MakeResellerRequest) (*resellerv1.MakeResellerResponse, error) {
	by, err := callerOf(ctx)
	if err != nil {
		return nil, err
	}
	id, err := uuid.Parse(req.GetCustomerId())
	if err != nil {
		return nil, errNoCustomer
	}
	now := s.cfg.Now()
	var name string
	err = s.store.Tx(ctx, func(q *db.Queries) error {
		org, err := q.LockCustomer(ctx, id)
		if store.IsNotFound(err) {
			return errNoCustomer
		}
		if err != nil {
			return err
		}
		if org.ResellerID != nil {
			return errHasOne
		}
		if _, err := q.GetReseller(ctx, id); err == nil {
			return errIsOne
		} else if !store.IsNotFound(err) {
			return err
		}
		if err := q.InsertReseller(ctx, db.InsertResellerParams{ID: id, Now: now}); err != nil {
			return err
		}
		name = org.Name
		return s.record(ctx, q, by, audit.ActionResellerMade, id, map[string]string{"name": org.Name})
	})
	if err != nil {
		return nil, s.fail(ctx, "make a customer a reseller", err)
	}
	return &resellerv1.MakeResellerResponse{Reseller: &resellerv1.Reseller{Id: id.String(), Name: name, Since: timestamppb.New(now)}}, nil
}

// EndReseller implements the ResellerService.
func (s *Service) EndReseller(ctx context.Context, req *resellerv1.EndResellerRequest) (*resellerv1.EndResellerResponse, error) {
	by, err := callerOf(ctx)
	if err != nil {
		return nil, err
	}
	id, err := uuid.Parse(req.GetId())
	if err != nil {
		return nil, errNoReseller
	}
	err = s.store.Tx(ctx, func(q *db.Queries) error {
		// Whoever adds a customer holds the reseller's row until that is done.
		r, err := q.LockResellerToEnd(ctx, id)
		if store.IsNotFound(err) {
			return errNoReseller
		}
		if err != nil {
			return err
		}
		if n, err := q.CustomersOfReseller(ctx, id); err != nil {
			return err
		} else if n > 0 {
			return errHasThem
		}
		if _, err := q.DeleteReseller(ctx, id); err != nil {
			return err
		}
		return s.record(ctx, q, by, audit.ActionResellerEnded, id, map[string]string{"name": r.Name})
	})
	if err != nil {
		return nil, s.fail(ctx, "take back that a customer is a reseller", err)
	}
	return &resellerv1.EndResellerResponse{}, nil
}

// GiveCustomers implements the ResellerService. Each customer has a transaction of its own: one who
// stays does not hold up the others.
func (s *Service) GiveCustomers(ctx context.Context, req *resellerv1.GiveCustomersRequest) (*resellerv1.GiveCustomersResponse, error) {
	by, err := callerOf(ctx)
	if err != nil {
		return nil, err
	}
	if n := len(req.GetCustomerIds()); n == 0 || n > mostGiven {
		return nil, errTooMany
	}
	var to *uuid.UUID
	if req.GetResellerId() != "" {
		id, err := uuid.Parse(req.GetResellerId())
		if err != nil {
			return nil, errNoReseller
		}
		if _, err := s.store.Queries().GetReseller(ctx, id); store.IsNotFound(err) {
			return nil, errNoReseller
		} else if err != nil {
			return nil, s.fail(ctx, "give customers to somebody", err)
		}
		to = &id
	}
	out := &resellerv1.GiveCustomersResponse{}
	for _, raw := range req.GetCustomerIds() {
		one := &resellerv1.GivenCustomer{Id: raw}
		id, err := uuid.Parse(raw)
		if err != nil {
			err = errNoCustomer
		} else {
			err = s.give(ctx, by, id, to, one)
		}
		var known *connect.Error
		switch {
		case errors.As(err, &known):
			one.Problem, one.NewPasskeys = known.Message(), nil
		case err != nil:
			return nil, s.fail(ctx, "give customers to somebody", err)
		}
		out.Customers = append(out.Customers, one)
	}
	return out, nil
}

func (s *Service) give(ctx context.Context, by caller, id uuid.UUID, to *uuid.UUID, out *resellerv1.GivenCustomer) error {
	return s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		details := map[string]string{}
		var brand uuid.UUID
		if to != nil {
			r, err := q.LockReseller(ctx, *to)
			if store.IsNotFound(err) {
				return errNoReseller
			}
			if err != nil {
				return err
			}
			brand, details["to"] = r.BrandID, r.Name
		}
		org, err := q.LockCustomer(ctx, id)
		if store.IsNotFound(err) {
			return errNoCustomer
		}
		if err != nil {
			return err
		}
		out.Name, details["name"] = org.Name, org.Name
		if to == nil && org.ResellerID == nil || to != nil && org.ResellerID != nil && *org.ResellerID == *to {
			return nil // they have them already
		}
		if err := mayGo(ctx, q, org); err != nil {
			return err
		}
		if org.ResellerID != nil {
			was, err := q.GetReseller(ctx, *org.ResellerID)
			if err != nil {
				return err
			}
			details["from"] = was.Name
		}
		if to == nil {
			// The host knows them by the name that they know.
			brand = org.BrandID
		}
		// What one gave them, the other has not.
		if err := q.DeletePlaces(ctx, id); err != nil {
			return err
		}
		if err := q.SetResellerOfCustomer(ctx, db.SetResellerOfCustomerParams{ID: id, ResellerID: to}); store.IsUniqueViolation(err) {
			return connect.NewError(connect.CodeAlreadyExists, "another customer has this name there: rename one of them first")
		} else if err != nil {
			return err
		}
		if out.NewPasskeys, err = s.cfg.Brand(ctx, tx, q, org, brand); err != nil {
			return err
		}
		return s.record(ctx, q, by, audit.ActionResellerGiven, id, details)
	})
}

// mayGo says whether a customer can go to somebody else. What they have from whoever sells to them
// now is a contract with that one, and a contract does not change sides.
func mayGo(ctx context.Context, q *db.Queries, org db.Organization) error {
	if _, err := q.GetReseller(ctx, org.ID); err == nil {
		return connect.NewError(connect.CodeFailedPrecondition, "a reseller cannot have a reseller")
	} else if !store.IsNotFound(err) {
		return err
	}
	left, err := customers.WhatIsLeft(ctx, q, org.ID)
	if err != nil {
		return err
	}
	has := ""
	switch {
	case len(left.Products) > 0:
		has = "they still have products: end these first, and keep the projects"
	case len(left.Orders) > 0:
		has = "an order of theirs is not done: see to it under Sales first"
	case left.Bills:
		has = "they have open bills, or credit: settle that first"
	default:
		sold, err := q.CustomerSoldElsewhere(ctx, org.ID)
		if err != nil {
			return err
		}
		if sold != "" {
			has = "their project " + sold + " is sold in another program: take it back from that first, under Programs"
		}
	}
	if has != "" {
		return connect.NewError(connect.CodeFailedPrecondition, has)
	}
	return nil
}
