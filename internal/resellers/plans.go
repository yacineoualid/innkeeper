// SPDX-License-Identifier: AGPL-3.0-only

package resellers

import (
	"context"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	resellerv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/reseller/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/hosting/account"
	"github.com/yacineoualid/innkeeper/internal/plans"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// Plans for resellers (ADR-0068, decision 9): how many customers and projects, how much disk space for
// all of them, and how large one project can be.

const (
	maxName, maxDescription = 60, 200
	// maxCount is as many customers and projects as a plan can speak of.
	maxCount = 100_000
)

var (
	errNoPlan    = connect.NewError(connect.CodeNotFound, "no plan for resellers has this ID")
	errNameTaken = connect.NewError(connect.CodeAlreadyExists, "another plan for resellers has this name")
	errNoName    = connect.NewError(connect.CodeInvalidArgument, "whoever sells here needs a name of their own: tick that, too")
	errLargest   = connect.NewError(connect.CodeInvalidArgument, "choose one of your plans for the largest project that they can make")
)

func planMessage(r db.ListResellerPlansRow) *resellerv1.ResellerPlan {
	p := r.ResellerPlan
	out := &resellerv1.ResellerPlan{
		Id: p.ID.String(), Name: p.Name, Description: p.Description, PromiseMore: p.PromiseMore, OwnBrand: p.OwnBrand, Sells: p.Sells,
		LargestPlanId: p.LargestID.String(), LargestPlanName: r.LargestName, Resellers: uint32(r.Resellers), //nolint:gosec // a count
	}
	if p.MostCustomers.Valid {
		n := uint32(p.MostCustomers.Int32) //nolint:gosec // more than zero, says the database
		out.Customers = &n
	}
	if p.MostProjects.Valid {
		n := uint32(p.MostProjects.Int32) //nolint:gosec // as above
		out.Projects = &n
	}
	if p.DiskBytes.Valid {
		n := uint64(p.DiskBytes.Int64) //nolint:gosec // as above
		out.DiskBytes = &n
	}
	return out
}

func lockPlan(ctx context.Context, q *db.Queries, id string) (db.ResellerPlan, error) {
	plan, err := uuid.Parse(id)
	if err != nil {
		return db.ResellerPlan{}, errNoPlan
	}
	p, err := q.LockResellerPlan(ctx, plan)
	if store.IsNotFound(err) {
		return p, errNoPlan
	}
	return p, err
}

// ListResellerPlans implements the ResellerService.
func (s *Service) ListResellerPlans(ctx context.Context, _ *resellerv1.ListResellerPlansRequest) (*resellerv1.ListResellerPlansResponse, error) {
	rows, err := s.store.Queries().ListResellerPlans(ctx, uuid.Nil)
	if err != nil {
		return nil, s.fail(ctx, "list the plans for resellers", err)
	}
	out := &resellerv1.ListResellerPlansResponse{}
	for _, r := range rows {
		out.Plans = append(out.Plans, planMessage(r))
	}
	return out, nil
}

func text(what, in string, least, most int) (string, error) {
	in = strings.Join(strings.FieldsFunc(in, func(r rune) bool { return unicode.IsSpace(r) || !unicode.IsPrint(r) }), " ")
	if n := utf8.RuneCountInString(in); n < least || n > most {
		return "", connect.NewError(connect.CodeInvalidArgument, "the "+what+" must have "+strconv.Itoa(least)+" to "+strconv.Itoa(most)+" characters")
	}
	return in, nil
}

// numbers are the limits of a plan as the database has them.
func numbers(p *resellerv1.ResellerPlan) (customers, projects pgtype.Int4, disk pgtype.Int8, err error) {
	count := func(what string, n *uint32) (pgtype.Int4, error) {
		if n == nil {
			return pgtype.Int4{}, nil
		}
		if *n == 0 || *n > maxCount {
			return pgtype.Int4{}, connect.NewError(connect.CodeInvalidArgument, "enter how many "+what+" they may have, from 1 to 100,000, or nothing for as many as they like")
		}
		return pgtype.Int4{Int32: int32(*n), Valid: true}, nil
	}
	if customers, err = count("customers", p.Customers); err != nil {
		return customers, projects, disk, err
	}
	if projects, err = count("projects", p.Projects); err != nil {
		return customers, projects, disk, err
	}
	if p.DiskBytes != nil {
		if *p.DiskBytes < account.MinDiskBytes || *p.DiskBytes > account.MaxDiskBytes {
			return customers, projects, disk, connect.NewError(connect.CodeInvalidArgument, "their disk space must be from 256 MiB to 1 PiB, or nothing for as much as they like")
		}
		disk = pgtype.Int8{Int64: int64(*p.DiskBytes), Valid: true} //nolint:gosec // bounded above
	}
	return customers, projects, disk, nil
}

// SaveResellerPlan implements the ResellerService.
func (s *Service) SaveResellerPlan(ctx context.Context, req *resellerv1.SaveResellerPlanRequest) (*resellerv1.SaveResellerPlanResponse, error) {
	by, err := callerOf(ctx)
	if err != nil {
		return nil, err
	}
	in := req.GetPlan()
	name, err := text("name", in.GetName(), 1, maxName)
	if err != nil {
		return nil, err
	}
	description, err := text("description", in.GetDescription(), 0, maxDescription)
	if err != nil {
		return nil, err
	}
	customers, projects, disk, err := numbers(in)
	if err != nil {
		return nil, err
	}
	if in.GetSells() && !in.GetOwnBrand() {
		return nil, errNoName
	}
	largest, err := uuid.Parse(in.GetLargestPlanId())
	if err != nil {
		return nil, errLargest
	}
	out, now := &resellerv1.SaveResellerPlanResponse{}, s.cfg.Now()
	err = s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		host, _, err := plans.OfHost(ctx, q, largest)
		if connect.CodeOf(err) == connect.CodeNotFound {
			return errLargest
		}
		if err != nil {
			return err
		}
		var id uuid.UUID
		action, details := audit.ActionResellerPlanSaved, map[string]string{"name": name, "largest": host.Name, "sells": strconv.FormatBool(in.GetSells())}
		for what, n := range map[string]pgtype.Int8{"customers": {Int64: int64(customers.Int32), Valid: customers.Valid}, "projects": {Int64: int64(projects.Int32), Valid: projects.Valid}, "disk_bytes": disk} {
			if n.Valid {
				details[what] = strconv.FormatInt(n.Int64, 10)
			}
		}
		if in.GetId() == "" {
			id, err = q.InsertResellerPlan(ctx, db.InsertResellerPlanParams{
				Name: name, Description: description, MostCustomers: customers, MostProjects: projects, DiskBytes: disk, PromiseMore: in.GetPromiseMore(), LargestID: largest, OwnBrand: in.GetOwnBrand(), Sells: in.GetSells(), Now: now,
			})
		} else {
			was, lerr := lockPlan(ctx, q, in.GetId())
			if lerr != nil {
				return lerr
			}
			id, details["old_name"] = was.ID, was.Name
			err = q.UpdateResellerPlan(ctx, db.UpdateResellerPlanParams{
				ID: id, Name: name, Description: description, MostCustomers: customers, MostProjects: projects, DiskBytes: disk, PromiseMore: in.GetPromiseMore(), LargestID: largest, OwnBrand: in.GetOwnBrand(), Sells: in.GetSells(), Now: now,
			})
			if err == nil && was.LargestID != largest {
				var under []uuid.UUID
				if under, err = q.ProjectsUnderResellerPlan(ctx, id); err == nil {
					err = s.cfg.Apply(ctx, tx, q, under, now)
				}
			}
		}
		if store.IsUniqueViolation(err) {
			return errNameTaken
		}
		if err != nil {
			return err
		}
		if err := s.record(ctx, q, by, action, "reseller_plan", id, details); err != nil {
			return err
		}
		all, err := q.ListResellerPlans(ctx, id)
		for _, r := range all {
			out.Plan = planMessage(r)
		}
		return err
	})
	if err != nil {
		return nil, s.fail(ctx, "save a plan for resellers", err)
	}
	return out, nil
}

