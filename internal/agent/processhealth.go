// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/hosting/account"
	"github.com/yacineoualid/innkeeper/internal/hosting/process"
)

const (
	// healthInterval is how often the processes are checked (ADR-0025,
	// decision 7), and healthTimeout how long one web app's check may take.
	healthInterval = 30 * time.Second
	healthTimeout  = 5 * time.Second
	// healthFailures is how many checks fail in a row before a web app
	// shows Degraded and is restarted.
	healthFailures = 3
	// runtimeCheck is how often the agent looks at whether a Node.js line
	// is due for a check, and runtimeInterval how often each is checked
	// for a new release (ADR-0025, decision 5).
	runtimeCheck    = time.Hour
	runtimeInterval = 24 * time.Hour
)

// background checks the processes every healthInterval.
func (p *processes) background(ctx context.Context) {
	if !p.isRoot() || !p.units.Running() {
		return
	}
	t := time.NewTicker(healthInterval)
	defer t.Stop()
	updates := time.NewTicker(runtimeCheck)
	defer updates.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			p.checkAll(ctx)
		case <-updates.C:
			p.updateRuntimes(ctx)
		}
	}
}

// updateRuntimes moves each Node.js line that processes use to its newest
// release, once a day, and restarts the web apps and workers on a line that
// moved; a scheduled job's next run uses it. The release they ran stays
// until the line moves again.
func (p *processes) updateRuntimes(ctx context.Context) {
	byLine := map[string][]*agentv1.ProcessSpec{}
	for _, spec := range p.live() {
		if line, ok := strings.CutPrefix(spec.GetRuntime(), "node-"); ok && !spec.GetStopped() {
			byLine[line] = append(byLine[line], spec)
		}
	}
	for line, specs := range byLine {
		p.mu.Lock()
		due := p.now().Sub(p.checked[line]) >= runtimeInterval
		if due {
			if p.checked == nil {
				p.checked = map[string]time.Time{}
			}
			p.checked[line] = p.now()
		}
		p.mu.Unlock()
		if !due {
			continue
		}
		moved, err := p.runtimes.UpdateNode(ctx, line)
		if err != nil {
			p.log.Warn("cannot check Node.js for a new release", "line", line, "error", err)
			continue
		}
		if !moved {
			continue
		}
		p.log.Info("Node.js moved to its newest release; restarting its processes", "line", line, "processes", len(specs))
		for _, spec := range specs {
			if spec.GetKind() == process.KindScheduled {
				continue
			}
			if err := p.units.Systemctl(ctx, "restart", processUnit(spec)); err != nil {
				p.log.Error("cannot restart a process on the new Node.js", "process", processUnit(spec), "error", err)
			}
		}
	}
}

// checkAll checks every process the agent runs. One whose unit changed
// state, or whose checks found something new, is applied again, so that its
// status shows it. Web apps are asked for their health and their ports for
// who listens on them. The rule on the ports is loaded again if it went, as
// when nftables's own service empties the rule set.
func (p *processes) checkAll(ctx context.Context) {
	web := false
	for id, spec := range p.live() {
		if spec.GetStopped() {
			continue
		}
		unit := processUnit(spec)
		if spec.GetKind() == process.KindScheduled {
			unit = processTimer(spec)
		}
		st, err := p.units.State(ctx, unit)
		if err != nil {
			p.log.Warn("cannot read a process's state", "process", unit, "error", err)
			continue
		}
		state := st.Active + "/" + st.Sub
		if spec.GetKind() == process.KindScheduled {
			state = st.Active // Sub changes with every run
		}
		changed := p.see(id, state)
		if spec.GetKind() == process.KindWeb {
			web = true
			if st.Active == "active" && p.checkWeb(ctx, id, spec) {
				changed = true
			}
		}
		if changed && p.requeue != nil {
			p.requeue(process.Kind, id)
		}
	}
	if web && !p.guardLoaded(ctx) {
		p.log.Warn("the rule on the apps' ports was gone; loading it again")
		if err := p.units.Systemctl(ctx, "reload-or-restart", AppsFirewallUnit); err != nil {
			p.log.Error("cannot load the rule on the apps' ports", "error", err)
		}
	}
}

