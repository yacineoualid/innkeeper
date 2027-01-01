// SPDX-License-Identifier: AGPL-3.0-only

// Package customers manages the host's customers, the people in them, and the
// guests of single projects (ADR-0034). Who may call what is checked before,
// by the interceptor in package auth.
package customers

import (
	"context"
	"errors"
	"log/slog"
	"net/netip"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/timestamppb"

	brandv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/brand/v1"
	customerv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/customer/v1"
	"github.com/yacineoualid/innkeeper/gen/go/innkeeper/customer/v1/customerv1connect"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/brands"
	"github.com/yacineoualid/innkeeper/internal/hosting/suspend"
	"github.com/yacineoualid/innkeeper/internal/identity"
	"github.com/yacineoualid/innkeeper/internal/jobs"
	"github.com/yacineoualid/innkeeper/internal/mailer"
	"github.com/yacineoualid/innkeeper/internal/plans"
	"github.com/yacineoualid/innkeeper/internal/setup"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// EventProjectMoved is published when a project belongs to another customer, or to
// the host. Its subject is the project's ID.
const EventProjectMoved = "customers.project_moved"

// Publisher adds events to a transaction; *jobs.Runner is one.
type Publisher interface {
	Publish(ctx context.Context, tx pgx.Tx, e jobs.Event) error
}

// Config configures the service.
type Config struct {
	// Now is the clock; nil means time.Now.
	Now    func() time.Time
	Events Publisher
	Access auth.Access
	// InvitationURL returns the address of the invitation page for a token, at the panel's
	// address for a brand, as identity.InvitationURL does.
	InvitationURL func(ctx context.Context, q *db.Queries, brand uuid.UUID, token string) (string, error)
	// Face is how the panel looks to a customer, as brands.Book.FaceFor says; nil for as always.
	Face func(ctx context.Context, q *db.Queries, customer uuid.UUID) (*brandv1.Face, error)
	// Emails reports whether there is a relay for emails, and Send sends one,
	// as notices.Service does.
	Emails func(ctx context.Context, q *db.Queries) (bool, error)
	Send   func(ctx context.Context, brand uuid.UUID, m mailer.Email) error
	// Added caps how many customers a reseller adds, each of which sends an email to somebody. nil
	// is 50 at once, and then two an hour.
	Added *auth.Limiter
	// SendBackIn has an email with a way back in sent to somebody, as
	// identity.BackIn.Ask does.
	SendBackIn func(ctx context.Context, tx pgx.Tx, q *db.Queries, user uuid.UUID, by *uuid.UUID, from *netip.Addr) error
	// RemoveKeys removes SSH keys from their projects, as
	// hosting.Service.RemoveKeys does.
	RemoveKeys func(ctx context.Context, tx pgx.Tx, q *db.Queries, keys []uuid.UUID, by uuid.UUID, ip *netip.Addr) error
	// ProjectChanged has a project's server learn of what it may have, as
	// hosting.Service.ProjectChanged does.
	ProjectChanged func(ctx context.Context, tx pgx.Tx, project uuid.UUID) error
}

// Service manages customers and their people.
type Service struct {
	store *store.Store
	cfg   Config
	log   *slog.Logger
}

var (
	_ customerv1connect.CustomerServiceHandler = (*Service)(nil)
	_ customerv1connect.PeopleServiceHandler   = (*Service)(nil)
)

// New returns the service. Subscribe its Subscribers to the job runner.
func New(st *store.Store, cfg Config, log *slog.Logger) *Service {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Added == nil {
		cfg.Added = auth.NewLimiter(50, 30*time.Minute, cfg.Now)
	}
	return &Service{store: st, cfg: cfg, log: log}
}

// Register adds the services to the web API's server.
func (s *Service) Register(server *connect.Server) {
	customerv1connect.RegisterCustomerServiceHandler(server, s)
	customerv1connect.RegisterPeopleServiceHandler(server, s)
}

var (
	errNoCustomer = connect.NewError(connect.CodeNotFound, "no customer has this ID")
	errNoBrand    = connect.NewError(connect.CodeNotFound, "no brand has this ID")
	errNoReseller = connect.NewError(connect.CodeNotFound, "no reseller has this ID")
	errNoProject  = connect.NewError(connect.CodeNotFound, "no project has this ID, or it is being removed")
	errNameTaken  = connect.NewError(connect.CodeAlreadyExists, "another customer has this name")
)

// fail returns err as it is if it is for people, and otherwise logs it.
func (s *Service) fail(ctx context.Context, doing string, err error) error {
	var known *connect.Error
	if errors.As(err, &known) {
		return err
	}
	s.log.ErrorContext(ctx, "could not "+doing, "error", err)
	return connect.NewError(connect.CodeInternal, "something went wrong; the control plane's log says what")
}

// caller is who calls, and from where.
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

// record writes an event to the audit log.
func (s *Service) record(ctx context.Context, q *db.Queries, by caller, action, kind string, id uuid.UUID, details map[string]string) error {
	_, err := audit.Append(ctx, q, s.cfg.Now(), audit.Event{
		Action: action, ActorUserID: &by.UserID, ActorIP: &by.ip, TargetType: kind, TargetID: id.String(), Details: details,
	})
	return err
}

// ListCustomers implements the CustomerService.
func (s *Service) ListCustomers(ctx context.Context, req *customerv1.ListCustomersRequest) (*customerv1.ListCustomersResponse, error) {
	of, err := resellerOf(req.GetResellerId())
	if err != nil {
		return nil, err
	}
	rows, err := s.store.Queries().ListCustomers(ctx, of)
	if err != nil {
		return nil, s.fail(ctx, "list the customers", err)
	}
	out := &customerv1.ListCustomersResponse{}
	for _, r := range rows {
		out.Customers = append(out.Customers, &customerv1.Customer{
			Id: r.ID.String(), Name: r.Name, CreatedAt: timestamppb.New(r.CreatedAt), Projects: r.Projects, People: r.People, Owners: r.Owners, BrandId: r.BrandID.String(),
			Reseller: r.Reseller, Customers: r.Customers, SellerId: r.SellerID.String(),
		})
		if r.ResellerID != nil {
			out.Customers[len(out.Customers)-1].ResellerId = r.ResellerID.String()
		}
		if r.NewUntil != nil {
			out.Customers[len(out.Customers)-1].NewUntil = timestamppb.New(*r.NewUntil)
		}
	}
	return out, nil
}

// resellerOf returns whom a request names as a reseller; nil for nobody.
func resellerOf(id string) (*uuid.UUID, error) {
	if id == "" {
		return nil, nil
	}
	of, err := uuid.Parse(id)
	if err != nil {
		return nil, errNoReseller
	}
	return &of, nil
}

// CreateCustomer implements the CustomerService.
func (s *Service) CreateCustomer(ctx context.Context, req *customerv1.CreateCustomerRequest) (*customerv1.CreateCustomerResponse, error) {
	by, err := callerOf(ctx)
	if err != nil {
		return nil, err
	}
	name, err := identity.CheckName(req.GetName())
	if err != nil {
		return nil, err
	}
	of, err := resellerOf(req.GetResellerId())
	if err != nil {
		return nil, err
	}
	if of != nil && by.Role == "" {
		if ok, _ := s.cfg.Added.AllowPerson(*of); !ok {
			return nil, connect.NewError(connect.CodeResourceExhausted, "you have added many customers in a short time: try again in an hour")
		}
	}
	brand := brands.First
	if req.GetBrandId() != "" {
		if brand, err = uuid.Parse(req.GetBrandId()); err != nil {
			return nil, errNoBrand
		}
	}
	out := &customerv1.CreateCustomerResponse{}
	add := func(tx pgx.Tx, q *db.Queries) error {
		details := map[string]string{"name": name}
		if of != nil {
			r, err := q.LockReseller(ctx, *of)
			if store.IsNotFound(err) {
				return errNoReseller
			}
			if err != nil {
				return err
			}
			// They know the host by the name by which the reseller does.
			brand, details["reseller"] = r.BrandID, r.Name
		}
		b, err := q.LockBrand(ctx, brand)
		if store.IsNotFound(err) || err == nil && b.ResellerID != nil && of == nil {
			return errNoBrand // or it is a reseller's, and so for their customers
		} else if err != nil {
			return err
		}
		profile, err := q.ShareProfile(ctx)
		if err != nil {
			return err
		}
		if profile == setup.ProfilePersonalServer {
			return connect.NewError(connect.CodeFailedPrecondition, "this is a personal server: let customers in first, in Settings under Profile")
		}
		org, err := q.InsertOrganization(ctx, db.InsertOrganizationParams{Name: name, Kind: "customer", BrandID: brand, ResellerID: of, Now: s.cfg.Now()})
		if store.IsUniqueViolation(err) {
			return errNameTaken
		}
		if err != nil {
			return err
		}
		if err := s.record(ctx, q, by, audit.ActionCustomerCreated, "customer", org.ID, details); err != nil {
			return err
		}
		out.Customer = &customerv1.Customer{Id: org.ID.String(), Name: name, CreatedAt: timestamppb.New(org.CreatedAt), BrandId: brand.String(), ResellerId: req.GetResellerId(), SellerId: b.SellerID.String()}
		out.Invitation, out.Url, err = s.invite(ctx, tx, q, by, place{org: org}, req.GetOwnerEmail(), auth.CustomerOwner)
		return err
	}
	err = s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		if of != nil {
			if _, err := q.GetReseller(ctx, *of); store.IsNotFound(err) {
				return errNoReseller
			} else if err != nil {
				return err
			}
		}
		return plans.WithRoom(ctx, q, of, func() error { return add(tx, q) })
	})
	if err != nil {
		return nil, s.fail(ctx, "add a customer", err)
	}
	return out, nil
}

