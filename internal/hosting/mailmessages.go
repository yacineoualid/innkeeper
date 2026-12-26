// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"context"
	"fmt"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

const (
	// maxTraceDays is how far back messages are looked for.
	maxTraceDays = 7
	// traceTimeout is how long a server may read its logs, which are long on a busy
	// one.
	traceTimeout = 50 * time.Second
	// maxSearch is more than the longest address.
	maxSearch = 300
	// maxQueueChange is how many messages in the queue are changed at once.
	maxQueueChange = 500
)

// ListMessages says what became of a project's messages, as its server's logs have it.
func (h mailHandler) ListMessages(ctx context.Context, req *hostingv1.ListMessagesRequest) (*hostingv1.ListMessagesResponse, error) {
	project, err := uuid.Parse(req.GetProjectId())
	if err != nil {
		return nil, errNoProject
	}
	days := min(max(int(req.GetDays()), 1), maxTraceDays)
	search := strings.TrimSpace(req.GetSearch())
	if len(search) > maxSearch {
		return nil, connect.NewError(connect.CodeInvalidArgument, "this is longer than any address")
	}
	a, err := h.s.store.Queries().GetHostingAccount(ctx, project)
	if store.IsNotFound(err) || err == nil && a.RemovedAt != nil {
		return nil, errNoProject
	}
	if err != nil {
		return nil, h.s.fail(ctx, "read a project", err)
	}
	resp, err := h.s.ask(ctx, a.NodeID, &agentv1.AgentRequest{Body: &agentv1.AgentRequest_ListMessages{ListMessages: &agentv1.ListMessagesRequest{
		Account: a.Name, Since: timestamppb.New(h.s.cfg.Now().Add(-time.Duration(days) * 24 * time.Hour)), Search: search,
	}}}, traceTimeout)
	if err := h.s.askError(ctx, "ask a server what became of messages", resp, err); err != nil {
		return nil, err
	}
	list := resp.GetListMessages()
	out := &hostingv1.ListMessagesResponse{More: list.GetMore()}
	for _, m := range list.GetMessages() {
		out.Messages = append(out.Messages, &hostingv1.Message{
			Id: m.GetId(), At: m.GetAt(), Out: m.GetOut(), From: m.GetFrom(), To: m.GetTo(), State: hostingv1.MessageState(m.GetState()),
			Said: m.GetSaid(), By: m.GetBy(), Score: m.Score, Signs: m.GetSigns(),
		})
	}
	return out, nil
}

// ListMailQueue returns what a server still has to bring to others.
func (h mailServerHandler) ListMailQueue(ctx context.Context, req *hostingv1.ListMailQueueRequest) (*hostingv1.ListMailQueueResponse, error) {
	n, err := h.server(ctx, h.s.store.Queries(), req.GetNodeId())
	if err != nil {
		return nil, h.s.fail(ctx, "read a server", err)
	}
	resp, err := h.s.ask(ctx, n.ID, &agentv1.AgentRequest{Body: &agentv1.AgentRequest_ListMailQueue{ListMailQueue: &agentv1.ListMailQueueRequest{}}}, 0)
	if err := h.s.askError(ctx, "ask a server for its mail queue", resp, err); err != nil {
		return nil, err
	}
	list := resp.GetListMailQueue()
	out := &hostingv1.ListMailQueueResponse{Count: list.GetCount()}
	for _, m := range list.GetMessages() {
		out.Messages = append(out.Messages, &hostingv1.QueuedMessage{
			Id: m.GetId(), At: m.GetAt(), SizeBytes: m.GetSizeBytes(), From: m.GetFrom(), To: m.GetTo(), Why: m.GetWhy(), Held: m.GetHeld(),
		})
	}
	return out, nil
}

// ChangeMailQueue has a server try messages at once, or delete them.
func (h mailServerHandler) ChangeMailQueue(ctx context.Context, req *hostingv1.ChangeMailQueueRequest) (*hostingv1.ChangeMailQueueResponse, error) {
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	switch n := len(req.GetIds()); {
	case req.GetTryNow() == req.GetDelete():
		return nil, connect.NewError(connect.CodeInvalidArgument, "say whether to try the messages at once or to delete them")
	case n == 0 || n > maxQueueChange:
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Sprintf("choose from 1 to %d messages", maxQueueChange))
	}
	n, err := h.server(ctx, h.s.store.Queries(), req.GetNodeId())
	if err != nil {
		return nil, h.s.fail(ctx, "read a server", err)
	}
	resp, err := h.s.ask(ctx, n.ID, &agentv1.AgentRequest{Body: &agentv1.AgentRequest_ChangeMailQueue{ChangeMailQueue: &agentv1.ChangeMailQueueRequest{
		Ids: req.GetIds(), TryNow: req.GetTryNow(), Delete: req.GetDelete(),
	}}}, 0)
	if err := h.s.askError(ctx, "have a server change its mail queue", resp, err); err != nil {
		return nil, err
	}
	if req.GetDelete() {
		ip := auth.PeerAddr(ctx)
		err := h.s.store.Tx(ctx, func(q *db.Queries) error {
			_, err := audit.Append(ctx, q, h.s.cfg.Now(), audit.Event{
				Action: audit.ActionQueuedMailDeleted, ActorUserID: &p.UserID, ActorIP: &ip, TargetType: "node", TargetID: n.ID.String(),
				Details: map[string]string{"name": n.Name, "messages": fmt.Sprint(len(req.GetIds()))},
			})
			return err
		})
		if err != nil {
			return nil, h.s.fail(ctx, "record that mail was deleted", err)
		}
	}
	return &hostingv1.ChangeMailQueueResponse{}, nil
}