// see records a process's unit state and reports whether it changed since
// the last check; the first is not a change, as Apply reported it.
func (p *processes) see(id, state string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.seen == nil {
		p.seen = map[string]string{}
	}
	old, ok := p.seen[id]
	p.seen[id] = state
	return ok && old != state
}

// checkWeb checks a running web app and reports whether what its status
// should show changed.
//
// Its port first: another account's process listening on it would get the
// app's requests once its connection is allowed, so the agent ends it and
// restarts the app, which takes its port back. systemd's SocketBindDeny=,
// which would stop such a process from binding the port at all, needs
// systemd's BPF framework, which neither Ubuntu 24.04's nor AlmaLinux 9's
// systemd is built with.
func (p *processes) checkWeb(ctx context.Context, id string, spec *agentv1.ProcessSpec) bool {
	port, uid := spec.GetPort(), spec.GetUid()
	ls, err := p.ports.Listeners(port)
	if err != nil {
		p.log.Warn("cannot read who listens on a port", "port", port, "error", err)
		return false
	}
	own, other := false, -1
	for i, l := range ls {
		if l.UID == uid {
			own = true
		} else if other < 0 {
			other = i
		}
	}
	if other >= 0 {
		l := ls[other]
		var msg string
		if account.CheckUID(l.UID) != nil {
			// The server's own user: the agent leaves it.
			msg = fmt.Sprintf("the user with UID %d listens on port %d, which is this app's: free the port, or remove the app and add it again for another", l.UID, port)
		} else if err := p.ports.End(l); err != nil {
			msg = fmt.Sprintf("the account with UID %d listens on this app's port %d, and the agent could not end its process: %v", l.UID, port, err)
		} else {
			msg = fmt.Sprintf("the account with UID %d was listening on this app's port %d; the agent ended its process", l.UID, port)
			p.log.Warn("ended another account's process that listened on an app's port", "port", port, "uid", l.UID, "app", processUnit(spec))
			if !own {
				_ = p.units.Systemctl(ctx, "restart", processUnit(spec))
			}
		}
		return p.setHealth(id, health{reason: "PortTaken", message: msg})
	}
	cctx, cancel := context.WithTimeout(ctx, healthTimeout)
	err = p.probe(cctx, port, spec.GetHealthPath())
	cancel()
	if err == nil {
		return p.setHealth(id, health{})
	}
	return p.failCheck(ctx, id, spec, err)
}

// setHealth records a check's result; a passing check clears the count of
// failures. It reports whether the problem shown changed.
func (p *processes) setHealth(id string, h health) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.health == nil {
		p.health = map[string]*health{}
	}
	old := p.health[id]
	if old == nil {
		old = &health{}
	}
	changed := old.reason != h.reason || old.message != h.message
	p.health[id] = &h
	return changed
}

// failCheck counts a failed check; at healthFailures in a row, the app
// shows Degraded and is restarted. It reports whether the problem shown
// changed.
func (p *processes) failCheck(ctx context.Context, id string, spec *agentv1.ProcessSpec, cause error) bool {
	p.mu.Lock()
	if p.health == nil {
		p.health = map[string]*health{}
	}
	h := p.health[id]
	if h == nil {
		h = &health{}
		p.health[id] = h
	}
	h.failures++
	restart := h.failures >= healthFailures
	changed := false
	if restart {
		msg := fmt.Sprintf("its health check failed %d times in a row, so the agent restarted it: %v", healthFailures, cause)
		changed = h.reason != "HealthCheckFailing" || h.message != msg
		h.failures, h.reason, h.message = 0, "HealthCheckFailing", msg
	}
	p.mu.Unlock()
	if restart {
		p.log.Warn("restarting a web app that fails its health check", "app", processUnit(spec), "error", cause)
		if err := p.units.Systemctl(ctx, "restart", processUnit(spec)); err != nil {
			p.log.Error("cannot restart a web app", "app", processUnit(spec), "error", err)
		}
	}
	return changed
}