// RenameCustomer implements the CustomerService.
func (s *Service) RenameCustomer(ctx context.Context, req *customerv1.RenameCustomerRequest) (*customerv1.RenameCustomerResponse, error) {
	by, err := callerOf(ctx)
	if err != nil {
		return nil, err
	}
	name, err := identity.CheckName(req.GetName())
	if err != nil {
		return nil, err
	}
	err = s.store.Tx(ctx, func(q *db.Queries) error {
		org, err := lockCustomer(ctx, q, req.GetId())
		if err != nil || org.Name == name {
			return err
		}
		if _, err := q.RenameCustomer(ctx, db.RenameCustomerParams{ID: org.ID, Name: name}); store.IsUniqueViolation(err) {
			return errNameTaken
		} else if err != nil {
			return err
		}
		return s.record(ctx, q, by, audit.ActionCustomerRenamed, "customer", org.ID, map[string]string{"name": name, "was": org.Name})
	})
	if err != nil {
		return nil, s.fail(ctx, "rename a customer", err)
	}
	return &customerv1.RenameCustomerResponse{}, nil
}

// RemoveCustomer implements the CustomerService.
func (s *Service) RemoveCustomer(ctx context.Context, req *customerv1.RemoveCustomerRequest) (*customerv1.RemoveCustomerResponse, error) {
	by, err := callerOf(ctx)
	if err != nil {
		return nil, err
	}
	err = s.store.Tx(ctx, func(q *db.Queries) error {
		org, err := lockCustomer(ctx, q, req.GetId())
		if err != nil {
			return err
		}
		left, err := WhatIsLeft(ctx, q, org.ID)
		if err != nil {
			return err
		}
		first := ""
		switch {
		case left.Customers:
			first = " still has customers: give them to somebody else first"
		case len(left.Projects) > 0:
			first = " still has projects: remove them, or give them to somebody else, first"
		case len(left.Products) > 0:
			first = " still has products: end what they have first"
		case len(left.Orders) > 0:
			first = " still has an order that is not done: see to it under Orders and shop first"
		case left.Bills:
			first = " still has open bills, or credit: settle that first"
		case left.Books:
			first = " sold here as a firm of their own, and the law wants its books kept: end all else, and leave this"
		}
		if first != "" {
			return connect.NewError(connect.CodeFailedPrecondition, org.Name+first)
		}
		if err := Close(ctx, q, org.ID); err != nil {
			return err
		}
		return s.record(ctx, q, by, audit.ActionCustomerRemoved, "customer", org.ID, map[string]string{"name": org.Name})
	})
	if err != nil {
		return nil, s.fail(ctx, "remove a customer", err)
	}
	return &customerv1.RemoveCustomerResponse{}, nil
}

