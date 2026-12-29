// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"context"
	"errors"
	"net/netip"
	"slices"
	"strconv"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	"github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1/hostingv1connect"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/hosting/account"
	"github.com/yacineoualid/innkeeper/internal/jobs"
	"github.com/yacineoualid/innkeeper/internal/plans"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

type handler struct{ s *Service }

var _ hostingv1connect.HostingServiceHandler = handler{}

var (
	errNotFound   = connect.NewError(connect.CodeNotFound, "no account has this ID, or it is being removed")
	errNoCustomer = connect.NewError(connect.CodeNotFound, "no customer has this ID")
	errNoID       = connect.NewError(connect.CodeInvalidArgument, "an account ID is required")
)

func (h handler) ListAccounts(ctx context.Context, req *hostingv1.ListAccountsRequest) (*hostingv1.ListAccountsResponse, error) {
	s := h.s
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	q := s.store.Queries()
	var of *uuid.UUID
	if req.GetResellerId() != "" {
		id, err := uuid.Parse(req.GetResellerId())
		if err != nil {
			return nil, connect.NewError(connect.CodeNotFound, "no reseller has this ID")
		}
		of = &id
	}
	if !p.Can(auth.PermHostingRead) {
		return s.projectsOf(ctx, q, p, of)
	}
	rows, err := q.ListHostingAccounts(ctx, db.ListHostingAccountsParams{Person: p.UserID, ResellerID: of})
	if err != nil {
		return nil, s.fail(ctx, "list accounts", err)
	}
	servers, err := s.webServers(ctx, q)
	if err != nil {
		return nil, s.fail(ctx, "list web servers", err)
	}
	// The defaults of an account on the server Innkeeper would choose.
	defaults := defaultLimits
	if node, err := chooseServer(servers, uuid.Nil); err == nil {
		if defaults, err = defaultsFor(ctx, q, servers, node); err != nil {
			return nil, s.fail(ctx, "read default limits", err)
		}
	}
	res := &hostingv1.ListAccountsResponse{
		Accounts:      make([]*hostingv1.Account, 0, len(rows)),
		Servers:       make([]*hostingv1.Server, 0, len(servers)),
		DefaultLimits: defaults.message(),
	}
	if s.cfg.BackedUp != nil {
		if res.BackedUp, err = s.cfg.BackedUp(ctx, q); err != nil {
			return nil, s.fail(ctx, "read the place for backups", err)
		}
	}
	ids := make([]uuid.UUID, len(rows))
	for i, r := range rows {
		ids[i] = r.ID
	}
	reached, err := plans.ReachedLately(ctx, q, ids, s.cfg.Now())
	if err != nil {
		return nil, s.fail(ctx, "read what projects reached of their limits", err)
	}
	why, err := suspensionsOf(ctx, q, rows)
	if err != nil {
		return nil, s.fail(ctx, "read why projects are suspended", err)
	}
	for _, r := range rows {
		m := accountMessage(r, p, why[r.ID])
		m.Reached = reached[r.ID]
		res.Accounts = append(res.Accounts, m)
	}
	for _, sv := range servers {
		res.Servers = append(res.Servers, &hostingv1.Server{
			Id:       sv.ID.String(),
			Name:     sv.Name,
			Online:   sv.online,
			Accounts: sv.Accounts,

			DiskLimited: disksLimited(sv.QuotasReport),
			MemoryBytes: factsOf(sv.Facts).GetMemoryBytes(),
		})
	}
	return res, nil
}

// projectsOf is ListAccounts for somebody who is not on the staff: the
// projects that they are let into, and nothing about the servers.
func (s *Service) projectsOf(ctx context.Context, q *db.Queries, p *auth.Principal, of *uuid.UUID) (*hostingv1.ListAccountsResponse, error) {
	rows, err := projectsSeenBy(ctx, q, p, of)
	if err != nil {
		return nil, s.fail(ctx, "list somebody's projects", err)
	}
	why, err := suspensionsOf(ctx, q, rows)
	if err != nil {
		return nil, s.fail(ctx, "read why projects are suspended", err)
	}
	res := &hostingv1.ListAccountsResponse{Accounts: make([]*hostingv1.Account, len(rows))}
	for i, r := range rows {
		res.Accounts[i] = accountMessage(r, p, why[r.ID])
	}
	return res, nil
}

