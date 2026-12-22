// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"context"
	"errors"
	"strconv"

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
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

type handler struct{ s *Service }

var _ hostingv1connect.HostingServiceHandler = handler{}

var (
	errNotFound = connect.NewError(connect.CodeNotFound, "no account has this ID, or it is being removed")
	errNoID     = connect.NewError(connect.CodeInvalidArgument, "an account ID is required")
)

func (h handler) ListAccounts(ctx context.Context, _ *hostingv1.ListAccountsRequest) (*hostingv1.ListAccountsResponse, error) {
	s := h.s
	q := s.store.Queries()
	rows, err := q.ListHostingAccounts(ctx, uuid.Nil)
	if err != nil {
		return nil, s.fail(ctx, "list accounts", err)
	}
	servers, err := s.webServers(ctx, q)
	if err != nil {
		return nil, s.fail(ctx, "list web servers", err)
	}
	res := &hostingv1.ListAccountsResponse{
		Accounts:      make([]*hostingv1.Account, 0, len(rows)),
		Servers:       make([]*hostingv1.Server, 0, len(servers)),
		DefaultLimits: defaultLimits.message(),
	}
	for _, r := range rows {
		res.Accounts = append(res.Accounts, accountMessage(r))
	}
	for _, sv := range servers {
		res.Servers = append(res.Servers, &hostingv1.Server{
			Id:       sv.ID.String(),
			Name:     sv.Name,
			Online:   sv.online,
			Accounts: sv.Accounts,
		})
	}
	return res, nil
}

func (h handler) CreateAccount(ctx context.Context, req *hostingv1.CreateAccountRequest) (*hostingv1.CreateAccountResponse, error) {
	s := h.s
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	name := req.GetName()
	if err := account.CheckName(name); err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, "account name: "+err.Error())
	}
	l, err := limitsFrom(req.GetLimits(), defaultLimits)
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err.Error())
	}
	var want uuid.UUID
	if req.GetNodeId() != "" {
		if want, err = uuid.Parse(req.GetNodeId()); err != nil {
			return nil, connect.NewError(connect.CodeInvalidArgument, "the server ID is not valid")
		}
	}

	ip := auth.PeerAddr(ctx)
	now := s.cfg.Now()
	var created db.HostingAccount
	err = s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		servers, err := s.webServers(ctx, q)
		if err != nil {
			return err
		}
		node, err := chooseServer(servers, want)
		if err != nil {
			return err
		}
		created, err = q.InsertHostingAccount(ctx, db.InsertHostingAccountParams{
			Name:        name,
			NodeID:      node,
			CpuPercent:  l.cpuPercent,
			MemoryBytes: l.memoryBytes,
			Processes:   l.processes,
			CreatedBy:   &p.UserID,
			Now:         now,
		})
		switch {
		case store.IsUniqueViolation(err):
			return connect.NewError(connect.CodeAlreadyExists, "an account named "+name+" already exists")
		case isSequenceExhausted(err):
			return connect.NewError(connect.CodeResourceExhausted, "no UIDs are left in the range for accounts")
		case err != nil:
			return err
		}
		details := l.details()
		details["name"] = name
		details["uid"] = strconv.Itoa(int(created.Uid))
		details["node"] = node.String()
		if _, err := audit.Append(ctx, q, now, audit.Event{
			Action:      audit.ActionAccountCreated,
			ActorUserID: &p.UserID,
			ActorIP:     &ip,
			TargetType:  "hosting_account",
			TargetID:    created.ID.String(),
			Details:     details,
		}); err != nil {
			return err
		}
		return s.events.Publish(ctx, tx, jobs.Event{Type: EventAccountChanged, Subject: created.ID.String()})
	})
	if err != nil {
		return nil, s.fail(ctx, "create account", err)
	}
	s.log.InfoContext(ctx, "account created", "account", created.ID, "name", name, "uid", created.Uid, "node", created.NodeID)
	a, err := h.get(ctx, created.ID)
	if err != nil {
		return nil, err
	}
	return &hostingv1.CreateAccountResponse{Account: a}, nil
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
		// Nothing would apply the change on a removed server.
		n, err := q.GetNode(ctx, a.NodeID)
		if err != nil {
			return err
		}
		if n.RemovedAt != nil {
			return connect.NewError(connect.CodeFailedPrecondition,
				"the server of this account was removed, so the account cannot change; remove it instead")
		}
		old := limits{cpuPercent: a.CpuPercent, memoryBytes: a.MemoryBytes, processes: a.Processes}
		l, err := limitsFrom(req.GetLimits(), old)
		if err != nil {
			return connect.NewError(connect.CodeInvalidArgument, err.Error())
		}
		if l == old {
			return nil
		}
		if _, err := q.UpdateHostingAccountLimits(ctx, db.UpdateHostingAccountLimitsParams{
			ID:          id,
			CpuPercent:  l.cpuPercent,
			MemoryBytes: l.memoryBytes,
			Processes:   l.processes,
			Now:         now,
		}); err != nil {
			return err
		}
		details := l.details()
		for k, v := range old.details() {
			details["old_"+k] = v
		}
		details["name"] = a.Name
		if _, err := audit.Append(ctx, q, now, audit.Event{
			Action:      audit.ActionAccountUpdated,
			ActorUserID: &p.UserID,
			ActorIP:     &ip,
			TargetType:  "hosting_account",
			TargetID:    id.String(),
			Details:     details,
		}); err != nil {
			return err
		}
		return s.events.Publish(ctx, tx, jobs.Event{Type: EventAccountChanged, Subject: id.String()})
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

