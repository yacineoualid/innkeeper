// SPDX-License-Identifier: AGPL-3.0-only

package nodes

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net/netip"
	"slices"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	nodev1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/node/v1"
	"github.com/yacineoualid/innkeeper/gen/go/innkeeper/node/v1/nodev1connect"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/edge/edgeapi"
	"github.com/yacineoualid/innkeeper/internal/pki"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// RegisterConsole adds innkeeper.node.v1.NodeService to the web API server.
// The interceptor in package auth checks nodes.read, nodes.manage and
// step-up before every call.
func (s *Service) RegisterConsole(server *connect.Server) {
	nodev1connect.RegisterNodeServiceHandler(server, consoleHandler{s})
}

type consoleHandler struct{ s *Service }

func (h consoleHandler) ListNodes(ctx context.Context, req *nodev1.ListNodesRequest) (*nodev1.ListNodesResponse, error) {
	rows, err := h.s.store.Queries().ListNodes(ctx, req.GetIncludeRemoved())
	if err != nil {
		return nil, h.s.fail(ctx, "list nodes", err)
	}
	edges, err := h.s.store.Queries().ListLiveNodeObjects(ctx, edgeapi.Kind)
	if err != nil {
		return nil, h.s.fail(ctx, "list edges", err)
	}
	byNode := make(map[uuid.UUID]*db.NodeObject, len(edges))
	for i := range edges {
		byNode[edges[i].NodeID] = &edges[i]
	}
	now := h.s.cfg.Now()
	res := &nodev1.ListNodesResponse{Nodes: make([]*nodev1.Node, 0, len(rows))}
	for _, n := range rows {
		m := nodeMessage(n, now)
		if o := byNode[n.ID]; o != nil || slices.Contains(n.Roles, "edge") {
			m.Edge = nodeEdge(o)
		}
		res.Nodes = append(res.Nodes, m)
	}
	return res, nil
}

func (h consoleHandler) ListJoinTokens(ctx context.Context, _ *nodev1.ListJoinTokensRequest) (*nodev1.ListJoinTokensResponse, error) {
	rows, err := h.s.store.Queries().ListOpenJoinTokens(ctx, h.s.cfg.Now())
	if err != nil {
		return nil, h.s.fail(ctx, "list join tokens", err)
	}
	res := &nodev1.ListJoinTokensResponse{JoinTokens: make([]*nodev1.JoinToken, 0, len(rows))}
	for _, t := range rows {
		m := &nodev1.JoinToken{
			Id:        t.ID.String(),
			Roles:     RoleEnums(t.Roles),
			CreatedAt: timestamppb.New(t.CreatedAt),
			ExpiresAt: timestamppb.New(t.ExpiresAt),
		}
		if t.CreatedByName != nil {
			m.CreatedByName = *t.CreatedByName
		}
		res.JoinTokens = append(res.JoinTokens, m)
	}
	return res, nil
}

func (h consoleHandler) CreateJoinToken(ctx context.Context, req *nodev1.CreateJoinTokenRequest) (*nodev1.CreateJoinTokenResponse, error) {
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	ids, err := RoleIDsOf(req.GetRoles())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err.Error())
	}
	ip := auth.PeerAddr(ctx)
	tok, row, err := IssueJoinToken(ctx, h.s.store, h.s.cfg.AgentAddress, ids, &p.UserID, &ip, h.s.cfg.Now())
	if err != nil {
		return nil, h.s.fail(ctx, "create join token", err)
	}
	return &nodev1.CreateJoinTokenResponse{
		JoinToken: &nodev1.JoinToken{
			Id:            row.ID.String(),
			Roles:         RoleEnums(row.Roles),
			CreatedAt:     timestamppb.New(row.CreatedAt),
			ExpiresAt:     timestamppb.New(row.ExpiresAt),
			CreatedByName: p.Name,
		},
		Token: tok.String(),
	}, nil
}

