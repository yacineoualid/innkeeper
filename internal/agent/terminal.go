// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"os/user"
	"strconv"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/cage"
	"github.com/yacineoualid/innkeeper/internal/hosting/account"
)

// Terminals (ADR-0024, decision 5): on the control plane's request, the
// agent starts an account's shell in its cage and its slice, on a
// pseudo-terminal it holds, and carries the terminal through a tunnel
// (ADR-0022, decision 6).

const (
	// maxTerminals is how many terminals a server runs at once.
	maxTerminals = 16
	// terminalChunk is the most a tunnel message carries.
	terminalChunk = 32 << 10
	// hangUpWait is how long a shell has to end after its terminal hangs
	// up, before it and what it started are stopped.
	hangUpWait = 5 * time.Second
)

// tunnel is the agent's side of a tunnel.
type tunnel interface {
	Send(*agentv1.TunnelRequest) error
	Receive() (*agentv1.TunnelResponse, error)
	Close() error
}

// tunnelLinger is how long the agent waits for the control plane to end a
// tunnel that it has nothing more for: long enough for a slow browser to
// take the end of a download that is on its way.
const tunnelLinger = 10 * time.Minute

// endTunnel says how a tunnel ended and closes it, but only once the control
// plane has ended it too, which the caller tells with over: closing it
// cancels whatever of it the control plane has not read yet, which for a
// small file is all of it. It waits for linger at most.
func endTunnel(tun tunnel, end *agentv1.TunnelEnd, over <-chan struct{}, linger time.Duration) {
	defer func() { _ = tun.Close() }()
	if tun.Send(&agentv1.TunnelRequest{End: end}) != nil {
		return
	}
	select {
	case <-over:
	case <-time.After(linger):
	}
}

// drainTunnel leaves out whatever still comes through a tunnel, and closes
// the channel it returns once the control plane has ended it.
func drainTunnel(tun tunnel) <-chan struct{} {
	over := make(chan struct{})
	go func() {
		defer close(over)
		for {
			if _, err := tun.Receive(); err != nil {
				return
			}
		}
	}()
	return over
}

// tunnelOpener opens tunnels on the stream's connection. base lasts as
// long as the stream: a terminal ends with it.
type tunnelOpener struct {
	base context.Context
	open func(ctx context.Context, requestID string) (tunnel, error)
}

type tunnelKey struct{}

// withTunnels gives a request's context the way to open tunnels.
func withTunnels(ctx context.Context, o tunnelOpener) context.Context {
	return context.WithValue(ctx, tunnelKey{}, o)
}

func tunnelsFrom(ctx context.Context) (tunnelOpener, bool) {
	o, ok := ctx.Value(tunnelKey{}).(tunnelOpener)
	return o, ok && o.open != nil
}

// shell is how a terminal's shell runs: its command, and how to stop what
// is left of it once the terminal ends.
type shell struct {
	cmd  *exec.Cmd
	stop func()
}

// terminals starts accounts' shells on pseudo-terminals.
type terminals struct {
	// objects returns the node's desired objects of a kind.
	objects func(kind string) []*agentv1.DesiredObject
	// shell returns an account's shell; tests replace it.
	shell func(name string, uid uint32, unit string) shell
	// owner gives the terminal to the account, as root.
	owner func(f *os.File, uid uint32) error
	slots chan struct{}
	log   *slog.Logger
}

func newTerminals(sd Systemd, log *slog.Logger) *terminals {
	return &terminals{
		shell: func(_ string, uid uint32, unit string) shell { return cageShell(sd, uid, unit) },
		owner: giveTTY,
		slots: make(chan struct{}, maxTerminals),
		log:   log,
	}
}

// cageShell runs ik-cage as the account, with bash as a login shell.
func cageShell(sd Systemd, uid uint32, unit string) shell {
	return inCage(sd, uid, unit, "TERM=xterm-256color", "-interactive")
}

// inCage runs ik-cage as the account with args, such as a shell or
// sftp-server. With systemd, it runs in a scope of its own in the
// account's slice, which is stopped with what it still runs at the end.
// The agent clears its own supplementary groups first, as systemd-run's
// scope mode keeps them, and gives it a short environment, which it passes
// on; term is the one variable that differs.
func inCage(sd Systemd, uid uint32, unit, term string, args ...string) shell {
	id := strconv.FormatUint(uint64(uid), 10)
	env := []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin", term, "LANG=C.UTF-8"}
	if sd.Running() {
		// The account's name and UID were checked against the desired state;
		// unit and args are the agent's own.
		argv := append([]string{
			"--scope", "--quiet", "--collect",
			"--unit=" + unit, "--slice=" + sliceName(uid), "--uid=" + id, "--gid=" + id,
			"--", cage.Path,
		}, args...)
		cmd := exec.Command("systemd-run", argv...) //nolint:gosec,noctx // see above; it outlives the request
		cmd.Env, cmd.Dir = env, "/"
		cmd.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: 0, Gid: 0, Groups: []uint32{}}}
		return shell{cmd: cmd, stop: func() {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			_ = sd.Stop(ctx, unit+".scope")
		}}
	}
	cmd := exec.Command(cage.Path, args...) //nolint:gosec,noctx // a fixed program and the agent's arguments; it outlives the request
	cmd.Env, cmd.Dir = env, "/"
	cmd.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: uid, Gid: uid, Groups: []uint32{}}}
	return shell{cmd: cmd, stop: func() {}}
}

