// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"context"
	"slices"
	"strconv"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	"github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1/hostingv1connect"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/hosting/post"
	"github.com/yacineoualid/innkeeper/internal/nodes"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// mailServerHandler serves innkeeper.hosting.v1.MailServerService, for those who
// look after the servers.
type mailServerHandler struct{ s *Service }

var _ hostingv1connect.MailServerServiceHandler = mailServerHandler{}

var errNoServer = connect.NewError(connect.CodeNotFound, "no server has this ID, or it was removed")

func (h mailServerHandler) server(ctx context.Context, q *db.Queries, id string) (db.Node, error) {
	node, err := uuid.Parse(id)
	if err != nil {
		return db.Node{}, errNoServer
	}
	n, err := q.GetNode(ctx, node)
	if store.IsNotFound(err) || err == nil && n.RemovedAt != nil {
		return db.Node{}, errNoServer
	}
	return n, err
}

// mailServerState reads how far a server got with its mail server.
func mailServerState(ctx context.Context, q *db.Queries, node uuid.UUID) (hostingv1.MailState, string, *agentv1.MailServerReport, error) {
	report := &agentv1.MailServerReport{}
	row, err := q.GetNodeObject(ctx, db.GetNodeObjectParams{NodeID: node, Kind: post.ServerKind, ObjectID: node})
	if store.IsNotFound(err) || err == nil && row.Deleted {
		return hostingv1.MailState_MAIL_STATE_UNSPECIFIED, "", report, nil
	}
	if err != nil {
		return 0, "", nil, err
	}
	if err := proto.Unmarshal(row.Report, report); err != nil {
		return 0, "", nil, err
	}
	state := hostingv1.MailState_MAIL_STATE_APPLYING
	switch {
	case row.State == "failed":
		state = hostingv1.MailState_MAIL_STATE_FAILED
	case (row.State == "ready" || row.State == "degraded") && row.ObservedGeneration >= row.Generation:
		state = hostingv1.MailState_MAIL_STATE_READY
	}
	return state, row.Message, report, nil
}

func (h mailServerHandler) GetMailServer(ctx context.Context, req *hostingv1.GetMailServerRequest) (*hostingv1.GetMailServerResponse, error) {
	q := h.s.store.Queries()
	n, err := h.server(ctx, q, req.GetNodeId())
	if err != nil {
		return nil, h.s.fail(ctx, "read a server", err)
	}
	out := &hostingv1.GetMailServerResponse{LearnedEnough: post.LearnedEnough}
	if out.Host, out.Why, err = mailServerOf(ctx, q, n.ID); err != nil {
		return nil, h.s.fail(ctx, "read a mail server's name", err)
	}
	var report *agentv1.MailServerReport
	if out.State, out.Message, report, err = mailServerState(ctx, q, n.ID); err != nil {
		return nil, h.s.fail(ctx, "read how a mail server is", err)
	}
	out.LearnedSpam, out.LearnedGood = report.GetLearnedSpam(), report.GetLearnedGood()
	if out.LooksForSpam, err = q.LooksForSpam(ctx, n.ID); err != nil {
		return nil, h.s.fail(ctx, "read whether a server looks for spam", err)
	}
	for _, l := range report.GetLists() {
		if i := slices.IndexFunc(post.SenderLists, func(s post.SenderList) bool { return s.Zone == l.GetList() }); i >= 0 {
			out.Lists = append(out.Lists, &hostingv1.MailListing{
				Name: post.SenderLists[i].Name, Link: post.SenderLists[i].Link, Address: l.GetAddress(), State: hostingv1.MailListState(l.GetState()), At: l.GetAt(),
			})
		}
	}
	return out, nil
}

func (h mailServerHandler) SetSpamFilter(ctx context.Context, req *hostingv1.SetSpamFilterRequest) (*hostingv1.SetSpamFilterResponse, error) {
	s := h.s
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	n, err := h.server(ctx, s.store.Queries(), req.GetNodeId())
	if err != nil {
		return nil, s.fail(ctx, "read a server", err)
	}
	ip, now := auth.PeerAddr(ctx), s.cfg.Now()
	err = s.store.TxPgx(ctx, func(_ pgx.Tx, q *db.Queries) error {
		removed, err := nodes.LockNode(ctx, q, n.ID)
		if err != nil {
			return err
		}
		if removed {
			return errNoServer
		}
		was, err := q.LooksForSpam(ctx, n.ID)
		if err != nil || was == req.GetOn() {
			return err
		}
		if err := q.SetLookForSpam(ctx, db.SetLookForSpamParams{NodeID: n.ID, LookForSpam: req.GetOn()}); err != nil {
			return err
		}
		_, err = audit.Append(ctx, q, now, audit.Event{
			Action: audit.ActionSpamFilterChanged, ActorUserID: &p.UserID, ActorIP: &ip, TargetType: "node", TargetID: n.ID.String(),
			Details: map[string]string{"name": n.Name, "on": strconv.FormatBool(req.GetOn())},
		})
		return err
	})
	if err == nil {
		err = s.placeMail(ctx, n.ID)
	}
	if err != nil {
		return nil, s.fail(ctx, "turn a server's look for spam on or off", err)
	}
	return &hostingv1.SetSpamFilterResponse{}, nil
}
