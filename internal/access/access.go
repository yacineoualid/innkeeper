// SPDX-License-Identifier: AGPL-3.0-only

// Package access knows whose project is whose (ADR-0034): which customer has
// it, who its people are, who is let into one project only, and which reseller
// looks after the customer (ADR-0068).
package access

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"

	optionsv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/options/v1"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// kinds are the kinds of things in projects, as the query ProjectOf has them.
var kinds = map[optionsv1.Names]string{
	optionsv1.Names_NAMES_PROJECT:       "project",
	optionsv1.Names_NAMES_SITE:          "site",
	optionsv1.Names_NAMES_PROCESS:       "process",
	optionsv1.Names_NAMES_CONTAINER_APP: "container_app",
	optionsv1.Names_NAMES_DATABASE:      "database",
	optionsv1.Names_NAMES_DATABASE_USER: "database_user",
	optionsv1.Names_NAMES_SSH_KEY:       "ssh_key",
	optionsv1.Names_NAMES_BACKUP:        "backup",
	optionsv1.Names_NAMES_ZONE:          "zone",
	optionsv1.Names_NAMES_MAIL_DOMAIN:   "mail_domain",
	optionsv1.Names_NAMES_MAILBOX:       "mailbox",
	optionsv1.Names_NAMES_FTP_ACCOUNT:   "ftp_account",
}

// sold are the kinds of things that belong to one firm which sells, or to somebody who buys from one, as the
// query SellersOf has them.
var sold = map[optionsv1.Names]string{
	optionsv1.Names_NAMES_SELLER:       "seller",
	optionsv1.Names_NAMES_CUSTOMER:     "customer",
	optionsv1.Names_NAMES_PROJECT:      "project",
	optionsv1.Names_NAMES_PRODUCT:      "product",
	optionsv1.Names_NAMES_PRICE:        "price",
	optionsv1.Names_NAMES_VOUCHER:      "voucher",
	optionsv1.Names_NAMES_TERMS:        "terms",
	optionsv1.Names_NAMES_TAX_RATE:     "tax_rate",
	optionsv1.Names_NAMES_SUBSCRIPTION: "subscription",
	optionsv1.Names_NAMES_INVOICE:      "invoice",
	optionsv1.Names_NAMES_BANK_ENTRY:   "bank_entry",
	optionsv1.Names_NAMES_ORDER:        "order",
	optionsv1.Names_NAMES_CANCELLATION: "cancellation",
	optionsv1.Names_NAMES_WITHDRAWAL:   "withdrawal",
	optionsv1.Names_NAMES_PRICE_CHANGE: "price_change",
	optionsv1.Names_NAMES_UNWELCOME:    "unwelcome",
}

// Service is the auth.Access of the installation.
type Service struct {
	store *store.Store
	now   func() time.Time
}

var _ auth.Access = (*Service)(nil)

// New returns the service. now is the clock; nil means time.Now.
func New(st *store.Store, now func() time.Time) *Service {
	if now == nil {
		now = time.Now
	}
	return &Service{store: st, now: now}
}

