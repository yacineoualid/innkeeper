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
	"github.com/yacineoualid/innkeeper/internal/hosting/suspend"
	"github.com/yacineoualid/innkeeper/internal/plans"
	"github.com/yacineoualid/innkeeper/internal/programs"
	"github.com/yacineoualid/innkeeper/internal/sales/form"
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
	// Apply has projects learn what they may have by now, as plans.Service.ApplyTo does.
	Apply func(ctx context.Context, tx pgx.Tx, q *db.Queries, projects []uuid.UUID, now time.Time) error
	// Move gives a project to a customer, whom the transaction holds, as customers.Service.Move does.
	Move func(ctx context.Context, tx pgx.Tx, q *db.Queries, by *auth.Principal, project uuid.UUID, to *db.Organization) error
	// TakeOver ends what a customer has from the reseller who sells to them, whose projects are these, as they go
	// to somebody else, at another brand. billing.Service.TakeOver does so.
	TakeOver func(ctx context.Context, tx pgx.Tx, q *db.Queries, org db.Organization, projects []uuid.UUID, brand uuid.UUID, by form.Caller) error
	// Suspend gives a project a reason to be suspended, or without a text takes it away, as
	// hosting.Service.Suspend does.
	Suspend func(ctx context.Context, tx pgx.Tx, q *db.Queries, project uuid.UUID, kind suspend.Kind, reason string, by *uuid.UUID, now time.Time) (bool, error)
	// Tell has an email sent to those of the staff who look after sales. PublicURL is for links in it.
	Tell      func(ctx context.Context, tx pgx.Tx, q *db.Queries, subject, text string) error
	PublicURL string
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
	errOrdering   = connect.NewError(connect.CodeFailedPrecondition, "somebody is ordering from this reseller, and would be their customer: stop the reseller, and try it again tomorrow")
	errManyTheirs = connect.NewError(connect.CodeInvalidArgument, "choose between 1 and 200 projects")
	errNoProject  = connect.NewError(connect.CodeNotFound, "no project has this ID, or it was removed")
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
	*auth.Principal
	ip netip.Addr
}

func callerOf(ctx context.Context) (caller, error) {
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return caller{}, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	return caller{p, auth.PeerAddr(ctx)}, nil
}

func (s *Service) record(ctx context.Context, q *db.Queries, by caller, action, kind string, id uuid.UUID, details map[string]string) error {
	_, err := audit.Append(ctx, q, s.cfg.Now(), audit.Event{
		Action: action, ActorUserID: &by.UserID, ActorIP: &by.ip, TargetType: kind, TargetID: id.String(), Details: details,
	})
	return err
}

// ListResellers implements the ResellerService.
func (s *Service) ListResellers(ctx context.Context, _ *resellerv1.ListResellersRequest) (*resellerv1.ListResellersResponse, error) {
	out := &resellerv1.ListResellersResponse{}
	err := s.store.Tx(ctx, func(q *db.Queries) error {
		ids, err := q.ListResellers(ctx)
		if err != nil {
			return err
		}
		for _, id := range ids {
			r, err := s.read(ctx, q, id)
			if err != nil {
				return err
			}
			out.Resellers = append(out.Resellers, r)
		}
		return nil
	})
	if err != nil {
		return nil, s.fail(ctx, "list the resellers", err)
	}
	return out, nil
}

// read is what a reseller has, and may have.
func (s *Service) read(ctx context.Context, q *db.Queries, id uuid.UUID) (*resellerv1.Reseller, error) {
	n, err := plans.NumbersOf(ctx, q, id, false)
	if store.IsNotFound(err) {
		return nil, errNoReseller
	}
	if err != nil {
		return nil, err
	}
	r := n.Row
	out := &resellerv1.Reseller{
		Id: r.Organization.ID.String(), Name: r.Organization.Name, Since: timestamppb.New(r.Since),
		Customers: int32(r.Customers), Projects: int32(r.Projects), ProjectsWithoutLimit: int32(r.Endless), //nolint:gosec // counts
		PromisedBytes: uint64(r.Promised), UsedBytes: uint64(r.Used), //nolint:gosec // never negative
		Sites: int32(r.Sites), Suspended: int32(r.Above), Waiting: int32(r.Waiting), //nolint:gosec // counts
	}
	if f, err := q.FirmOfReseller(ctx, id); err == nil {
		out.Firm = &resellerv1.ResellerFirm{SellerId: f.ID.String(), Name: f.Name, ShopOpen: f.ShopOpen && r.PlanID != nil && n.Plan.Sells && !r.Stopped}
	} else if !store.IsNotFound(err) {
		return nil, err
	}
	if out.Stops, err = s.stopsOf(ctx, q, id); err != nil {
		return nil, err
	}
	if out.Sold, err = q.ResellerHasProduct(ctx, id); err != nil {
		return nil, err
	}
	if r.PlanID != nil {
		all, err := q.ListResellerPlans(ctx, *r.PlanID)
		if err != nil {
			return nil, err
		}
		for _, p := range all {
			out.Plan = planMessage(p)
		}
	}
	return out, nil
}

