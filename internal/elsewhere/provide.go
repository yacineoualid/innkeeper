// SPDX-License-Identifier: AGPL-3.0-only

package elsewhere

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	elsewherev1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/elsewhere/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/brands"
	"github.com/yacineoualid/innkeeper/internal/hosting"
	"github.com/yacineoualid/innkeeper/internal/plans"
	"github.com/yacineoualid/innkeeper/internal/setup"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// client is who bought something there.
type client struct{ number, name, email string }

// Provide implements the ElsewhereService. It takes two transactions: between them, the DNS says
// whose the domain is. If the second does not happen, there is a customer without a project, and
// the next call goes on from there.
func (s *Service) Provide(ctx context.Context, req *elsewherev1.ProvideRequest) (*elsewherev1.ProvideResponse, error) {
	by, err := programOf(ctx)
	if err != nil {
		return nil, err
	}
	if err := checkNumber(req.GetNumber()); err != nil {
		return nil, err
	}
	who, err := checked(req.GetClient())
	if err != nil {
		return nil, err
	}
	k := known{req.GetNumber(), req.GetUserName(), req.GetDomain()}
	out := &elsewherev1.ProvideResponse{}
	domain := ""
	if req.GetDomain() != "" {
		if domain, err = s.cfg.Hosting.CheckDomain(ctx, s.store.Queries(), req.GetDomain()); err != nil {
			out.DomainProblem = sentence(err.Error())
		}
	}

	var (
		plan     db.Plan
		customer db.Organization
	)
	err = s.tx(ctx, by, func(tx pgx.Tx, q *db.Queries) error {
		if by.reseller != nil {
			// They stay a reseller until it is done, and nobody else counts what they have.
			if _, err := q.LockResellerToCount(ctx, *by.reseller); err != nil {
				return err
			}
		}
		if plan, err = planNamed(ctx, q, by.reseller, req.GetPlan()); err != nil {
			return err
		}
		p, ok, err := s.take(ctx, q, by, k)
		if err != nil {
			return err
		}
		if ok {
			if customer, err = s.provideAgain(ctx, tx, q, by, p, who, plan); err != nil {
				return err
			}
			if _, err = q.SiteToName(ctx, p.ID); store.IsNotFound(err) {
				domain, err = "", nil // it has one, or no site that could
			}
			return err
		}
		if err := s.room(ctx, q, by, who, plan); err != nil {
			return err
		}
		if customer, err = s.customerOf(ctx, q, by, who); err != nil {
			return err
		}
		return s.meet(ctx, q, by, who, customer)
	})
	if err != nil {
		return nil, s.fail(ctx, "make what was sold in a program", err)
	}
	if domain != "" {
		if err := s.cfg.Hosting.ClaimForSite(ctx, customer.ID, domain); err != nil {
			return nil, s.fail(ctx, "see whose a domain is", err)
		}
	}
	err = s.tx(ctx, by, func(tx pgx.Tx, q *db.Queries) error {
		var id uuid.UUID
		var problem string
		p, ok, err := s.find(ctx, q, by, k)
		switch {
		case err != nil:
			return err
		case ok:
			id = p.ID
			if domain != "" {
				problem, err = s.cfg.Hosting.NameSold(ctx, tx, q, id, domain, s.cfg.Now())
			}
		default:
			// A reseller has no more than the host lets them.
			err = plans.WithRoom(ctx, q, by.reseller, func() error {
				if customer, err := q.LockCustomer(ctx, customer.ID); err != nil {
					return err
				} else if !by.has(customer) {
					return errAgain // somebody else looks after them since a moment ago
				}
				made, err := s.cfg.Hosting.MakeSold(ctx, tx, q, hosting.Sold{Customer: customer.ID, Plan: plan.ID, Domain: domain, By: by.UserID, IP: by.ip}, s.cfg.Now())
				if err != nil {
					return err
				}
				id, problem, out.Made = made.Project, made.LeftOut, true
				return q.InsertElsewhereService(ctx, db.InsertElsewhereServiceParams{ProjectID: id, ProgramID: by.UserID, Number: k.number, ClientNumber: who.number, Now: s.cfg.Now()})
			})
		}
		if err != nil {
			return err
		}
		if problem == "" && domain != "" {
			if problem, err = s.cfg.Hosting.DomainWaits(ctx, q, customer.ID, domain); err != nil {
				return err
			}
		}
		if problem != "" {
			out.DomainProblem = sentence(problem)
		}
		out.Service, err = s.message(ctx, q, by, id)
		return err
	})
	if err != nil {
		return nil, s.fail(ctx, "make what was sold in a program", err)
	}
	return out, nil
}

