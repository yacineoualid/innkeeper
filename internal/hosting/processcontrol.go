// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"context"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/timestamppb"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/jobs"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// Starting, stopping and restarting a process, and reading its output
// (ADR-0025, decision 7). A stop is part of the desired state, so that the
// process stays stopped whatever happens on its server; a restart and a log
// read are agent requests (ADR-0022).

func (h processHandler) StartProcess(ctx context.Context, req *hostingv1.StartProcessRequest) (*hostingv1.StartProcessResponse, error) {
	m, err := h.setStopped(ctx, req.GetId(), false)
	if err != nil {
		return nil, err
	}
	return &hostingv1.StartProcessResponse{Process: m}, nil
}

func (h processHandler) StopProcess(ctx context.Context, req *hostingv1.StopProcessRequest) (*hostingv1.StopProcessResponse, error) {
	m, err := h.setStopped(ctx, req.GetId(), true)
	if err != nil {
		return nil, err
	}
	return &hostingv1.StopProcessResponse{Process: m}, nil
}

// setStopped stops or starts a process. Asking for what is already so
// changes nothing.
func (h processHandler) setStopped(ctx context.Context, rawID string, stopped bool) (*hostingv1.Process, error) {
	s := h.s
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	ip := auth.PeerAddr(ctx)
	now := s.cfg.Now()
	var accountID, id uuid.UUID
	err := s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		pr, a, err := lockProcess(ctx, q, rawID)
		if err != nil {
			return err
		}
		accountID, id = pr.AccountID, pr.ID
		if pr.Stopped == stopped {
			return nil
		}
		if _, err := q.SetProcessStopped(ctx, db.SetProcessStoppedParams{ID: pr.ID, Stopped: stopped, Now: now}); err != nil {
			return err
		}
		action := audit.ActionProcessStarted
		if stopped {
			action = audit.ActionProcessStopped
		}
		if _, err := audit.Append(ctx, q, now, audit.Event{
			Action: action, ActorUserID: &p.UserID, ActorIP: &ip, TargetType: "process", TargetID: pr.ID.String(),
			Details: map[string]string{"project": a.Name, "name": pr.Name},
		}); err != nil {
			return err
		}
		return s.events.Publish(ctx, tx, jobs.Event{Type: EventProcessChanged, Subject: pr.ID.String()})
	})
	if err != nil {
		what := "start process"
		if stopped {
			what = "stop process"
		}
		return nil, s.fail(ctx, what, err)
	}
	return h.one(ctx, accountID, id)
}

// RestartProcess asks the process's server to restart it at once.
func (h processHandler) RestartProcess(ctx context.Context, req *hostingv1.RestartProcessRequest) (*hostingv1.RestartProcessResponse, error) {
	s := h.s
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	pr, err := h.liveProcess(ctx, req.GetId())
	if err != nil {
		return nil, err
	}
	if pr.Stopped {
		return nil, connect.NewError(connect.CodeFailedPrecondition, pr.Name+" is stopped: start it instead")
	}
	resp, err := s.nodes.Ask(ctx, pr.NodeID, &agentv1.AgentRequest{Body: &agentv1.AgentRequest_RestartProcess{
		RestartProcess: &agentv1.RestartProcessRequest{Account: pr.AccountName, Name: pr.Name},
	}}, 0)
	if err := s.askError(ctx, "ask the server to restart the process", resp, err); err != nil {
		return nil, err
	}
	ip := auth.PeerAddr(ctx)
	now := s.cfg.Now()
	err = s.store.Tx(ctx, func(q *db.Queries) error {
		_, err := audit.Append(ctx, q, now, audit.Event{
			Action: audit.ActionProcessRestarted, ActorUserID: &p.UserID, ActorIP: &ip, TargetType: "process", TargetID: pr.ID.String(),
			Details: map[string]string{"project": pr.AccountName, "name": pr.Name},
		})
		return err
	})
	if err != nil {
		return nil, s.fail(ctx, "record the restart", err)
	}
	return &hostingv1.RestartProcessResponse{}, nil
}

// ReadProcessLog asks the process's server for the end of its output. It
// is not audited per read, as for sites' logs (ADR-0022, Q2).
func (h processHandler) ReadProcessLog(ctx context.Context, req *hostingv1.ReadProcessLogRequest) (*hostingv1.ReadProcessLogResponse, error) {
	lines := req.GetLines()
	if lines == 0 {
		lines = defaultLogLines
	}
	if lines > maxLogLines {
		return nil, connect.NewError(connect.CodeInvalidArgument, "ask for at most 1000 lines")
	}
	pr, err := h.liveProcess(ctx, req.GetId())
	if err != nil {
		return nil, err
	}
	resp, err := h.s.nodes.Ask(ctx, pr.NodeID, &agentv1.AgentRequest{Body: &agentv1.AgentRequest_ReadProcessLog{
		ReadProcessLog: &agentv1.ReadProcessLogRequest{Account: pr.AccountName, Name: pr.Name, Lines: lines},
	}}, 0)
	if err := h.s.askError(ctx, "ask the server for the process's output", resp, err); err != nil {
		return nil, err
	}
	got := resp.GetReadProcessLog()
	if got == nil {
		return nil, connect.NewError(connect.CodeInternal, "the server's answer holds no output")
	}
	out := &hostingv1.ReadProcessLogResponse{Truncated: got.GetTruncated(), ReadAt: timestamppb.New(h.s.cfg.Now())}
	for _, l := range got.GetLines() {
		out.Lines = append(out.Lines, &hostingv1.ProcessLogLine{Time: l.GetTime(), Text: l.GetText()})
	}
	return out, nil
}

// liveProcess returns a process that is not removed.
func (h processHandler) liveProcess(ctx context.Context, rawID string) (db.GetProcessRow, error) {
	id, err := uuid.Parse(rawID)
	if err != nil {
		return db.GetProcessRow{}, connect.NewError(connect.CodeInvalidArgument, "the process ID is not valid")
	}
	pr, err := h.s.store.Queries().GetProcess(ctx, id)
	if store.IsNotFound(err) || (err == nil && pr.RemovedAt != nil) {
		return pr, errNoProcess
	}
	if err != nil {
		return pr, h.s.fail(ctx, "read the process", err)
	}
	return pr, nil
}
