// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"context"
	"io"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	planv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/plan/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/nodes"
)

// fakeTermTunnel stands for a terminal's tunnel: the test plays the agent.
type fakeTermTunnel struct {
	toAgent   chan *agentv1.TunnelResponse
	fromAgent chan *agentv1.TunnelRequest
	closed    chan struct{}
	once      sync.Once
}

func newFakeTermTunnel() *fakeTermTunnel {
	return &fakeTermTunnel{
		toAgent: make(chan *agentv1.TunnelResponse, 16), fromAgent: make(chan *agentv1.TunnelRequest, 16),
		closed: make(chan struct{}),
	}
}

func (f *fakeTermTunnel) Send(r *agentv1.TunnelResponse) error {
	select {
	case <-f.closed:
		return io.ErrClosedPipe
	case f.toAgent <- r:
		return nil
	}
}

func (f *fakeTermTunnel) Receive() (*agentv1.TunnelRequest, error) {
	select {
	case r := <-f.fromAgent:
		return r, nil
	case <-f.closed:
		return nil, io.EOF
	}
}

func (f *fakeTermTunnel) Close() { f.once.Do(func() { close(f.closed) }) }

// terminal is an OpenTerminal call running in the background.
type terminal struct {
	out    chan *hostingv1.OpenTerminalResponse
	done   chan error
	cancel context.CancelFunc
}

func openTerm(h *harness, ctx context.Context, project string) *terminal {
	ctx, cancel := context.WithCancel(ctx)
	t := &terminal{out: make(chan *hostingv1.OpenTerminalResponse, 64), done: make(chan error, 1), cancel: cancel}
	go func() {
		t.done <- terminalHandler{h.svc}.open(ctx, &hostingv1.OpenTerminalRequest{ProjectId: project, Cols: 80, Rows: 24},
			func(r *hostingv1.OpenTerminalResponse) error { t.out <- r; return nil })
	}()
	return t
}

func (t *terminal) next(tb testing.TB) *hostingv1.OpenTerminalResponse {
	tb.Helper()
	select {
	case r := <-t.out:
		return r
	case err := <-t.done:
		// What it said last may be there as well: select picks one of the two at random.
		select {
		case r := <-t.out:
			t.done <- err
			return r
		default:
		}
		tb.Fatalf("the terminal ended: %v", err)
	case <-time.After(10 * time.Second):
		tb.Fatal("nothing from the terminal within 10 seconds")
	}
	return nil
}