// room says no before there is a customer for nothing: a reseller may have no room for the project.
func (s *Service) room(ctx context.Context, q *db.Queries, by caller, who client, plan db.Plan) error {
	if by.reseller == nil {
		return nil
	}
	_, err := q.ElsewhereClient(ctx, db.ElsewhereClientParams{ProgramID: by.UserID, Number: who.number})
	if ignoreNotFound(err) != nil {
		return err
	}
	newcomer := err != nil
	has, err := plans.NumbersOf(ctx, q, *by.reseller, true)
	if err != nil {
		return err
	}
	limits, err := plans.LimitsOfPlans(ctx, q, plan.ID)
	if err != nil {
		return err
	}
	return has.RoomToSell(limits[plan.ID], newcomer)
}

// sentence ends a text as people expect it.
func sentence(text string) string {
	if text = strings.TrimSpace(text); text == "" || strings.HasSuffix(text, ".") {
		return text
	}
	return text + "."
}

// provideAgain gives a project that is there to who has it now, and the plan. It returns the
// customer that has it.
func (s *Service) provideAgain(ctx context.Context, tx pgx.Tx, q *db.Queries, by caller, p project, who client, plan db.Plan) (db.Organization, error) {
	if p.LeavingSince != nil {
		return db.Organization{}, errLeaving
	}
	org, err := s.settle(ctx, tx, q, by, p, who)
	if err != nil || p.PlanID != nil && *p.PlanID == plan.ID {
		return org, err // the plan stays as it is, also with what the staff allowed beside it
	}
	much, err := plans.TooMuch(ctx, q, p.ID, plan.ID)
	if err != nil {
		return org, err
	}
	if len(much) > 0 {
		return org, connect.NewError(connect.CodeFailedPrecondition, fmt.Sprintf("%s has more than the plan %s allows: %s. Remove some of that first", p.Name, plan.Name, strings.Join(much, "; ")))
	}
	return org, s.cfg.Hosting.SetPlan(ctx, tx, q, p.ID, plan.ID, by.UserID, by.ip, s.cfg.Now())
}

// settle sees to it that a project is its client's, and returns the customer that has it. One that
// was given to the program, and that has a customer already, stays with that one: the staff know why.
func (s *Service) settle(ctx context.Context, tx pgx.Tx, q *db.Queries, by caller, p project, who client) (db.Organization, error) {
	var org db.Organization
	if p.CustomerID == nil || p.client != "" && p.client != who.number {
		var err error
		if org, err = s.customerOf(ctx, q, by, who); err != nil {
			return org, err
		}
		if err := s.cfg.Move(ctx, tx, q, by.Principal, p.ID, &org); err != nil {
			return org, err
		}
	} else {
		var err error
		if org, err = q.LockCustomer(ctx, *p.CustomerID); err != nil {
			return org, err
		}
		if err := s.meetCustomer(ctx, q, by, who, org); err != nil {
			return org, err
		}
	}
	if p.client != who.number {
		if err := q.ElsewhereClientOf(ctx, db.ElsewhereClientOfParams{ProjectID: p.ID, ProgramID: by.UserID, ClientNumber: who.number}); err != nil {
			return org, err
		}
	}
	return org, s.meet(ctx, q, by, who, org)
}