// RemoveResellerPlan implements the ResellerService.
func (s *Service) RemoveResellerPlan(ctx context.Context, req *resellerv1.RemoveResellerPlanRequest) (*resellerv1.RemoveResellerPlanResponse, error) {
	by, err := callerOf(ctx)
	if err != nil {
		return nil, err
	}
	err = s.store.Tx(ctx, func(q *db.Queries) error {
		p, err := lockPlan(ctx, q, req.GetId())
		if err != nil {
			return err
		}
		all, err := q.ListResellerPlans(ctx, p.ID)
		if err != nil {
			return err
		}
		if len(all) == 1 && all[0].Resellers > 0 {
			return connect.NewError(connect.CodeFailedPrecondition, "resellers have this plan ("+strconv.Itoa(int(all[0].Resellers))+"): give them another one first")
		}
		if n, err := q.ProductsWithResellerPlan(ctx, &p.ID); err != nil {
			return err
		} else if n > 0 {
			return errPlanIsSold
		}
		if err := q.DeleteResellerPlan(ctx, p.ID); err != nil {
			return err
		}
		return s.record(ctx, q, by, audit.ActionResellerPlanRemoved, "reseller_plan", p.ID, map[string]string{"name": p.Name})
	})
	if err != nil {
		return nil, s.fail(ctx, "remove a plan for resellers", err)
	}
	return &resellerv1.RemoveResellerPlanResponse{}, nil
}
