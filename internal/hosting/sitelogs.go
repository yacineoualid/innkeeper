// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"context"
	"errors"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	"github.com/yacineoualid/innkeeper/internal/hosting/site"
	"github.com/yacineoualid/innkeeper/internal/nodes"
	"github.com/yacineoualid/innkeeper/internal/store"
)

// Lines a log read returns: by default, and at most (ADR-0022).
const (
	defaultLogLines = 100
	maxLogLines     = 1000
)

// ReadSiteLog asks the site's server for the end of one of its logs. It is
// not audited per read (ADR-0022, Q2): hosting.read already shows the
// sites.
func (h siteHandler) ReadSiteLog(ctx context.Context, req *hostingv1.ReadSiteLogRequest) (*hostingv1.ReadSiteLogResponse, error) {
	id, err := uuid.Parse(req.GetSiteId())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, "the site ID is not valid")
	}
	var log agentv1.SiteLog
	switch req.GetLog() {
	case hostingv1.SiteLog_SITE_LOG_ACCESS:
		log = agentv1.SiteLog_SITE_LOG_ACCESS
	case hostingv1.SiteLog_SITE_LOG_ERROR:
		log = agentv1.SiteLog_SITE_LOG_ERROR
	default:
		return nil, connect.NewError(connect.CodeInvalidArgument, "choose the access log or the error log")
	}
	lines := req.GetLines()
	if lines == 0 {
		lines = defaultLogLines
	}
	if lines > maxLogLines {
		return nil, connect.NewError(connect.CodeInvalidArgument, "ask for at most 1000 lines")
	}
	st, err := h.s.store.Queries().GetSiteForSync(ctx, id)
	if store.IsNotFound(err) || (err == nil && st.RemovedAt != nil) {
		return nil, errNoSite
	}
	if err != nil {
		return nil, h.s.fail(ctx, "read the site", err)
	}
	if st.Kind != site.KindPHP {
		return nil, connect.NewError(connect.CodeFailedPrecondition,
			"only PHP sites have logs yet: the edge serves static sites, and its logs come later")
	}
	resp, err := h.s.nodes.Ask(ctx, st.NodeID, &agentv1.AgentRequest{Body: &agentv1.AgentRequest_ReadSiteLog{
		ReadSiteLog: &agentv1.ReadSiteLogRequest{Account: st.AccountName, Site: st.Name, Log: log, Lines: lines},
	}}, 0)
	if err := h.s.askError(ctx, "ask the server for the log", resp, err); err != nil {
		return nil, err
	}
	got := resp.GetReadSiteLog()
	if got == nil {
		return nil, connect.NewError(connect.CodeInternal, "the server's answer holds no log")
	}
	return &hostingv1.ReadSiteLogResponse{
		Lines: got.GetLines(), SizeBytes: got.GetSize(), Truncated: got.GetTruncated(), ReadAt: timestamppb.New(h.s.cfg.Now()),
	}, nil
}

// askError turns what Ask returned into an API error, or nil if the agent
// answered.
func (s *Service) askError(ctx context.Context, what string, resp *agentv1.AgentResponse, err error) error {
	switch {
	case errors.Is(err, nodes.ErrOffline):
		// Not Unavailable: that code means the control plane itself did not
		// answer, and the panel says so.
		return connect.NewError(connect.CodeFailedPrecondition, "the project's server is not connected; try again once it is online")
	case errors.Is(err, nodes.ErrBusy):
		return connect.NewError(connect.CodeResourceExhausted, "the project's server is busy; try again in a moment")
	case errors.Is(err, context.DeadlineExceeded):
		return connect.NewError(connect.CodeDeadlineExceeded, "the project's server did not answer in time")
	case err != nil:
		return s.fail(ctx, what, err)
	}
	if e := resp.GetError(); e != nil {
		return agentError(e)
	}
	return nil
}

// agentError turns an agent's refusal into an API error.
func agentError(e *agentv1.AgentError) error {
	msg := e.GetMessage()
	switch e.GetCode() {
	case agentv1.AgentError_CODE_UNSUPPORTED:
		return connect.NewError(connect.CodeUnimplemented, "this server's agent is too old for this; update the innkeeper-agent package on it")
	case agentv1.AgentError_CODE_NOT_FOUND:
		return connect.NewError(connect.CodeNotFound, msg)
	case agentv1.AgentError_CODE_INVALID:
		return connect.NewError(connect.CodeInvalidArgument, msg)
	case agentv1.AgentError_CODE_BUSY:
		return connect.NewError(connect.CodeResourceExhausted, "the project's server is busy; try again in a moment")
	}
	return connect.NewError(connect.CodeInternal, "the server could not answer: "+msg)
}