// planNamed returns the plan of this name, of the host's or a reseller's, or says which there are.
func planNamed(ctx context.Context, q *db.Queries, of *uuid.UUID, name string) (db.Plan, error) {
	name = strings.TrimSpace(name)
	rows, err := q.ListPlans(ctx, db.ListPlansParams{ResellerID: of})
	if err != nil {
		return db.Plan{}, err
	}
	names := make([]string, len(rows))
	for i, r := range rows {
		if strings.EqualFold(r.Plan.Name, name) {
			return r.Plan, nil
		}
		names[i] = r.Plan.Name
	}
	if len(names) == 0 {
		return db.Plan{}, connect.NewError(connect.CodeFailedPrecondition, "there are no plans here yet: make one first, in the console under Plans")
	}
	slices.Sort(names)
	return db.Plan{}, connect.NewError(connect.CodeInvalidArgument, fmt.Sprintf("there is no plan %q. These are the plans: %s", clean(name, 80), strings.Join(names, ", ")))
}

// customerOf returns the customer of a client, with its lock, and makes one for a new client.
func (s *Service) customerOf(ctx context.Context, q *db.Queries, by caller, who client) (db.Organization, error) {
	c, err := q.ElsewhereClient(ctx, db.ElsewhereClientParams{ProgramID: by.UserID, Number: who.number})
	if err == nil {
		org, err := q.LockCustomer(ctx, c.CustomerID)
		if err == nil && !by.has(org) {
			err = errNotYours
		}
		return org, err
	}
	if ignoreNotFound(err) != nil {
		return db.Organization{}, err
	}
	profile, err := q.ShareProfile(ctx)
	if err != nil {
		return db.Organization{}, err
	}
	if profile == setup.ProfilePersonalServer {
		return db.Organization{}, errPersonal
	}
	// Names are unique here, and there they are not.
	name := who.name
	for _, more := range []string{"", " (" + who.number + ")", " (" + clean(by.Name, 20) + " " + who.number + ")"} {
		if most := 100 - utf8.RuneCountInString(more); utf8.RuneCountInString(who.name) > most {
			name = clean(who.name, most) + more
		} else {
			name = who.name + more
		}
		taken, err := q.CustomerNameTaken(ctx, db.CustomerNameTakenParams{ResellerID: by.reseller, Name: name})
		if err != nil {
			return db.Organization{}, err
		}
		if !taken {
			break
		}
	}
	brand := brands.Here(ctx).ID
	if by.reseller != nil {
		r, err := q.GetReseller(ctx, *by.reseller)
		if err != nil {
			return db.Organization{}, err
		}
		brand = r.BrandID
	} else if brands.Here(ctx).OfReseller {
		brand = brands.First // a program of the host's that calls at the address of a reseller
	}
	var org db.Organization
	err = plans.WithRoom(ctx, q, by.reseller, func() (err error) {
		org, err = q.InsertOrganization(ctx, db.InsertOrganizationParams{Name: name, Kind: "customer", BrandID: brand, ResellerID: by.reseller, Now: s.cfg.Now()})
		return err
	})
	if err != nil {
		return org, err // somebody else took the name at this moment, or a reseller has no room
	}
	if err := s.record(ctx, q, by, audit.ActionCustomerCreated, "customer", org.ID, map[string]string{"name": name, "number": who.number}); err != nil {
		return org, err
	}
	return org, q.InsertElsewhereClient(ctx, db.InsertElsewhereClientParams{ProgramID: by.UserID, Number: who.number, CustomerID: org.ID, Now: s.cfg.Now()})
}

// meetCustomer writes down that a customer who was here before is a client there, unless the
// client is another one's already, or the customer another client.
func (s *Service) meetCustomer(ctx context.Context, q *db.Queries, by caller, who client, org db.Organization) error {
	_, err := q.ElsewhereClient(ctx, db.ElsewhereClientParams{ProgramID: by.UserID, Number: who.number})
	if err == nil || ignoreNotFound(err) != nil {
		return err
	}
	return q.InsertElsewhereClient(ctx, db.InsertElsewhereClientParams{ProgramID: by.UserID, Number: who.number, CustomerID: org.ID, Now: s.cfg.Now()})
}
