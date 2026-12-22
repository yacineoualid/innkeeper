// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/hosting/account"
)

// fakeTunnel is a tunnel in memory: the test types into in and reads what
// the terminal shows from out.
type fakeTunnel struct {
	in     chan *agentv1.TunnelResponse
	out    chan *agentv1.TunnelRequest
	mu     sync.Mutex
	closed bool
	// waits keeps the control plane from ending the tunnel as the agent
	// does, which it otherwise does at once.
	waits  bool
	over   chan struct{}
	hangUp sync.Once
}

// end is the control plane ending the tunnel.
func (f *fakeTunnel) end() { f.hangUp.Do(func() { close(f.over) }) }

func newFakeTunnel() *fakeTunnel {
	return &fakeTunnel{
		in: make(chan *agentv1.TunnelResponse, 16), out: make(chan *agentv1.TunnelRequest, 1024), over: make(chan struct{}),
	}
}

func (f *fakeTunnel) Send(r *agentv1.TunnelRequest) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.closed {
		return io.ErrClosedPipe
	}
	f.out <- r
	if r.GetEnd() != nil && !f.waits {
		f.end()
	}
	return nil
}

func (f *fakeTunnel) Receive() (*agentv1.TunnelResponse, error) {
	// What was sent before the end comes first.
	select {
	case r := <-f.in:
		return r, nil
	default:
	}
	select {
	case r := <-f.in:
		return r, nil
	case <-f.over:
		return nil, io.EOF
	}
}

func (f *fakeTunnel) Close() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.closed = true
	return nil
}

// until reads what the terminal shows until it holds want, and returns the
// end message if one came first.
func (f *fakeTunnel) until(t *testing.T, want string) *agentv1.TunnelEnd {
	t.Helper()
	var seen strings.Builder
	deadline := time.After(10 * time.Second)
	for {
		select {
		case r := <-f.out:
			if r.GetEnd() != nil {
				if want != "" {
					t.Errorf("the terminal ended before %q; it showed %q", want, seen.String())
				}
				return r.GetEnd()
			}
			seen.Write(r.GetData())
			if want != "" && strings.Contains(seen.String(), want) {
				return nil
			}
		case <-deadline:
			t.Fatalf("no %q within 10 seconds; the terminal showed %q", want, seen.String())
		}
	}
}

func (f *fakeTunnel) typeIn(s string) { f.in <- &agentv1.TunnelResponse{Data: []byte(s)} }

func testTerminals(t *testing.T, slots int) (*terminals, *[]string) {
	t.Helper()
	var started []string
	var mu sync.Mutex
	acct := accountObj("a", "shop", 100000, 1, false)
	return &terminals{
		objects: func(kind string) []*agentv1.DesiredObject {
			if kind == account.Kind {
				return []*agentv1.DesiredObject{acct, accountObj("g", "gone", 100001, 2, true)}
			}
			return nil
		},
		// A plain shell stands for the cage, which needs bubblewrap.
		shell: func(name string, uid uint32, unit string) shell {
			mu.Lock()
			started = append(started, name+" "+unit)
			mu.Unlock()
			cmd := exec.Command("/bin/sh", "-i") //nolint:noctx // as the agent's
			cmd.Env = []string{"PATH=/usr/bin:/bin", "PS1=$ ", "TERM=dumb"}
			return shell{cmd: cmd, stop: func() {}}
		},
		owner: func(*os.File, uint32) error { return nil },
		slots: make(chan struct{}, slots),
		log:   slog.New(slog.DiscardHandler),
	}, &started
}

func openRequest(account string, uid uint32) (*agentv1.AgentRequest, *agentv1.OpenTerminalRequest) {
	ot := &agentv1.OpenTerminalRequest{Account: account, Uid: uid, Size: &agentv1.TerminalSize{Cols: 80, Rows: 24}}
	return &agentv1.AgentRequest{Id: "0f3c-REQ-42", Body: &agentv1.AgentRequest_OpenTerminal{OpenTerminal: ot}}, ot
}

