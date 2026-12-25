// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/hosting/account"
	"github.com/yacineoualid/innkeeper/internal/hosting/process"
)

// Who holds the apps' ports (ADR-0025, decision 3): web apps', and those of
// container apps (ADR-0026, decision 6). Any user may bind a
// port that is free, such as an app's while it restarts, and the app then
// ends as its port is in use. The edge forwards nothing to another account's
// process, so what is left to do is to give the app its port back.
//
// systemd's SocketBindDeny=, which would stop such a bind, needs systemd's
// BPF framework, which neither Ubuntu 24.04's nor AlmaLinux 9's systemd is
// built with.

const (
	// portRounds is how often take looks for who holds the ports: once
	// to know whom to pause, once to end what they hold, and more where
	// others come meanwhile.
	portRounds = 8
	// portWait is how long the accounts that held a port stay paused, at
	// most, for the app to take it, and portLook how often the agent looks.
	portWait = 30 * time.Second
	portLook = 200 * time.Millisecond
	// thawAfter is when systemd lets a paused account go on should the agent
	// not: longer than take takes.
	thawAfter = 2 * time.Minute
	// holderScan is how long looking through the accounts' processes may
	// take.
	holderScan = 15 * time.Second
	// hiddenLooks is in how many looks, portLook apart, no process of a
	// paused account may show who listens on a port before all of them are
	// ended. One look proves nothing: a socket outlives its process for an
	// instant.
	hiddenLooks = 3
	// endWait is how long a process that was ended may take to be gone.
	endWait = 2 * time.Second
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

// portApp is an app with a port of its own on the server: a web app, or one
// port of a container app's service.
type portApp struct {
	port, uid uint32
	unit      string
	// noBlock starts it without waiting: a service may first wait for
	// others.
	noBlock bool
}

// portKeeper gives apps their ports back from other accounts' processes. Web
// apps and container apps share it.
type portKeeper struct {
	table portTable
	units unitManager
	log   *slog.Logger
	// mu lets only one take run at a time: it lets the accounts that it
	// paused go on, which another one may still need paused.
	mu sync.Mutex
}

func newPortKeeper() *portKeeper {
	return &portKeeper{table: procPorts{root: "/"}, units: systemctlUnits{root: "/"}, log: slog.Default()}
}

// look says who listens on an app's port: the app itself, and others. A
// user of the server's own that does is a problem to report, and is left.
func (k *portKeeper) look(app portApp) (own, others bool, problem string) {
	uids, err := k.table.Listeners(app.port)
	if err != nil {
		k.log.Warn("cannot read who listens on a port", "port", app.port, "error", err)
		return true, false, ""
	}
	for _, uid := range uids {
		switch {
		case uid == app.uid:
			own = true
		case account.CheckUID(uid) != nil:
			return true, false, fmt.Sprintf("the user with UID %d listens on port %d, which is this app's: free the port, or remove the app and add it again for another", uid, app.port)
		default:
			others = true
		}
	}
	return own, others, ""
}

// take gives apps their ports back from other accounts' processes that hold
// them, and says for which apps it did, with what happened. A holder may
// have others ready to take a port as soon as it is free, so everything its
// account runs is paused until the app listens. apps, by any key, are those
// that do not listen on their port, or share it; wanted reports whether one
// is still to run, and started is told of each that is started again.
func (k *portKeeper) take(ctx context.Context, apps map[string]portApp, wanted func(key string) bool, started func(key string)) map[string]string {
	k.mu.Lock()
	defer k.mu.Unlock()
	ports, byPort := map[uint32]bool{}, map[uint32]string{}
	for key, app := range apps {
		ports[app.port], byPort[app.port] = true, key
	}
	paused := map[uint32]bool{}
	defer func() {
		// Also when the agent is being stopped.
		rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		for uid := range paused {
			if err := k.table.Resume(rctx, uid); err != nil {
				k.log.Error("cannot let an account go on; systemd does soon", "uid", uid, "error", err)
			}
		}
	}()
	held := map[string]holder{} // by app
	hidden := map[uint32]int{}  // the looks that found nobody, by port
	for range portRounds {
		hs := k.holders(ctx, apps, ports, byPort)
		if len(hs) == 0 {
			break
		}
		fresh := false
		for _, h := range hs {
			held[byPort[h.Port]] = h
			if !paused[h.UID] {
				paused[h.UID], fresh = true, true
				if err := k.table.Pause(ctx, h.UID); err != nil {
					k.log.Warn("cannot pause an account that holds an app's port", "uid", h.UID, "error", err)
				}
			}
		}
		if fresh {
			continue // paused, nobody takes the port any more: look again
		}
		again := false
		for _, h := range hs {
			if h.PID == 0 {
				if hidden[h.Port]++; hidden[h.Port] < hiddenLooks {
					again = true
					continue
				}
				k.log.Warn("nobody shows who holds an app's port: everything that the account runs is ended", "port", h.Port, "uid", h.UID)
			}
			if err := k.table.End(ctx, h); err != nil {
				k.log.Warn("cannot end a process that holds an app's port", "port", h.Port, "uid", h.UID, "pid", h.PID, "error", err)
			}
		}
		if again {
			select {
			case <-ctx.Done():
			case <-time.After(portLook):
			}
		}
	}

	freed, waiting, again := map[string]string{}, map[string]bool{}, map[string]bool{}
	for _, key := range slices.Sorted(maps.Keys(held)) {
		app, h := apps[key], held[key]
		if !wanted(key) {
			continue // removed or stopped meanwhile
		}
		k.log.Warn("ended another account's process that held an app's port", "port", h.Port, "uid", h.UID, "app", app.unit)
		freed[key] = fmt.Sprintf("the account with UID %d held this app's port %d; the agent ended its process", h.UID, h.Port)
		if uids, err := k.table.Listeners(h.Port); err == nil && slices.Contains(uids, app.uid) {
			continue
		}
		if !again[app.unit] { // one that has several ports starts once
			again[app.unit] = true
			_ = k.units.Systemctl(ctx, "reset-failed", app.unit) // it may have ended too often
			args := []string{"restart", app.unit}
			if app.noBlock {
				args = []string{"restart", "--no-block", app.unit}
			}
			if err := k.units.Systemctl(ctx, args...); err != nil {
				k.log.Error("cannot restart an app", "app", app.unit, "error", err)
				continue
			}
			started(key)
		}
		waiting[key] = true
	}
	k.await(ctx, apps, waiting)
	return freed
}

// holders returns the other accounts' processes that hold the apps' ports.
func (k *portKeeper) holders(ctx context.Context, apps map[string]portApp, ports map[uint32]bool, byPort map[uint32]string) []holder {
	hs, err := k.table.Holders(ctx, ports)
	if err != nil {
		k.log.Warn("cannot look through all of the accounts' processes for the apps' ports", "error", err)
	}
	hs = slices.DeleteFunc(hs, func(h holder) bool { return apps[byPort[h.Port]].uid == h.UID })
	// The kernel names the user of a socket that listens, even one that its
	// processes hide, such as in a message between two of them.
	for key, app := range apps {
		uids, _ := k.table.Listeners(app.port) // look reports errors
		for _, uid := range uids {
			if uid != app.uid && account.CheckUID(uid) == nil &&
				!slices.ContainsFunc(hs, func(h holder) bool { return byPort[h.Port] == key && h.UID == uid }) {
				hs = append(hs, holder{Port: app.port, UID: uid})
			}
		}
	}
	return hs
}

// await waits until the apps listen on their ports, for portWait at most.
// One that ends instead has a problem of its own.
func (k *portKeeper) await(ctx context.Context, apps map[string]portApp, waiting map[string]bool) {
	deadline := time.Now().Add(portWait)
	for first := true; len(waiting) > 0 && time.Now().Before(deadline); first = false {
		for key := range maps.Clone(waiting) {
			app := apps[key]
			uids, err := k.table.Listeners(app.port)
			if err == nil && slices.Contains(uids, app.uid) {
				delete(waiting, key)
				continue
			}
			if first && app.noBlock {
				continue // systemd may not have begun yet
			}
			if st, err := k.units.State(ctx, app.unit); err != nil || st.Active == "failed" || st.Sub == "auto-restart" {
				delete(waiting, key)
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

// webPort is a web app as the portKeeper takes it.
func webPort(spec *agentv1.ProcessSpec) portApp {
	return portApp{port: spec.GetPort(), uid: spec.GetUid(), unit: processUnit(spec)}
}

// takePorts gives web apps their ports back, and has their statuses say so.
func (p *processes) takePorts(ctx context.Context, apps map[string]*agentv1.ProcessSpec) {
	byID := map[string]portApp{}
	for id, spec := range apps {
		byID[id] = webPort(spec)
	}
	freed := p.ports.take(ctx, byID, func(id string) bool {
		spec := p.live()[id]
		return spec != nil && !spec.GetStopped()
	}, p.markStarted)
	for id, msg := range freed {
		if p.setHealth(id, health{reason: "PortTaken", message: msg}) && p.requeue != nil {
			p.requeue(process.Kind, id)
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
	// Until it is gone, its sockets are there and nobody shows them.
	for end := time.Now().Add(endWait); ; {
		n, err := unix.Poll([]unix.PollFd{{Fd: int32(pidfd), Events: unix.POLLIN}}, int(max(0, time.Until(end)).Milliseconds())) //nolint:gosec // a file descriptor
		switch {
		case errors.Is(err, syscall.EINTR):
			continue
		case err != nil:
			return err
		case n == 0:
			return errors.New("it does not end")
		}
		return nil
	}
}

// freezeFile is the switch that pauses everything an account runs.
func freezeFile(uid uint32) string {
	return fmt.Sprintf("/sys/fs/cgroup/user.slice/user-%d.slice/cgroup.freeze", uid)
}

// thawUnit is the timer that lets a paused account go on.
func thawUnit(uid uint32) string { return fmt.Sprintf("innkeeper-thaw-%d", uid) }

// Pause has systemd resume the account later before it pauses it: an agent
// that ends meanwhile must not leave it paused. It returns once the account
// stands still: until then, one process may hand a socket to another, and a
// look at who holds it would find nobody.
func (t procPorts) Pause(ctx context.Context, uid uint32) error {
	unit := thawUnit(uid)
	_ = run(ctx, "systemctl", "stop", unit+".timer") // an earlier agent's
	if err := run(ctx, "systemd-run", "--quiet", "--collect", "--unit="+unit,
		"--on-active="+strconv.Itoa(int(thawAfter.Seconds())), "--timer-property=AccuracySec=1s",
		"/bin/sh", "-c", "echo 0 >"+freezeFile(uid)); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(t.root, freezeFile(uid)), []byte("1"), 0); err != nil { //nolint:gosec // the kernel's file
		return err
	}
	return t.standsStill(ctx, uid)
}

// pauseWait is how long an account may take to stand still.
const pauseWait = 2 * time.Second

func (t procPorts) standsStill(ctx context.Context, uid uint32) error {
	events := filepath.Join(t.root, filepath.Dir(freezeFile(uid)), "cgroup.events")
	for end := time.Now().Add(pauseWait); ; {
		b, err := os.ReadFile(events) //nolint:gosec // the kernel's file
		if err != nil {
			return err
		}
		if strings.Contains(string(b), "frozen 1") {
			return nil
		}
		if time.Now().After(end) {
			return errors.New("it does not stand still")
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(5 * time.Millisecond):
		}
	}
}

func (t procPorts) Resume(ctx context.Context, uid uint32) error {
	err := os.WriteFile(filepath.Join(t.root, freezeFile(uid)), []byte("0"), 0) //nolint:gosec // the kernel's file
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err // systemd's timer tries again
	}
	_ = run(ctx, "systemctl", "stop", thawUnit(uid)+".timer")
	return nil // without its slice, the account runs nothing
}
