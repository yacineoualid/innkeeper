// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strconv"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	"github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1/hostingv1connect"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/plans"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

const (
	// maxPlaces is how many places a customer may have of one plan.
	maxPlaces = 10_000
	// maxMadeInADay is how many projects a customer may make within a day. Each
	// takes a user ID that is never used again, and leaves a backup behind for a
	// month when it goes.
	maxMadeInADay = 20
)

var (
	errNoPlace     = connect.NewError(connect.CodeFailedPrecondition, "this project is not in one of your places: ask your host to remove it")
	errPlaceMissed = connect.NewError(connect.CodeResourceExhausted, "all your places for this plan are taken: remove a project first, or ask your host for more")
)

// placeHandler is the PlaceService: projects that customers make themselves, in
// places that the staff give them (ADR-0035, decision 8).
type placeHandler struct{ s *Service }

var _ hostingv1connect.PlaceServiceHandler = placeHandler{}

// ListPlaces implements the PlaceService.
func (h placeHandler) ListPlaces(ctx context.Context, req *hostingv1.ListPlacesRequest) (*hostingv1.ListPlacesResponse, error) {
	id, err := uuid.Parse(req.GetCustomerId())
	if err != nil {
		return nil, errNoCustomer
	}
	out := &hostingv1.ListPlacesResponse{}
	err = h.s.store.Tx(ctx, func(q *db.Queries) error {
		if _, err := q.GetCustomer(ctx, id); store.IsNotFound(err) {
			return errNoCustomer
		} else if err != nil {
			return err
		}
		rows, err := q.ListPlaces(ctx, id)
		if err != nil {
			return err
		}
		ids := make([]uuid.UUID, len(rows))
		for i, r := range rows {
			ids[i] = r.Plan.ID
		}
		limits, err := plans.LimitsOfPlans(ctx, q, ids...)
		if err != nil {
			return err
		}
		for _, r := range rows {
			out.Places = append(out.Places, &hostingv1.Place{
				PlanId: r.Plan.ID.String(), PlanName: r.Plan.Name, PlanDescription: r.Plan.Description, Limits: limits[r.Plan.ID].Messages(),
				Places: uint32(r.Places), Taken: uint32(r.Taken), //nolint:gosec // never negative
			})
		}
		if err := addProductPlaces(ctx, q, id, out); err != nil {
			return err
		}
		if h.s.cfg.BackedUp != nil {
			out.BackedUp, err = h.s.cfg.BackedUp(ctx, q)
		}
		return err
	})
	if err != nil {
		return nil, h.s.fail(ctx, "list a customer's places", err)
	}
	return out, nil
}

// SetPlaces implements the PlaceService.
func (h placeHandler) SetPlaces(ctx context.Context, req *hostingv1.SetPlacesRequest) (*hostingv1.SetPlacesResponse, error) {
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	customer, err := uuid.Parse(req.GetCustomerId())
	if err != nil {
		return nil, errNoCustomer
	}
	want := map[uuid.UUID]int32{}
	for _, c := range req.GetPlaces() {
		plan, err := uuid.Parse(c.GetPlanId())
		if err != nil {
			return nil, plans.ErrNoPlan
		}
		if _, twice := want[plan]; twice {
			return nil, connect.NewError(connect.CodeInvalidArgument, "a plan is there twice")
		}
		if c.GetPlaces() > maxPlaces {
			return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Sprintf("a customer may have up to %d places of a plan", maxPlaces))
		}
		want[plan] = int32(c.GetPlaces()) //nolint:gosec // bounded above
	}
	ip, now := auth.PeerAddr(ctx), h.s.cfg.Now()
	err = h.s.store.Tx(ctx, func(q *db.Queries) error {
		// The plans first and then the customer, as when a project is made.
		names := map[uuid.UUID]string{}
		var chosen []db.Plan
		ids := make([]uuid.UUID, 0, len(want))
		for id := range want {
			ids = append(ids, id)
		}
		slices.SortFunc(ids, func(a, b uuid.UUID) int { return cmp.Compare(a.String(), b.String()) })
		for _, id := range ids {
			pl, _, err := plans.OfPlan(ctx, q, id)
			if err != nil {
				return err
			}
			names[id], chosen = pl.Name, append(chosen, pl)
		}
		org, err := q.LockCustomer(ctx, customer)
		if store.IsNotFound(err) {
			return errNoCustomer
		}
		if err != nil {
			return err
		}
		for _, pl := range chosen {
			if err := plans.SameSide(pl, &org); err != nil {
				return err
			}
		}
		details := map[string]string{"name": org.Name}
		old, err := q.ListPlaces(ctx, customer)
		if err != nil {
			return err
		}
		changed := false
		for _, r := range old {
			if want[r.Plan.ID] != r.Places {
				changed = true
				details["old_"+r.Plan.Name] = strconv.Itoa(int(r.Places))
			}
		}
		if err := q.DeletePlaces(ctx, customer); err != nil {
			return err
		}
		for _, id := range ids {
			if n := want[id]; n > 0 {
				if err := q.InsertPlaces(ctx, db.InsertPlacesParams{CustomerID: customer, PlanID: id, Places: n}); err != nil {
					return err
				}
				if i := slices.IndexFunc(old, func(r db.ListPlacesRow) bool { return r.Plan.ID == id }); i < 0 || old[i].Places != n {
					changed = true
					details[names[id]] = strconv.Itoa(int(n))
				}
			}
		}
		if !changed {
			return nil
		}
		_, err = audit.Append(ctx, q, now, audit.Event{
			Action: audit.ActionCustomerPlaces, ActorUserID: &p.UserID, ActorIP: &ip, TargetType: "customer", TargetID: customer.String(), Details: details,
		})
		return err
	})
	if err != nil {
		return nil, h.s.fail(ctx, "change a customer's places", err)
	}
	return &hostingv1.SetPlacesResponse{}, nil
}