func TestTerminalService(t *testing.T) {
	h := newHarness(t)
	terms := terminalHandler{h.svc}
	h.addNode("main", time.Second, "web")
	alice := h.mustCreate("alice", "")
	h.sync()
	var tunnels []*fakeTermTunnel
	var asked []*agentv1.OpenTerminalRequest
	var mu sync.Mutex
	h.svc.tunnels = func(_ context.Context, _ uuid.UUID, req *agentv1.AgentRequest, _ time.Duration) (terminalTunnel, *agentv1.AgentResponse, error) {
		mu.Lock()
		defer mu.Unlock()
		asked = append(asked, req.GetOpenTerminal())
		tun := newFakeTermTunnel()
		tunnels = append(tunnels, tun)
		return tun, &agentv1.AgentResponse{Result: &agentv1.AgentResponse_OpenTerminal{OpenTerminal: &agentv1.OpenTerminalResponse{}}}, nil
	}

	// Sizes out of bounds, and projects that are not there.
	send := func(*hostingv1.OpenTerminalResponse) error { return nil }
	for name, req := range map[string]*hostingv1.OpenTerminalRequest{
		"too narrow": {ProjectId: alice.GetId(), Cols: 5, Rows: 24},
		"too tall":   {ProjectId: alice.GetId(), Cols: 80, Rows: 500},
		"a bad ID":   {ProjectId: "x", Cols: 80, Rows: 24},
	} {
		if err := terms.open(h.owner, req, send); codeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := terms.open(h.owner, &hostingv1.OpenTerminalRequest{ProjectId: uuid.NewString(), Cols: 80, Rows: 24}, send); codeOf(err) != connect.CodeNotFound {
		t.Errorf("no such project: %v", err)
	}

	// Opened: the server is asked for the project's user, and the first
	// message names the session.
	term := openTerm(h, h.owner, alice.GetId())
	first := term.next(t)
	if first.GetSessionId() == "" {
		t.Fatalf("first message %v", first)
	}
	if a := asked[0]; a.GetAccount() != "alice" || a.GetUid() != alice.GetUid() || a.GetSize().GetCols() != 80 || a.GetSize().GetRows() != 24 {
		t.Errorf("the server was asked %v", a)
	}
	if d := h.auditDetails(audit.ActionTerminalOpened, "hosting_account"); d["project"] != "alice" || d["session"] != first.GetSessionId() {
		t.Errorf("audit %v", d)
	}
	tun := tunnels[0]

	// What the server shows reaches the browser.
	tun.fromAgent <- &agentv1.TunnelRequest{Data: []byte("$ ")}
	if r := term.next(t); string(r.GetData()) != "$ " {
		t.Errorf("output %v", r)
	}
	// What is typed, and sizes, reach the server; only from the person who
	// opened the terminal.
	id := first.GetSessionId()
	if _, err := terms.SendTerminalInput(h.owner, &hostingv1.SendTerminalInputRequest{SessionId: id, Data: []byte("ls\r")}); err != nil {
		t.Fatal(err)
	}
	if r := <-tun.toAgent; string(r.GetData()) != "ls\r" {
		t.Errorf("typed %v", r)
	}
	if _, err := terms.ResizeTerminal(h.owner, &hostingv1.ResizeTerminalRequest{SessionId: id, Cols: 132, Rows: 40}); err != nil {
		t.Fatal(err)
	}
	if r := <-tun.toAgent; r.GetSize().GetCols() != 132 || r.GetSize().GetRows() != 40 {
		t.Errorf("size %v", r)
	}
	someone := auth.WithPrincipal(bg, &auth.Principal{UserID: uuid.New(), Name: "Sam", Role: auth.RoleOwner})
	if _, err := terms.SendTerminalInput(someone, &hostingv1.SendTerminalInputRequest{SessionId: id, Data: []byte("x")}); codeOf(err) != connect.CodeNotFound {
		t.Errorf("someone else's input: %v", err)
	}
	if _, err := terms.ResizeTerminal(someone, &hostingv1.ResizeTerminalRequest{SessionId: id, Cols: 80, Rows: 24}); codeOf(err) != connect.CodeNotFound {
		t.Errorf("someone else's resize: %v", err)
	}
	if _, err := terms.SendTerminalInput(h.owner, &hostingv1.SendTerminalInputRequest{SessionId: id, Data: make([]byte, maxTerminalInput+1)}); codeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("too much input: %v", err)
	}
	if _, err := terms.ResizeTerminal(h.owner, &hostingv1.ResizeTerminalRequest{SessionId: id, Cols: 1, Rows: 1}); codeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("a bad size: %v", err)
	}

	// The shell exits: the browser hears why, the end is audited, and the
	// session is gone.
	tun.fromAgent <- &agentv1.TunnelRequest{End: &agentv1.TunnelEnd{ExitCode: 0, Reason: "the shell exited"}}
	if r := term.next(t); !r.GetEnded() || r.GetReason() != "the shell exited" {
		t.Errorf("end %v", r)
	}
	if err := <-term.done; err != nil {
		t.Errorf("open returned %v", err)
	}
	if d := h.auditDetails(audit.ActionTerminalClosed, "hosting_account"); d["reason"] != "the shell exited" || d["session"] != id || d["seconds"] == "" {
		t.Errorf("audit %v", d)
	}
	if _, err := terms.SendTerminalInput(h.owner, &hostingv1.SendTerminalInputRequest{SessionId: id, Data: []byte("x")}); codeOf(err) != connect.CodeNotFound {
		t.Errorf("input after the end: %v", err)
	}
	select {
	case <-tun.closed:
	default:
		t.Error("the tunnel stayed open")
	}

	// Four terminals a person; the browser leaving ends one.
	var open []*terminal
	for range maxTerminalsPerUser {
		term := openTerm(h, h.owner, alice.GetId())
		term.next(t)
		open = append(open, term)
	}
	if err := terms.open(h.owner, &hostingv1.OpenTerminalRequest{ProjectId: alice.GetId(), Cols: 80, Rows: 24}, send); codeOf(err) != connect.CodeResourceExhausted {
		t.Errorf("a fifth terminal: %v", err)
	}
	other := openTerm(h, someone, alice.GetId())
	other.next(t)
	for _, term := range open {
		term.cancel()
		if err := <-term.done; err != nil {
			t.Errorf("a terminal the browser left: %v", err)
		}
	}
	again := openTerm(h, h.owner, alice.GetId())
	again.next(t)
	if d := h.auditDetails(audit.ActionTerminalClosed, "hosting_account"); d["reason"] != "the browser closed the terminal" {
		t.Errorf("audit after the browser went: %v", d)
	}
	again.cancel()
	other.cancel()
	for _, term := range []*terminal{again, other} {
		if err := <-term.done; err != nil {
			t.Errorf("a terminal the browser left: %v", err)
		}
	}

	// No input for too long closes it.
	old := terminalIdle
	terminalIdle = 100 * time.Millisecond
	t.Cleanup(func() { terminalIdle = old })
	idle := openTerm(h, h.owner, alice.GetId())
	idle.next(t)
	if r := idle.next(t); !r.GetEnded() || !strings.Contains(r.GetReason(), "no input") {
		t.Errorf("idle: %v", r)
	}
	if err := <-idle.done; err != nil {
		t.Errorf("an idle terminal: %v", err)
	}

	// The server is away, or refuses.
	for name, tc := range map[string]struct {
		resp *agentv1.AgentResponse
		err  error
		code connect.Code
	}{
		"offline":   {nil, nodes.ErrOffline, connect.CodeFailedPrecondition},
		"full":      {&agentv1.AgentResponse{Result: &agentv1.AgentResponse_Error{Error: &agentv1.AgentError{Code: agentv1.AgentError_CODE_BUSY}}}, nil, connect.CodeResourceExhausted},
		"no tunnel": {nil, nodes.ErrNoTunnel, connect.CodeUnavailable},
	} {
		h.svc.tunnels = func(context.Context, uuid.UUID, *agentv1.AgentRequest, time.Duration) (terminalTunnel, *agentv1.AgentResponse, error) {
			return nil, tc.resp, tc.err
		}
		if err := terms.open(h.owner, &hostingv1.OpenTerminalRequest{ProjectId: alice.GetId(), Cols: 80, Rows: 24}, send); codeOf(err) != tc.code {
			t.Errorf("%s: %v", name, err)
		}
	}
	// Refusals take no place, and ended terminals give theirs back.
	h.svc.terms.mu.Lock()
	n := h.svc.terms.perUser[h.ownerID]
	h.svc.terms.mu.Unlock()
	if n != 0 {
		t.Errorf("%d places taken", n)
	}
}

