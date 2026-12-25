// SPDX-License-Identifier: AGPL-3.0-only

package nodes

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/durationpb"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
)

// Agent requests (ADR-0022): the control plane asks a node's agent and
// waits for the answer, over the node's stream. Requests are not stored.

var (
	// ErrOffline is returned when the node has no stream to this process,
	// or its stream ended before it answered.
	ErrOffline = errors.New("the server is not connected")
	// ErrBusy is returned when the node already has too many requests
	// waiting.
	ErrBusy = errors.New("the server has too many requests waiting")
)

const (
	// DefaultRequestTimeout is how long Ask waits unless told otherwise.
	DefaultRequestTimeout = 10 * time.Second
	// MaxRequestTimeout is the longest a request may wait.
	MaxRequestTimeout = 60 * time.Second
	// maxPending is how many requests a node may have waiting.
	maxPending = 32
)

// Ask sends a request to a node's agent and waits for its answer, at most
// timeout (zero means DefaultRequestTimeout). It sets the request's ID and
// timeout. The answer may be an AgentError; a node that is not connected
// gives ErrOffline at once.
func (s *Service) Ask(ctx context.Context, node uuid.UUID, req *agentv1.AgentRequest, timeout time.Duration) (*agentv1.AgentResponse, error) {
	req.Id = uuid.NewString()
	return s.ask(ctx, node, req, timeout)
}

// ask is Ask for a request whose ID is set.
func (s *Service) ask(ctx context.Context, node uuid.UUID, req *agentv1.AgentRequest, timeout time.Duration) (*agentv1.AgentResponse, error) {
	if timeout <= 0 {
		timeout = DefaultRequestTimeout
	}
	timeout = min(timeout, MaxRequestTimeout)
	req.Timeout = durationpb.New(timeout)
	answer, forget, err := s.conns.ask(node, req)
	if err != nil {
		return nil, err
	}
	defer forget()
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	select {
	case resp, ok := <-answer:
		if !ok {
			return nil, ErrOffline
		}
		return resp, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// ask queues a request on a node's stream and returns where its answer
// will come, and a function that forgets it.
func (r *registry) ask(node uuid.UUID, req *agentv1.AgentRequest) (<-chan *agentv1.AgentResponse, func(), error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	c, ok := r.conns[node]
	if !ok || c.pending == nil {
		return nil, nil, ErrOffline
	}
	if len(c.pending) >= maxPending {
		return nil, nil, ErrBusy
	}
	answer := make(chan *agentv1.AgentResponse, 1)
	select {
	case c.requests <- req:
	default:
		return nil, nil, ErrBusy
	}
	id := req.GetId()
	c.pending[id] = answer
	return answer, func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		if c.pending[id] == answer {
			delete(c.pending, id)
		}
	}, nil
}

// answer hands a response to the request that waits for it. An answer
// nobody waits for, too late or unknown, is dropped.
func (r *registry) answer(node uuid.UUID, resp *agentv1.AgentResponse) {
	r.mu.Lock()
	defer r.mu.Unlock()
	c, ok := r.conns[node]
	if !ok {
		return
	}
	if answer, ok := c.pending[resp.GetId()]; ok {
		delete(c.pending, resp.GetId())
		answer <- resp
	}
}