// CreateProject implements the PlaceService.
func (h placeHandler) CreateProject(ctx context.Context, req *hostingv1.CreateProjectRequest) (*hostingv1.CreateProjectResponse, error) {
	customer, err := uuid.Parse(req.GetCustomerId())
	if err != nil {
		return nil, errNoCustomer
	}
	if req.GetSubscriptionId() != "" {
		a, err := h.inProductPlace(ctx, customer, req)
		if err != nil {
			return nil, err
		}
		return &hostingv1.CreateProjectResponse{Project: a}, nil
	}
	plan, err := uuid.Parse(req.GetPlanId())
	if err != nil {
		return nil, plans.ErrNoPlan
	}
	a, err := handler(h).make(ctx, newProject{
		name: req.GetName(), plan: &plan, customer: &customer,
		may: func(ctx context.Context, q *db.Queries, now time.Time) error {
			rows, err := q.ListPlaces(ctx, customer)
			if err != nil {
				return err
			}
			i := slices.IndexFunc(rows, func(r db.ListPlacesRow) bool { return r.Plan.ID == plan })
			if i < 0 {
				return plans.ErrNoPlan // whether there is such a plan is not theirs to know
			}
			if rows[i].Taken >= rows[i].Places {
				return errPlaceMissed
			}
			return notTooMany(ctx, q, customer, now)
		},
	})
	if err != nil {
		return nil, err
	}
	return &hostingv1.CreateProjectResponse{Project: a}, nil
}

var errPayFirst = connect.NewError(connect.CodeFailedPrecondition, "a project of yours is suspended because a bill is not paid. Pay it first, and then make another one")

// errWarned says no more than what they read in the reason for it.
var errWarned = connect.NewError(connect.CodeFailedPrecondition, "a project of yours is suspended because of what your bank says of a payment. Write to your host first")

// notTooMany keeps a customer from making project after project, and from making one while
// another is suspended because nobody pays for it.
func notTooMany(ctx context.Context, q *db.Queries, customer uuid.UUID, now time.Time) error {
	if owes, err := q.CustomerOwes(ctx, customer); err != nil {
		return err
	} else if owes {
		return errPayFirst
	}
	if warned, err := q.CustomerWarned(ctx, customer); err != nil {
		return err
	} else if warned {
		return errWarned
	}
	made, err := q.ProjectsMadeSince(ctx, db.ProjectsMadeSinceParams{CustomerID: &customer, Since: now.Add(-24 * time.Hour)})
	if err != nil {
		return err
	}
	if made >= maxMadeInADay {
		return connect.NewError(connect.CodeResourceExhausted, fmt.Sprintf("you got %d projects within a day, which is as many as you may: try again tomorrow, or ask your host", made))
	}
	return nil
}

// addProductPlaces adds the places that come with products which a customer has
// (ADR-0045, decision 15).
func addProductPlaces(ctx context.Context, q *db.Queries, customer uuid.UUID, out *hostingv1.ListPlacesResponse) error {
	rows, err := q.ListProductPlaces(ctx, customer)
	if err != nil {
		return err
	}
	ids := make([]uuid.UUID, len(rows))
	for i, r := range rows {
		ids[i] = r.Plan.ID
	}
	limits, err := plans.LimitsOfPlans(ctx, q, ids...)
	if err != nil {
		return err
	}
	waits, err := q.WaitsForTransfer(ctx, customer)
	if err != nil {
		return err
	}
	for _, r := range rows {
		p := &hostingv1.Place{
			PlanId: r.Plan.ID.String(), PlanName: r.Plan.Name, PlanDescription: r.Plan.Description, Limits: limits[r.Plan.ID].Messages(),
			Places: 1, SubscriptionId: r.ID.String(), ProductName: r.ProductName, WaitsForTransfer: waits,
		}
		if r.ProjectID != nil {
			p.Taken, p.ProjectName = 1, *r.ProjectName
		}
		out.Places = append(out.Places, p)
	}
	return nil
}

