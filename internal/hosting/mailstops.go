// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/hosting/post"
	"github.com/yacineoualid/innkeeper/internal/plans"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// A server stops a sender that behaves like a spammer, and says so in what it reports
// of its mail server (ADR-0038, decision 11). What is kept here is who let a sender go
// again.

// customerLetsGoEvery is how often somebody who is not on the staff can let the same
// sender go.
const customerLetsGoEvery = 24 * time.Hour

var errNoStop = connect.NewError(connect.CodeNotFound, "no sender of this project is stopped under this ID: it can send again already")

// passwordsFirst reports whether a stopped mailbox needs new passwords: others know
// one of them, or a program that has one sends spam.
func passwordsFirst(s *agentv1.MailStop) bool {
	return s.GetMailboxId() != "" && s.GetReason() != agentv1.MailStopReason_MAIL_STOP_REASON_NOBODY_THERE
}

// oldPasswords returns how many of the passwords of a stopped mailbox are from before
// it was stopped.
func oldPasswords(ctx context.Context, q *db.Queries, s *agentv1.MailStop) (int64, error) {
	id, err := uuid.Parse(s.GetMailboxId())
	if err != nil || !passwordsFirst(s) {
		return 0, nil //nolint:nilerr // it is a project's programs
	}
	return q.OldMailPasswords(ctx, db.OldMailPasswordsParams{MailboxID: id, Before: s.GetAt().AsTime()})
}

// stoppedOf are the stops of a project's senders, as its server reports them.
func stoppedOf(report *agentv1.MailServerReport, project string) []*agentv1.MailStop {
	return slices.DeleteFunc(slices.Clone(report.GetStops()), func(s *agentv1.MailStop) bool { return s.GetAccount() != project })
}

func (h mailHandler) stopped(ctx context.Context, q *db.Queries, a db.HostingAccount, report *agentv1.MailServerReport) ([]*hostingv1.StoppedSender, error) {
	stops := stoppedOf(report, a.Name)
	if len(stops) == 0 {
		return nil, nil
	}
	gone, err := q.MailLetGoOnNode(ctx, db.MailLetGoOnNodeParams{NodeID: a.NodeID, Since: h.s.cfg.Now().Add(-post.LetGoFor)})
	if err != nil {
		return nil, err
	}
	var out []*hostingv1.StoppedSender
	for _, s := range stops {
		old, err := oldPasswords(ctx, q, s)
		if err != nil {
			return nil, err
		}
		out = append(out, &hostingv1.StoppedSender{
			Id: s.GetId(), MailboxId: s.GetMailboxId(), Sender: s.GetSender(), At: s.GetAt(), Reason: hostingv1.StopReason(s.GetReason()),
			Refused: s.GetRefused(), Recipients: s.GetRecipients(), Spam: s.GetSpam(), Messages: s.GetMessages(), Networks: s.GetNetworks(),
			Examples: s.GetExamples(), Held: s.GetHeld(), NeedsPasswords: old > 0,
			LetGo: slices.ContainsFunc(gone, func(g db.MailLetGoOnNodeRow) bool { return g.StopID.String() == s.GetId() }),
		})
	}
	return out, nil
}

func (h mailHandler) LetSendAgain(ctx context.Context, req *hostingv1.LetSendAgainRequest) (*hostingv1.LetSendAgainResponse, error) {
	s := h.s
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	project, err := uuid.Parse(req.GetProjectId())
	if err != nil {
		return nil, errNoProject
	}
	id, err := uuid.Parse(req.GetStopId())
	if err != nil {
		return nil, errNoStop
	}
	staff, ip, now := p.Can(auth.PermHostingRead), auth.PeerAddr(ctx), s.cfg.Now()
	var node uuid.UUID
	err = s.store.TxPgx(ctx, func(_ pgx.Tx, q *db.Queries) error {
		a, err := lockProject(ctx, q, project)
		if err != nil {
			return err
		}
		node = a.NodeID
		_, _, report, err := mailServerState(ctx, q, node)
		if err != nil {
			return err
		}
		stops := stoppedOf(report, a.Name)
		i := slices.IndexFunc(stops, func(t *agentv1.MailStop) bool { return t.GetId() == id.String() })
		if i < 0 {
			return errNoStop
		}
		stop := stops[i]
		old, err := oldPasswords(ctx, q, stop)
		if err != nil {
			return err
		}
		if old > 0 {
			return connect.NewError(connect.CodeFailedPrecondition, fmt.Sprintf(
				"%s still has %d of the passwords from before: take them back, and add new ones", stop.GetSender(), old))
		}
		if !staff {
			again, err := q.LetGoByCustomerSince(ctx, db.LetGoByCustomerSinceParams{AccountID: a.ID, Sender: stop.GetSender(), Since: now.Add(-customerLetsGoEvery)})
			if err != nil {
				return err
			}
			if again {
				return connect.NewError(connect.CodeFailedPrecondition, stop.GetSender()+" was let go within the last day already, and was stopped again: ask your host")
			}
		}
		n, err := q.LetMailGo(ctx, db.LetMailGoParams{
			StopID: id, NodeID: node, AccountID: a.ID, Sender: stop.GetSender(), SendHeld: req.GetSendHeld(), ByStaff: staff, LetGoBy: &p.UserID, Now: now,
		})
		if err != nil || n == 0 {
			return err // somebody else was faster
		}
		_, err = audit.Append(ctx, q, now, audit.Event{
			Action: audit.ActionSenderLetGo, ActorUserID: &p.UserID, ActorIP: &ip, TargetType: "hosting_account", TargetID: a.ID.String(),
			Details: map[string]string{"sender": stop.GetSender(), "project": a.Name, "held_sent": strconv.FormatBool(req.GetSendHeld())},
		})
		return err
	})
	if err == nil {
		err = s.placeMail(ctx, node)
	}
	if err != nil {
		return nil, s.fail(ctx, "let a sender go", err)
	}
	return &hostingv1.LetSendAgainResponse{}, nil
}

// letGo are the stops of a server's that somebody ended.
func (s *Service) letGo(ctx context.Context, q *db.Queries, node uuid.UUID) ([]*agentv1.MailLetGo, error) {
	rows, err := q.MailLetGoOnNode(ctx, db.MailLetGoOnNodeParams{NodeID: node, Since: s.cfg.Now().Add(-post.LetGoFor)})
	if err != nil {
		return nil, err
	}
	var out []*agentv1.MailLetGo
	for _, r := range rows {
		out = append(out, &agentv1.MailLetGo{StopId: r.StopID.String(), SendHeld: r.SendHeld})
	}
	return out, nil
}

// recipientsAnHour is to how many recipients an hour each of a project's senders can
// write; 0 is no limit.
func recipientsAnHour(ctx context.Context, q *db.Queries, project uuid.UUID) (uint32, error) {
	l, err := plans.OfProject(ctx, q, project)
	if err != nil {
		return 0, err
	}
	most, _ := l.Most(plans.MailRecipients)
	return uint32(min(most, 1<<30)), nil //nolint:gosec // capped
}
