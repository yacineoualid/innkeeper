// SPDX-License-Identifier: AGPL-3.0-only

package nodes

import (
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect/v2"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	nodev1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/node/v1"
)

type openedTunnel struct {
	t    *Tunnel
	resp *agentv1.AgentResponse
	err  error
}

func openTunnel(svc *Service, n node) chan openedTunnel {
	out := make(chan openedTunnel, 1)
	go func() {
		t, resp, err := svc.OpenTunnel(bg, n.id, &agentv1.AgentRequest{Body: &agentv1.AgentRequest_OpenTerminal{
			OpenTerminal: &agentv1.OpenTerminalRequest{Account: "alice", Uid: 100000},
		}}, 5*time.Second)
		out <- openedTunnel{t, resp, err}
	}()
	return out
}

func answerTerminal(t *testing.T, stream interface {
	Send(*agentv1.ConnectRequest) error
}, id string, e *agentv1.AgentError,
) {
	t.Helper()
	resp := &agentv1.AgentResponse{Id: id, Result: &agentv1.AgentResponse_OpenTerminal{OpenTerminal: &agentv1.OpenTerminalResponse{}}}
	if e != nil {
		resp.Result = &agentv1.AgentResponse_Error{Error: e}
	}
	if err := stream.Send(&agentv1.ConnectRequest{Message: &agentv1.ConnectRequest_Response{Response: resp}}); err != nil {
		t.Fatal(err)
	}
}

func TestTunnel(t *testing.T) {
	h := newHarness(t, Config{HeartbeatInterval: 5 * time.Second})
	n := h.enroll(h.token(nodev1.NodeRole_NODE_ROLE_WEB), "web-1")
	other := h.enroll(h.token(nodev1.NodeRole_NODE_ROLE_WEB), "web-2")

	// Not connected: offline at once.
	if _, _, err := h.svc.OpenTunnel(bg, n.id, &agentv1.AgentRequest{}, time.Second); !errors.Is(err, ErrOffline) {
		t.Errorf("not connected: %v", err)
	}
	stream, _ := h.open(n)
	h.open(other)
	waiting := openTunnel(h.svc, n)
	req := nextRequest(t, stream)

	// A tunnel for a request nobody sent, or opened by another server for
	// this one, is refused.
	for name, tc := range map[string]struct {
		n  node
		id string
	}{"an unknown request": {n, "unknown"}, "another server": {other, req.GetId()}, "no request named": {n, ""}} {
		tun, err := h.agent(tc.n).Tunnel(bg)
		if err != nil {
			t.Fatal(err)
		}
		if err := tun.Send(&agentv1.TunnelRequest{RequestId: tc.id}); err != nil {
			t.Fatal(err)
		}
		if _, err := tun.Receive(); code(err) != connect.CodePermissionDenied {
			t.Errorf("%s: %v", name, err)
		}
		_ = tun.Close()
	}

	// The agent opens the tunnel, then answers.
	tun, err := h.agent(n).Tunnel(bg)
	if err != nil {
		t.Fatal(err)
	}
	if err := tun.Send(&agentv1.TunnelRequest{RequestId: req.GetId()}); err != nil {
		t.Fatal(err)
	}
	answerTerminal(t, stream, req.GetId(), nil)
	got := <-waiting
	if got.err != nil || got.t == nil || got.resp.GetOpenTerminal() == nil {
		t.Fatalf("OpenTunnel = %v, %v, %v", got.t, got.resp, got.err)
	}
	// Both ways.
	if err := tun.Send(&agentv1.TunnelRequest{Data: []byte("shown")}); err != nil {
		t.Fatal(err)
	}
	if r, err := got.t.Receive(); err != nil || string(r.GetData()) != "shown" {
		t.Errorf("control plane received %v, %v", r, err)
	}
	if err := got.t.Send(&agentv1.TunnelResponse{Data: []byte("typed")}); err != nil {
		t.Fatal(err)
	}
	if r, err := tun.Receive(); err != nil || string(r.GetData()) != "typed" {
		t.Errorf("agent received %v, %v", r, err)
	}
	// The same request cannot be claimed twice.
	again, _ := h.agent(n).Tunnel(bg)
	_ = again.Send(&agentv1.TunnelRequest{RequestId: req.GetId()})
	if _, err := again.Receive(); code(err) != connect.CodePermissionDenied {
		t.Errorf("a second tunnel for the request: %v", err)
	}
	// Closing it on the control plane's side ends the agent's.
	got.t.Close()
	got.t.Close() // twice is fine
	if _, err := tun.Receive(); err == nil {
		t.Error("the agent's side is still open")
	}

	// The agent refuses: no tunnel, the answer says why.
	waiting = openTunnel(h.svc, n)
	req = nextRequest(t, stream)
	answerTerminal(t, stream, req.GetId(), &agentv1.AgentError{Code: agentv1.AgentError_CODE_BUSY, Message: "full"})
	if got := <-waiting; got.err != nil || got.t != nil || got.resp.GetError().GetCode() != agentv1.AgentError_CODE_BUSY {
		t.Errorf("a refusal: %v, %v, %v", got.t, got.resp, got.err)
	}

	// An answer without a tunnel.
	old := tunnelWait
	tunnelWait = 100 * time.Millisecond
	t.Cleanup(func() { tunnelWait = old })
	waiting = openTunnel(h.svc, n)
	req = nextRequest(t, stream)
	answerTerminal(t, stream, req.GetId(), nil)
	if got := <-waiting; !errors.Is(got.err, ErrNoTunnel) {
		t.Errorf("no tunnel: %v", got.err)
	}
	// A tunnel that comes too late is refused.
	late, _ := h.agent(n).Tunnel(bg)
	_ = late.Send(&agentv1.TunnelRequest{RequestId: req.GetId()})
	if _, err := late.Receive(); code(err) != connect.CodePermissionDenied {
		t.Errorf("a late tunnel: %v", err)
	}
}