// changing is an auth.Access whose answers change while something is open.
type changing struct {
	auth.StaffOnly
	may, still atomic.Bool
}

func (c *changing) May(context.Context, *auth.Principal, auth.Scope, string) (bool, error) {
	return c.may.Load(), nil
}

func (c *changing) Still(context.Context, *auth.Principal, auth.Scope, string) (bool, error) {
	return c.still.Load(), nil
}

// TestAccessEnds: what somebody has open in a project ends when their access
// does (ADR-0034).
func TestAccessEnds(t *testing.T) {
	defer func(d time.Duration) { watchEvery = d }(watchEvery)
	watchEvery = 20 * time.Millisecond
	h := newHarness(t)
	terms, files := terminalHandler{h.svc}, fileHandler{h.svc}
	h.addNode("main", time.Second, "web")
	alice := h.mustCreate("alice", "")
	h.sync()
	fake := newFakeFiles(h)
	access := &changing{}
	access.may.Store(true)
	access.still.Store(true)
	h.svc.cfg.Access = access

	upload, err := files.StartUpload(h.owner, &hostingv1.StartUploadRequest{ProjectId: alice.GetId(), Path: "a", Size: 10})
	if err != nil {
		t.Fatal(err)
	}
	sending := fake.tunnels[0]
	h.svc.tunnels = func(context.Context, uuid.UUID, *agentv1.AgentRequest, time.Duration) (terminalTunnel, *agentv1.AgentResponse, error) {
		return newFakeTermTunnel(), &agentv1.AgentResponse{Result: &agentv1.AgentResponse_OpenTerminal{OpenTerminal: &agentv1.OpenTerminalResponse{}}}, nil
	}
	term := openTerm(h, h.owner, alice.GetId())
	id := term.next(t).GetSessionId()
	if _, err := terms.SendTerminalInput(h.owner, &hostingv1.SendTerminalInputRequest{SessionId: id, Data: []byte("ls")}); err != nil {
		t.Fatal(err)
	}

	// Nothing that they send is taken from then on.
	access.may.Store(false)
	if _, err := terms.SendTerminalInput(h.owner, &hostingv1.SendTerminalInputRequest{SessionId: id, Data: []byte("ls")}); codeOf(err) != connect.CodeNotFound {
		t.Errorf("typed without access: %v", err)
	}
	if _, err := files.SendUploadChunk(h.owner, &hostingv1.SendUploadChunkRequest{UploadId: upload.GetUploadId(), Data: []byte("x")}); codeOf(err) != connect.CodeNotFound {
		t.Errorf("uploaded without access: %v", err)
	}
	select {
	case <-sending.closed:
	default:
		t.Error("the upload stayed open")
	}
	// And the terminal shows nothing more.
	access.still.Store(false)
	if r := term.next(t); !r.GetEnded() || !strings.Contains(r.GetReason(), "cannot manage this project") {
		t.Errorf("the terminal went on: %v", r)
	}
	if err := <-term.done; err != nil {
		t.Error(err)
	}
}

