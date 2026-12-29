// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"context"
	"regexp"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/timestamppb"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/hosting/process"
	"github.com/yacineoualid/innkeeper/internal/jobs"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// Starting, stopping and restarting a process, reading its output, and a
// scheduled job's runs (ADR-0025, decisions 7 and 8). A stop is part of the
// desired state, so that the process stays stopped whatever happens on its
// server; the others are agent requests (ADR-0022).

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
	if err := h.arrived(ctx, pr); err != nil {
		return nil, err
	}
	resp, err := s.nodes.Ask(ctx, pr.NodeID, &agentv1.AgentRequest{Body: &agentv1.AgentRequest_RestartProcess{
		RestartProcess: &agentv1.RestartProcessRequest{Account: pr.AccountName, Name: pr.Name},
	}}, 0)
	if err := s.askError(ctx, "ask the server to restart the process", resp, err); err != nil {
		return nil, err
	}
	if err := h.record(ctx, p, pr, audit.ActionProcessRestarted); err != nil {
		return nil, s.fail(ctx, "record the restart", err)
	}
	return &hostingv1.RestartProcessResponse{}, nil
}

// How long somebody waits for a change of a process to be on its server, and how often that is looked
// at. Mostly it is there within a second.
const (
	arrivesIn     = 10 * time.Second
	lookIfArrived = 200 * time.Millisecond
)

var errNotArrived = connect.NewError(connect.CodeFailedPrecondition, "the project's server is still taking over the last change: try again in a moment")

// arrived waits until a process's server has it as it is now. What is asked of the server directly could
// overtake a change that was saved a moment ago: then it would build, run or restart what was there before.
func (h processHandler) arrived(ctx context.Context, pr db.GetProcessRow) error {
	if !h.s.nodes.IsConnected(pr.NodeID) {
		return nil // asking it says so
	}
	return h.awaitGeneration(ctx, pr, arrivesIn)
}

func (h processHandler) awaitGeneration(ctx context.Context, pr db.GetProcessRow, within time.Duration) error {
	ctx, cancel := context.WithTimeout(ctx, within)
	defer cancel()
	for {
		o, err := h.s.store.Queries().GetNodeObject(ctx, db.GetNodeObjectParams{NodeID: pr.NodeID, Kind: process.Kind, ObjectID: pr.ID})
		switch {
		case err == nil && o.ObservedGeneration >= pr.Generation:
			return nil
		case ctx.Err() != nil:
			return errNotArrived
		case err != nil && !store.IsNotFound(err):
			return h.s.fail(ctx, "read whether a change has arrived", err)
		}
		select {
		case <-ctx.Done():
			return errNotArrived
		case <-time.After(lookIfArrived):
		}
	}
}

// record writes what a person had a process's server do to the audit log.
func (h processHandler) record(ctx context.Context, p *auth.Principal, pr db.GetProcessRow, action string) error {
	ip := auth.PeerAddr(ctx)
	return h.s.store.Tx(ctx, func(q *db.Queries) error {
		_, err := audit.Append(ctx, q, h.s.cfg.Now(), audit.Event{
			Action: action, ActorUserID: &p.UserID, ActorIP: &ip, TargetType: "process", TargetID: pr.ID.String(),
			Details: map[string]string{"project": pr.AccountName, "name": pr.Name},
		})
		return err
	})
}

// RunProcess asks a scheduled job's server to run it at once.
func (h processHandler) RunProcess(ctx context.Context, req *hostingv1.RunProcessRequest) (*hostingv1.RunProcessResponse, error) {
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	pr, err := h.scheduledJob(ctx, req.GetId())
	if err != nil {
		return nil, err
	}
	if pr.Stopped {
		return nil, connect.NewError(connect.CodeFailedPrecondition, pr.Name+" is stopped: start it first")
	}
	if err := h.arrived(ctx, pr); err != nil {
		return nil, err
	}
	resp, err := h.s.nodes.Ask(ctx, pr.NodeID, &agentv1.AgentRequest{Body: &agentv1.AgentRequest_RunProcess{
		RunProcess: &agentv1.RunProcessRequest{Account: pr.AccountName, Name: pr.Name},
	}}, 0)
	if err := h.s.askError(ctx, "ask the server to run the job", resp, err); err != nil {
		return nil, err
	}
	if err := h.record(ctx, p, pr, audit.ActionProcessRun); err != nil {
		return nil, h.s.fail(ctx, "record the run", err)
	}
	return &hostingv1.RunProcessResponse{}, nil
}

// ListProcessRuns asks a scheduled job's server for its last runs.
func (h processHandler) ListProcessRuns(ctx context.Context, req *hostingv1.ListProcessRunsRequest) (*hostingv1.ListProcessRunsResponse, error) {
	pr, err := h.scheduledJob(ctx, req.GetId())
	if err != nil {
		return nil, err
	}
	resp, err := h.s.nodes.Ask(ctx, pr.NodeID, &agentv1.AgentRequest{Body: &agentv1.AgentRequest_ListProcessRuns{
		ListProcessRuns: &agentv1.ListProcessRunsRequest{Account: pr.AccountName, Name: pr.Name, Since: outputSince(pr)},
	}}, 0)
	if err := h.s.askError(ctx, "ask the server for the job's runs", resp, err); err != nil {
		return nil, err
	}
	got := resp.GetListProcessRuns()
	if got == nil {
		return nil, connect.NewError(connect.CodeInternal, "the server's answer holds no runs")
	}
	return &hostingv1.ListProcessRunsResponse{Runs: processRuns(got.GetRuns()), ReadAt: timestamppb.New(h.s.cfg.Now())}, nil
}

