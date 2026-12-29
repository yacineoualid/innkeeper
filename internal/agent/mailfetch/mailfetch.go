// SPDX-License-Identifier: AGPL-3.0-only

// Package mailfetch has Dovecot make an image of a mailbox on another server, over IMAP
// (ADR-0061, decisions 13 and 19 to 22). Whatever that server says is hostile. So
// Dovecot runs in a sandbox without a network, as the project's mail user, and sees
// nothing of this server but the image. The connection is opened out here, where it is
// decided to where it may lead, and passed in.
package mailfetch

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/yacineoualid/innkeeper/internal/agent/dump"
	"github.com/yacineoualid/innkeeper/internal/agent/sysfile"
	"github.com/yacineoualid/innkeeper/internal/inside"
)

// Task is what is fetched, and from where.
type Task struct {
	Host     string `json:"host"`
	Port     uint16 `json:"port"`
	User     string `json:"user"`
	Password string `json:"password"`
	// Roots are authorities whose certificates count, instead of the system's: for
	// tests.
	Roots []byte `json:"roots,omitempty"`
}

// The ports of IMAP: encrypted from the first byte on, and with STARTTLS.
const (
	portTLS      = 993
	portSTARTTLS = 143
)

const (
	// Longest is how long a fetch may take, and quiet how long nothing may come.
	Longest = 12 * time.Hour
	quiet   = 10 * time.Minute
	// maxConnections is how many Dovecot may have at once. It needs one.
	maxConnections = 4
	// runDir has a folder for each fetch while it goes on. No password is ever in it.
	runDir = "run/innkeeper/mail-fetch"
	// unit begins the names of the sandboxes.
	unit = "innkeeper-mail-fetch-"
)

// Check reports why something cannot be fetched.
func (t Task) Check() error {
	host := strings.TrimSuffix(t.Host, ".")
	switch {
	case t.Port != portTLS && t.Port != portSTARTTLS:
		return fmt.Errorf("the port has to be %d, or %d with STARTTLS", portTLS, portSTARTTLS)
	case host == "" || len(host) > 253 || strings.ContainsAny(host, "/:@%\"\\ ") || !printable(host):
		return errors.New("the server's name is not valid")
	case t.User == "" || len(t.User) > 320 || !printable(t.User):
		return errors.New("the user name is not valid")
	case t.Password == "" || len(t.Password) > 1024 || !printable(t.Password):
		return errors.New("the password is not valid")
	}
	return nil
}

func printable(s string) bool {
	return strings.ToValidUTF8(s, "") == s && !strings.ContainsFunc(s, func(r rune) bool { return r < ' ' || r == 0x7f })
}

// Fetcher does fetches on a server.
type Fetcher struct {
	// Root is where the file system starts: "/" on a server.
	Root string
	// Resolve finds the addresses of a name, Dial connects to one, and Own returns
	// those of this server. Nil means the system's.
	Resolve func(ctx context.Context, host string) ([]netip.Addr, error)
	Dial    func(ctx context.Context, to netip.AddrPort) (net.Conn, error)
	Own     func() ([]netip.Addr, error)
	// Run runs the part in the sandbox, which gets the task on its input. The folder way
	// has the way out. Nil runs it.
	Run func(ctx context.Context, name string, task []byte, way, image string, uid uint32) error
}

// Fetch brings the image of a mailbox up to date. The folder image is the mail user's.
// read hears how many bytes came. An error is for people.
func (f *Fetcher) Fetch(ctx context.Context, t Task, image string, uid uint32, read func(bytes uint64)) error {
	if err := t.Check(); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, Longest)
	defer cancel()
	to, first, err := f.reach(ctx, t)
	if err != nil {
		return err
	}
	w := &way{to: to, dial: f.dial, read: read}
	w.first.Store(&first)
	defer w.close()

	name := strings.ToLower(rand.Text()[:16])
	dir := filepath.Join(f.Root, runDir, name)
	out := filepath.Join(dir, "way")
	task, err := json.Marshal(t) //nolint:gosec // it goes into the sandbox, and nowhere else
	if err != nil {
		return err
	}
	if err := errors.Join(sysfile.MkdirAll(filepath.Dir(filepath.Dir(dir))), os.MkdirAll(dir, 0o700)); err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	// The sandbox's user has to get through, whatever the agent's umask is. The folder
	// above is root's alone.
	if err := errors.Join(os.Mkdir(out, 0o711), os.Chmod(out, 0o711)); err != nil { //nolint:gosec // as above
		return err
	}
	ln, err := (&net.ListenConfig{}).Listen(ctx, "unix", filepath.Join(out, wayName))
	if err != nil {
		return err
	}
	defer func() { _ = ln.Close() }()
	if err := os.Chmod(filepath.Join(out, wayName), 0o666); err != nil { //nolint:gosec // as above: only the sandbox sees it
		return err
	}
	go w.open(ctx, ln)
	run := f.Run
	if run == nil {
		run = inSandbox
	}
	err = run(ctx, unit+name, task, out, image, uid)
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return fmt.Errorf("it took more than %d hours. What came so far is here, and the next time goes on from there", int(Longest.Hours()))
	}
	return err
}

