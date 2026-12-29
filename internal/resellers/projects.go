// SPDX-License-Identifier: AGPL-3.0-only

package resellers

import (
	"context"
	"errors"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	resellerv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/reseller/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// GiveToReseller implements the ResellerService: projects that no customer has, such as those of a
// reseller on another server (ADR-0068, decision 22), go to a reseller, each with a customer.
func (s *Service) GiveToReseller(ctx context.Context, req *resellerv1.GiveToResellerRequest) (*resellerv1.GiveToResellerResponse, error) {
	by, err := callerOf(ctx)
	if err != nil {
		return nil, err
	}
	if n := len(req.GetProjectIds()); n == 0 || n > mostGiven {
		return nil, errManyTheirs
	}
	to, err := uuid.Parse(req.GetResellerId())
	if err != nil {
		return nil, errNoReseller
	}
	if _, err := s.store.Queries().GetReseller(ctx, to); store.IsNotFound(err) {
		return nil, errNoReseller
	} else if err != nil {
		return nil, s.fail(ctx, "give projects to a reseller", err)
	}
	out := &resellerv1.GiveToResellerResponse{}
	for _, raw := range req.GetProjectIds() {
		one := &resellerv1.GivenProject{Id: raw}
		id, err := uuid.Parse(raw)
		if err != nil {
			err = errNoProject
		} else {
			err = s.giveProject(ctx, by, id, to, one)
		}
		var known *connect.Error
		switch {
		case errors.As(err, &known):
			one.Problem, one.CustomerName = known.Message(), ""
		case err != nil:
			return nil, s.fail(ctx, "give projects to a reseller", err)
		}
		out.Projects = append(out.Projects, one)
	}
	return out, nil
}

func (s *Service) giveProject(ctx context.Context, by caller, id, to uuid.UUID, out *resellerv1.GivenProject) error {
	return s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		r, err := q.LockReseller(ctx, to)
		if store.IsNotFound(err) {
			return errNoReseller
		}
		if err != nil {
			return err
		}
		p, err := q.ProjectToGive(ctx, id)
		if store.IsNotFound(err) {
			return errNoProject
		}
		if err != nil {
			return err
		}
		out.Name = p.Name
		if p.CustomerID != nil {
			return connect.NewError(connect.CodeFailedPrecondition, "it belongs to a customer: give this customer to the reseller, with all their projects")
		}
		if out.CustomerName, err = q.FreeCustomerName(ctx, db.FreeCustomerNameParams{Name: p.Called, ResellerID: to}); err != nil {
			return err
		}
		org, err := q.InsertOrganization(ctx, db.InsertOrganizationParams{Name: out.CustomerName, Kind: "customer", BrandID: r.BrandID, ResellerID: &to, Now: s.cfg.Now()})
		if store.IsUniqueViolation(err) {
			return connect.NewError(connect.CodeAborted, "somebody else made a customer with this name at the same moment: try again")
		}
		if err != nil {
			return err
		}
		if err := s.record(ctx, q, by, audit.ActionCustomerCreated, "customer", org.ID, map[string]string{"name": org.Name, "reseller": r.Name, "project": p.Name}); err != nil {
			return err
		}
		return s.cfg.Move(ctx, tx, q, by.Principal, id, &org)
	})
}