// projectsSeenBy are the projects of somebody who is not of the staff: those of their customers, and those
// that they are let into, or those below a reseller.
func projectsSeenBy(ctx context.Context, q *db.Queries, p *auth.Principal, of *uuid.UUID) ([]db.ListHostingAccountsRow, error) {
	// Those of a reseller's customers, if that was asked: whether they may was checked before.
	params := db.ListHostingAccountsParams{Person: p.UserID, OnlyTheirs: of == nil, ResellerID: of}
	customer, project, placed := p.Place()
	if placed {
		// Whatever roles of their own they have do not count.
		params.Person, params.CustomerID = uuid.Nil, &customer
		if project != uuid.Nil {
			params.ID, params.OnlyTheirs = project, false
		}
	}
	rows, err := q.ListHostingAccounts(ctx, params)
	if err != nil || !placed || project == uuid.Nil {
		return rows, err
	}
	return slices.DeleteFunc(rows, func(r db.ListHostingAccountsRow) bool {
		return r.CustomerID == nil && customer != uuid.Nil || r.CustomerID != nil && *r.CustomerID != customer // it is somebody else's by now
	}), nil
}

func (h handler) CreateAccount(ctx context.Context, req *hostingv1.CreateAccountRequest) (*hostingv1.CreateAccountResponse, error) {
	n := newProject{name: req.GetName(), limits: req.GetLimits()}
	if req.GetPlanId() != "" {
		if req.GetLimits() != nil {
			return nil, connect.NewError(connect.CodeInvalidArgument, "give the account a plan or limits, and not both")
		}
		id, err := uuid.Parse(req.GetPlanId())
		if err != nil {
			return nil, plans.ErrNoPlan
		}
		n.plan = &id
	}
	if req.GetCustomerId() != "" {
		id, err := uuid.Parse(req.GetCustomerId())
		if err != nil {
			return nil, errNoCustomer
		}
		n.customer = &id
	}
	if req.GetNodeId() != "" {
		var err error
		if n.node, err = uuid.Parse(req.GetNodeId()); err != nil {
			return nil, connect.NewError(connect.CodeInvalidArgument, "the server ID is not valid")
		}
	}
	if plans.Held(ctx) && (n.customer == nil || n.plan == nil) {
		return nil, connect.NewError(connect.CodeInvalidArgument, "choose the customer that gets the project, and one of your plans")
	}
	a, err := h.make(ctx, n)
	if err != nil {
		return nil, err
	}
	return &hostingv1.CreateAccountResponse{Account: a}, nil
}

// newProject is a project that somebody makes.
type newProject struct {
	name string
	// node is where it is to be; Nil lets Innkeeper choose.
	node uuid.UUID
	// plan is its plan, or limits what it may have; those left out are the
	// server's defaults.
	plan     *uuid.UUID
	limits   *hostingv1.Limits
	customer *uuid.UUID
	// subscription is what it belongs to, if its place comes with a product.
	subscription *uuid.UUID
	// may is asked in the transaction, with the customer locked; nil for yes.
	may func(ctx context.Context, q *db.Queries, now time.Time) error
}

// make makes a project, in the name of whoever calls.
func (h handler) make(ctx context.Context, n newProject) (*hostingv1.Account, error) {
	s := h.s
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	if err := account.CheckName(n.name); err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, "account name: "+err.Error())
	}
	// Checked now; the defaults for the fields left out depend on the
	// server, chosen below.
	if _, err := limitsFrom(n.limits, defaultLimits); err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err.Error())
	}

	ip := auth.PeerAddr(ctx)
	var created db.HostingAccount
	err := s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) (err error) {
		created, err = s.insertProject(ctx, tx, q, n, &p.UserID, &ip, s.cfg.Now())
		return err
	})
	if err != nil {
		return nil, s.fail(ctx, "create account", err)
	}
	s.log.InfoContext(ctx, "account created", "account", created.ID, "name", n.name, "uid", created.Uid, "node", created.NodeID)
	return h.get(ctx, created.ID)
}

