// SPDX-License-Identifier: AGPL-3.0-only

package nodes

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1/agentv1connect"
	nodev1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/node/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/store/db"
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

func TestRestartNode(t *testing.T) {
	h := newHarness(t, Config{HeartbeatInterval: 5 * time.Second})
	n := h.enroll(h.token(nodev1.NodeRole_NODE_ROLE_WEB), "web-1")
	restart := func(id string) error {
		_, err := h.console.RestartNode(h.owner, &nodev1.RestartNodeRequest{Id: id})
		return err
	}
	if err := restart(n.id.String()); code(err) != connect.CodeUnavailable {
		t.Errorf("not connected: %v", err)
	}
	if err := restart(""); code(err) != connect.CodeInvalidArgument {
		t.Errorf("no ID: %v", err)
	}
	if err := restart(uuid.NewString()); code(err) != connect.CodeNotFound {
		t.Errorf("another ID: %v", err)
	}

	stream, _ := h.open(n)
	answer := func(resp *agentv1.AgentResponse) error {
		t.Helper()
		done := make(chan error, 1)
		go func() { done <- restart(n.id.String()) }()
		req := nextRequest(t, stream)
		if req.GetRestartNode() == nil {
			t.Errorf("it was asked %v", req)
		}
		resp.Id = req.GetId()
		if err := stream.Send(&agentv1.ConnectRequest{Message: &agentv1.ConnectRequest_Response{Response: resp}}); err != nil {
			t.Fatal(err)
		}
		return <-done
	}
	for wrong, says := range map[agentv1.AgentError_Code]string{
		agentv1.AgentError_CODE_UNSUPPORTED: "update innkeeper-agent there",
		agentv1.AgentError_CODE_FAILED:      "no bus",
	} {
		err := answer(&agentv1.AgentResponse{Result: &agentv1.AgentResponse_Error{Error: &agentv1.AgentError{Code: wrong, Message: "no bus"}}})
		if code(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), says) {
			t.Errorf("%v: %v", wrong, err)
		}
	}
	// Only a restart that happens is in the audit log.
	if err := answer(&agentv1.AgentResponse{Result: &agentv1.AgentResponse_RestartNode{RestartNode: &agentv1.RestartNodeResponse{}}}); err != nil {
		t.Fatal(err)
	}
	ev, details := h.auditEvent(audit.ActionNodeRestarted)
	if ev.TargetID != n.id.String() || ev.ActorUserID == nil || *ev.ActorUserID != h.ownerID || details["name"] != "web-1" {
		t.Errorf("audit event %+v %v", ev, details)
	}
}

// TestAskWhileReportsWait: a node with hundreds of projects reports much at times, and changes to it hold its row. Whoever
// has clicked something does not wait for that, and nothing of what was reported gets lost.
func TestAskWhileReportsWait(t *testing.T) {
	h := newHarness(t, Config{HeartbeatInterval: 300 * time.Millisecond})
	n := h.enroll(h.token(nodev1.NodeRole_NODE_ROLE_WEB), "web-1")
	var ids []uuid.UUID
	for i := range 40 {
		ids = append(ids, uuid.New())
		h.put(n.id, accountObject(ids[i], fmt.Sprintf("a%d", i), 1, false))
	}
	stream, _ := h.open(n)
	held, waits, done := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	letGo := sync.OnceFunc(func() { close(waits) })
	defer letGo()
	go func() {
		done <- h.st.Tx(bg, func(q *db.Queries) error {
			_, err := LockNode(bg, q, n.id)
			close(held)
			<-waits
			return err
		})
	}()
	<-held
	send := func(m *agentv1.ConnectRequest) {
		t.Helper()
		if err := stream.Send(m); err != nil {
			t.Fatal(err)
		}
	}
	send(heartbeat) // it waits for the row
	for _, id := range ids {
		send(&agentv1.ConnectRequest{Message: &agentv1.ConnectRequest_ObjectStatus{ObjectStatus: &agentv1.ObjectStatus{
			Kind: KindAccount, Id: id.String(), Generation: 1, State: agentv1.ObjectState_OBJECT_STATE_READY,
		}}})
	}
	for range 5 { // longer than a node may be quiet
		waiting := ask(h.svc, n.id, 5*time.Second)
		req := nextRequest(t, stream)
		send(&agentv1.ConnectRequest{Message: &agentv1.ConnectRequest_Response{Response: &agentv1.AgentResponse{Id: req.GetId()}}})
		if got := <-waiting; got.err != nil {
			t.Fatalf("while the row is held: %v", got.err)
		}
		time.Sleep(250 * time.Millisecond)
	}
	if err := stream.CloseSend(); err != nil {
		t.Fatal(err)
	}
	letGo()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	waitFor(t, "all reports", func() bool {
		var ready int
		if err := h.st.Pool().QueryRow(bg, `SELECT count(*) FROM node_objects WHERE state = 'ready'`).Scan(&ready); err != nil {
			t.Fatal(err)
		}
		return ready == len(ids)
	})
}