// Sweep ends the fetches of an agent that was cut short, and removes what they left.
func (f *Fetcher) Sweep(ctx context.Context) error {
	dir := filepath.Join(f.Root, runDir)
	if _, err := os.Stat(dir); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	err := exec.CommandContext(ctx, "/usr/bin/systemctl", "stop", unit+"*.service").Run()
	return errors.Join(err, os.RemoveAll(dir))
}

// reach looks the server up once, and returns the first of its addresses that answers,
// with a connection to it.
func (f *Fetcher) reach(ctx context.Context, t Task) (netip.AddrPort, net.Conn, error) {
	var none netip.AddrPort
	resolve := f.Resolve
	if resolve == nil {
		resolve = func(ctx context.Context, host string) ([]netip.Addr, error) {
			return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
		}
	}
	ask, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	all, err := resolve(ask, t.Host)
	if err != nil || len(all) == 0 {
		return none, nil, fmt.Errorf("there is no server %s: look whether the name is right", t.Host)
	}
	own := f.Own
	if own == nil {
		own = ownAddresses
	}
	mine, err := own()
	if err != nil {
		return none, nil, err
	}
	all = slices.DeleteFunc(slices.Clone(all), func(a netip.Addr) bool {
		return !inside.Outside(a) || slices.Contains(mine, inside.Reached(a))
	})
	if len(all) == 0 {
		return none, nil, fmt.Errorf("%s does not lead to a server on the internet, but into a private network, or here", t.Host)
	}
	for _, a := range all[:min(len(all), 6)] {
		to := netip.AddrPortFrom(a.Unmap(), t.Port)
		if c, err := f.dial(ctx, to); err == nil {
			return to, c, nil
		}
	}
	return none, nil, fmt.Errorf("%s does not answer at port %d", t.Host, t.Port)
}

func (f *Fetcher) dial(ctx context.Context, to netip.AddrPort) (net.Conn, error) {
	if f.Dial != nil {
		return f.Dial(ctx, to)
	}
	return (&net.Dialer{Timeout: 15 * time.Second}).DialContext(ctx, "tcp", to.String())
}

func ownAddresses() ([]netip.Addr, error) {
	all, err := net.InterfaceAddrs()
	if err != nil {
		return nil, err
	}
	var out []netip.Addr
	for _, a := range all {
		if n, ok := a.(*net.IPNet); ok {
			if ip, ok := netip.AddrFromSlice(n.IP); ok {
				out = append(out, ip.Unmap())
			}
		}
	}
	return out, nil
}

// way is how the sandbox reaches the one address that it may.
type way struct {
	to    netip.AddrPort
	dial  func(ctx context.Context, to netip.AddrPort) (net.Conn, error)
	read  func(bytes uint64)
	first atomic.Pointer[net.Conn]
	bytes atomic.Uint64
}

// next is a connection to the server.
func (w *way) next(ctx context.Context) (net.Conn, error) {
	if c := w.first.Swap(nil); c != nil {
		return *c, nil
	}
	return w.dial(ctx, w.to)
}

func (w *way) close() {
	if c := w.first.Swap(nil); c != nil {
		_ = (*c).Close()
	}
}

func (w *way) open(ctx context.Context, ln net.Listener) {
	places := make(chan struct{}, maxConnections)
	var wg sync.WaitGroup
	defer wg.Wait()
	for {
		in, err := ln.Accept()
		if err != nil {
			return
		}
		select {
		case places <- struct{}{}:
		default:
			_ = in.Close()
			continue
		}
		wg.Go(func() {
			defer func() { <-places }()
			out, err := w.next(ctx)
			if err != nil {
				_ = in.Close()
				return
			}
			stop := context.AfterFunc(ctx, func() { _ = out.Close() })
			defer stop()
			join(in, &counted{Conn: out, w: w})
		})
	}
}