// insertProject makes a project whose name and limits were checked. by is who makes it, and ip
// from where; nil if an order does.
func (s *Service) insertProject(ctx context.Context, tx pgx.Tx, q *db.Queries, n newProject, by *uuid.UUID, ip *netip.Addr, now time.Time) (db.HostingAccount, error) {
	var none db.HostingAccount
	servers, err := s.webServers(ctx, q)
	if err != nil {
		return none, err
	}
	node, err := chooseServer(servers, n.node)
	if err != nil {
		return none, err
	}
	base, err := defaultsFor(ctx, q, servers, node)
	if err != nil {
		return none, err
	}
	l, err := limitsFrom(n.limits, base)
	if err != nil {
		return none, err
	}
	own, planName := plans.Of(l.cpuPercent, l.memoryBytes, l.processes, l.diskBytes), ""
	var pl db.Plan
	may := own
	if n.plan != nil {
		if pl, may, err = plans.OfPlan(ctx, q, *n.plan); err != nil {
			return none, err
		}
		own, planName = nil, pl.Name
	}
	// The plan first, then the reseller, and then the customer: see plans.NumbersOf.
	reseller, err := plans.Reseller(ctx, q, n.customer)
	if err != nil {
		return none, err
	}
	created := none
	err = plans.WithRoom(ctx, q, reseller, func() error {
		if reseller != nil {
			most, err := plans.Ceiling(ctx, q, *reseller)
			if err != nil {
				return err
			}
			may = may.Within(most)
		}
		created, err = s.putProject(ctx, tx, q, n, node, reseller, pl, planName, may, own, by, ip, now)
		return err
	})
	return created, err
}

// putProject writes a project down, on a server and with limits that were chosen.
func (s *Service) putProject(ctx context.Context, tx pgx.Tx, q *db.Queries, n newProject, node uuid.UUID, reseller *uuid.UUID, pl db.Plan, planName string, may, own plans.Limits, by *uuid.UUID, ip *netip.Addr, now time.Time) (db.HostingAccount, error) {
	var none db.HostingAccount
	l := limitsOfPlan(may)
	details := l.details()
	if planName != "" {
		details["plan"] = planName
	}
	var customer *db.Organization
	if n.customer != nil {
		org, err := q.LockCustomer(ctx, *n.customer)
		if store.IsNotFound(err) {
			return none, errNoCustomer
		}
		if err != nil {
			return none, err
		}
		if idText(org.ResellerID) != idText(reseller) {
			return none, connect.NewError(connect.CodeAborted, "somebody else looks after this customer since a moment ago: try again")
		}
		customer, details["customer"] = &org, org.Name
	}
	if n.plan != nil {
		if err := plans.SameSide(pl, customer); err != nil {
			return none, err
		}
	}
	if n.may != nil {
		if err := n.may(ctx, q, now); err != nil {
			return none, err
		}
	}
	created, err := q.InsertHostingAccount(ctx, db.InsertHostingAccountParams{
		Name:       n.name,
		CustomerID: n.customer, SubscriptionID: n.subscription,
		NodeID:      node,
		CpuPercent:  l.cpuPercent,
		MemoryBytes: l.memoryBytes,
		Processes:   l.processes,
		DiskBytes:   l.diskBytes,
		CreatedBy:   by,
		Now:         now,
	})
	switch {
	case store.IsUniqueViolation(err):
		return none, connect.NewError(connect.CodeAlreadyExists, "an account named "+n.name+" already exists")
	case isSequenceExhausted(err):
		return none, connect.NewError(connect.CodeResourceExhausted, "no UIDs are left in the range for accounts")
	case err != nil:
		return none, err
	}
	if err := plans.Save(ctx, q, created.ID, n.plan, own); err != nil {
		return none, err
	}
	details["name"] = n.name
	details["uid"] = strconv.Itoa(int(created.Uid))
	details["node"] = node.String()
	if _, err := audit.Append(ctx, q, now, audit.Event{
		Action:      audit.ActionAccountCreated,
		ActorUserID: by,
		ActorIP:     ip,
		TargetType:  "hosting_account",
		TargetID:    created.ID.String(),
		Details:     details,
	}); err != nil {
		return none, err
	}
	return created, s.events.Publish(ctx, tx, jobs.Event{Type: EventAccountChanged, Subject: created.ID.String()})
}

