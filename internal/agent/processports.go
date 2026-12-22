// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/hosting/account"
	"github.com/yacineoualid/innkeeper/internal/hosting/process"
)

// Who holds the web apps' ports (ADR-0025, decision 3). Any user may bind a
// port that is free, such as an app's while it restarts, and the app then
// ends as its port is in use. The edge forwards nothing to another account's
// process, so what is left to do is to give the app its port back.
//
// systemd's SocketBindDeny=, which would stop such a bind, needs systemd's
// BPF framework, which neither Ubuntu 24.04's nor AlmaLinux 9's systemd is
// built with.

const (
	// portRounds is how often takePorts looks for who holds the ports: once
	// to know whom to pause, once to end what they hold, and more where
	// others come meanwhile.
	portRounds = 8
	// portWait is how long the accounts that held a port stay paused, at
	// most, for the app to take it, and portLook how often the agent looks.
	portWait = 30 * time.Second
	portLook = 200 * time.Millisecond
	// thawAfter is when systemd lets a paused account go on should the agent
	// not: longer than takePorts takes.
	thawAfter = 2 * time.Minute
	// holderScan is how long looking through the accounts' processes may
	// take.
	holderScan = 15 * time.Second
)

// portTable finds who holds TCP ports; tests replace it.
type portTable interface {
	// Listeners returns the users that listen on a port.
	Listeners(port uint32) ([]uint32, error)
	// Holders returns the accounts' processes that have a socket bound to
	// one of the ports, listening or not.
	Holders(ctx context.Context, ports map[uint32]bool) ([]holder, error)
	// End kills a holder's process.
	End(ctx context.Context, h holder) error
	// Pause stops everything an account runs until Resume, or for thawAfter.
	Pause(ctx context.Context, uid uint32) error
	Resume(ctx context.Context, uid uint32) error
}

// holder is a process with a socket bound to a port. A PID of 0 stands for
// everything the account runs, where no process of its shows the socket.
type holder struct {
	Port, UID uint32
	PID       int
}

// checkPort looks at who listens on a web app's port: the app itself, and
// others. A user of the server's own that does is reported, and left.
func (p *processes) checkPort(id string, spec *agentv1.ProcessSpec) (own, others, changed bool) {
	port := spec.GetPort()
	uids, err := p.ports.Listeners(port)
	if err != nil {
		p.log.Warn("cannot read who listens on a port", "port", port, "error", err)
		return true, false, false
	}
	for _, uid := range uids {
		switch {
		case uid == spec.GetUid():
			own = true
		case account.CheckUID(uid) != nil:
			msg := fmt.Sprintf("the user with UID %d listens on port %d, which is this app's: free the port, or remove the app and add it again for another", uid, port)
			return true, false, p.setHealth(id, health{reason: "PortTaken", message: msg})
		default:
			others = true
		}
	}
	return own, others, false
}

// takePorts gives web apps their ports back from other accounts' processes
// that hold them. A holder may have others ready to take a port as soon as
// it is free, so everything its account runs is paused until the app
// listens. apps are those that do not listen on their port, or share it.
func (p *processes) takePorts(ctx context.Context, apps map[string]*agentv1.ProcessSpec) {
	ports, byPort := map[uint32]bool{}, map[uint32]string{}
	for id, spec := range apps {
		ports[spec.GetPort()], byPort[spec.GetPort()] = true, id
	}
	paused := map[uint32]bool{}
	defer func() {
		// Also when the agent is being stopped.
		rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		for uid := range paused {
			if err := p.ports.Resume(rctx, uid); err != nil {
				p.log.Error("cannot let an account go on; systemd does soon", "uid", uid, "error", err)
			}
		}
	}()
	held := map[string]holder{} // by app
	for range portRounds {
		hs := p.portHolders(ctx, apps, ports, byPort)
		if len(hs) == 0 {
			break
		}
		fresh := false
		for _, h := range hs {
			held[byPort[h.Port]] = h
			if !paused[h.UID] {
				paused[h.UID], fresh = true, true
				if err := p.ports.Pause(ctx, h.UID); err != nil {
					p.log.Warn("cannot pause an account that holds an app's port", "uid", h.UID, "error", err)
				}
			}
		}
		if fresh {
			continue // paused, nobody takes the port any more: look again
		}
		for _, h := range hs {
			if err := p.ports.End(ctx, h); err != nil {
				p.log.Warn("cannot end a process that holds an app's port", "port", h.Port, "uid", h.UID, "pid", h.PID, "error", err)
			}
		}
	}

	waiting := map[string]bool{}
	live := p.live()
	for id, h := range held {
		spec := live[id]
		if spec == nil || spec.GetStopped() {
			continue // removed or stopped meanwhile
		}
		p.log.Warn("ended another account's process that held an app's port", "port", h.Port, "uid", h.UID, "app", processUnit(spec))
		msg := fmt.Sprintf("the account with UID %d held this app's port %d; the agent ended its process", h.UID, h.Port)
		if uids, err := p.ports.Listeners(h.Port); err != nil || !slices.Contains(uids, spec.GetUid()) {
			_ = p.units.Systemctl(ctx, "reset-failed", processUnit(spec)) // it may have ended too often
			if err := p.units.Systemctl(ctx, "restart", processUnit(spec)); err != nil {
				p.log.Error("cannot restart a web app", "app", processUnit(spec), "error", err)
			} else {
				p.markStarted(id)
				waiting[id] = true
			}
		}
		if p.setHealth(id, health{reason: "PortTaken", message: msg}) && p.requeue != nil {
			defer p.requeue(process.Kind, id)
		}
	}
	p.awaitPorts(ctx, apps, waiting)
}