// ScopeOf implements auth.Access. A kind that is in no project and of no
// customer, such as a server, is nowhere.
func (s *Service) ScopeOf(ctx context.Context, kind optionsv1.Names, id uuid.UUID) (auth.Scope, bool, error) {
	q := s.store.Queries()
	var (
		scope auth.Scope
		err   error
	)
	switch kind {
	case optionsv1.Names_NAMES_CUSTOMER:
		_, err = q.GetCustomer(ctx, id)
		scope = auth.InCustomer(id)
	case optionsv1.Names_NAMES_RESELLER:
		_, err = q.GetReseller(ctx, id)
		scope = auth.OfReseller(id)
	case optionsv1.Names_NAMES_PLAN:
		var of *uuid.UUID
		if of, err = q.ResellerOfPlan(ctx, id); of != nil {
			scope = auth.OfReseller(*of)
		} else if err == nil {
			return scope, false, nil // the host's
		}
	case optionsv1.Names_NAMES_BRAND:
		var of *uuid.UUID
		if of, err = q.ResellerOfBrand(ctx, id); of != nil {
			scope = auth.OfReseller(*of)
		} else if err == nil {
			return scope, false, nil // the host's
		}
	case optionsv1.Names_NAMES_TICKET, optionsv1.Names_NAMES_TICKET_MESSAGE:
		of := q.TicketReseller
		if kind == optionsv1.Names_NAMES_TICKET_MESSAGE {
			of = q.ResellerOfMessage
		}
		var who *uuid.UUID
		if who, err = of(ctx, id); who != nil {
			scope = auth.OfReseller(*who)
		} else if err == nil {
			return scope, false, nil // the host's staff answer it
		}
	case optionsv1.Names_NAMES_PROGRAM:
		var customer *uuid.UUID
		if customer, err = q.ProgramScope(ctx, id); customer != nil {
			scope = auth.InCustomer(*customer)
		} else if err == nil {
			return scope, false, nil // the host's
		}
	case optionsv1.Names_NAMES_INVITATION:
		var inv db.InvitationScopeRow
		inv, err = q.InvitationScope(ctx, id)
		switch {
		case inv.AccountID != nil:
			scope = auth.InProject(*inv.AccountID)
		case inv.Kind == "customer":
			scope = auth.InCustomer(inv.OrganizationID)
		case err == nil:
			return scope, false, nil // to the staff
		}
	default:
		k, ok := kinds[kind]
		if !ok {
			return scope, false, nil
		}
		scope.Project, err = q.ProjectOf(ctx, db.ProjectOfParams{Kind: k, ID: id})
	}
	if store.IsNotFound(err) {
		return auth.Scope{}, false, nil
	}
	return scope, err == nil, err
}

// May implements auth.Access.
func (s *Service) May(ctx context.Context, p *auth.Principal, in auth.Scope, permission string) (bool, error) {
	if p.Can(permission) {
		return true, nil
	}
	q := s.store.Queries()
	if auth.ForBuyers(permission) {
		// The host sells nothing to those whom a reseller looks after (ADR-0068): its terms, and the ways to
		// pay it, are none of their business.
		buys, err := q.BuysFromHost(ctx, db.BuysFromHostParams{CustomerID: in.Customer, ProjectID: in.Project})
		if err != nil && !store.IsNotFound(err) || err == nil && !buys {
			return false, err
		}
	}
	if customer, project, ok := p.Place(); ok {
		// Whatever roles of their own they have do not count.
		if project != uuid.Nil && in.Project != project {
			return false, nil
		}
		of, stopped, byStaff := in.Customer, false, false
		if in.Project != uuid.Nil {
			a, err := q.GetHostingAccount(ctx, in.Project)
			if store.IsNotFound(err) {
				return false, nil
			}
			if err != nil {
				return false, err
			}
			stopped = a.SuspendedAt != nil
			if a.CustomerID != nil {
				of = *a.CustomerID
			}
			if stopped {
				if byStaff, err = q.SuspendedByStaff(ctx, in.Project); err != nil {
					return false, err
				}
			}
		}
		return of == customer && p.CanThere(permission) && (!stopped || auth.WhileSuspended(permission, byStaff)), nil
	}
	switch {
	case in.Reseller != uuid.Nil:
		role, err := q.RoleInReseller(ctx, db.RoleInResellerParams{ResellerID: in.Reseller, UserID: p.UserID})
		if store.IsNotFound(err) {
			return false, nil
		}
		if err != nil || !auth.ResellerCan(role, permission) {
			return false, err
		}
		return s.notStopped(ctx, in, permission)
	case in.Customer != uuid.Nil:
		r, err := q.RolesInCustomer(ctx, db.RolesInCustomerParams{CustomerID: in.Customer, UserID: p.UserID})
		switch {
		case err != nil:
			return false, err
		case auth.CustomerCan(r.InCustomer, permission):
			return true, nil
		case !auth.ResellerCan(r.InReseller, permission):
			return false, nil
		}
		return s.notStopped(ctx, in, permission)
	}
	rows, err := q.RolesInProject(ctx, db.RolesInProjectParams{UserID: p.UserID, AccountID: in.Project})
	if err != nil {
		return false, err
	}
	for _, r := range rows {
		can, goesOn := auth.GuestCan, auth.WhileSuspended
		switch r.InWhat {
		case "customer":
			can = auth.CustomerCan
		case "reseller":
			can, goesOn = auth.ResellerCan, auth.ResellerWhileSuspended
		}
		if !can(r.Role, permission) || r.Suspended && !goesOn(permission, r.ByStaff) {
			continue
		}
		if r.InWhat == "reseller" {
			if ok, err := s.notStopped(ctx, in, permission); err != nil {
				return false, err
			} else if !ok {
				continue
			}
		}
		return true, nil
	}
	return false, nil
}