// runStates are the agent's states of a run as the API's.
var runStates = map[agentv1.ProcessRun_State]hostingv1.ProcessRunState{
	agentv1.ProcessRun_STATE_RUNNING:       hostingv1.ProcessRunState_PROCESS_RUN_STATE_RUNNING,
	agentv1.ProcessRun_STATE_SUCCEEDED:     hostingv1.ProcessRunState_PROCESS_RUN_STATE_SUCCEEDED,
	agentv1.ProcessRun_STATE_FAILED:        hostingv1.ProcessRunState_PROCESS_RUN_STATE_FAILED,
	agentv1.ProcessRun_STATE_TIMED_OUT:     hostingv1.ProcessRunState_PROCESS_RUN_STATE_TIMED_OUT,
	agentv1.ProcessRun_STATE_OUT_OF_MEMORY: hostingv1.ProcessRunState_PROCESS_RUN_STATE_OUT_OF_MEMORY,
	agentv1.ProcessRun_STATE_STOPPED:       hostingv1.ProcessRunState_PROCESS_RUN_STATE_STOPPED,
}

func processRuns(runs []*agentv1.ProcessRun) []*hostingv1.ProcessRun {
	out := make([]*hostingv1.ProcessRun, len(runs))
	for i, r := range runs {
		out[i] = &hostingv1.ProcessRun{
			Id: r.GetId(), State: runStates[r.GetState()], StartedAt: r.GetStartedAt(), EndedAt: r.GetEndedAt(), ExitStatus: r.ExitStatus,
		}
	}
	return out
}

// scheduledJob returns a scheduled job that is not removed.
func (h processHandler) scheduledJob(ctx context.Context, rawID string) (db.GetProcessRow, error) {
	pr, err := h.liveProcess(ctx, rawID)
	if err == nil && pr.Kind != process.KindScheduled {
		return pr, connect.NewError(connect.CodeInvalidArgument, pr.Name+" is not a scheduled job")
	}
	return pr, err
}

// runID is the ID of a scheduled job's run: systemd's, on its server.
var runID = regexp.MustCompile(`^[0-9a-f]{32}$`)

// ReadProcessLog asks the process's server for the end of its output, or of
// one run's. It is not audited per read, as for sites' logs (ADR-0022, Q2).
func (h processHandler) ReadProcessLog(ctx context.Context, req *hostingv1.ReadProcessLogRequest) (*hostingv1.ReadProcessLogResponse, error) {
	lines, err := logLines(req.GetLines())
	if err != nil {
		return nil, err
	}
	if req.GetRunId() != "" && !runID.MatchString(req.GetRunId()) {
		return nil, connect.NewError(connect.CodeInvalidArgument, "the run's ID is not valid")
	}
	pr, err := h.liveProcess(ctx, req.GetId())
	if err != nil {
		return nil, err
	}
	resp, err := h.s.nodes.Ask(ctx, pr.NodeID, &agentv1.AgentRequest{Body: &agentv1.AgentRequest_ReadProcessLog{
		ReadProcessLog: &agentv1.ReadProcessLogRequest{
			Account: pr.AccountName, Name: pr.Name, Lines: lines, Run: req.GetRunId(), Since: outputSince(pr),
		},
	}}, 0)
	if err := h.s.askError(ctx, "ask the server for the process's output", resp, err); err != nil {
		return nil, err
	}
	got := resp.GetReadProcessLog()
	if got == nil {
		return nil, connect.NewError(connect.CodeInternal, "the server's answer holds no output")
	}
	return &hostingv1.ReadProcessLogResponse{
		Lines: processLogLines(got.GetLines()), Truncated: got.GetTruncated(), ReadAt: timestamppb.New(h.s.cfg.Now()),
	}, nil
}

// logLines is how many lines to ask a server for: 0 means the default.
func logLines(n uint32) (uint32, error) {
	if n == 0 {
		return defaultLogLines, nil
	}
	if n > maxLogLines {
		return 0, connect.NewError(connect.CodeInvalidArgument, "ask for at most 1000 lines")
	}
	return n, nil
}

func processLogLines(lines []*agentv1.ProcessLogLine) []*hostingv1.ProcessLogLine {
	out := make([]*hostingv1.ProcessLogLine, len(lines))
	for i, l := range lines {
		out[i] = &hostingv1.ProcessLogLine{Time: l.GetTime(), Text: l.GetText()}
	}
	return out
}

// clockSlack is how far a server's clock may be behind the control plane's
// before a new process's first lines are left out of its output.
const clockSlack = 10 * time.Second

// outputSince is from when a process's output is its own: its server's
// journal knows it by name, and an earlier process, even of a removed
// project of the same name, may have had it.
func outputSince(pr db.GetProcessRow) *timestamppb.Timestamp {
	return timestamppb.New(pr.CreatedAt.Add(-clockSlack))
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