// Left is what stands in the way of closing a customer.
type Left struct {
	// Projects, Products and Orders are named.
	Projects, Products, Orders []string
	// Customers says that it is a reseller, and still has some.
	Customers bool
	// Bills says that there are bills that are not paid, or money that is theirs. Nobody could
	// settle that any more.
	Bills bool
	// Books says that it sold here as a firm of its own, as a reseller, whose books have to be kept.
	Books bool
}

// Nothing reports whether a customer can be closed.
func (l Left) Nothing() bool {
	return len(l.Projects)+len(l.Products)+len(l.Orders) == 0 && !l.Bills && !l.Customers && !l.Books
}

// WhatIsLeft returns what stands in the way of closing a customer.
func WhatIsLeft(ctx context.Context, q *db.Queries, customer uuid.UUID) (Left, error) {
	var l Left
	rows, err := q.LeftOfCustomer(ctx, customer)
	if err != nil {
		return l, err
	}
	for _, r := range rows {
		switch r.Kind {
		case "project":
			l.Projects = append(l.Projects, r.Name)
		case "product":
			l.Products = append(l.Products, r.Name)
		default:
			l.Orders = append(l.Orders, r.Name)
		}
	}
	if l.Bills, err = q.AccountIsOpen(ctx, customer); err != nil {
		return l, err
	}
	n, err := q.CustomersOfReseller(ctx, customer)
	if err != nil {
		return l, err
	}
	l.Customers = n > 0
	if _, err = q.FirmOfReseller(ctx, customer); store.IsNotFound(err) {
		return l, nil
	}
	l.Books = err == nil
	return l, err
}

