// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/types/known/durationpb"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/nodes"
)

// echoSites answers ReadSiteLog with fixed lines, after release is closed
// if it is set.
type echoSites struct{ release chan struct{} }

func (echoSites) Apply(context.Context, *agentv1.DesiredObject) Result  { return ready() }
func (echoSites) Delete(context.Context, *agentv1.DesiredObject) Result { return deleted() }

func (e echoSites) answer(ctx context.Context, req *agentv1.AgentRequest) (*agentv1.AgentResponse, bool) {
	rl := req.GetReadSiteLog()
	if rl == nil {
		return nil, false
	}
	if e.release != nil {
		select {
		case <-e.release:
		case <-ctx.Done():
		}
	}
	return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_ReadSiteLog{ReadSiteLog: &agentv1.ReadSiteLogResponse{
		Lines: []string{"GET / 200", rl.GetAccount() + "/" + rl.GetSite()}, Size: 42,
	}}}, true
}

// TestAgentAnswersRequests runs a request over a real stream, from the
// control plane to the agent and back (ADR-0022).
func TestAgentAnswersRequests(t *testing.T) {
	// Without a sign of life for three times as long, the server counts as not connected. A busy machine
	// can stand still for some hundred milliseconds.
	cp := newControlPlane(t, nodes.Config{HeartbeatInterval: 5 * time.Second})
	dir := t.TempDir()
	a := New(Config{
		StateDir: dir, Facts: func() Facts { return testFacts }, PollInterval: 20 * time.Millisecond,
		Reconcilers: map[string]Reconciler{"site": echoSites{}},
	}, slog.New(slog.DiscardHandler))
	ctx, cancel := context.WithCancel(bg)
	done := make(chan error, 1)
	go func() { done <- a.Run(ctx) }()
	defer func() {
		cancel()
		if err := <-done; err != nil && !errors.Is(err, context.Canceled) {
			t.Errorf("Run: %v", err)
		}
	}()
	id, err := Join(bg, cp.token(), JoinOptions{StateDir: dir, Facts: testFacts})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the agent to connect", func() bool { return cp.svc.Connected() == 1 })

	resp, err := cp.svc.Ask(bg, id.NodeID, &agentv1.AgentRequest{Body: &agentv1.AgentRequest_ReadSiteLog{
		ReadSiteLog: &agentv1.ReadSiteLogRequest{Account: "alice", Site: "blog", Log: agentv1.SiteLog_SITE_LOG_ACCESS, Lines: 10},
	}}, 5*time.Second)
	if err != nil || !slices.Equal(resp.GetReadSiteLog().GetLines(), []string{"GET / 200", "alice/blog"}) || resp.GetReadSiteLog().GetSize() != 42 {
		t.Fatalf("Ask = %v, %v", resp, err)
	}
	// A kind no reconciler answers.
	resp, err = cp.svc.Ask(bg, id.NodeID, &agentv1.AgentRequest{}, 5*time.Second)
	if err != nil || resp.GetError().GetCode() != agentv1.AgentError_CODE_UNSUPPORTED {
		t.Errorf("an unknown kind: %v, %v", resp, err)
	}
}

// Eight requests run at once; a ninth is answered busy at once.
func TestRequestsLimit(t *testing.T) {
	release := make(chan struct{})
	r := newRequests(map[string]Reconciler{"site": echoSites{release: release}})
	ask := func(id string, timeout time.Duration) {
		r.start(bg, &agentv1.AgentRequest{Id: id, Timeout: durationOf(timeout), Body: &agentv1.AgentRequest_ReadSiteLog{
			ReadSiteLog: &agentv1.ReadSiteLogRequest{Account: "alice", Site: "blog", Lines: 1},
		}})
	}
	for i := range maxRequests {
		ask(string(rune('a'+i)), 10*time.Second)
	}
	time.Sleep(50 * time.Millisecond)
	ask("ninth", 10*time.Second)
	select {
	case resp := <-r.answers:
		if resp.GetId() != "ninth" || resp.GetError().GetCode() != agentv1.AgentError_CODE_BUSY {
			t.Errorf("first answer: %v, want the ninth, busy", resp)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no answer")
	}
	close(release)
	for range maxRequests {
		select {
		case resp := <-r.answers:
			if resp.GetReadSiteLog() == nil {
				t.Errorf("answer: %v", resp)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("the eight did not finish")
		}
	}
}

func durationOf(d time.Duration) *durationpb.Duration { return durationpb.New(d) }

// bigSites answers with more than an answer may hold.
type bigSites struct{ echoSites }

func (bigSites) answer(context.Context, *agentv1.AgentRequest) (*agentv1.AgentResponse, bool) {
	return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_ReadSiteLog{ReadSiteLog: &agentv1.ReadSiteLogResponse{
		Lines: []string{strings.Repeat("x", maxAnswerSize)},
	}}}, true
}

func TestRequestsAnswerSize(t *testing.T) {
	r := newRequests(map[string]Reconciler{"site": bigSites{}})
	resp := r.run(bg, &agentv1.AgentRequest{Id: "big", Body: &agentv1.AgentRequest_ReadSiteLog{
		ReadSiteLog: &agentv1.ReadSiteLogRequest{Account: "alice", Site: "blog", Lines: 1},
	}})
	if resp.GetId() != "big" || resp.GetError().GetCode() != agentv1.AgentError_CODE_FAILED {
		t.Errorf("answer: %v, want a failure", resp.GetError())
	}
}