// ReadReseller implements the ResellerService. The reseller's people do not hear of the host's plans.
func (s *Service) ReadReseller(ctx context.Context, req *resellerv1.ReadResellerRequest) (*resellerv1.ReadResellerResponse, error) {
	id, err := uuid.Parse(req.GetId())
	if err != nil {
		return nil, errNoReseller
	}
	out := &resellerv1.ReadResellerResponse{}
	err = s.store.Tx(ctx, func(q *db.Queries) error {
		if out.Reseller, err = s.read(ctx, q, id); err != nil {
			return err
		}
		most, err := plans.Ceiling(ctx, q, id)
		if err == nil && out.Reseller.GetPlan() != nil {
			out.Largest = most.Messages()
		}
		return err
	})
	if err != nil {
		return nil, s.fail(ctx, "read what a reseller has", err)
	}
	if p := out.GetReseller().GetPlan(); p != nil && plans.Held(ctx) {
		p.Id, p.LargestPlanId, p.LargestPlanName, p.Resellers = "", "", "", 0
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
	out := &resellerv1.MakeResellerResponse{}
	err = s.store.Tx(ctx, func(q *db.Queries) error {
		org, err := q.LockCustomer(ctx, id)
		if store.IsNotFound(err) {
			return errNoCustomer
		}
		if err != nil {
			return err
		}
		plan, err := lockPlan(ctx, q, req.GetPlanId())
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
		if err := q.InsertReseller(ctx, db.InsertResellerParams{ID: id, PlanID: plan.ID, Now: now}); err != nil {
			return err
		}
		if err := s.record(ctx, q, by, audit.ActionResellerMade, "customer", id, map[string]string{"name": org.Name, "plan": plan.Name}); err != nil {
			return err
		}
		out.Reseller, err = s.read(ctx, q, id)
		return err
	})
	if err != nil {
		return nil, s.fail(ctx, "make a customer a reseller", err)
	}
	return out, nil
}

// SetResellerPlan implements the ResellerService.
func (s *Service) SetResellerPlan(ctx context.Context, req *resellerv1.SetResellerPlanRequest) (*resellerv1.SetResellerPlanResponse, error) {
	by, err := callerOf(ctx)
	if err != nil {
		return nil, err
	}
	id, err := uuid.Parse(req.GetId())
	if err != nil {
		return nil, errNoReseller
	}
	out := &resellerv1.SetResellerPlanResponse{}
	err = s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		plan, err := lockPlan(ctx, q, req.GetPlanId())
		if err != nil {
			return err
		}
		if _, err := q.LockResellerToCount(ctx, id); store.IsNotFound(err) {
			return errNoReseller
		} else if err != nil {
			return err
		}
		if sold, err := q.ResellerHasProduct(ctx, id); err != nil {
			return err
		} else if sold {
			return errSold
		}
		was, err := s.read(ctx, q, id)
		if err != nil {
			return err
		}
		if was.GetPlan().GetId() != plan.ID.String() {
			if err := q.SetPlanOfReseller(ctx, db.SetPlanOfResellerParams{ID: id, PlanID: plan.ID}); err != nil {
				return err
			}
			if err := s.applyTo(ctx, tx, q, id); err != nil {
				return err
			}
			if err := s.record(ctx, q, by, audit.ActionResellerPlan, "customer", id, map[string]string{"name": was.GetName(), "plan": plan.Name, "was": was.GetPlan().GetName()}); err != nil {
				return err
			}
		}
		// One whose product has ended goes on without one, now that the host says so.
		if err := s.StopFor(ctx, tx, q, id, StopEnded, "", s.cfg.Now()); err != nil {
			return err
		}
		out.Reseller, err = s.read(ctx, q, id)
		return err
	})
	if err != nil {
		return nil, s.fail(ctx, "give a reseller another plan", err)
	}
	return out, nil
}

// applyTo has all projects of a reseller's customers learn what they may have by now.
func (s *Service) applyTo(ctx context.Context, tx pgx.Tx, q *db.Queries, reseller uuid.UUID) error {
	projects, err := q.ProjectsOfReseller(ctx, reseller)
	if err != nil {
		return err
	}
	return s.cfg.Apply(ctx, tx, q, projects, s.cfg.Now())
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
		if sold, err := q.ResellerHasProduct(ctx, id); err != nil {
			return err
		} else if sold {
			return errSold
		}
		if n, err := q.CustomersOfReseller(ctx, id); err != nil {
			return err
		} else if n > 0 {
			return errHasThem
		}
		if selling, err := q.SellsToSomebody(ctx, id); err != nil {
			return err
		} else if selling {
			return errOrdering
		}
		if err := noMore(ctx, q, id, s.cfg.Now()); err != nil {
			return err
		}
		return s.record(ctx, q, by, audit.ActionResellerEnded, "customer", id, map[string]string{"name": r.Name})
	})
	if err != nil {
		return nil, s.fail(ctx, "take back that a customer is a reseller", err)
	}
	return &resellerv1.EndResellerResponse{}, nil
}