// counted is a connection that ends when nothing comes any more, and whose bytes are
// counted.
type counted struct {
	net.Conn
	w *way
}

func (c *counted) Read(b []byte) (int, error) {
	if err := c.SetReadDeadline(time.Now().Add(quiet)); err != nil {
		return 0, err
	}
	n, err := c.Conn.Read(b)
	if n > 0 && c.w.read != nil {
		c.w.read(c.w.bytes.Add(uint64(n)))
	}
	return n, err
}

func (c *counted) Write(b []byte) (int, error) {
	if err := c.SetWriteDeadline(time.Now().Add(quiet)); err != nil {
		return 0, err
	}
	return c.Conn.Write(b)
}

// inSandbox runs `innkeeperd mail-fetch`.
func inSandbox(ctx context.Context, name string, task []byte, way, image string, uid uint32) error {
	args := []string{"--quiet", "--pipe", "--wait", "--collect", "--service-type=exec", "--unit=" + name, "--description=Innkeeper: fetching mail from another server"}
	for _, p := range properties(way, image) {
		args = append(args, "--property="+p)
	}
	cmd := exec.CommandContext(ctx, "/usr/bin/systemd-run", append(args, "--", "/usr/bin/innkeeperd", "mail-fetch", strconv.FormatUint(uint64(uid), 10))...) //nolint:gosec // no shell, and the names are ours
	cmd.Dir, cmd.Env = "/", []string{"PATH=/usr/bin:/bin", "LANG=C.UTF-8"}
	// systemd-run only watches the service.
	cmd.Cancel = func() error {
		stop, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
		defer cancel()
		_ = exec.CommandContext(stop, "/usr/bin/systemctl", "stop", name+".service").Run() //nolint:gosec // our own unit
		return cmd.Process.Kill()
	}
	cmd.WaitDelay = 10 * time.Second
	stderr := &dump.Tail{}
	cmd.Stdin, cmd.Stderr = bytes.NewReader(task), stderr
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if said := strings.TrimPrefix(strings.TrimSpace(stderr.String()), "innkeeperd: "); said != "" {
			return errors.New(short(said))
		}
		return fmt.Errorf("the fetch ended by itself: %w", err)
	}
	return nil
}

// properties are the sandbox's. It sees programs, their libraries, the authorities for
// certificates, and the image.
func properties(way, image string) []string {
	return []string{
		// See become.
		"CapabilityBoundingSet=CAP_SETUID CAP_SETGID", "NoNewPrivileges=yes",
		"PrivateNetwork=yes", "RestrictAddressFamilies=AF_INET AF_UNIX",
		"TemporaryFileSystem=/:ro", "BindReadOnlyPaths=/usr",
		"BindReadOnlyPaths=-/lib -/lib64 -/bin -/etc/ld.so.cache -/etc/passwd -/etc/group -/etc/nsswitch.conf -/etc/localtime -/etc/ssl -/etc/pki -/etc/crypto-policies",
		"BindPaths=" + image + ":" + insideImage + ":norbind", "BindPaths=" + way + ":" + insideWay + ":norbind",
		"PrivateTmp=yes", "WorkingDirectory=/tmp",
		"Nice=10", "OOMScoreAdjust=900", "OOMPolicy=stop", "MemoryMax=1G", "TasksMax=64", "UMask=0077", "PrivateDevices=yes", "ProtectProc=invisible", "ProcSubset=pid", "ProtectClock=yes",
		"ProtectControlGroups=yes", "ProtectHostname=yes", "ProtectKernelLogs=yes", "ProtectKernelModules=yes", "ProtectKernelTunables=yes",
		"RestrictNamespaces=yes", "RestrictRealtime=yes", "RestrictSUIDSGID=yes", "LockPersonality=yes", "MemoryDenyWriteExecute=yes",
		"SystemCallArchitectures=native", "SystemCallFilter=@system-service", "SystemCallErrorNumber=EPERM",
		// As in backup.readProperties.
		"SELinuxContext=system_u:system_r:unconfined_service_t:s0",
		fmt.Sprintf("RuntimeMaxSec=%d", int(Longest.Seconds())), "TimeoutStopSec=30",
	}
}