// chooseServer returns the wanted server if it can take accounts, or the
// first in Innkeeper's order when none is wanted.
func chooseServer(servers []server, want uuid.UUID) (uuid.UUID, error) {
	if want == uuid.Nil {
		if len(servers) == 0 {
			return uuid.Nil, connect.NewError(connect.CodeFailedPrecondition,
				"no server has the web role: add one in Servers with the Web role first")
		}
		return servers[0].ID, nil
	}
	for _, sv := range servers {
		if sv.ID == want {
			return want, nil
		}
	}
	return uuid.Nil, connect.NewError(connect.CodeInvalidArgument, "choose a server that has the web role and is not removed")
}

func isSequenceExhausted(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "2200H"
}

func (h handler) UpdateAccount(ctx context.Context, req *hostingv1.UpdateAccountRequest) (*hostingv1.UpdateAccountResponse, error) {
	s := h.s
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	id, err := uuid.Parse(req.GetId())
	if err != nil {
		return nil, errNoID
	}
	if req.GetLimits() == nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, "limits are required")
	}
	ip := auth.PeerAddr(ctx)
	now := s.cfg.Now()
	err = s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		a, err := q.GetHostingAccount(ctx, id)
		if store.IsNotFound(err) || err == nil && a.RemovedAt != nil {
			return errNotFound
		}
		if err != nil {
			return err
		}
		old := limits{cpuPercent: a.CpuPercent, memoryBytes: a.MemoryBytes, processes: a.Processes, diskBytes: a.DiskBytes}
		l, err := limitsFrom(req.GetLimits(), old)
		if err != nil {
			return connect.NewError(connect.CodeInvalidArgument, err.Error())
		}
		if l == old {
			return nil
		}
		// The rest of what the project may have stays, and its plan too.
		own, err := plans.Exceptions(ctx, q, id)
		if err != nil {
			return err
		}
		for k, most := range plans.Of(l.cpuPercent, l.memoryBytes, l.processes, l.diskBytes) {
			if before := plans.Of(old.cpuPercent, old.memoryBytes, old.processes, old.diskBytes); !same(before[k], most) {
				own[k] = most
			}
		}
		return s.plans.Set(ctx, tx, q, p.UserID, ip, id, a.PlanID, own, now)
	})
	if err != nil {
		return nil, s.fail(ctx, "update account", err)
	}
	a, err := h.get(ctx, id)
	if err != nil {
		return nil, err
	}
	return &hostingv1.UpdateAccountResponse{Account: a}, nil
}

func same(a, b *uint64) bool { return (a == nil) == (b == nil) && (a == nil || *a == *b) }

// limitsOfPlan are what a plan says of what the account itself has.
func limitsOfPlan(may plans.Limits) limits {
	n := func(k plans.Kind) uint64 { most, _ := may.Most(k); return most }
	return limits{
		cpuPercent: int32(n(plans.CPU)), memoryBytes: int64(n(plans.Memory)), processes: int32(n(plans.Processes)), //nolint:gosec // checked against their ranges
		diskBytes: int64(n(plans.DiskSpace)), //nolint:gosec // as above
	}
}

// get returns one account as the console shows it.
func (h handler) get(ctx context.Context, id uuid.UUID) (*hostingv1.Account, error) {
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	q := h.s.store.Queries()
	rows, err := q.ListHostingAccounts(ctx, db.ListHostingAccountsParams{ID: id, Person: p.UserID})
	if err != nil {
		return nil, h.s.fail(ctx, "read account", err)
	}
	if len(rows) == 0 {
		return nil, errNotFound
	}
	why, err := suspensionsOf(ctx, q, rows)
	if err != nil {
		return nil, h.s.fail(ctx, "read why a project is suspended", err)
	}
	return accountMessage(rows[0], p, why[id]), nil
}