func TestTerminal(t *testing.T) {
	if _, err := os.Stat("/dev/ptmx"); err != nil {
		t.Skip("no pseudo-terminals here")
	}
	terms, started := testTerminals(t, 2)
	tun := newFakeTunnel()
	var opened []string
	ctx := withTunnels(bg, tunnelOpener{base: bg, open: func(_ context.Context, id string) (tunnel, error) {
		opened = append(opened, id)
		return tun, nil
	}})
	req, ot := openRequest("shop", 100000)
	resp := terms.open(ctx, req, ot)
	if resp.GetOpenTerminal() == nil {
		t.Fatalf("open = %v", resp)
	}
	if len(opened) != 1 || opened[0] != req.GetId() || len(*started) != 1 || (*started)[0] != "shop innkeeper-terminal-0f3c42" {
		t.Errorf("tunnel for %q, shells %q", opened, *started)
	}

	// What is typed reaches the shell; what it prints comes back.
	tun.typeIn("echo hello-$((6*7))\n")
	tun.until(t, "hello-42")
	// A new size reaches the terminal.
	tun.in <- &agentv1.TunnelResponse{Size: &agentv1.TerminalSize{Cols: 132, Rows: 40}}
	tun.typeIn("stty size\n")
	tun.until(t, "40 132")
	// A size out of bounds is brought within them.
	tun.in <- &agentv1.TunnelResponse{Size: &agentv1.TerminalSize{Cols: 100000, Rows: 0}}
	tun.typeIn("stty size\n")
	tun.until(t, "2 500")

	// The shell's exit ends the terminal, with its status, and frees its
	// place.
	tun.typeIn("exit 3\n")
	end := tun.until(t, "")
	if end.GetExitCode() != 3 || end.GetReason() != "the shell exited" {
		t.Errorf("end %v", end)
	}
	waitFor(t, "the terminal's place freed", func() bool { return len(terms.slots) == 0 })

	// The control plane closing the tunnel hangs the shell up. One that
	// leaves before the signal ends it, as its input is over, has a status of
	// its own: it did not exit by itself either.
	for _, line := range []string{"echo ready-$((6*7))", "trap '' HUP; echo ready-$((6*7)); cat; exit 0"} {
		tun2 := newFakeTunnel()
		ctx2 := withTunnels(bg, tunnelOpener{base: bg, open: func(context.Context, string) (tunnel, error) { return tun2, nil }})
		req2, ot2 := openRequest("shop", 100000)
		if resp := terms.open(ctx2, req2, ot2); resp.GetOpenTerminal() == nil {
			t.Fatalf("open = %v", resp)
		}
		tun2.typeIn(line + "\n")
		tun2.until(t, "ready-42")
		time.Sleep(100 * time.Millisecond) // it waits, and shows nothing more
		closed := time.Now()
		tun2.end()
		end = tun2.until(t, "")
		if took := time.Since(closed); took >= hangUpWait {
			t.Errorf("%s: the shell was killed after %s, and not hung up", line, took)
		}
		if end.GetExitCode() != -1 || end.GetReason() != "the terminal was closed" {
			t.Errorf("%s: end after a close %v", line, end)
		}
		waitFor(t, "the terminal's place freed", func() bool { return len(terms.slots) == 0 })
	}
}

func TestTerminalRefuses(t *testing.T) {
	terms, started := testTerminals(t, 1)
	ctx := withTunnels(bg, tunnelOpener{base: bg, open: func(context.Context, string) (tunnel, error) { return newFakeTunnel(), nil }})
	for name, tc := range map[string]struct {
		ctx     context.Context
		account string
		uid     uint32
		code    agentv1.AgentError_Code
	}{
		"a bad name":                {ctx, "Shop", 100000, agentv1.AgentError_CODE_INVALID},
		"a UID out of the range":    {ctx, "shop", 1000, agentv1.AgentError_CODE_INVALID},
		"an account not here":       {ctx, "other", 100002, agentv1.AgentError_CODE_NOT_FOUND},
		"the name with another UID": {ctx, "shop", 100003, agentv1.AgentError_CODE_NOT_FOUND},
		"a removed account":         {ctx, "gone", 100001, agentv1.AgentError_CODE_NOT_FOUND},
		"no tunnels":                {bg, "shop", 100000, agentv1.AgentError_CODE_FAILED},
	} {
		req, ot := openRequest(tc.account, tc.uid)
		if got := terms.open(tc.ctx, req, ot).GetError().GetCode(); got != tc.code {
			t.Errorf("%s: %v, want %v", name, got, tc.code)
		}
	}
	if len(*started) != 0 {
		t.Errorf("shells started: %q", *started)
	}
	// While the server runs all the terminals it may, another is refused.
	terms.slots <- struct{}{}
	req, ot := openRequest("shop", 100000)
	if got := terms.open(ctx, req, ot).GetError().GetCode(); got != agentv1.AgentError_CODE_BUSY {
		t.Errorf("full: %v", got)
	}
}

func TestShortID(t *testing.T) {
	for id, want := range map[string]string{
		"6f0c1e2d-aaaa-bbbb-cccc-0123456789ab": "6f0c1e2daaaa",
		"--":                                   "x",
		"AbC-1":                                "b1",
	} {
		if got := shortID(id); got != want {
			t.Errorf("shortID(%q) = %q, want %q", id, got, want)
		}
	}
}

// TestEndTunnel: the agent closes a tunnel only once the control plane has
// ended it, as closing it cancels what is still on its way.
func TestEndTunnel(t *testing.T) {
	isClosed := func(tun *fakeTunnel) bool {
		tun.mu.Lock()
		defer tun.mu.Unlock()
		return tun.closed
	}
	tun := newFakeTunnel()
	tun.waits = true
	done := make(chan struct{})
	go func() {
		defer close(done)
		endTunnel(tun, &agentv1.TunnelEnd{Reason: "done"}, drainTunnel(tun), time.Minute)
	}()
	if r := <-tun.out; r.GetEnd().GetReason() != "done" {
		t.Errorf("sent %v", r)
	}
	time.Sleep(20 * time.Millisecond)
	if isClosed(tun) {
		t.Fatal("closed before the control plane ended it")
	}
	tun.end()
	<-done
	if !isClosed(tun) {
		t.Error("left open")
	}

	// A control plane that never ends it does not keep it for ever.
	stuck := newFakeTunnel()
	stuck.waits = true
	endTunnel(stuck, &agentv1.TunnelEnd{}, make(chan struct{}), time.Millisecond)
	if !isClosed(stuck) {
		t.Error("left open after the wait")
	}
}