var (
	errNoSubscription = connect.NewError(connect.CodeNotFound, "you have no such product, or it ended")
	errTransferFirst  = connect.NewError(connect.CodeFailedPrecondition, "your order waits for your transfer: you can make a project once the money is here")
	errPlaceOfProduct = connect.NewError(connect.CodeResourceExhausted, "there is a project in this place already: remove it first, or ask your host for another one")
)

// inProductPlace makes a project in the place that comes with a product.
func (h placeHandler) inProductPlace(ctx context.Context, customer uuid.UUID, req *hostingv1.CreateProjectRequest) (*hostingv1.Account, error) {
	id, err := uuid.Parse(req.GetSubscriptionId())
	if err != nil {
		return nil, errNoSubscription
	}
	// find looks for the place, first to know its plan, and then once it is ours.
	find := func(q *db.Queries) (db.ListProductPlacesRow, error) {
		rows, err := q.ListProductPlaces(ctx, customer)
		if err != nil {
			return db.ListProductPlacesRow{}, err
		}
		i := slices.IndexFunc(rows, func(r db.ListProductPlacesRow) bool { return r.ID == id })
		if i < 0 {
			return db.ListProductPlacesRow{}, errNoSubscription
		}
		return rows[i], nil
	}
	place, err := find(h.s.store.Queries())
	if err != nil {
		return nil, h.s.fail(ctx, "find the place of a product", err)
	}
	return handler(h).make(ctx, newProject{
		name: req.GetName(), plan: &place.Plan.ID, customer: &customer, subscription: &id,
		may: func(ctx context.Context, q *db.Queries, now time.Time) error {
			locked, err := find(q)
			if err != nil {
				return err
			}
			if locked.ProjectID != nil || locked.Plan.ID != place.Plan.ID {
				return errPlaceOfProduct
			}
			if waits, err := q.WaitsForTransfer(ctx, customer); err != nil {
				return err
			} else if waits {
				return errTransferFirst
			}
			return notTooMany(ctx, q, customer, now)
		},
	})
}

// RemoveProject implements the PlaceService. The project is backed up first
// wherever that is possible, and its backups are kept: an owner's passkey in the
// wrong hands must not be the end of everything.
func (h placeHandler) RemoveProject(ctx context.Context, req *hostingv1.RemoveProjectRequest) (*hostingv1.RemoveProjectResponse, error) {
	if err := h.inPlace(ctx, req.GetProjectId()); err != nil {
		return nil, err
	}
	res, err := handler(h).RemoveAccount(ctx, &hostingv1.RemoveAccountRequest{Id: req.GetProjectId()})
	if err != nil {
		return nil, err
	}
	return &hostingv1.RemoveProjectResponse{Waits: res.GetWaits()}, nil
}

// KeepProject implements the PlaceService.
func (h placeHandler) KeepProject(ctx context.Context, req *hostingv1.KeepProjectRequest) (*hostingv1.KeepProjectResponse, error) {
	if err := h.inPlace(ctx, req.GetProjectId()); err != nil {
		return nil, err
	}
	if _, err := handler(h).KeepAccount(ctx, &hostingv1.KeepAccountRequest{Id: req.GetProjectId()}); err != nil {
		return nil, err
	}
	return &hostingv1.KeepProjectResponse{}, nil
}

// inPlace says no unless a project is in one of its customer's places: what the
// host gave them besides is the host's to take away.
func (h placeHandler) inPlace(ctx context.Context, project string) error {
	id, err := uuid.Parse(project)
	if err != nil {
		return errNoID
	}
	err = h.s.store.TxPgx(ctx, func(_ pgx.Tx, q *db.Queries) error {
		a, err := q.GetHostingAccount(ctx, id)
		if store.IsNotFound(err) || err == nil && a.RemovedAt != nil {
			return errNotFound
		}
		if err != nil {
			return err
		}
		if a.SubscriptionID != nil {
			return nil // its place comes with a product
		}
		if a.CustomerID == nil || a.PlanID == nil {
			return errNoPlace
		}
		rows, err := q.ListPlaces(ctx, *a.CustomerID)
		if err != nil {
			return err
		}
		if !slices.ContainsFunc(rows, func(r db.ListPlacesRow) bool { return r.Plan.ID == *a.PlanID }) {
			return errNoPlace
		}
		return nil
	})
	if err != nil {
		return h.s.fail(ctx, "read a project's place", err)
	}
	return nil
}
