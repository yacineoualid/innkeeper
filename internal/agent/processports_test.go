// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/hosting/process"
)

// TestTakePorts: another account's process that holds a web app's port is
// ended and the app started again, whatever the app's state, with the
// account paused until the app has its port.
func TestTakePorts(t *testing.T) {
	const own, other, port = 100000, 100001, 21000
	setup := func(t *testing.T, st unitState) *processTest {
		t.Helper()
		pt := newProcessTest(t)
		api := processObject("api", process.KindWeb, port, false)
		pt.objects = []*agentv1.DesiredObject{api}
		pt.p.Apply(bg, api)
		pt.p.checkAll(bg)
		pt.units.states[apiUnit] = st
		pt.units.take()
		// The app takes its port as it starts, if it is free.
		pt.units.started = func(unit string) {
			if unit == apiUnit && len(pt.ports.listeners[port]) == 0 && pt.ports.bound[port] == 0 {
				pt.ports.listeners[port] = []uint32{own}
			}
		}
		pt.asked = nil
		return pt
	}
	restarted := []string{"reset-failed " + apiUnit, "restart " + apiUnit}
	for name, st := range map[string]unitState{
		"the app runs without its port": {Active: "active", Sub: "running"},
		"the app starts again":          {Active: "activating", Sub: "auto-restart"},
		"systemd stopped trying":        {Active: "failed", Sub: "failed"},
	} {
		t.Run(name, func(t *testing.T) {
			pt := setup(t, st)
			pt.ports.listeners[port] = []uint32{other}
			pt.ports.reserves = map[uint32]int{other: 100}
			pt.p.checkAll(bg)
			if calls := pt.ports.take(); !slices.Equal(calls, []string{"pause 100001", "end 100001 100001", "resume 100001"}) {
				t.Errorf("ports: %q", calls)
			}
			if calls := pt.units.take(); !slices.Equal(calls, restarted) {
				t.Errorf("units: %q", calls)
			}
			if ls := pt.ports.listeners[port]; !slices.Equal(ls, []uint32{own}) {
				t.Errorf("the port is %v's", ls)
			}
			if !slices.Contains(pt.asked, "process/p-api") {
				t.Errorf("asked %q", pt.asked)
			}
			if r := pt.p.Apply(bg, pt.objects[0]); r.Reason != "PortTaken" || !strings.Contains(r.Message, "100001") {
				t.Errorf("status: %+v", r)
			}
			// The next check passes.
			pt.p.checkAll(bg)
			if r := pt.p.Apply(bg, pt.objects[0]); r.State != agentv1.ObjectState_OBJECT_STATE_READY {
				t.Errorf("status: %+v", r)
			}
		})
	}

	t.Run("a socket that does not listen", func(t *testing.T) {
		pt := setup(t, unitState{Active: "failed", Sub: "failed"})
		pt.ports.bound = map[uint32]uint32{port: other}
		pt.p.checkAll(bg)
		if calls := pt.units.take(); !slices.Equal(calls, restarted) || !slices.Equal(pt.ports.listeners[port], []uint32{own}) {
			t.Errorf("units %q, the port is %v's", calls, pt.ports.listeners[port])
		}
	})
	t.Run("a listener that no process shows", func(t *testing.T) {
		pt := setup(t, unitState{Active: "failed", Sub: "failed"})
		pt.ports.listeners[port], pt.ports.hidden = []uint32{other}, true
		pt.p.checkAll(bg)
		if calls := pt.ports.take(); !slices.Equal(calls, []string{"pause 100001", "end 100001 0", "resume 100001"}) {
			t.Errorf("ports: %q", calls)
		}
	})
	t.Run("a socket that outlives its process for an instant", func(t *testing.T) {
		pt := setup(t, unitState{Active: "failed", Sub: "failed"})
		pt.ports.listeners[port], pt.ports.lingers = []uint32{other}, 2
		pt.p.checkAll(bg)
		// Its process is ended, and nothing else of the account's.
		if calls := pt.ports.take(); !slices.Equal(calls, []string{"pause 100001", "end 100001 100001", "resume 100001"}) {
			t.Errorf("ports: %q", calls)
		}
	})
	t.Run("on another address, beside the app", func(t *testing.T) {
		pt := setup(t, unitState{Active: "active", Sub: "running"})
		pt.ports.listeners[port] = []uint32{own, other}
		pt.p.checkAll(bg)
		if calls := pt.units.take(); len(calls) != 0 || !slices.Equal(pt.ports.listeners[port], []uint32{own}) {
			t.Errorf("units %q, the port is %v's", calls, pt.ports.listeners[port])
		}
	})
	t.Run("the app ends by itself", func(t *testing.T) {
		pt := setup(t, unitState{Active: "failed", Sub: "failed"})
		pt.p.checkAll(bg)
		if calls := pt.ports.take(); len(calls) != 0 {
			t.Errorf("ports: %q", calls)
		}
		if calls := pt.units.take(); len(calls) != 0 {
			t.Errorf("units: %q", calls)
		}
		// Its port was held, but it does not start: nobody waits for it.
		pt.ports.listeners[port] = []uint32{other}
		pt.units.started = func(unit string) { pt.units.states[unit] = unitState{Active: "activating", Sub: "auto-restart"} }
		pt.p.checkAll(bg)
		if calls := pt.ports.take(); !slices.Contains(calls, "resume 100001") {
			t.Errorf("ports: %q", calls)
		}
	})
	t.Run("the server's own user", func(t *testing.T) {
		pt := setup(t, unitState{Active: "active", Sub: "running"})
		pt.ports.listeners[port] = []uint32{33}
		pt.p.checkAll(bg)
		if calls := append(pt.ports.take(), pt.units.take()...); len(calls) != 0 {
			t.Errorf("calls %q", calls)
		}
		if r := pt.p.Apply(bg, pt.objects[0]); r.Reason != "PortTaken" || !strings.Contains(r.Message, "free the port") {
			t.Errorf("status: %+v", r)
		}
	})
}