// noMore takes back that somebody is a reseller, who has no customers. Their brand is the host's from now on.
// If they sold here, their firm stays theirs with its books, as the law wants these kept (ADR-0069).
func noMore(ctx context.Context, q *db.Queries, reseller uuid.UUID, now time.Time) error {
	if err := errors.Join(q.LeaveBrandToHost(ctx, db.LeaveBrandToHostParams{ID: reseller, Now: now}), programs.OfNobody(ctx, q, reseller, now)); err != nil {
		return err
	}
	_, err := q.DeleteReseller(ctx, reseller)
	return err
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
			err = s.give(ctx, by, id, to, req.GetEndContracts(), one)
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

func (s *Service) give(ctx context.Context, by caller, id uuid.UUID, to *uuid.UUID, ends bool, out *resellerv1.GivenCustomer) error {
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
		sold, err := mayGo(ctx, q, org, ends)
		if err != nil {
			return err
		}
		if org.ResellerID != nil {
			was, err := q.GetReseller(ctx, *org.ResellerID)
			if err != nil {
				return err
			}
			details["from"] = was.Name
			if to == nil {
				// They keep the name by which they know the host, unless it is the reseller's.
				brand = org.BrandID
				if brand == was.BrandID {
					brand = was.OwnBrandID
				}
			}
		}
		// What one gave them, the other has not.
		projects, err := plans.GoesTo(ctx, q, id)
		if err != nil {
			return err
		}
		// Nor have they a contract with that one.
		if sold && s.cfg.TakeOver != nil {
			if err := s.cfg.TakeOver(ctx, tx, q, org, projects, brand, form.Caller{User: by.UserID, IP: by.ip}); err != nil {
				return err
			}
			details["contracts"] = "ended"
		}
		if err := errors.Join(q.DeletePlaces(ctx, id), customers.OtherSide(ctx, q, projects, to == nil), q.ForgetClient(ctx, db.ForgetClientParams{CustomerID: id, Now: s.cfg.Now()})); err != nil {
			return err
		}
		// They do not stand still for that one any more.
		for _, p := range projects {
			if s.cfg.Suspend == nil {
				break
			}
			if _, err := s.cfg.Suspend(ctx, tx, q, p, suspend.Above, "", &by.UserID, s.cfg.Now()); err != nil {
				return err
			}
		}
		if err := q.SetResellerOfCustomer(ctx, db.SetResellerOfCustomerParams{ID: id, ResellerID: to}); store.IsUniqueViolation(err) {
			return connect.NewError(connect.CodeAlreadyExists, "another customer has this name there: rename one of them first")
		} else if err != nil {
			return err
		}
		if err := s.cfg.Apply(ctx, tx, q, projects, s.cfg.Now()); err != nil {
			return err
		}
		if _, err := q.TicketsGoAlong(ctx, db.TicketsGoAlongParams{CustomerID: id}); err != nil {
			return err
		}
		org.ResellerID = to
		if out.NewPasskeys, err = s.cfg.Brand(ctx, tx, q, org, brand); err != nil {
			return err
		}
		return s.record(ctx, q, by, audit.ActionResellerGiven, "customer", id, details)
	})
}

// mayGo says whether a customer can go to somebody else. What they have from whoever sells to them
// now is a contract with that one, and a contract does not change sides. If that is a reseller, it can end
// with it (ADR-0069, decision 20). It returns whether something of a reseller's ends.
func mayGo(ctx context.Context, q *db.Queries, org db.Organization, ends bool) (bool, error) {
	if _, err := q.GetReseller(ctx, org.ID); err == nil {
		return false, connect.NewError(connect.CodeFailedPrecondition, "a reseller cannot have a reseller")
	} else if !store.IsNotFound(err) {
		return false, err
	}
	left, err := customers.WhatIsLeft(ctx, q, org.ID)
	if err != nil {
		return false, err
	}
	if org.ResellerID != nil && len(left.Products)+len(left.Orders) > 0 || org.ResellerID != nil && left.Bills {
		switch _, err := q.FirmOfReseller(ctx, *org.ResellerID); {
		case err != nil && !store.IsNotFound(err):
			return false, err
		case err == nil && ends:
			return true, nil
		case err == nil:
			return false, connect.NewError(connect.CodeFailedPrecondition, "they have a contract with their reseller, or something is still to be paid: say that this ends today, or have the reseller end it")
		}
	}
	has := ""
	switch {
	case len(left.Products) > 0:
		has = "they still have products: end these first, and keep the projects"
	case len(left.Orders) > 0:
		has = "an order of theirs is not done: see to it under Orders and shop first"
	case left.Bills:
		has = "they have open bills, or credit: settle that first"
	default:
		sold, err := q.CustomerSoldElsewhere(ctx, org.ID)
		if err != nil {
			return false, err
		}
		switch {
		case sold == "":
		case org.ResellerID == nil:
			has = "their project " + sold + " is sold in another program: take it back from that first, under Programs"
		case ends:
			return true, nil
		default:
			has = "their reseller sells the project " + sold + " in a program of their own: say that this ends today, or have the reseller take it back from that program"
		}
	}
	if has != "" {
		return false, connect.NewError(connect.CodeFailedPrecondition, has)
	}
	return false, nil
}