func (h consoleHandler) CancelJoinToken(ctx context.Context, req *nodev1.CancelJoinTokenRequest) (*nodev1.CancelJoinTokenResponse, error) {
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	id, err := uuid.Parse(req.GetId())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, "a join token ID is required")
	}
	ip := auth.PeerAddr(ctx)
	now := h.s.cfg.Now()
	err = h.s.store.Tx(ctx, func(q *db.Queries) error {
		n, err := q.CancelJoinToken(ctx, db.CancelJoinTokenParams{ID: id, Now: now})
		if err != nil {
			return err
		}
		if n == 0 {
			return connect.NewError(connect.CodeNotFound, "no open join token has this ID; it may have been used or have expired")
		}
		_, err = audit.Append(ctx, q, now, audit.Event{
			Action:      audit.ActionJoinTokenCancelled,
			ActorUserID: &p.UserID,
			ActorIP:     &ip,
			TargetType:  "join_token",
			TargetID:    id.String(),
		})
		return err
	})
	if err != nil {
		return nil, h.s.fail(ctx, "cancel join token", err)
	}
	return &nodev1.CancelJoinTokenResponse{}, nil
}

func (h consoleHandler) RemoveNode(ctx context.Context, req *nodev1.RemoveNodeRequest) (*nodev1.RemoveNodeResponse, error) {
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	id, err := uuid.Parse(req.GetId())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, "a server ID is required")
	}
	ip := auth.PeerAddr(ctx)
	now := h.s.cfg.Now()
	var removed db.Node
	err = h.s.store.Tx(ctx, func(q *db.Queries) error {
		removed, err = q.RemoveNode(ctx, db.RemoveNodeParams{ID: id, Now: now})
		if store.IsNotFound(err) {
			if _, err := q.GetNode(ctx, id); err == nil {
				return connect.NewError(connect.CodeFailedPrecondition, "this server was already removed")
			}
			return connect.NewError(connect.CodeNotFound, "no server has this ID")
		}
		if err != nil {
			return err
		}
		_, err = audit.Append(ctx, q, now, audit.Event{
			Action:      audit.ActionNodeRemoved,
			ActorUserID: &p.UserID,
			ActorIP:     &ip,
			TargetType:  "node",
			TargetID:    id.String(),
			Details:     map[string]string{"name": removed.Name},
		})
		return err
	})
	if err != nil {
		return nil, h.s.fail(ctx, "remove node", err)
	}
	h.s.conns.disconnect(id, errNodeRemoved)
	h.s.log.InfoContext(ctx, "removed node", "node", id, "name", removed.Name)
	return &nodev1.RemoveNodeResponse{Node: nodeMessage(removed, now)}, nil
}

// IssueJoinToken makes and stores a join token for a node with the given
// roles, and records it in the audit log. createdBy and ip are nil when root
// makes the token on the server (`innkeeper-core join-token`).
func IssueJoinToken(ctx context.Context, st *store.Store, address string, roleIDs []string,
	createdBy *uuid.UUID, ip *netip.Addr, now time.Time,
) (pki.JoinToken, db.InsertJoinTokenRow, error) {
	roleIDs, err := CheckRoles(roleIDs)
	if err != nil {
		return pki.JoinToken{}, db.InsertJoinTokenRow{}, connect.NewError(connect.CodeInvalidArgument, err.Error())
	}
	secret := make([]byte, pki.SecretSize)
	if _, err := rand.Read(secret); err != nil {
		return pki.JoinToken{}, db.InsertJoinTokenRow{}, err
	}
	hash := sha256.Sum256(secret)
	tok := pki.JoinToken{Address: address, Secret: base64.RawURLEncoding.EncodeToString(secret)}
	var row db.InsertJoinTokenRow
	err = st.Tx(ctx, func(q *db.Queries) error {
		if tok.CAFingerprint, err = CAFingerprint(ctx, q); err != nil {
			return err
		}
		row, err = q.InsertJoinToken(ctx, db.InsertJoinTokenParams{
			TokenHash: hash[:],
			Roles:     roleIDs,
			CreatedBy: createdBy,
			Now:       now,
			ExpiresAt: now.Add(JoinTokenLifetime),
		})
		if err != nil {
			return err
		}
		via := "console"
		if createdBy == nil {
			via = "server"
		}
		_, err = audit.Append(ctx, q, now, audit.Event{
			Action:      audit.ActionJoinTokenCreated,
			ActorUserID: createdBy,
			ActorIP:     ip,
			TargetType:  "join_token",
			TargetID:    row.ID.String(),
			Details:     map[string]string{"roles": strings.Join(roleIDs, ","), "via": via},
		})
		return err
	})
	return tok, row, err
}