// TestBoundPorts finds this process's own sockets: one that listens, one
// that is only bound, and no UDP one.
func TestBoundPorts(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	bound, err := unix.Socket(unix.AF_INET, unix.SOCK_STREAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = unix.Close(bound) }()
	if err := unix.Bind(bound, &unix.SockaddrInet4{Addr: [4]byte{127, 0, 0, 1}}); err != nil {
		t.Fatal(err)
	}
	sa, err := unix.Getsockname(bound)
	if err != nil {
		t.Fatal(err)
	}
	udp, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = udp.Close() }()
	listens := uint32(ln.Addr().(*net.TCPAddr).Port) //nolint:gosec // a port
	holds := uint32(sa.(*unix.SockaddrInet4).Port)   //nolint:gosec // a port
	ports := map[uint32]bool{listens: true, holds: true}
	if u := uint32(udp.LocalAddr().(*net.UDPAddr).Port); !ports[u] { //nolint:gosec // a port
		ports[u] = true
	}
	got, err := boundPorts(bg, "/proc/self/fd", os.Getpid(), ports, map[string]uint32{})
	if err != nil || len(got) != 2 || !got[listens] || !got[holds] {
		t.Errorf("ports %v, %v; want %d and %d", got, err, listens, holds)
	}
	if ls, err := (procPorts{root: "/"}).Listeners(holds); err != nil || len(ls) != 0 {
		t.Errorf("a socket that is only bound listens: %v, %v", ls, err)
	}
}

// TestProcPorts finds and ends a process of an account, which takes root.
func TestProcPorts(t *testing.T) {
	ports := procPorts{root: "/"}
	if err := ports.End(bg, holder{UID: 33, PID: os.Getpid()}); err == nil {
		t.Error("ended a process of the server's own user")
	}
	if os.Geteuid() != 0 {
		t.Skip("starting a process as an account takes root")
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := uint32(ln.Addr().(*net.TCPAddr).Port) //nolint:gosec // a port
	f, err := ln.(*net.TCPListener).File()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("sleep", "60")
	cmd.ExtraFiles = []*os.File{f}
	cmd.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: 165000, Gid: 165000}}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Process.Kill() }()
	_, _ = f.Close(), ln.Close()
	hs, err := ports.Holders(bg, map[uint32]bool{port: true})
	want := holder{Port: port, UID: 165000, PID: cmd.Process.Pid}
	if err != nil || !slices.Equal(hs, []holder{want}) {
		t.Fatalf("holders %v, %v; want %v", hs, err, want)
	}
	// Its PID is another user's by now: left alone.
	if err := ports.End(bg, holder{Port: port, UID: 165001, PID: want.PID}); err != nil {
		t.Error(err)
	}
	if b, err := os.ReadFile("/proc/" + strconv.Itoa(want.PID) + "/comm"); err != nil || strings.TrimSpace(string(b)) != "sleep" {
		t.Fatalf("ended: %q, %v", b, err)
	}
	if err := ports.End(bg, want); err != nil {
		t.Fatal(err)
	}
	// Its socket went with it, not a moment later.
	if uids, err := ports.Listeners(port); err != nil || len(uids) != 0 {
		t.Errorf("users that listen on its port: %v, %v", uids, err)
	}
	if err := cmd.Wait(); err == nil || !strings.Contains(err.Error(), "killed") {
		t.Errorf("the process: %v", err)
	}
	if err := ports.End(bg, want); err != nil {
		t.Errorf("a process that ended already: %v", err)
	}
}

// TestStandsStill: an account counts as paused once the kernel says that all of
// it stands still.
func TestStandsStill(t *testing.T) {
	root := t.TempDir()
	events := filepath.Join(root, filepath.Dir(freezeFile(100000)), "cgroup.events")
	ports := procPorts{root: root}
	if err := ports.standsStill(t.Context(), 100000); err == nil {
		t.Error("an account without a slice stands still")
	}
	write := func(frozen string) {
		if err := errors.Join(os.MkdirAll(filepath.Dir(events), 0o750), os.WriteFile(events, []byte("populated 1\nfrozen "+frozen+"\n"), 0o600)); err != nil {
			t.Error(err)
		}
	}
	write("0")
	start := time.Now()
	time.AfterFunc(50*time.Millisecond, func() { write("1") })
	if err := ports.standsStill(t.Context(), 100000); err != nil || time.Since(start) < 50*time.Millisecond {
		t.Errorf("after %v: %v", time.Since(start), err)
	}
	write("0")
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	if err := ports.standsStill(ctx, 100000); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("one that never does: %v", err)
	}
}