// Close closes a customer of whom nothing is left. Whoever calls it has locked it. Its bills stay,
// as the law wants it (ADR-0047).
func Close(ctx context.Context, q *db.Queries, customer uuid.UUID) error {
	// A removed project that comes back is the host's then, who has other plans than a reseller.
	if of, err := plans.Reseller(ctx, q, &customer); err != nil {
		return err
	} else if of != nil {
		if _, err := plans.GoesTo(ctx, q, customer); err != nil {
			return err
		}
	}
	if err := errors.Join(q.DeleteDraftsOfCustomer(ctx, customer), q.LetGoOfRemovedProjects(ctx, &customer), q.ForgetWhoOrdered(ctx, customer), q.ForgetOldBillsOf(ctx, customer)); err != nil {
		return err
	}
	_, err := q.DeleteCustomer(ctx, customer)
	return err
}

// MoveProject implements the CustomerService.
func (s *Service) MoveProject(ctx context.Context, req *customerv1.MoveProjectRequest) (*customerv1.MoveProjectResponse, error) {
	by, err := callerOf(ctx)
	if err != nil {
		return nil, err
	}
	project, err := uuid.Parse(req.GetProjectId())
	if err != nil {
		return nil, errNoProject
	}
	if req.GetCustomerId() == "" && plans.Held(ctx) {
		return nil, connect.NewError(connect.CodeInvalidArgument, "choose the customer who gets the project")
	}
	err = s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		// The customer first, as RemoveCustomer has it.
		var to *db.Organization
		if req.GetCustomerId() != "" {
			org, err := lockCustomer(ctx, q, req.GetCustomerId())
			if err != nil {
				return err
			}
			to = &org
		}
		return s.Move(ctx, tx, q, by.Principal, project, to)
	})
	if err != nil {
		return nil, s.fail(ctx, "move a project", err)
	}
	return &customerv1.MoveProjectResponse{}, nil
}