// RestartNode restarts a server.
func (h consoleHandler) RestartNode(ctx context.Context, req *nodev1.RestartNodeRequest) (*nodev1.RestartNodeResponse, error) {
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	id, err := uuid.Parse(req.GetId())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, "a server ID is required")
	}
	ip, now := auth.PeerAddr(ctx), h.s.cfg.Now()
	// The server answers before it goes. If this is its own server, there is
	// still time to write down who did it.
	err = h.s.store.Tx(ctx, func(q *db.Queries) error {
		n, err := q.GetNode(ctx, id)
		if store.IsNotFound(err) || err == nil && n.RemovedAt != nil {
			return connect.NewError(connect.CodeNotFound, "no server has this ID, or it was removed")
		}
		if err != nil {
			return err
		}
		if _, err := audit.Append(ctx, q, now, audit.Event{
			Action: audit.ActionNodeRestarted, ActorUserID: &p.UserID, ActorIP: &ip, TargetType: "node", TargetID: id.String(),
			Details: map[string]string{"name": n.Name},
		}); err != nil {
			return err
		}
		resp, err := h.s.Ask(ctx, id, &agentv1.AgentRequest{Body: &agentv1.AgentRequest_RestartNode{RestartNode: &agentv1.RestartNodeRequest{}}}, 0)
		switch e := resp.GetError(); {
		case errors.Is(err, ErrOffline):
			return connect.NewError(connect.CodeUnavailable, "the server is not connected; restart it at its provider, or on itself")
		case err != nil:
			return err
		case e.GetCode() == agentv1.AgentError_CODE_UNSUPPORTED:
			return connect.NewError(connect.CodeFailedPrecondition, "the server's agent is older than the control plane: update innkeeper-agent there")
		case e != nil:
			return connect.NewError(connect.CodeFailedPrecondition, e.GetMessage())
		}
		return nil
	})
	if err != nil {
		return nil, h.s.fail(ctx, "restart node", err)
	}
	h.s.log.InfoContext(ctx, "a server restarts", "node", id)
	return &nodev1.RestartNodeResponse{}, nil
}

// errNodeRemoved is why a removed node's stream is closed.
var errNodeRemoved = connect.NewError(connect.CodePermissionDenied,
	"this server was removed from the installation; join it again with innkeeperd join")

// fail turns err into an API error, logging unexpected ones.
func (s *Service) fail(ctx context.Context, what string, err error) error {
	var ce *connect.Error
	if errors.As(err, &ce) {
		return ce
	}
	s.log.ErrorContext(ctx, what, "error", err)
	return connect.NewError(connect.CodeInternal, "internal error")
}

// edgeStates maps an edge object's recorded state to the API's.
var edgeStates = map[string]nodev1.EdgeState{
	"progressing": nodev1.EdgeState_EDGE_STATE_APPLYING,
	"ready":       nodev1.EdgeState_EDGE_STATE_READY,
	"degraded":    nodev1.EdgeState_EDGE_STATE_DEGRADED,
	"failed":      nodev1.EdgeState_EDGE_STATE_FAILED,
}

// nodeEdge describes a server's edge from its edge object: applying until
// the agent reports on the latest settings, then what it reported. The last
// report of what the edge has is kept while new settings are on their way.
func nodeEdge(o *db.NodeObject) *nodev1.NodeEdge {
	e := &nodev1.NodeEdge{State: nodev1.EdgeState_EDGE_STATE_APPLYING}
	if o == nil {
		return e
	}
	if o.StatusAt != nil {
		e.ReportedAt = timestamppb.New(*o.StatusAt)
	}
	if st, ok := edgeStates[o.State]; ok && o.ObservedGeneration >= o.Generation {
		e.State, e.Reason, e.Message = st, o.Reason, o.Message
	}
	r := &agentv1.EdgeReport{}
	if len(o.Report) > 0 && proto.Unmarshal(o.Report, r) == nil {
		e.Hosts, e.Issuing, e.Certificates, e.CertificatesTotal = r.GetHosts(), r.GetIssuing(), r.GetCertificates(), r.GetCertificatesTotal()
	}
	return e
}
