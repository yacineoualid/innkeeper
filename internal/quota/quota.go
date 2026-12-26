// SPDX-License-Identifier: AGPL-3.0-only

// Package quota keeps which servers shall have disk quotas, and brings that to
// the servers (ADR-0031, decisions 1 to 6).
package quota

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	quotav1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/quota/v1"
	"github.com/yacineoualid/innkeeper/gen/go/innkeeper/quota/v1/quotav1connect"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/nodes"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// Kind is the kind of the quotas' object, whose ID is the server's.
const Kind = "quotas"

// Service serves innkeeper.quota.v1.QuotaService.
type Service struct {
	store  *store.Store
	notify func(node uuid.UUID)
	now    func() time.Time
	log    *slog.Logger
}

var _ quotav1connect.QuotaServiceHandler = (*Service)(nil)

// New returns the service. notify tells a server that something new is there
// for it; now is the clock, and nil means time.Now.
func New(st *store.Store, notify func(node uuid.UUID), now func() time.Time, log *slog.Logger) *Service {
	if now == nil {
		now = time.Now
	}
	return &Service{store: st, notify: notify, now: now, log: log}
}

// Register adds the service to the web API server.
func (s *Service) Register(server *connect.Server) {
	quotav1connect.RegisterQuotaServiceHandler(server, s)
}

// Sync gives a server its quotas' object if it has none yet, so that it says
// whether it can have them. It is a nodes.ConnectFunc.
func (s *Service) Sync(ctx context.Context, node uuid.UUID) error {
	changed := false
	err := s.store.Tx(ctx, func(q *db.Queries) error {
		removed, err := nodes.LockNode(ctx, q, node)
		if err != nil || removed {
			return err
		}
		changed, err = place(ctx, q, node)
		return err
	})
	if err != nil {
		return fmt.Errorf("update the quotas of server %s: %w", node, err)
	}
	if changed {
		s.notify(node)
	}
	return nil
}

// place writes a server's quotas' object if it is not as it should be. q's
// transaction holds the server's lock.
func place(ctx context.Context, q *db.Queries, node uuid.UUID) (bool, error) {
	wanted, err := wanted(ctx, q, node)
	if err != nil {
		return false, err
	}
	want := &agentv1.DesiredObject{Spec: &agentv1.DesiredObject_Quotas{Quotas: &agentv1.QuotasSpec{On: wanted}}}
	obj := nodes.Object{Kind: Kind, ID: node, Generation: 1, Spec: want}
	row, err := q.GetNodeObject(ctx, db.GetNodeObjectParams{NodeID: node, Kind: Kind, ObjectID: node})
	switch {
	case store.IsNotFound(err):
	case err != nil:
		return false, err
	default:
		have := &agentv1.DesiredObject{}
		if err := proto.Unmarshal(row.Spec, have); err != nil {
			return false, err
		}
		if !row.Deleted && proto.Equal(have, want) {
			return false, nil
		}
		obj.Generation = row.Generation + 1
	}
	return nodes.Put(ctx, q, node, obj)
}

func wanted(ctx context.Context, q *db.Queries, node uuid.UUID) (bool, error) {
	row, err := q.GetNodeQuotas(ctx, node)
	if store.IsNotFound(err) {
		return false, nil
	}
	return row.Wanted, err
}

// server returns the ID of a server that is not removed, and its name.
func (s *Service) server(ctx context.Context, q *db.Queries, id string) (db.Node, error) {
	node, err := uuid.Parse(id)
	if err != nil {
		return db.Node{}, connect.NewError(connect.CodeInvalidArgument, "a server ID is required")
	}
	n, err := q.GetNode(ctx, node)
	if store.IsNotFound(err) || err == nil && n.RemovedAt != nil {
		return db.Node{}, connect.NewError(connect.CodeNotFound, "no server has this ID, or it was removed")
	}
	return n, err
}