// giveTTY gives the terminal to the account, mode 0620 with the tty group,
// as sshd does, so that tools that check their terminal's owner work.
func giveTTY(f *os.File, uid uint32) error {
	if os.Geteuid() != 0 {
		return nil
	}
	gid := -1
	if g, err := user.LookupGroup("tty"); err == nil {
		if n, err := strconv.Atoi(g.Gid); err == nil {
			gid = n
		}
	}
	if err := f.Chown(int(uid), gid); err != nil {
		return err
	}
	return f.Chmod(0o620)
}

// hasAccount reports whether the node's desired state has the account.
func (t *terminals) hasAccount(name string, uid uint32) bool {
	if t.objects == nil {
		return false
	}
	for _, o := range t.objects(account.Kind) {
		a := o.GetAccount()
		if !o.GetDeleted() && a.GetName() == name && a.GetUid() == uid {
			return true
		}
	}
	return false
}

// open starts the shell, opens the request's tunnel and answers. The
// terminal then runs in the background until it ends.
func (t *terminals) open(ctx context.Context, req *agentv1.AgentRequest, ot *agentv1.OpenTerminalRequest) *agentv1.AgentResponse {
	name, uid := ot.GetAccount(), ot.GetUid()
	if account.CheckName(name) != nil || account.CheckUID(uid) != nil {
		return requestError(req, agentv1.AgentError_CODE_INVALID, "the account's name or UID is not valid")
	}
	if !t.hasAccount(name, uid) {
		return requestError(req, agentv1.AgentError_CODE_NOT_FOUND, "the project is not on this server")
	}
	opener, ok := tunnelsFrom(ctx)
	if !ok {
		return requestError(req, agentv1.AgentError_CODE_FAILED, "the agent cannot open a tunnel")
	}
	select {
	case t.slots <- struct{}{}:
	default:
		return requestError(req, agentv1.AgentError_CODE_BUSY,
			fmt.Sprintf("this server has %d terminals open, the most it runs", maxTerminals))
	}
	release := func() { <-t.slots }

	pty, tty, err := openPTY()
	if err != nil {
		release()
		return requestError(req, agentv1.AgentError_CODE_FAILED, "open a terminal: "+err.Error())
	}
	setTerminalSize(pty, ot.GetSize())
	if err := t.owner(tty, uid); err != nil {
		_ = tty.Close()
		_ = pty.Close()
		release()
		return requestError(req, agentv1.AgentError_CODE_FAILED, "give the terminal to the account: "+err.Error())
	}
	sh := t.shell(name, uid, "innkeeper-terminal-"+shortID(req.GetId()))
	sh.cmd.Stdin, sh.cmd.Stdout, sh.cmd.Stderr = tty, tty, tty
	if sh.cmd.SysProcAttr == nil {
		sh.cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	sh.cmd.SysProcAttr.Setsid, sh.cmd.SysProcAttr.Setctty, sh.cmd.SysProcAttr.Ctty = true, true, 0
	err = sh.cmd.Start()
	_ = tty.Close() // the shell has its own
	if err != nil {
		_ = pty.Close()
		release()
		return requestError(req, agentv1.AgentError_CODE_FAILED, "start the shell: "+err.Error())
	}
	// The tunnel lasts as long as the stream, not as long as the request.
	tun, err := opener.open(opener.base, req.GetId()) //nolint:contextcheck // see above
	if err != nil {
		_ = pty.Close() // hangs the shell up
		go func() {
			_ = sh.cmd.Wait()
			sh.stop()
			release()
		}()
		return requestError(req, agentv1.AgentError_CODE_FAILED, "open the tunnel: "+err.Error())
	}
	t.log.Info("terminal opened", "account", name, "request", req.GetId())
	go func() {
		defer release()
		code, reason := t.serve(opener.base, sh, pty, tun)
		t.log.Info("terminal closed", "account", name, "request", req.GetId(), "exit_code", code, "reason", reason)
	}()
	return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_OpenTerminal{OpenTerminal: &agentv1.OpenTerminalResponse{}}}
}