// Move gives a project to a customer, or with nil to the host itself, in a transaction that has the
// customer's lock.
func (s *Service) Move(ctx context.Context, tx pgx.Tx, q *db.Queries, by *auth.Principal, project uuid.UUID, to *db.Organization) error {
	a, err := q.LockHostingAccount(ctx, project)
	if store.IsNotFound(err) || err == nil && a.RemovedAt != nil {
		return errNoProject
	}
	if err != nil {
		return err
	}
	if (to == nil) == (a.CustomerID == nil) && (to == nil || to.ID == *a.CustomerID) {
		return nil
	}
	// What a customer has for it would be left behind.
	if has, err := q.ProductsOfProject(ctx, a.ID); err != nil {
		return err
	} else if len(has) > 0 {
		return connect.NewError(connect.CodeFailedPrecondition,
			a.Name+" belongs to what its customer has ("+strings.Join(has, ", ")+"): end that first, and keep the project")
	}
	was, err := plans.Reseller(ctx, q, a.CustomerID)
	if err != nil {
		return err
	}
	// Whoever else looks after it has other plans, did not suspend it, and does not sell it in the same program.
	otherSide := to == nil && was != nil || to != nil && ((was == nil) != (to.ResellerID == nil) || was != nil && *was != *to.ResellerID)
	if otherSide && to != nil && to.ResellerID != nil {
		if sold, err := q.SoldElsewhereBy(ctx, a.ID); err != nil {
			return err
		} else if sold != "" {
			return connect.NewError(connect.CodeFailedPrecondition, a.Name+" is sold in "+sold+": take it back from that first, under Programs")
		}
	}
	details := map[string]string{"name": a.Name}
	var customer *uuid.UUID
	if to != nil {
		customer, details["to"] = &to.ID, to.Name
	}
	if a.CustomerID != nil {
		org, err := q.GetCustomer(ctx, *a.CustomerID)
		if err != nil {
			return err
		}
		details["from"] = org.Name
	}
	now := s.cfg.Now()
	if otherSide {
		if err := errors.Join(plans.Detach(ctx, q, a.ID), OtherSide(ctx, q, []uuid.UUID{a.ID}, to == nil || to.ResellerID == nil)); err != nil {
			return err
		}
	}
	if err := q.SetProjectCustomer(ctx, db.SetProjectCustomerParams{ID: a.ID, CustomerID: customer, Now: now}); err != nil {
		return err
	}
	if to != nil {
		// Its domains go with it, as the staff say so.
		if err := q.ClaimsOfMoved(ctx, db.ClaimsOfMovedParams{AccountID: a.ID, CustomerID: to.ID, Now: now}); err != nil {
			return err
		}
	}
	// Guests were let in by whoever had it.
	if _, err := q.DeleteGuests(ctx, a.ID); err != nil {
		return err
	}
	if err := q.RevokeProjectInvitations(ctx, db.RevokeProjectInvitationsParams{AccountID: &a.ID, Now: now}); err != nil {
		return err
	}
	if err := s.record(ctx, q, caller{by, auth.PeerAddr(ctx)}, audit.ActionProjectMoved, "hosting_account", a.ID, details); err != nil {
		return err
	}
	if s.cfg.Events == nil {
		return nil
	}
	// One of them may be new, and the other not (ADR-0052). And who looks after it now may give it less.
	if err := s.projectChanged(ctx, tx, q, a.ID); err != nil {
		return err
	}
	return s.cfg.Events.Publish(ctx, tx, jobs.Event{Type: EventProjectMoved, Subject: a.ID.String()})
}

// OtherSide has projects that a reseller suspended stay so when they go to the host: then it is the
// staff who let them go on. With another reseller, it is that one. No program sells them any more: those of the
// one before reach nothing of the next.
func OtherSide(ctx context.Context, q *db.Queries, projects []uuid.UUID, toHost bool) error {
	becomes := suspend.Reseller
	if toHost {
		becomes = suspend.Staff
	}
	if err := q.LeavePrograms(ctx, db.LeaveProgramsParams{Projects: projects, Becomes: string(becomes)}); err != nil || !toHost {
		return err
	}
	return errors.Join(q.ResellersReasonsToStaff(ctx, projects), q.ForgetResellersReasons(ctx, projects))
}

func lockCustomer(ctx context.Context, q *db.Queries, id string) (db.Organization, error) {
	u, err := uuid.Parse(id)
	if err != nil {
		return db.Organization{}, errNoCustomer
	}
	org, err := q.LockCustomer(ctx, u)
	if store.IsNotFound(err) {
		return org, errNoCustomer
	}
	return org, err
}