// TestTerminalOfAPlan: a terminal ends once the project may not have SSH.
func TestTerminalOfAPlan(t *testing.T) {
	defer func(d time.Duration) { watchEvery = d }(watchEvery)
	watchEvery = 20 * time.Millisecond
	h := newHarness(t)
	h.addNode("main", time.Second, "web")
	with, without := h.plan("With"), h.plan("Without", most(kindSSH, 0))
	project := h.withPlan("alice", with.GetId())
	h.svc.tunnels = func(context.Context, uuid.UUID, *agentv1.AgentRequest, time.Duration) (terminalTunnel, *agentv1.AgentResponse, error) {
		return newFakeTermTunnel(), &agentv1.AgentResponse{Result: &agentv1.AgentResponse_OpenTerminal{OpenTerminal: &agentv1.OpenTerminalResponse{}}}, nil
	}
	term := openTerm(h, h.owner, project)
	term.next(t)
	if _, err := h.svc.plans.SetProjectLimits(h.owner, &planv1.SetProjectLimitsRequest{ProjectId: project, PlanId: without.GetId()}); err != nil {
		t.Fatal(err)
	}
	if r := term.next(t); !r.GetEnded() || !strings.Contains(r.GetReason(), "may not have a terminal") {
		t.Errorf("the terminal went on: %v", r)
	}
	if err := <-term.done; err != nil {
		t.Error(err)
	}
}
