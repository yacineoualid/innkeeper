// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"context"

	"connectrpc.com/connect/v2"
	"google.golang.org/protobuf/types/known/timestamppb"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
)

// Building a process from the panel (ADR-0025, decision 9): its server runs
// the build command, keeps its output, and restarts the process if it
// succeeds. All three are agent requests (ADR-0022).

// BuildProcess asks the process's server to run its build command.
func (h processHandler) BuildProcess(ctx context.Context, req *hostingv1.BuildProcessRequest) (*hostingv1.BuildProcessResponse, error) {
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	pr, err := h.liveProcess(ctx, req.GetId())
	if err != nil {
		return nil, err
	}
	if pr.BuildCommand == "" {
		return nil, connect.NewError(connect.CodeFailedPrecondition, pr.Name+" has no build command: add one first")
	}
	if err := h.arrived(ctx, pr); err != nil {
		return nil, err
	}
	resp, err := h.s.nodes.Ask(ctx, pr.NodeID, &agentv1.AgentRequest{Body: &agentv1.AgentRequest_BuildProcess{
		BuildProcess: &agentv1.BuildProcessRequest{Account: pr.AccountName, Name: pr.Name},
	}}, 0)
	if err := h.s.askError(ctx, "ask the server to build the process", resp, err); err != nil {
		return nil, err
	}
	if err := h.record(ctx, p, pr, audit.ActionProcessBuild); err != nil {
		return nil, h.s.fail(ctx, "record the build", err)
	}
	return &hostingv1.BuildProcessResponse{}, nil
}

// StopProcessBuild asks the process's server to end a build that goes on.
func (h processHandler) StopProcessBuild(ctx context.Context, req *hostingv1.StopProcessBuildRequest) (*hostingv1.StopProcessBuildResponse, error) {
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	pr, err := h.liveProcess(ctx, req.GetId())
	if err != nil {
		return nil, err
	}
	resp, err := h.s.nodes.Ask(ctx, pr.NodeID, &agentv1.AgentRequest{Body: &agentv1.AgentRequest_StopProcessBuild{
		StopProcessBuild: &agentv1.StopProcessBuildRequest{Account: pr.AccountName, Name: pr.Name},
	}}, 0)
	if err := h.s.askError(ctx, "ask the server to stop the build", resp, err); err != nil {
		return nil, err
	}
	if err := h.record(ctx, p, pr, audit.ActionProcessBuildStopped); err != nil {
		return nil, h.s.fail(ctx, "record the end of the build", err)
	}
	return &hostingv1.StopProcessBuildResponse{}, nil
}

// ReadProcessBuild asks the process's server for its last build and the end
// of its output. Like a log's, reads are not audited.
func (h processHandler) ReadProcessBuild(ctx context.Context, req *hostingv1.ReadProcessBuildRequest) (*hostingv1.ReadProcessBuildResponse, error) {
	lines, err := logLines(req.GetLines())
	if err != nil {
		return nil, err
	}
	pr, err := h.liveProcess(ctx, req.GetId())
	if err != nil {
		return nil, err
	}
	resp, err := h.s.nodes.Ask(ctx, pr.NodeID, &agentv1.AgentRequest{Body: &agentv1.AgentRequest_ReadProcessBuild{
		ReadProcessBuild: &agentv1.ReadProcessBuildRequest{Account: pr.AccountName, Name: pr.Name, Lines: lines, Since: outputSince(pr)},
	}}, 0)
	if err := h.s.askError(ctx, "ask the server for the process's build", resp, err); err != nil {
		return nil, err
	}
	got := resp.GetReadProcessBuild()
	if got == nil {
		return nil, connect.NewError(connect.CodeInternal, "the server's answer holds no build")
	}
	return processBuild(got, timestamppb.New(h.s.cfg.Now())), nil
}

// processBuild is the agent's answer on a build as the API's.
func processBuild(got *agentv1.ReadProcessBuildResponse, readAt *timestamppb.Timestamp) *hostingv1.ReadProcessBuildResponse {
	out := &hostingv1.ReadProcessBuildResponse{Lines: processLogLines(got.GetLines()), Truncated: got.GetTruncated(), ReadAt: readAt}
	if b := got.GetBuild(); b != nil {
		out.Build = processRuns([]*agentv1.ProcessRun{b})[0]
	}
	return out
}
