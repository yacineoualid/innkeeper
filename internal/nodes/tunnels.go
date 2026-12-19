// SPDX-License-Identifier: AGPL-3.0-only

package nodes

import (
	"context"
	"errors"
	"sync"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1/agentv1connect"
)

// Tunnels (ADR-0022, decision 6): a request such as OpenTerminal asks the
// agent to open AgentService.Tunnel, a stream of its own with its own flow
// control, whose first message names the request. The control plane hands
// it to the request that waits for it, and refuses any other.

// ErrNoTunnel is returned when the agent answered a request but opened no
// tunnel for it in time.
var ErrNoTunnel = errors.New("the server did not open the tunnel")

// tunnelWait is how long OpenTunnel waits for the tunnel once the agent has
// answered: it opens the tunnel first, so this covers only the two streams
// arriving in another order. Tests shorten it.
var tunnelWait = 10 * time.Second

// Tunnel is an open tunnel to a node's agent. One goroutine may receive
// while others send.
type Tunnel struct {
	stream agentv1connect.AgentServiceTunnelServerStream
	sendMu sync.Mutex
	done   chan struct{}
	once   sync.Once
}

// Send sends what was typed, or a new size, to the agent.
func (t *Tunnel) Send(r *agentv1.TunnelResponse) error {
	t.sendMu.Lock()
	defer t.sendMu.Unlock()
	return t.stream.Send(r)
}

// Receive returns the agent's next message. It fails once the tunnel ends.
func (t *Tunnel) Receive() (*agentv1.TunnelRequest, error) {
	return t.stream.Receive()
}

// Close ends the tunnel: the agent sees its end. It may be called more than
// once.
func (t *Tunnel) Close() {
	t.once.Do(func() { close(t.done) })
}

// OpenTunnel sends a request that asks the node's agent for a tunnel, such
// as OpenTerminal, and returns the tunnel with the agent's answer. An
// answer that is an AgentError comes with no tunnel and no error.
func (s *Service) OpenTunnel(ctx context.Context, node uuid.UUID, req *agentv1.AgentRequest, timeout time.Duration) (*Tunnel, *agentv1.AgentResponse, error) {
	req.Id = uuid.NewString()
	waiter := make(chan *Tunnel, 1)
	forget, err := s.conns.expectTunnel(node, req.GetId(), waiter)
	if err != nil {
		return nil, nil, err
	}
	defer forget()
	resp, err := s.ask(ctx, node, req, timeout)
	if err != nil || resp.GetError() != nil {
		return nil, resp, err
	}
	timer := time.NewTimer(tunnelWait)
	defer timer.Stop()
	select {
	case t := <-waiter:
		return t, resp, nil
	case <-timer.C:
		return nil, nil, ErrNoTunnel
	case <-ctx.Done():
		return nil, nil, ctx.Err()
	}
}

// expectTunnel records that a request waits for its tunnel, and returns the
// function that forgets it. A tunnel that came but was not taken is closed.
func (r *registry) expectTunnel(node uuid.UUID, id string, waiter chan *Tunnel) (func(), error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	c, ok := r.conns[node]
	if !ok || c.pending == nil {
		return nil, ErrOffline
	}
	c.tunnels[id] = waiter
	return func() {
		r.mu.Lock()
		if c.tunnels[id] == waiter {
			delete(c.tunnels, id)
		}
		r.mu.Unlock()
		select {
		case t := <-waiter:
			t.Close()
		default:
		}
	}, nil
}

// claimTunnel hands a tunnel to the request of this node that waits for
// it. It reports false for a request that is unknown, of another node, or
// no longer waiting.
func (r *registry) claimTunnel(node uuid.UUID, id string, t *Tunnel) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	c, ok := r.conns[node]
	if !ok {
		return false
	}
	waiter, ok := c.tunnels[id]
	if !ok {
		return false
	}
	delete(c.tunnels, id)
	waiter <- t // buffered, and only this claim sends on it
	return true
}

var errUnclaimedTunnel = connect.NewError(connect.CodePermissionDenied, "no request of this server waits for this tunnel")

// Tunnel serves a tunnel that a node's agent opened for a request: its
// first message names the request. The stream stays open until the request's
// side closes the tunnel or the agent goes.
func (h agentHandler) Tunnel(ctx context.Context, stream agentv1connect.AgentServiceTunnelServerStream) error {
	c, ok := callerFrom(ctx)
	if !ok {
		return connect.NewError(connect.CodeUnauthenticated, "this method needs the node's certificate")
	}
	first, err := stream.Receive()
	if err != nil {
		return endOfStream(err)
	}
	t := &Tunnel{stream: stream, done: make(chan struct{})}
	if first.GetRequestId() == "" || !h.s.conns.claimTunnel(c.node.ID, first.GetRequestId(), t) {
		return errUnclaimedTunnel
	}
	select {
	case <-t.done:
		return nil
	case <-ctx.Done():
		t.Close()
		return nil
	}
}