// portHolders returns the other accounts' processes that hold the apps'
// ports.
func (p *processes) portHolders(ctx context.Context, apps map[string]*agentv1.ProcessSpec, ports map[uint32]bool, byPort map[uint32]string) []holder {
	hs, err := p.ports.Holders(ctx, ports)
	if err != nil {
		p.log.Warn("cannot look through all of the accounts' processes for the apps' ports", "error", err)
	}
	hs = slices.DeleteFunc(hs, func(h holder) bool { return apps[byPort[h.Port]].GetUid() == h.UID })
	// The kernel names the user of a socket that listens, even one that its
	// processes hide, such as in a message between two of them.
	for id, spec := range apps {
		uids, _ := p.ports.Listeners(spec.GetPort()) // checkPort reports errors
		for _, uid := range uids {
			if uid != spec.GetUid() && account.CheckUID(uid) == nil &&
				!slices.ContainsFunc(hs, func(h holder) bool { return byPort[h.Port] == id && h.UID == uid }) {
				hs = append(hs, holder{Port: spec.GetPort(), UID: uid})
			}
		}
	}
	return hs
}

// awaitPorts waits until the apps listen on their ports, for portWait at
// most. One that ends instead has a problem of its own.
func (p *processes) awaitPorts(ctx context.Context, apps map[string]*agentv1.ProcessSpec, waiting map[string]bool) {
	deadline := time.Now().Add(portWait)
	for len(waiting) > 0 && time.Now().Before(deadline) {
		for id := range maps.Clone(waiting) {
			uids, err := p.ports.Listeners(apps[id].GetPort())
			if err == nil && slices.Contains(uids, apps[id].GetUid()) {
				delete(waiting, id)
				continue
			}
			if st, err := p.units.State(ctx, processUnit(apps[id])); err != nil || st.Active == "failed" || st.Sub == "auto-restart" {
				delete(waiting, id)
			}
		}
		if len(waiting) == 0 {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(portLook):
		}
	}
}

// procPorts reads the kernel's socket tables and the accounts' processes in
// /proc.
type procPorts struct{ root string }

func (t procPorts) Listeners(port uint32) ([]uint32, error) {
	var out []uint32
	for _, f := range []string{"proc/net/tcp", "proc/net/tcp6"} {
		b, err := os.ReadFile(filepath.Join(t.root, f)) //nolint:gosec // fixed paths
		if errors.Is(err, fs.ErrNotExist) {
			continue // no IPv6
		}
		if err != nil {
			return nil, err
		}
		out = append(out, parseListeners(string(b), port)...)
	}
	return out, nil
}

// parseListeners reads /proc/net/tcp's lines: the local address is
// HEXADDR:HEXPORT, state 0A is LISTEN, and the UID is the eighth field.
func parseListeners(table string, port uint32) []uint32 {
	var out []uint32
	for i, line := range strings.Split(table, "\n") {
		f := strings.Fields(line)
		if i == 0 || len(f) < 10 || f[3] != "0A" {
			continue
		}
		_, hexPort, ok := strings.Cut(f[1], ":")
		n, err := strconv.ParseUint(hexPort, 16, 16)
		if !ok || err != nil || uint32(n) != port {
			continue
		}
		if uid, err := strconv.ParseUint(f[7], 10, 32); err == nil {
			out = append(out, uint32(uid))
		}
	}
	return out
}

// Holders looks at the sockets that the accounts' processes hold: a socket
// that is bound to a port keeps it from the app without listening on it, and
// is in none of the kernel's tables. The agent takes a copy of each socket
// to ask it for its address.
func (t procPorts) Holders(ctx context.Context, ports map[uint32]bool) ([]holder, error) {
	ctx, cancel := context.WithTimeout(ctx, holderScan)
	defer cancel()
	procDir := filepath.Join(t.root, "proc")
	entries, err := os.ReadDir(procDir)
	if err != nil {
		return nil, err
	}
	var out []holder
	known := map[string]uint32{} // the port of each socket, 0 for none, by its link
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		fi, err := os.Stat(filepath.Join(procDir, e.Name()))
		if err != nil {
			continue
		}
		uid, ok := fileOwner("", fi)
		if !ok || account.CheckUID(uid) != nil {
			continue
		}
		found, err := boundPorts(ctx, filepath.Join(procDir, e.Name(), "fd"), pid, ports, known)
		for port := range found {
			out = append(out, holder{Port: port, UID: uid, PID: pid})
		}
		if err != nil {
			return out, err
		}
	}
	return out, nil
}