// GetQuotas returns whether a server has quotas.
func (s *Service) GetQuotas(ctx context.Context, req *quotav1.GetQuotasRequest) (*quotav1.GetQuotasResponse, error) {
	q := s.store.Queries()
	n, err := s.server(ctx, q, req.GetNodeId())
	if err != nil {
		return nil, s.fail(ctx, "read the server", err)
	}
	row, err := q.GetNodeObject(ctx, db.GetNodeObjectParams{NodeID: n.ID, Kind: Kind, ObjectID: n.ID})
	if err != nil && !store.IsNotFound(err) {
		return nil, s.fail(ctx, "read a server's quotas", err)
	}
	out, err := state(row)
	if err != nil {
		return nil, s.fail(ctx, "read a server's quotas", err)
	}
	return out, nil
}

// state is what the console shows of a server's object, which may be missing.
func state(row db.NodeObject) (*quotav1.GetQuotasResponse, error) {
	out := &quotav1.GetQuotasResponse{State: quotav1.QuotaState_QUOTA_STATE_APPLYING}
	if row.Generation == 0 {
		return out, nil // it has not connected yet
	}
	report := &agentv1.QuotasReport{}
	if err := proto.Unmarshal(row.Report, report); err != nil {
		return nil, err
	}
	out.FileSystem, out.Mount, out.Boot = report.GetFileSystem(), report.GetMount(), report.GetBoot()
	if row.ObservedGeneration < row.Generation {
		return out, nil
	}
	out.KernelsWithout, out.LastStart = report.GetKernelsWithout(), report.GetLastStart()
	switch {
	case row.Reason == "UnknownKind":
		out.State, out.Message = quotav1.QuotaState_QUOTA_STATE_FAILED, "The server's agent is older than the control plane: update innkeeper-agent there."
	case row.State == "failed":
		out.State, out.Message = quotav1.QuotaState_QUOTA_STATE_FAILED, row.Message
	case report.GetImpossible() != "":
		out.State, out.Message = quotav1.QuotaState_QUOTA_STATE_IMPOSSIBLE, report.GetImpossible()
	case report.GetOn() && report.GetRestart():
		out.State = quotav1.QuotaState_QUOTA_STATE_RESTART_TO_TURN_OFF
	case report.GetOn():
		out.State = quotav1.QuotaState_QUOTA_STATE_ON
	case report.GetRestart():
		out.State = quotav1.QuotaState_QUOTA_STATE_RESTART_TO_TURN_ON
	default:
		out.State = quotav1.QuotaState_QUOTA_STATE_OFF
	}
	if row.State == "degraded" {
		out.Message = row.Message // projects that are not counted
	}
	return out, nil
}

// SetQuotas has a server get ready to turn its quotas on or off.
func (s *Service) SetQuotas(ctx context.Context, req *quotav1.SetQuotasRequest) (*quotav1.SetQuotasResponse, error) {
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	n, err := s.server(ctx, s.store.Queries(), req.GetNodeId())
	if err != nil {
		return nil, s.fail(ctx, "read the server", err)
	}
	ip, now, changed := auth.PeerAddr(ctx), s.now(), false
	err = s.store.Tx(ctx, func(q *db.Queries) error {
		removed, err := nodes.LockNode(ctx, q, n.ID)
		if err != nil {
			return err
		}
		if removed {
			return connect.NewError(connect.CodeNotFound, "this server was removed")
		}
		was, err := wanted(ctx, q, n.ID)
		if err != nil || was == req.GetOn() {
			return err
		}
		if err := q.SetNodeQuotas(ctx, db.SetNodeQuotasParams{NodeID: n.ID, Wanted: req.GetOn(), Now: now}); err != nil {
			return err
		}
		if _, err := audit.Append(ctx, q, now, audit.Event{
			Action: audit.ActionQuotasChanged, ActorUserID: &p.UserID, ActorIP: &ip, TargetType: "node", TargetID: n.ID.String(),
			Details: map[string]string{"name": n.Name, "on": strconv.FormatBool(req.GetOn())},
		}); err != nil {
			return err
		}
		changed, err = place(ctx, q, n.ID)
		return err
	})
	if err != nil {
		return nil, s.fail(ctx, "change a server's quotas", err)
	}
	if changed {
		s.notify(n.ID)
	}
	return &quotav1.SetQuotasResponse{}, nil
}

func (s *Service) fail(ctx context.Context, what string, err error) error {
	var ce *connect.Error
	if errors.As(err, &ce) {
		return ce
	}
	s.log.ErrorContext(ctx, what, "error", err)
	return connect.NewError(connect.CodeInternal, "internal error")
}