// serve carries a terminal until it ends: the shell exits, the control
// plane closes the tunnel, or the stream goes. It returns the shell's exit
// status (-1 if it was stopped) and why it ended, which it also sends.
func (t *terminals) serve(ctx context.Context, sh shell, pty *os.File, tun tunnel) (int32, string) {
	// From the tunnel: what was typed, and sizes, until the control plane
	// ends it. Once the shell is gone, what still comes is lost.
	closed := make(chan struct{})
	go func() {
		defer close(closed)
		for {
			r, err := tun.Receive()
			if err != nil {
				return
			}
			if d := r.GetData(); len(d) > 0 {
				_, _ = pty.Write(d)
			}
			if s := r.GetSize(); s != nil {
				setTerminalSize(pty, s)
			}
		}
	}()
	// To the tunnel: what the terminal shows, until the last process
	// closes it.
	var sendMu sync.Mutex
	send := func(r *agentv1.TunnelRequest) error {
		sendMu.Lock()
		defer sendMu.Unlock()
		return tun.Send(r)
	}
	drained := make(chan struct{})
	go func() {
		defer close(drained)
		buf := make([]byte, terminalChunk)
		for {
			n, err := pty.Read(buf)
			if n > 0 {
				if send(&agentv1.TunnelRequest{Data: append([]byte(nil), buf[:n]...)}) != nil {
					return
				}
			}
			if err != nil {
				return // EIO once no process has the terminal open
			}
		}
	}()
	exited := make(chan struct{})
	go func() {
		_ = sh.cmd.Wait()
		close(exited)
	}()

	reason, byItself := "the terminal was closed", false
	select {
	case <-exited:
		reason, byItself = "the shell exited", true
		// Let the last output through, unless something it started keeps
		// the terminal open.
		select {
		case <-drained:
		case <-time.After(time.Second):
		}
	case <-closed:
	case <-ctx.Done():
		reason = "the agent's connection ended"
	}
	// Hang up: the session's leader gets SIGHUP, and with it the cage.
	_ = pty.Close()
	select {
	case <-exited:
	case <-time.After(hangUpWait):
		if p := sh.cmd.Process; p != nil {
			_ = syscall.Kill(-p.Pid, syscall.SIGKILL)
		}
		<-exited
	}
	sh.stop()
	// A shell that is hung up can still leave with a status of its own, as its
	// input ends just before the signal comes. That status says nothing.
	code := int32(-1)
	if ps := sh.cmd.ProcessState; byItself && ps != nil && ps.Exited() {
		code = int32(ps.ExitCode()) //nolint:gosec // an exit status
	}
	sendMu.Lock() // what the terminal showed goes first
	defer sendMu.Unlock()
	endTunnel(tun, &agentv1.TunnelEnd{ExitCode: code, Reason: reason}, closed, tunnelLinger)
	return code, reason
}

// openPTY opens a pseudo-terminal: the side the agent holds, and the one
// the shell gets. The agent's side does not block, so that closing it ends
// a read that waits. Otherwise that read keeps the terminal open, and a shell
// that waits at its prompt never hears that it is gone.
func openPTY() (pty, tty *os.File, err error) {
	fd, err := unix.Open("/dev/ptmx", unix.O_RDWR|unix.O_NOCTTY|unix.O_CLOEXEC|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, nil, err
	}
	pty = os.NewFile(uintptr(fd), "/dev/ptmx")
	if err := unix.IoctlSetPointerInt(fd, unix.TIOCSPTLCK, 0); err != nil {
		_ = pty.Close()
		return nil, nil, fmt.Errorf("unlock: %w", err)
	}
	n, err := unix.IoctlGetInt(fd, unix.TIOCGPTN)
	if err != nil {
		_ = pty.Close()
		return nil, nil, fmt.Errorf("name: %w", err)
	}
	tty, err = os.OpenFile("/dev/pts/"+strconv.Itoa(n), os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		_ = pty.Close()
		return nil, nil, err
	}
	return pty, tty, nil
}

// setTerminalSize sets a terminal's size, within sane bounds.
func setTerminalSize(pty *os.File, s *agentv1.TerminalSize) {
	if s == nil {
		return
	}
	cols, rows := min(max(s.GetCols(), 10), 500), min(max(s.GetRows(), 2), 200)
	// Not through Fd, which would make the terminal block again (openPTY).
	conn, err := pty.SyscallConn()
	if err != nil {
		return
	}
	_ = conn.Control(func(fd uintptr) {
		_ = unix.IoctlSetWinsize(int(fd), unix.TIOCSWINSZ, &unix.Winsize{Row: uint16(rows), Col: uint16(cols)}) //nolint:gosec // bounded above
	})
}

// shortID is the start of a request's ID, for unit names.
func shortID(id string) string {
	clean := make([]byte, 0, 12)
	for _, c := range []byte(id) {
		if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') {
			clean = append(clean, c)
			if len(clean) == 12 {
				break
			}
		}
	}
	if len(clean) == 0 {
		return "x"
	}
	return string(clean)
}