// TestStalledTunnels: a server's tunnels share one connection with its stream.
// Those whose bytes nobody takes do not hold it up, however many it may have.
func TestStalledTunnels(t *testing.T) {
	h := newHarness(t, Config{HeartbeatInterval: 5 * time.Second})
	n := h.enroll(h.token(nodev1.NodeRole_NODE_ROLE_WEB), "web-1")
	agent := h.agent(n) // one connection, as an agent has
	stream, err := agent.Connect(bg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = stream.Close() })
	if err := stream.Send(hello("dev")); err != nil {
		t.Fatal(err)
	}
	if _, err := stream.Receive(); err != nil {
		t.Fatal(err)
	}
	chunk := &agentv1.TunnelRequest{Data: make([]byte, 32<<10)}
	var sent atomic.Int64
	const tunnels = 51 // 32 file transfers, 16 terminals and 3 downloads from backups
	for range tunnels {
		waiting := openTunnel(h.svc, n)
		req := nextRequest(t, stream)
		tun, err := agent.Tunnel(bg)
		if err != nil {
			t.Fatal(err)
		}
		if err := tun.Send(&agentv1.TunnelRequest{RequestId: req.GetId()}); err != nil {
			t.Fatal(err)
		}
		answerTerminal(t, stream, req.GetId(), nil)
		got := <-waiting
		if got.err != nil || got.t == nil {
			t.Fatalf("OpenTunnel = %v, %v", got.resp, got.err)
		}
		t.Cleanup(got.t.Close)
		go func() { // until nobody takes more
			for tun.Send(chunk) == nil {
				sent.Add(1)
			}
		}()
	}
	// Until all of them are full.
	for last := int64(-1); last != sent.Load(); time.Sleep(200 * time.Millisecond) {
		last = sent.Load()
	}
	if sent.Load() < tunnels {
		t.Fatalf("only %d pieces were sent: the test proves nothing", sent.Load())
	}
	asking := ask(h.svc, n.id, 5*time.Second)
	answerTerminal(t, stream, nextRequest(t, stream).GetId(), nil)
	if a := <-asking; a.err != nil || a.resp.GetOpenTerminal() == nil {
		t.Errorf("with %d tunnels that nobody reads (%d MiB sent), the server's answer: %v, %v", tunnels, sent.Load()/32, a.resp, a.err)
	}
}