// notStopped reports whether the reseller of a scope may do something now: whether the host has not stopped
// them, or lets them do it all the same.
func (s *Service) notStopped(ctx context.Context, in auth.Scope, permission string) (bool, error) {
	if auth.ResellerWhileStopped(permission) {
		return true, nil
	}
	of, err := s.ResellerOf(ctx, in)
	if err != nil || of == uuid.Nil {
		return false, err
	}
	stopped, err := s.store.Queries().ResellerIsStopped(ctx, of)
	return err == nil && !stopped, err
}

// Stopped implements auth.Access.
func (s *Service) Stopped(ctx context.Context, p *auth.Principal, in auth.Scope, permission string) (bool, error) {
	of, err := s.ResellerOf(ctx, in)
	if err != nil || of == uuid.Nil {
		return false, err
	}
	q := s.store.Queries()
	role, err := q.RoleInReseller(ctx, db.RoleInResellerParams{ResellerID: of, UserID: p.UserID})
	if store.IsNotFound(err) || err == nil && !auth.ResellerCan(role, permission) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return q.ResellerIsStopped(ctx, of)
}

// ResellerOf implements auth.Access.
func (s *Service) ResellerOf(ctx context.Context, in auth.Scope) (uuid.UUID, error) {
	if in.Reseller != uuid.Nil {
		return in.Reseller, nil
	}
	of, err := s.store.Queries().ResellerOf(ctx, db.ResellerOfParams{ProjectID: in.Project, CustomerID: in.Customer})
	if store.IsNotFound(err) || err == nil && of == nil {
		return uuid.Nil, nil
	}
	if err != nil {
		return uuid.Nil, err
	}
	return *of, nil
}

// SellersOf implements auth.Access.
func (s *Service) SellersOf(ctx context.Context, kind optionsv1.Names, ids []uuid.UUID) ([]uuid.UUID, error) {
	k, ok := sold[kind]
	if !ok {
		return nil, fmt.Errorf("nobody knows to whom a thing of the kind %s belongs", kind)
	}
	return s.store.Queries().SellersOf(ctx, db.SellersOfParams{Kind: k, Ids: ids})
}

// Suspended implements auth.Access.
func (s *Service) Suspended(ctx context.Context, in auth.Scope) (bool, error) {
	if in.Project == uuid.Nil {
		return false, nil
	}
	a, err := s.store.Queries().GetHostingAccount(ctx, in.Project)
	if store.IsNotFound(err) {
		return false, nil
	}
	return a.SuspendedAt != nil, err
}

// Look finds a look at a customer's panel that p began in this browser and that
// is not over, for auth.Checks.
func (s *Service) Look(ctx context.Context, p *auth.Principal, id string) (*auth.Look, error) {
	look, err := uuid.Parse(id)
	if err != nil {
		return nil, nil //nolint:nilerr // no ID of a look is the same as one that is over
	}
	row, err := s.store.Queries().GetLook(ctx, db.GetLookParams{ID: look, UserID: &p.UserID, SessionID: p.SessionID, Now: s.now()})
	if store.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	out := &auth.Look{ID: row.ID, Customer: row.CustomerID, CustomerName: row.CustomerName, EndsAt: row.EndsAt}
	if row.ProjectID != nil {
		out.Project = *row.ProjectID
	}
	return out, nil
}

// Still implements auth.Access. Neither a look nor a program opens anything that could go on.
func (s *Service) Still(ctx context.Context, p *auth.Principal, in auth.Scope, permission string) (bool, error) {
	if p.Look != nil || p.Program != nil {
		return false, nil
	}
	row, err := s.store.Queries().GetSessionNow(ctx, db.GetSessionNowParams{ID: p.SessionID, Now: s.now()})
	if store.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	now := &auth.Principal{UserID: row.UserID, SessionID: row.ID, Email: row.Email, Name: row.Name, Role: row.HostRole}
	return s.May(ctx, now, in, permission)
}
