// SPDX-License-Identifier: AGPL-3.0-only

package edges

import (
	"context"
	"crypto/rand"
	"log/slog"
	"net"
	"sync"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	setupv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/setup/v1"
	"github.com/yacineoualid/innkeeper/internal/agent"
	"github.com/yacineoualid/innkeeper/internal/edge/edgeapi"
	"github.com/yacineoualid/innkeeper/internal/jobs"
	"github.com/yacineoualid/innkeeper/internal/nodes"
	"github.com/yacineoualid/innkeeper/internal/secrets"
	"github.com/yacineoualid/innkeeper/internal/setup"
	"github.com/yacineoualid/innkeeper/internal/store/db"
	"github.com/yacineoualid/innkeeper/internal/store/storetest"
)

// fakeEdge stands in for innkeeper-edge's control socket.
type fakeEdge struct {
	mu  sync.Mutex
	got []edgeapi.Settings
}

func (f *fakeEdge) PutSettings(_ context.Context, s edgeapi.Settings) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.got = append(f.got, s)
	return nil
}

func (*fakeEdge) Status(context.Context) (edgeapi.Status, error) {
	return edgeapi.Status{Hosts: 1, Issuing: true}, nil
}

func (f *fakeEdge) Certificates(context.Context) ([]edgeapi.Certificate, error) {
	return []edgeapi.Certificate{{Host: "site.test", Issuer: "Test CA", NotAfter: time.Date(2027, 3, 1, 0, 0, 0, 0, time.UTC)}}, nil
}

func (*fakeEdge) Challenges(context.Context) ([]edgeapi.Challenge, error) { return nil, nil }

func (f *fakeEdge) last() (edgeapi.Settings, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.got) == 0 {
		return edgeapi.Settings{}, false
	}
	return f.got[len(f.got)-1], true
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for range 500 {
		if ok() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

// TestEndToEnd runs the control plane's side and an agent: a server with
// the edge role joins and gets its edge's settings when it connects, then
// the new email when setup's answers change.
func TestEndToEnd(t *testing.T) {
	st := storetest.New(t)
	log := slog.New(slog.DiscardHandler)
	kek := make([]byte, secrets.KeySize)
	_, _ = rand.Read(kek)
	keyring, err := secrets.NewKeyring(kek)
	if err != nil {
		t.Fatal(err)
	}
	var lc net.ListenConfig
	ln, err := lc.Listen(bg, "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := ln.Addr().String()
	nodeSvc, err := nodes.New(bg, st, keyring, nodes.Config{AgentAddress: address, HeartbeatInterval: 200 * time.Millisecond}, log)
	if err != nil {
		t.Fatal(err)
	}
	runner, err := jobs.New(st, jobs.Config{PollInterval: 50 * time.Millisecond, RetryDelay: 100 * time.Millisecond, NoPeriodicJobs: true}, log)
	if err != nil {
		t.Fatal(err)
	}
	svc := New(st, nodeSvc, nil, log)
	svc.Register(nodeSvc)
	if err := runner.Subscribe(svc.Subscribers()...); err != nil {
		t.Fatal(err)
	}
	setupSvc := setup.New(st, keyring, setup.Config{Events: runner}, log)
	if err := runner.Start(bg); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(bg)
	served := make(chan error, 1)
	go func() { served <- nodeSvc.ServeAgents(ctx, ln) }()
	t.Cleanup(func() {
		cancel()
		if err := <-served; err != nil {
			t.Errorf("ServeAgents: %v", err)
		}
		if err := runner.Stop(bg); err != nil {
			t.Errorf("Stop: %v", err)
		}
	})

	tok, _, err := nodes.IssueJoinToken(bg, st, address, []string{"edge", "web"}, nil, nil, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	facts := agent.Facts{Hostname: "main", Arch: "amd64", CPUs: 2, CgroupV2: true, Supported: true}
	joined, err := agent.Join(bg, tok.String(), agent.JoinOptions{StateDir: dir, Facts: facts})
	if err != nil {
		t.Fatal(err)
	}
	nodeID := joined.NodeID
	edge := &fakeEdge{}
	a := agent.New(agent.Config{
		StateDir:     dir,
		Facts:        func() agent.Facts { return facts },
		PollInterval: 20 * time.Millisecond,
		Reconcilers:  map[string]agent.Reconciler{edgeapi.Kind: agent.NewEdge(edge)},
	}, log)
	actx, acancel := context.WithCancel(bg)
	done := make(chan error, 1)
	go func() { done <- a.Run(actx) }()
	defer func() {
		acancel()
		if err := <-done; err != nil {
			t.Errorf("Run: %v", err)
		}
	}()

	state := func() string {
		row, err := st.Queries().GetNodeObject(bg, db.GetNodeObjectParams{NodeID: nodeID, Kind: Kind, ObjectID: nodeID})
		if err != nil {
			return ""
		}
		return row.State + "/" + row.Reason
	}
	// Placed when the agent connects, without an email yet.
	waitFor(t, "the edge's first settings", func() bool { _, ok := edge.last(); return ok })
	waitFor(t, "the ready state", func() bool { return state() == "ready/" })

	// Setup gets an email: the event brings it to the edge.
	answers := &setupv1.SetupAnswers{Identity: &setupv1.ServerIdentity{AcmeEmail: "admin@example.com"}}
	if err := setupSvc.Save(bg, setup.Actor{Source: "cli"}, setup.Input{Answers: answers}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the new email", func() bool { s, _ := edge.last(); return s.ACMEEmail == "admin@example.com" })
	waitFor(t, "the ready state again", func() bool { return state() == "ready/" })

	// The agent reported what the edge has.
	waitFor(t, "the edge's report", func() bool {
		row, err := st.Queries().GetNodeObject(bg, db.GetNodeObjectParams{NodeID: nodeID, Kind: Kind, ObjectID: nodeID})
		r := &agentv1.EdgeReport{}
		return err == nil && proto.Unmarshal(row.Report, r) == nil && r.GetIssuing() && r.GetHosts() == 1 &&
			len(r.GetCertificates()) == 1 && r.GetCertificates()[0].GetHost() == "site.test"
	})
}