func (h handler) RemoveAccount(ctx context.Context, req *hostingv1.RemoveAccountRequest) (*hostingv1.RemoveAccountResponse, error) {
	s := h.s
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	id, err := uuid.Parse(req.GetId())
	if err != nil {
		return nil, errNoID
	}
	ip := auth.PeerAddr(ctx)
	now := s.cfg.Now()
	err = s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		a, err := q.RemoveHostingAccount(ctx, db.RemoveHostingAccountParams{ID: id, Now: now})
		if store.IsNotFound(err) {
			return errNotFound
		}
		if err != nil {
			return err
		}
		if _, err := audit.Append(ctx, q, now, audit.Event{
			Action:      audit.ActionAccountRemoved,
			ActorUserID: &p.UserID,
			ActorIP:     &ip,
			TargetType:  "hosting_account",
			TargetID:    id.String(),
			Details:     map[string]string{"name": a.Name, "uid": strconv.Itoa(int(a.Uid)), "node": a.NodeID.String()},
		}); err != nil {
			return err
		}
		// Its sites go with it: their routes leave the edge.
		siteIDs, err := q.RemoveAccountSites(ctx, db.RemoveAccountSitesParams{AccountID: id, Now: now})
		if err != nil {
			return err
		}
		if err := q.DeleteAccountSiteDomains(ctx, id); err != nil {
			return err
		}
		for _, sid := range siteIDs {
			if err := s.events.Publish(ctx, tx, jobs.Event{Type: EventSiteChanged, Subject: sid.String()}); err != nil {
				return err
			}
		}
		// Its databases and their users are dropped too (ADR-0023).
		if err := s.removeAccountDatabases(ctx, tx, q, id, now); err != nil {
			return err
		}
		// And its processes stop (ADR-0025).
		if err := s.removeAccountProcesses(ctx, tx, q, id, now); err != nil {
			return err
		}
		// Its container apps go with their volumes (ADR-0026).
		if err := s.removeAccountInstallations(ctx, tx, q, id, now); err != nil {
			return err
		}
		if err := s.removeAccountContainerApps(ctx, tx, q, id, now); err != nil {
			return err
		}
		return s.events.Publish(ctx, tx, jobs.Event{Type: EventAccountChanged, Subject: id.String()})
	})
	if err != nil {
		return nil, s.fail(ctx, "remove account", err)
	}
	s.log.InfoContext(ctx, "account removal requested", "account", id)
	return &hostingv1.RemoveAccountResponse{}, nil
}

// get returns one account as the console shows it.
func (h handler) get(ctx context.Context, id uuid.UUID) (*hostingv1.Account, error) {
	rows, err := h.s.store.Queries().ListHostingAccounts(ctx, id)
	if err != nil {
		return nil, h.s.fail(ctx, "read account", err)
	}
	if len(rows) == 0 {
		return nil, errNotFound
	}
	return accountMessage(rows[0]), nil
}