// boundPorts returns which of the ports a process's TCP sockets are bound
// to. A process that ends meanwhile holds none.
func boundPorts(ctx context.Context, fdDir string, pid int, ports map[uint32]bool, known map[string]uint32) (map[uint32]bool, error) {
	dir, err := os.Open(fdDir) //nolint:gosec // a process's folder in /proc
	if err != nil {
		return nil, nil //nolint:nilerr // it ended
	}
	defer func() { _ = dir.Close() }()
	pidfd := -1
	defer func() {
		if pidfd >= 0 {
			_ = unix.Close(pidfd)
		}
	}()
	found := map[uint32]bool{}
	for {
		if err := ctx.Err(); err != nil {
			return found, fmt.Errorf("looking through the accounts' processes took too long: %w", err)
		}
		names, err := dir.Readdirnames(1024)
		if err != nil || len(names) == 0 {
			return found, nil //nolint:nilerr // the end, or the process's
		}
		for _, name := range names {
			link, err := os.Readlink(filepath.Join(fdDir, name))
			if err != nil || !strings.HasPrefix(link, "socket:") {
				continue
			}
			port, ok := known[link]
			if !ok {
				if pidfd < 0 {
					if pidfd, err = unix.PidfdOpen(pid, 0); err != nil {
						return found, nil //nolint:nilerr // it ended
					}
				}
				fd, _ := strconv.Atoi(name)
				port = boundPort(pidfd, fd)
				known[link] = port
			}
			if ports[port] {
				found[port] = true
			}
		}
	}
}

// boundPort returns the port that a process's TCP socket is bound to, or 0.
func boundPort(pidfd, fd int) uint32 {
	s, err := unix.PidfdGetfd(pidfd, fd, 0)
	if err != nil {
		return 0
	}
	defer func() { _ = unix.Close(s) }()
	// Go's servers listen with MPTCP, whose ports are TCP's.
	if proto, err := unix.GetsockoptInt(s, unix.SOL_SOCKET, unix.SO_PROTOCOL); err != nil ||
		(proto != unix.IPPROTO_TCP && proto != unix.IPPROTO_MPTCP) {
		return 0
	}
	sa, err := unix.Getsockname(s)
	if err != nil {
		return 0
	}
	switch a := sa.(type) {
	case *unix.SockaddrInet4:
		return uint32(a.Port) //nolint:gosec // a port
	case *unix.SockaddrInet6:
		return uint32(a.Port) //nolint:gosec // a port
	}
	return 0
}

// End kills an account's process, unless its PID is another's by now, or
// all of its processes.
func (t procPorts) End(ctx context.Context, h holder) error {
	if account.CheckUID(h.UID) != nil {
		return errors.New("only an account's processes are ended")
	}
	if h.PID == 0 {
		return run(ctx, "systemctl", "kill", "--signal=KILL", fmt.Sprintf("user-%d.slice", h.UID))
	}
	pidfd, err := unix.PidfdOpen(h.PID, 0)
	if errors.Is(err, syscall.ESRCH) {
		return nil
	}
	if err != nil {
		return err
	}
	defer func() { _ = unix.Close(pidfd) }()
	fi, err := os.Stat(filepath.Join(t.root, "proc", strconv.Itoa(h.PID)))
	if err != nil {
		return nil //nolint:nilerr // it ended
	}
	if uid, ok := fileOwner("", fi); !ok || uid != h.UID {
		return nil
	}
	if err := unix.PidfdSendSignal(pidfd, unix.SIGKILL, nil, 0); err != nil && !errors.Is(err, syscall.ESRCH) {
		return err
	}
	return nil
}

// freezeFile is the switch that pauses everything an account runs.
func freezeFile(uid uint32) string {
	return fmt.Sprintf("/sys/fs/cgroup/user.slice/user-%d.slice/cgroup.freeze", uid)
}

// thawUnit is the timer that lets a paused account go on.
func thawUnit(uid uint32) string { return fmt.Sprintf("innkeeper-thaw-%d", uid) }

// Pause has systemd resume the account later before it pauses it: an agent
// that ends meanwhile must not leave it paused.
func (t procPorts) Pause(ctx context.Context, uid uint32) error {
	unit := thawUnit(uid)
	_ = run(ctx, "systemctl", "stop", unit+".timer") // an earlier agent's
	if err := run(ctx, "systemd-run", "--quiet", "--collect", "--unit="+unit,
		"--on-active="+strconv.Itoa(int(thawAfter.Seconds())), "--timer-property=AccuracySec=1s",
		"/bin/sh", "-c", "echo 0 >"+freezeFile(uid)); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(t.root, freezeFile(uid)), []byte("1"), 0) //nolint:gosec // the kernel's file
}

func (t procPorts) Resume(ctx context.Context, uid uint32) error {
	err := os.WriteFile(filepath.Join(t.root, freezeFile(uid)), []byte("0"), 0) //nolint:gosec // the kernel's file
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err // systemd's timer tries again
	}
	_ = run(ctx, "systemctl", "stop", thawUnit(uid)+".timer")
	return nil // without its slice, the account runs nothing
}
