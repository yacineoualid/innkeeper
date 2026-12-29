// SPDX-License-Identifier: AGPL-3.0-only

package plans

import (
	"context"
	"fmt"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// What resellers may have (ADR-0068, decisions 9 to 12): so many customers and projects, so much disk
// space for all of these together, and no project that is larger than one of the host's plans.

// Numbers are what a reseller has, and may have.
type Numbers struct {
	Row db.NumbersOfResellerRow
	// Plan is what they may have; nil for one whom the host has given none yet.
	Plan *db.ResellerPlan
}

// NumbersOf returns what a reseller has now. With count, nobody else adds or takes anything until the
// end of the transaction. Whoever locks plans and customers besides locks the plans first, then this,
// and then the customers.
func NumbersOf(ctx context.Context, q *db.Queries, reseller uuid.UUID, count bool) (Numbers, error) {
	var out Numbers
	if count {
		if _, err := q.LockResellerToCount(ctx, reseller); err != nil {
			return out, err
		}
	}
	var err error
	if out.Row, err = q.NumbersOfReseller(ctx, reseller); err != nil || out.Row.PlanID == nil {
		return out, err
	}
	all, err := q.ListResellerPlans(ctx, *out.Row.PlanID)
	if err != nil || len(all) != 1 {
		return out, fmt.Errorf("read the plan of a reseller: %d of them, %w", len(all), err)
	}
	out.Plan = &all[0].ResellerPlan
	return out, nil
}

// sold is what a reseller has with what they have sold already, though it is not made yet: whoever paid for a
// project gets one. If it is made, nothing is more than before.
func (n Numbers) sold() db.NumbersOfResellerRow {
	r := n.Row
	r.Customers += r.WaitingCustomers
	r.Projects += r.Waiting
	r.Promised += r.WaitingBytes
	r.Endless += r.WaitingEndless
	return r
}

// RoomToSell says why a reseller cannot sell a project with some limits now, to somebody new or to a customer
// whom they have: nobody pays for what cannot be made (ADR-0069, decision 15).
func (n Numbers) RoomToSell(l Limits, newcomer bool) error {
	then := n
	then.Row.Waiting++
	if newcomer {
		then.Row.WaitingCustomers++
	}
	if most := l[DiskSpace]; most != nil {
		then.Row.WaitingBytes += int64(*most) //nolint:gosec // no larger than what an account can have
	} else {
		then.Row.WaitingEndless++
	}
	return then.Room(n)
}

func full(text string) error { return connect.NewError(connect.CodeResourceExhausted, text) }

// Room says why a reseller cannot have what they have now, if it is more than before: a change that
// makes nothing worse is always fine. It is asked after the change, in the same transaction.
func (n Numbers) Room(before Numbers) error {
	is, was := n.sold(), before.sold()
	moreCustomers, moreProjects := is.Customers > was.Customers, is.Projects > was.Projects
	moreDisk := is.Promised > was.Promised || is.Endless > was.Endless
	if !moreCustomers && !moreProjects && !moreDisk {
		return nil
	}
	p := n.Plan
	switch {
	case p == nil:
		return full("your host has not said yet how much you may have: ask them")
	case moreCustomers && p.MostCustomers.Valid && is.Customers > int64(p.MostCustomers.Int32):
		return full(fmt.Sprintf("you may have at most %d customers: remove one first, or ask your host for more", p.MostCustomers.Int32))
	case moreProjects && p.MostProjects.Valid && is.Projects > int64(p.MostProjects.Int32):
		return full(fmt.Sprintf("all your customers together may have at most %d projects: remove one first, or ask your host for more", p.MostProjects.Int32))
	case !moreProjects && !moreDisk || !p.DiskBytes.Valid:
		return nil
	case p.PromiseMore:
		if is.Used >= p.DiskBytes.Int64 {
			return full(fmt.Sprintf("your customers use all of your %s of disk space: make room first, or ask your host for more", gib(p.DiskBytes.Int64)))
		}
	case is.Endless > was.Endless:
		return connect.NewError(connect.CodeFailedPrecondition, "this project needs a limit on its disk space, as all of yours together have one")
	case moreDisk && is.Promised > p.DiskBytes.Int64:
		return full(fmt.Sprintf("with this, your customers may use %s of disk space together, and you have %s: give a project less, or ask your host for more", gib(is.Promised), gib(p.DiskBytes.Int64)))
	}
	return nil
}

// mostNamed is how many projects are named that have more than another plan for resellers lets them have.
const mostNamed = 5

// TooMuchOfReseller says what a reseller has more of than another plan would let them have, as TooMuch does
// for a project.
func TooMuchOfReseller(ctx context.Context, q *db.Queries, reseller, plan uuid.UUID) ([]string, error) {
	rows, err := q.ListResellerPlans(ctx, plan)
	if err != nil || len(rows) != 1 {
		return nil, fmt.Errorf("read a plan for resellers: %d of them, %w", len(rows), err)
	}
	p := rows[0].ResellerPlan
	row, err := q.NumbersOfReseller(ctx, reseller)
	if store.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	has := Numbers{Row: row}.sold()
	var out []string
	if most := int64(p.MostCustomers.Int32); p.MostCustomers.Valid && has.Customers > most {
		out = append(out, fmt.Sprintf("%d customers, and the plan has %d", has.Customers, most))
	}
	if most := int64(p.MostProjects.Int32); p.MostProjects.Valid && has.Projects > most {
		out = append(out, fmt.Sprintf("%d projects, and the plan has %d", has.Projects, most))
	}
	switch most := p.DiskBytes.Int64; {
	case !p.DiskBytes.Valid:
	case p.PromiseMore && has.Used > most:
		out = append(out, fmt.Sprintf("%s of disk space in use, and the plan has %s", gib(has.Used), gib(most)))
	case !p.PromiseMore && has.Endless > 0:
		out = append(out, "projects without a limit on their disk space, and the plan has "+gib(most)+" for all together")
	case !p.PromiseMore && has.Promised > most:
		out = append(out, fmt.Sprintf("%s of disk space for their projects, and the plan has %s", gib(has.Promised), gib(most)))
	}
	if !p.OwnBrand {
		if named, err := q.ResellerHasBrand(ctx, reseller); err != nil {
			return nil, err
		} else if named {
			out = append(out, "a name of their own, and the plan has none")
		}
	}
	if !p.Sells {
		if selling, err := q.FirmOfReseller(ctx, reseller); err == nil && selling.ShopOpen {
			out = append(out, "a shop of their own, and with the plan nothing can be sold")
		} else if err != nil && !store.IsNotFound(err) {
			return nil, err
		}
	}
	projects, err := projectsBeyond(ctx, q, reseller, p.LargestID)
	return append(out, projects...), err
}

// projectsBeyond names the projects of a reseller that have more than a plan of the host's allows, which is
// the largest that they can be.
func projectsBeyond(ctx context.Context, q *db.Queries, reseller, largest uuid.UUID) ([]string, error) {
	ids, err := q.ProjectsOfReseller(ctx, reseller)
	if err != nil || len(ids) == 0 {
		return nil, err
	}
	all, err := LimitsOfPlans(ctx, q, largest)
	if err != nil {
		return nil, err
	}
	now, err := limitsOf(ctx, q, ids)
	if err != nil {
		return nil, err
	}
	rows, err := q.UsedByProjects(ctx, ids)
	if err != nil {
		return nil, err
	}
	ceiling := all[largest]
	if len(ceiling) > 0 {
		ceiling.full()
	}
	var out []string
	for _, r := range rows {
		l := now[r.AccountID]
		if more := beyond(l.base.full().and(l.extras).Within(ceiling), r); len(more) > 0 {
			if len(out) == mostNamed {
				return append(out, "and more projects that are too large for it"), nil
			}
			out = append(out, "the project "+r.Name+": "+strings.Join(more, "; "))
		}
	}
	return out, nil
}

func gib(n int64) string { return fmt.Sprintf("%.4g GiB", float64(n)/(1<<30)) }

// Held reports whether whoever calls is held to what a reseller may have: a reseller's people are, and
// their customers, and not the staff or Innkeeper itself.
func Held(ctx context.Context) bool {
	p, ok := auth.PrincipalFrom(ctx)
	return ok && p.Role == ""
}

// Reseller is who looks after a customer; nil for the host, and for nobody.
func Reseller(ctx context.Context, q *db.Queries, customer *uuid.UUID) (*uuid.UUID, error) {
	if customer == nil {
		return nil, nil
	}
	of, err := q.ResellerOf(ctx, db.ResellerOfParams{CustomerID: *customer})
	if store.IsNotFound(err) {
		return nil, nil
	}
	return of, err
}

// WithRoom does something that a reseller may have to have room for. Without a reseller, it only does
// it. The staff are not held to that, as it is they who say how much there is.
func WithRoom(ctx context.Context, q *db.Queries, reseller *uuid.UUID, do func() error) error {
	if reseller == nil {
		return do()
	}
	before, err := NumbersOf(ctx, q, *reseller, true)
	if err != nil {
		return err
	}
	if Held(ctx) && before.Row.Stopped {
		return forThem(ctx, q, *reseller, auth.ErrResellerStopped)
	}
	if err := do(); err != nil || !Held(ctx) {
		return err
	}
	after, err := NumbersOf(ctx, q, *reseller, false)
	if err != nil {
		return err
	}
	if err := after.Room(before); err != nil {
		return forThem(ctx, q, *reseller, err)
	}
	return nil
}

// Grows says why a reseller cannot give a project a larger plan than it has now, for whoever asks. It locks
// nothing, as the caller holds the customer already: two at once can go a little too far.
func Grows(ctx context.Context, q *db.Queries, reseller, was, is uuid.UUID) error {
	n, err := NumbersOf(ctx, q, reseller, false)
	if store.IsNotFound(err) {
		return nil // they are none any more, and what runs, runs on
	}
	if err != nil {
		return err
	}
	all, err := LimitsOfPlans(ctx, q, was, is)
	if err != nil {
		return err
	}
	then, before, after := n, all[was][DiskSpace], all[is][DiskSpace]
	switch {
	case after != nil && (before == nil || *after <= *before) || after == nil && before == nil:
		return nil
	case n.Row.Stopped:
		return forThem(ctx, q, reseller, auth.ErrResellerStopped)
	case after == nil:
		then.Row.Endless++
		then.Row.Promised -= int64(*before) //nolint:gosec // no larger than what an account can have
	default:
		then.Row.Promised += int64(*after - *before) //nolint:gosec // as above
	}
	if err := then.Room(n); err != nil {
		return forThem(ctx, q, reseller, err)
	}
	return nil
}

// forThem is why a reseller has no room, for the reseller's own people. What the reseller has is not for
// their customers to know.
func forThem(ctx context.Context, q *db.Queries, reseller uuid.UUID, why error) error {
	p, _ := auth.PrincipalFrom(ctx)
	if _, err := q.RoleInReseller(ctx, db.RoleInResellerParams{ResellerID: reseller, UserID: p.UserID}); store.IsNotFound(err) {
		return errHostFull
	} else if err != nil {
		return err
	}
	return why
}

var errHostFull = connect.NewError(connect.CodeResourceExhausted, "your host has no room for this at the moment: ask them")

// Ceiling is what a reseller can give a project at the most; empty for one without a plan.
func Ceiling(ctx context.Context, q *db.Queries, reseller uuid.UUID) (Limits, error) {
	n, err := NumbersOf(ctx, q, reseller, false)
	if err != nil || n.Plan == nil {
		return Limits{}, err
	}
	all, err := LimitsOfPlans(ctx, q, n.Plan.LargestID)
	return all[n.Plan.LargestID], err
}

// within refuses limits that go beyond what a reseller may give to anybody.
func within(ctx context.Context, q *db.Queries, reseller *uuid.UUID, l Limits) error {
	if reseller == nil {
		return nil
	}
	most, err := Ceiling(ctx, q, *reseller)
	if err != nil {
		return err
	}
	if above := l.Above(most); above != "" {
		return connect.NewError(connect.CodeInvalidArgument, "your host does not let one project have as much: "+above)
	}
	return nil
}

// SameSide says no to a plan of somebody who does not look after a customer. Without a customer, it is
// one of the host's.
func SameSide(p db.Plan, customer *db.Organization) error {
	var of *uuid.UUID
	if customer != nil {
		of = customer.ResellerID
	}
	switch {
	case same(p.ResellerID, of):
		return nil
	case of != nil:
		return connect.NewError(connect.CodeFailedPrecondition, "a reseller looks after this customer: give the project one of their plans, or limits of its own")
	}
	return ErrNoPlan // whoever asks for the host's own has no business with it
}

// OfHost is OfPlan for a plan of the host's own.
func OfHost(ctx context.Context, q *db.Queries, id uuid.UUID) (db.Plan, Limits, error) {
	return OfSide(ctx, q, nil, id)
}

// OfSide is OfPlan for a plan of a reseller's, or with nil for one of the host's.
func OfSide(ctx context.Context, q *db.Queries, reseller *uuid.UUID, id uuid.UUID) (db.Plan, Limits, error) {
	p, l, err := OfPlan(ctx, q, id)
	if err == nil && !same(p.ResellerID, reseller) {
		return p, nil, ErrNoPlan
	}
	return p, l, err
}

// ApplyTo has projects learn what they may have by now, and their servers.
func (s *Service) ApplyTo(ctx context.Context, tx pgx.Tx, q *db.Queries, projects []uuid.UUID, now time.Time) error {
	for _, id := range projects {
		if err := Apply(ctx, q, id, now); err != nil {
			return err
		}
		if err := s.cfg.ProjectChanged(ctx, tx, id); err != nil {
			return err
		}
	}
	return nil
}

// GoesTo has the projects of a customer be ready to go to somebody else, who has other plans: what
// their plans say, and what they have more by extras, stays as limits of their own. It returns those that are
// not removed, for ApplyTo once the customer is there.
func GoesTo(ctx context.Context, q *db.Queries, customer uuid.UUID) ([]uuid.UUID, error) {
	all, err := q.AllProjectsOfCustomer(ctx, customer)
	if err != nil {
		return nil, err
	}
	var living []uuid.UUID
	for _, a := range all {
		if a.PlanID != nil {
			if err := DetachAll(ctx, q, a.ID); err != nil {
				return nil, err
			}
		}
		if a.RemovedAt == nil {
			living = append(living, a.ID)
		}
	}
	return living, nil
}

// resellerOf reads whose plans a request is about; nil for the host's.
func resellerOf(ctx context.Context, q *db.Queries, id string) (*uuid.UUID, error) {
	if id == "" {
		return nil, nil
	}
	of, err := uuid.Parse(id)
	if err == nil {
		_, err = q.GetReseller(ctx, of)
		if err != nil && !store.IsNotFound(err) {
			return nil, err
		}
	}
	if err != nil {
		return nil, connect.NewError(connect.CodeNotFound, "no reseller has this ID")
	}
	return &of, nil
}
