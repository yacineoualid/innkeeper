// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"context"
	"crypto/rand"
	"log/slog"
	"net"
	"slices"
	"sync"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	"github.com/yacineoualid/innkeeper/internal/agent"
	"github.com/yacineoualid/innkeeper/internal/hosting/account"
	"github.com/yacineoualid/innkeeper/internal/jobs"
	"github.com/yacineoualid/innkeeper/internal/nodes"
	"github.com/yacineoualid/innkeeper/internal/secrets"
	"github.com/yacineoualid/innkeeper/internal/store/storetest"
)

// fakeServer stands in for the account reconciler, so the test leaves the
// machine alone. It keeps the specs it was given, by account name.
type fakeServer struct {
	mu      sync.Mutex
	specs   map[string]*agentv1.AccountSpec
	gens    map[string]int64
	deleted []string
}

func (f *fakeServer) Apply(_ context.Context, obj *agentv1.DesiredObject) agent.Result {
	f.mu.Lock()
	defer f.mu.Unlock()
	name := obj.GetAccount().GetName()
	f.specs[name] = proto.CloneOf(obj.GetAccount())
	f.gens[name] = obj.GetGeneration()
	return agent.Result{State: agentv1.ObjectState_OBJECT_STATE_READY}
}

func (f *fakeServer) Delete(_ context.Context, obj *agentv1.DesiredObject) agent.Result {
	f.mu.Lock()
	defer f.mu.Unlock()
	name := obj.GetAccount().GetName()
	if _, ok := f.specs[name]; ok {
		delete(f.specs, name)
		f.deleted = append(f.deleted, name)
	}
	return agent.Result{State: agentv1.ObjectState_OBJECT_STATE_DELETED}
}

// has returns the spec of an account at a generation, or nil.
func (f *fakeServer) has(name string, generation int64) *agentv1.AccountSpec {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.gens[name] != generation {
		return nil
	}
	return f.specs[name]
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// TestAccountEndToEnd runs the console, the job runner, the agent listener
// and a real agent together: an account created in the console reaches the
// server and turns ready, new limits follow, changes made while the agent
// is away arrive when it returns, and a removed account is deleted on the
// server and then from the list.
func TestAccountEndToEnd(t *testing.T) {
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
	svc := New(st, nodeSvc, runner, Config{}, log)
	if err := runner.Subscribe(svc.Subscribers()...); err != nil {
		t.Fatal(err)
	}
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
	h := handler{svc}
	owner, _ := addOwner(t, st)

	// A server joins and its agent connects.
	tok, _, err := nodes.IssueJoinToken(bg, st, address, []string{"web"}, nil, nil, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	facts := agent.Facts{Hostname: "web-1", Arch: "amd64", CPUs: 2, CgroupV2: true, Supported: true}
	if _, err := agent.Join(bg, tok.String(), agent.JoinOptions{StateDir: dir, Facts: facts}); err != nil {
		t.Fatal(err)
	}
	server := &fakeServer{specs: map[string]*agentv1.AccountSpec{}, gens: map[string]int64{}}
	start := func() (stop func()) {
		a := agent.New(agent.Config{
			StateDir:     dir,
			Facts:        func() agent.Facts { return facts },
			PollInterval: 20 * time.Millisecond,
			Reconcilers:  map[string]agent.Reconciler{account.Kind: server},
		}, log)
		actx, acancel := context.WithCancel(bg)
		done := make(chan error, 1)
		go func() { done <- a.Run(actx) }()
		waitFor(t, "the agent to connect", func() bool { return nodeSvc.Connected() == 1 })
		return func() {
			acancel()
			if err := <-done; err != nil {
				t.Errorf("Run: %v", err)
			}
			waitFor(t, "the stream to close", func() bool { return nodeSvc.Connected() == 0 })
		}
	}
	stop := start()

	find := func(name string) *hostingv1.Account {
		res, err := h.ListAccounts(owner, &hostingv1.ListAccountsRequest{})
		if err != nil {
			t.Fatal(err)
		}
		for _, a := range res.GetAccounts() {
			if a.GetName() == name {
				return a
			}
		}
		return nil
	}
	readyAt := func(name string, generation int64) func() bool {
		return func() bool {
			a := find(name)
			return a.GetState() == hostingv1.AccountState_ACCOUNT_STATE_READY && server.has(name, generation) != nil
		}
	}

	// Created in the console, the account is made on the server.
	created, err := h.CreateAccount(owner, &hostingv1.CreateAccountRequest{Name: "shop"})
	if err != nil {
		t.Fatal(err)
	}
	shop := created.GetAccount()
	waitFor(t, "shop to be ready", readyAt("shop", 1))
	spec := server.has("shop", 1)
	if spec.GetUid() != shop.GetUid() || spec.GetLimits().GetCpuPercent() != account.DefaultCPUPercent ||
		spec.GetLimits().GetMemoryMaxBytes() != account.DefaultMemoryBytes || spec.GetLimits().GetTasksMax() != account.DefaultProcesses {
		t.Errorf("the server got %v", spec)
	}

	// New limits are applied as the next generation.
	limits := &hostingv1.Limits{CpuPercent: 250, MemoryBytes: 2 << 30, Processes: 150}
	if _, err := h.UpdateAccount(owner, &hostingv1.UpdateAccountRequest{Id: shop.GetId(), Limits: limits}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the new limits", readyAt("shop", 2))
	if l := server.has("shop", 2).GetLimits(); l.GetCpuPercent() != 250 || l.GetMemoryMaxBytes() != 2<<30 || l.GetTasksMax() != 150 {
		t.Errorf("the server got %v", l)
	}

	// What changes while the agent is away arrives when it returns.
	stop()
	if _, err := h.CreateAccount(owner, &hostingv1.CreateAccountRequest{Name: "blog"}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "blog to be placed", func() bool {
		return find("blog").GetState() == hostingv1.AccountState_ACCOUNT_STATE_APPLYING
	})
	stop = start()
	defer func() { stop() }()
	waitFor(t, "blog to be ready", readyAt("blog", 1))

	// Removed, the account is deleted on the server, then from the list.
	if _, err := h.RemoveAccount(owner, &hostingv1.RemoveAccountRequest{Id: shop.GetId()}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "shop to be deleted", func() bool { return find("shop") == nil })
	server.mu.Lock()
	gone := slices.Clone(server.deleted)
	server.mu.Unlock()
	if !slices.Equal(gone, []string{"shop"}) {
		t.Errorf("deleted on the server: %v", gone)
	}
	if find("blog").GetState() != hostingv1.AccountState_ACCOUNT_STATE_READY {
		t.Errorf("blog is %v", find("blog").GetState())
	}

	// The name can be used again, with a new UID.
	again, err := h.CreateAccount(owner, &hostingv1.CreateAccountRequest{Name: "shop"})
	if err != nil {
		t.Fatal(err)
	}
	if again.GetAccount().GetUid() == shop.GetUid() {
		t.Error("a UID was used again")
	}
	waitFor(t, "the new shop to be ready", readyAt("shop", 1))
}
