// SPDX-License-Identifier: AGPL-3.0-only

package nodes

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1/agentv1connect"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	nodev1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/node/v1"
)

// nextRequest reads the stream until the control plane sends a request.
func nextRequest(t *testing.T, stream agentv1connect.AgentServiceConnectClientStream) *agentv1.AgentRequest {
	t.Helper()
	for {
		m, err := stream.Receive()
		if err != nil {
			t.Fatalf("waiting for a request: %v", err)
		}
		if req := m.GetRequest(); req != nil {
			return req
		}
	}
}

type asked struct {
	resp *agentv1.AgentResponse
	err  error
}

func ask(svc *Service, node uuid.UUID, timeout time.Duration) chan asked {
	out := make(chan asked, 1)
	go func() {
		resp, err := svc.Ask(bg, node, &agentv1.AgentRequest{Body: &agentv1.AgentRequest_ReadSiteLog{
			ReadSiteLog: &agentv1.ReadSiteLogRequest{Account: "alice", Site: "blog", Lines: 1},
		}}, timeout)
		out <- asked{resp, err}
	}()
	return out
}

func TestAsk(t *testing.T) {
	h := newHarness(t, Config{HeartbeatInterval: 5 * time.Second})
	n := h.enroll(h.token(nodev1.NodeRole_NODE_ROLE_WEB), "web-1")

	// Not connected: offline at once.
	if _, err := h.svc.Ask(bg, n.id, &agentv1.AgentRequest{}, time.Second); !errors.Is(err, ErrOffline) {
		t.Errorf("not connected: %v, want ErrOffline", err)
	}

	stream, _ := h.open(n)
	waiting := ask(h.svc, n.id, 5*time.Second)
	req := nextRequest(t, stream)
	if req.GetId() == "" || req.GetTimeout().AsDuration() != 5*time.Second || req.GetReadSiteLog().GetSite() != "blog" {
		t.Errorf("request: %v", req)
	}
	// An answer nobody waits for is dropped; the right one gets through.
	for _, id := range []string{"unknown", req.GetId()} {
		if err := stream.Send(&agentv1.ConnectRequest{Message: &agentv1.ConnectRequest_Response{Response: &agentv1.AgentResponse{
			Id: id, Result: &agentv1.AgentResponse_ReadSiteLog{ReadSiteLog: &agentv1.ReadSiteLogResponse{Lines: []string{id}}},
		}}}); err != nil {
			t.Fatal(err)
		}
	}
	if got := <-waiting; got.err != nil || got.resp.GetReadSiteLog().GetLines()[0] != req.GetId() {
		t.Errorf("answer: %v, %v", got.resp, got.err)
	}

	// No answer in time.
	waiting = ask(h.svc, n.id, 100*time.Millisecond)
	nextRequest(t, stream)
	if got := <-waiting; !errors.Is(got.err, context.DeadlineExceeded) {
		t.Errorf("no answer: %v", got.err)
	}

	// At most 32 wait; then the stream drops, and every one fails offline.
	var all []chan asked
	for range maxPending {
		all = append(all, ask(h.svc, n.id, 30*time.Second))
	}
	waitFor(t, "32 pending requests", func() bool {
		h.svc.conns.mu.Lock()
		defer h.svc.conns.mu.Unlock()
		c := h.svc.conns.conns[n.id]
		return c != nil && len(c.pending) == maxPending
	})
	if _, err := h.svc.Ask(bg, n.id, &agentv1.AgentRequest{}, time.Second); !errors.Is(err, ErrBusy) {
		t.Errorf("the 33rd: %v, want ErrBusy", err)
	}
	if err := stream.CloseSend(); err != nil {
		t.Fatal(err)
	}
	for _, w := range all {
		select {
		case got := <-w:
			if !errors.Is(got.err, ErrOffline) {
				t.Errorf("after the stream ended: %v, want ErrOffline", got.err)
			}
		case <-time.After(10 * time.Second):
			t.Fatal("a pending request was not failed when the stream ended")
		}
	}
}