// guardLoaded reports whether the rule on the apps' ports is loaded.
func (p *processes) guardLoaded(ctx context.Context) bool {
	if p.guardCheck != nil {
		return p.guardCheck(ctx)
	}
	return run(ctx, nftProgram, "list", "table", "inet", appsTable) == nil
}

// healthClient asks web apps for their health path: straight to the app,
// whatever proxy the agent's environment names, and without following
// redirects, which count as an answer.
var healthClient = &http.Client{
	Transport: &http.Transport{Proxy: nil, DisableKeepAlives: true},
	CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

// probeApp checks a web app over loopback: its health path must answer
// with a status below 400; without one, its port must take connections.
func probeApp(ctx context.Context, port uint32, path string) error {
	addr := net.JoinHostPort("127.0.0.1", strconv.FormatUint(uint64(port), 10))
	if path == "" {
		var d net.Dialer
		c, err := d.DialContext(ctx, "tcp", addr)
		if err != nil {
			return fmt.Errorf("nothing answers on %s: the app must listen on the port in $PORT, at the address in $HOST", addr)
		}
		return c.Close()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+addr+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "innkeeper-agent health check")
	resp, err := healthClient.Do(req)
	if err != nil {
		return fmt.Errorf("GET %s did not answer: %w", path, errors.Unwrap(err))
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode >= http.StatusBadRequest {
		return fmt.Errorf("GET %s answered %s", path, resp.Status)
	}
	return nil
}

// listener is a socket listening on a TCP port.
type listener struct {
	UID   uint32
	Inode uint64
}

// portTable finds who listens on a port, and ends it; tests replace it.
type portTable interface {
	Listeners(port uint32) ([]listener, error)
	// End kills the processes that hold the socket.
	End(l listener) error
}

// procPorts reads the kernel's socket tables in /proc.
type procPorts struct {
	root string
	// kill sends SIGKILL; tests replace it.
	kill func(pid int) error
}

func (t procPorts) Listeners(port uint32) ([]listener, error) {
	var out []listener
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
// HEXADDR:HEXPORT, state 0A is LISTEN, then the UID and the inode.
func parseListeners(table string, port uint32) []listener {
	var out []listener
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
		uid, err1 := strconv.ParseUint(f[7], 10, 32)
		inode, err2 := strconv.ParseUint(f[9], 10, 64)
		if err1 == nil && err2 == nil {
			out = append(out, listener{UID: uint32(uid), Inode: inode})
		}
	}
	return out
}

// End kills the listener's user's processes that hold its socket.
func (t procPorts) End(l listener) error {
	if account.CheckUID(l.UID) != nil {
		return errors.New("only an account's processes are ended")
	}
	kill := t.kill
	if kill == nil {
		kill = func(pid int) error { return syscall.Kill(pid, syscall.SIGKILL) }
	}
	target := "socket:[" + strconv.FormatUint(l.Inode, 10) + "]"
	procDir := filepath.Join(t.root, "proc")
	entries, err := os.ReadDir(procDir)
	if err != nil {
		return err
	}
	ended := 0
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		dir := filepath.Join(procDir, e.Name())
		if fi, err := os.Stat(dir); err != nil || !ownedBy(fi, l.UID) {
			continue
		}
		fds, err := os.ReadDir(filepath.Join(dir, "fd"))
		if err != nil {
			continue
		}
		for _, fd := range fds {
			if link, err := os.Readlink(filepath.Join(dir, "fd", fd.Name())); err == nil && link == target {
				if err := kill(pid); err == nil {
					ended++
				}
				break
			}
		}
	}
	if ended == 0 {
		return errors.New("no process of its holds the socket any more")
	}
	return nil
}

// ownedBy reports whether a /proc entry belongs to uid.
func ownedBy(fi fs.FileInfo, uid uint32) bool {
	owner, ok := fileOwner("", fi)
	return ok && owner == uid
}
