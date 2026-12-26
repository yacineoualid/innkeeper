// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"time"

	"google.golang.org/protobuf/proto"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
)

// Agent requests (ADR-0022): the control plane asks, the agent answers on
// the same stream. Requests run beside the reconcile worker, so a long
// package install does not hold up a log read.

// maxRequests is how many requests the agent runs at once.
const maxRequests = 8

// maxRequestTimeout bounds a request's own timeout.
const maxRequestTimeout = 60 * time.Second

// maxAnswerSize bounds an answer, so that one request cannot hold up the
// stream's other messages for long (ADR-0022).
const maxAnswerSize = 1 << 20

// answerer is a reconciler that answers some kinds of request. It returns
// false for a kind it does not know.
type answerer interface {
	answer(ctx context.Context, req *agentv1.AgentRequest) (*agentv1.AgentResponse, bool)
}

// requests runs the control plane's requests, at most maxRequests at once,
// and hands their answers to the stream.
type requests struct {
	answerers []answerer
	slots     chan struct{}
	answers   chan *agentv1.AgentResponse
	// objects are the node's, to know the projects that are held, and restored
	// reports whether an account's last restore ended.
	objects  func(kind string) []*agentv1.DesiredObject
	restored func(acct string) bool
}

func newRequests(reconcilers map[string]Reconciler) *requests {
	r := &requests{slots: make(chan struct{}, maxRequests), answers: make(chan *agentv1.AgentResponse, maxRequests)}
	for _, rec := range reconcilers {
		if a, ok := rec.(answerer); ok {
			r.answerers = append(r.answerers, a)
		}
	}
	return r
}

// start runs a request in the background. While maxRequests run, another
// is answered busy at once.
func (r *requests) start(ctx context.Context, req *agentv1.AgentRequest) {
	timeout := min(req.GetTimeout().AsDuration(), maxRequestTimeout)
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	go func() {
		ctx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		select {
		case r.slots <- struct{}{}:
		default:
			r.send(ctx, requestError(req, agentv1.AgentError_CODE_BUSY, "the agent is answering as many requests as it can"))
			return
		}
		resp := r.run(ctx, req)
		<-r.slots
		r.send(ctx, resp)
	}()
}

// run answers a request with the first answerer that knows its kind.
func (r *requests) run(ctx context.Context, req *agentv1.AgentRequest) *agentv1.AgentResponse {
	if resp := r.refuseResting(req); resp != nil {
		return resp
	}
	for _, a := range r.answerers {
		if resp, ok := a.answer(ctx, req); ok {
			if proto.Size(resp) > maxAnswerSize {
				return requestError(req, agentv1.AgentError_CODE_FAILED, "the answer is larger than 1 MiB")
			}
			resp.Id = req.GetId()
			return resp
		}
	}
	return requestError(req, agentv1.AgentError_CODE_UNSUPPORTED, "this agent does not know this kind of request")
}

// send hands an answer to the stream, unless the request's time is up: the
// control plane no longer waits for it then.
func (r *requests) send(ctx context.Context, resp *agentv1.AgentResponse) {
	select {
	case r.answers <- resp:
	case <-ctx.Done():
	}
}

func requestError(req *agentv1.AgentRequest, code agentv1.AgentError_Code, msg string) *agentv1.AgentResponse {
	return &agentv1.AgentResponse{Id: req.GetId(), Result: &agentv1.AgentResponse_Error{Error: &agentv1.AgentError{Code: code, Message: msg}}}
}
