// SPDX-License-Identifier: AGPL-3.0-only

// Package powerdns is the name server of a node with the role "dns" (ADR-0036):
// PowerDNS from its makers' packages, with its zones in files of its own. All of
// them can be made again at any time from what the control plane has.
package powerdns

import (
	"bytes"
	"context"
	"crypto/rand"
	_ "embed" // the key of PowerDNS's packages
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/yacineoualid/innkeeper/internal/agent/sysfile"
)

// Series is the series of PowerDNS that Innkeeper installs.
const Series = "51"

// Service is PowerDNS's systemd unit, on both systems.
const Service = "pdns.service"

const (
	binary = "/usr/sbin/pdns_server"
	// socket is where PowerDNS takes orders. PowerDNS lets everybody at it who
	// gets into its folder, which are root and PowerDNS only: see dropIn.
	socket  = "/run/pdns/api.sock"
	dataDir = "/var/lib/pdns"
)

// signingKey is the key of repo.powerdns.com's packages of series 4.9 and later:
// 9FAAA5577E8FCF62093D036C1B0C6205FD380FBB, "PowerDNS Release Signing Key",
// fetched from https://repo.powerdns.com/FD380FBB-pub.asc on 2026-12-25.
//
//go:embed keys/powerdns.asc
var signingKey []byte

// Runner runs a program and waits for it; webstack.ExecRunner is one.
type Runner interface {
	Run(ctx context.Context, env []string, name string, args ...string) error
}

// OS is the node's operating system, from /etc/os-release.
type OS struct {
	ID        string
	IDLike    []string
	VersionID string
	Codename  string
}

// layout is where a family of systems keeps PowerDNS.
type layout struct {
	packages []string
	confFile string
	files    map[string]string // of the repository
	keyFile  string
	apt      bool
}

const header = "# Written by innkeeper-agent (ADR-0036); changes here are overwritten.\n"

func layoutOf(o OS) (layout, error) {
	switch {
	case o.ID == "ubuntu":
		if o.Codename == "" {
			return layout{}, errors.New("/etc/os-release names no VERSION_CODENAME")
		}
		const key = "/etc/apt/keyrings/innkeeper-powerdns.asc"
		return layout{
			packages: []string{"pdns-server", "pdns-backend-lmdb"}, confFile: "/etc/powerdns/pdns.conf", keyFile: key, apt: true,
			files: map[string]string{
				"/etc/apt/sources.list.d/innkeeper-powerdns.sources": header + `Types: deb
URIs: https://repo.powerdns.com/ubuntu
Suites: ` + o.Codename + `-auth-` + Series + `
Components: main
Signed-By: ` + key + "\n",
				// Ubuntu's own packages have the same names.
				"/etc/apt/preferences.d/innkeeper-powerdns": header + `Package: pdns-*
Pin: origin repo.powerdns.com
Pin-Priority: 600
`,
			},
		}, nil
	case o.ID == "almalinux" || o.ID == "rocky" || o.ID == "rhel" || slices.Contains(o.IDLike, "rhel"):
		if major, _, _ := strings.Cut(o.VersionID, "."); major != "9" {
			return layout{}, fmt.Errorf("a name server needs Enterprise Linux 9, not %s", o.VersionID)
		}
		const key = "/etc/pki/rpm-gpg/RPM-GPG-KEY-innkeeper-powerdns"
		return layout{
			packages: []string{"pdns", "pdns-backend-lmdb"}, confFile: "/etc/pdns/pdns.conf", keyFile: key,
			files: map[string]string{
				// EPEL has packages of the same names.
				"/etc/yum.repos.d/innkeeper-powerdns.repo": header + `[innkeeper-powerdns]
name=PowerDNS ` + Series + ` for Enterprise Linux 9 (for Innkeeper)
baseurl=https://repo.powerdns.com/el/$basearch/$releasever/auth-` + Series + `
enabled=1
priority=90
gpgcheck=1
gpgkey=file://` + key + `
module_hotfixes=1
includepkgs=pdns*
`,
			},
		}, nil
	}
	return layout{}, fmt.Errorf("a name server is not supported on %s %s yet", o.ID, o.VersionID)
}

// dropIn adds to the service file of PowerDNS's makers, which locks it in well
// already. Its folder in /run has the socket, which only root may use besides.
const (
	dropInFile = "/etc/systemd/system/" + Service + ".d/50-innkeeper.conf"
	dropIn     = header + `[Service]
RuntimeDirectoryMode=0750
StateDirectory=pdns
StateDirectoryMode=0750
UMask=0077
`
)

// conf is PowerDNS's settings.
func conf(key string, addresses []netip.Addr) string {
	var list []string
	for _, a := range addresses {
		list = append(list, a.String())
	}
	return header + `launch=lmdb
lmdb-filename=` + dataDir + `/innkeeper.lmdb

# The server's own addresses, by name: others may answer at the rest, such as
# systemd-resolved at 127.0.0.53. One that comes a moment later, as from DHCP, is
# no reason not to start.
local-address=` + strings.Join(list, ",") + `
non-local-bind=yes

# Whoever is over the limit over UDP comes back over TCP. The makers' 20
# connections for all would be taken quickly.
max-tcp-connections=500
max-tcp-connections-per-client=20

# Name servers elsewhere copy zones with a key only, and only they hear of
# changes: not everybody whose name is in a zone.
allow-axfr-ips=
only-notify=
primary=yes

# The agent brings the zones over a socket that only root reaches.
api=yes
api-key=` + key + `
webserver=yes
webserver-address=` + socket + `
webserver-loglevel=none

# The version numbers of zones are Innkeeper's.
default-soa-edit=
default-soa-edit-signed=INCREMENT-WEEKS

# Whoever asks need not know which version this is, and neither do its makers:
# fixes come with the system's updates.
version-string=anonymous
security-poll-suffix=
loglevel=4
`
}

const (
	reloadUnit = "reload-pdns-unit"
	restart    = "restart-pdns"
)

// Server installs PowerDNS and brings zones to it.
type Server struct {
	// Root is where the file system starts: "/" on a server, a temporary
	// directory in tests.
	Root string
	OS   OS
	Run  Runner
	// Addresses returns the node's own addresses; nil asks the kernel.
	Addresses func() ([]netip.Addr, error)
	// Free says why nobody can answer questions at an address, or nil; nil tries.
	Free func(ctx context.Context, a netip.Addr) error
	// API sends PowerDNS a request; nil means over its socket.
	API func(ctx context.Context, method, path string, body, into any) error
	// Wait is how long Ensure waits for PowerDNS to answer after starting it; zero
	// means 20 seconds.
	Wait time.Duration

	mu    sync.Mutex
	ready atomic.Bool
	// keys are the secrets of those who copy zones that PowerDNS has, by name.
	keys sync.Map
}

// New returns the Server for a real server.
func New(o OS, run Runner) *Server { return &Server{Root: "/", OS: o, Run: run} }

func (s *Server) path(p string) string { return filepath.Join(s.Root, p) }

// Installed reports whether PowerDNS is on the server.
func (s *Server) Installed() bool {
	_, err := os.Stat(s.path(binary))
	return err == nil
}

// Ensure makes sure that PowerDNS is installed, has its settings and runs. After
// it succeeded once in this process, it does nothing until a request fails or
// Changed says that the node has other addresses.
func (s *Server) Ensure(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ready.Load() {
		return nil
	}
	lay, err := layoutOf(s.OS)
	if err != nil {
		return err
	}
	addresses, err := s.addresses()
	if err != nil {
		return err
	}
	todo := sysfile.Todo(s.path(sysfile.TodoDir))
	if _, err := todo.Change(s.path(dropInFile), []byte(dropIn), 0o644, reloadUnit, restart); err != nil {
		return err
	}
	if !s.Installed() {
		if err := s.nobodyElse(ctx, addresses); err != nil {
			return err
		}
		if err := s.install(ctx, lay); err != nil {
			return err
		}
	}
	key, err := s.key(lay.confFile)
	if err != nil {
		return err
	}
	if err := s.settings(ctx, todo, lay.confFile, conf(key, addresses)); err != nil {
		return err
	}
	if todo.Has(reloadUnit) {
		if err := s.Run.Run(ctx, nil, "systemctl", "daemon-reload"); err != nil {
			return err
		}
		if err := todo.Done(reloadUnit); err != nil {
			return err
		}
	}
	if err := s.Run.Run(ctx, nil, "systemctl", "enable", Service); err != nil {
		return err
	}
	do := "start"
	if todo.Has(restart) {
		do = "restart"
	}
	if err := s.Run.Run(ctx, nil, "systemctl", do, Service); err != nil {
		if other := s.nobodyElse(ctx, addresses); other != nil {
			return other
		}
		return err
	}
	if err := todo.Done(restart); err != nil {
		return err
	}
	if err := s.waitReady(ctx); err != nil {
		return err
	}
	s.ready.Store(true)
	return nil
}

// Stop turns PowerDNS off, when the last zone is gone.
func (s *Server) Stop(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.Installed() {
		return nil
	}
	s.ready.Store(false)
	return s.Run.Run(ctx, nil, "systemctl", "disable", "--now", Service)
}

func (s *Server) install(ctx context.Context, lay layout) error {
	files := map[string]string{lay.keyFile: string(signingKey)}
	for p, body := range lay.files {
		files[p] = body
	}
	for p, body := range files {
		if err := sysfile.Write(s.path(p), []byte(body), 0o644); err != nil {
			return err
		}
	}
	// Ubuntu's package starts PowerDNS right away, with its own settings, at all
	// addresses. That would fail, as systemd-resolved is at one of them.
	unit := s.path("/etc/systemd/system/" + Service)
	if err := os.Symlink("/dev/null", unit); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	err := s.installPackages(ctx, lay)
	if to, lerr := os.Readlink(unit); lerr == nil && to == "/dev/null" {
		err = errors.Join(err, os.Remove(unit), s.Run.Run(ctx, nil, "systemctl", "daemon-reload"))
	}
	if err != nil {
		return fmt.Errorf("install PowerDNS: %w", err)
	}
	return nil
}

func (s *Server) installPackages(ctx context.Context, lay layout) error {
	if lay.apt {
		env := []string{"DEBIAN_FRONTEND=noninteractive"}
		if err := s.Run.Run(ctx, env, "apt-get", "update", "-q"); err != nil {
			return err
		}
		return s.Run.Run(ctx, env, "apt-get", append([]string{"install", "-y", "-q", "--no-install-recommends", "-o", "Dpkg::Options::=--force-confold"}, lay.packages...)...)
	}
	// PowerDNS needs libsodium and LuaJIT from EPEL. AlmaLinux ships EPEL's
	// release package in its own signed repository.
	if err := s.Run.Run(ctx, nil, "dnf", "install", "-y", "-q", "epel-release"); err != nil {
		return err
	}
	return s.Run.Run(ctx, nil, "dnf", append([]string{"install", "-y", "-q", "--setopt=install_weak_deps=False"}, lay.packages...)...)
}

// key returns the key of PowerDNS's API, or a new one. Only root and PowerDNS
// reach the API, and this is the second lock on that door.
func (s *Server) key(confFile string) (string, error) {
	b, err := os.ReadFile(s.path(confFile))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	if bytes.HasPrefix(b, []byte(header)) {
		for l := range strings.Lines(string(b)) {
			if k, ok := strings.CutPrefix(strings.TrimSpace(l), "api-key="); ok && len(k) >= 26 {
				return k, nil
			}
		}
	}
	return rand.Text(), nil
}

// settings writes PowerDNS's settings, which it reads as its own user.
func (s *Server) settings(ctx context.Context, todo sysfile.Todo, file, body string) error {
	if _, err := todo.Change(s.path(file), []byte(body), 0o640, restart); err != nil {
		return err
	}
	return s.Run.Run(ctx, nil, "chown", "root:pdns", file)
}

// Changed reports whether the node has other addresses than PowerDNS answers at.
// Then the next Ensure looks at everything again.
func (s *Server) Changed() bool {
	lay, err := layoutOf(s.OS)
	if err != nil || !s.ready.Load() {
		return false
	}
	have, err := os.ReadFile(s.path(lay.confFile))
	if err != nil {
		s.ready.Store(false)
		return true
	}
	addresses, err := s.addresses()
	key, kerr := s.key(lay.confFile)
	if err != nil || kerr != nil || string(have) == conf(key, addresses) {
		return false
	}
	s.ready.Store(false)
	return true
}

func (s *Server) waitReady(ctx context.Context) error {
	wait := s.Wait
	if wait == 0 {
		wait = 20 * time.Second
	}
	deadline := time.Now().Add(wait)
	for {
		err := s.ask(ctx, "GET", "", nil, nil)
		if err == nil {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("PowerDNS does not answer: %w", err)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
}

// ErrTaken says that another program answers questions at the node's addresses.
var ErrTaken = errors.New("another program on this server answers DNS questions")

// nobodyElse returns an ErrTaken if another program has port 53.
func (s *Server) nobodyElse(ctx context.Context, addresses []netip.Addr) error {
	free := s.Free
	if free == nil {
		free = tryPort
	}
	for _, a := range addresses {
		if err := free(ctx, a); errors.Is(err, syscall.EADDRINUSE) {
			return fmt.Errorf("%w: port 53 of %s is taken. Stop it, or take the role of a name server from this server", ErrTaken, a)
		}
	}
	return nil
}

func tryPort(ctx context.Context, a netip.Addr) error {
	c, err := (&net.ListenConfig{}).ListenPacket(ctx, "udp", netip.AddrPortFrom(a, 53).String())
	if err != nil {
		return err
	}
	return c.Close()
}

// addresses returns where PowerDNS answers: at 127.0.0.1, and at each of the
// node's own addresses that others can reach.
func (s *Server) addresses() ([]netip.Addr, error) {
	ask := s.Addresses
	if ask == nil {
		ask = OwnAddresses
	}
	list, err := ask()
	if err != nil {
		return nil, fmt.Errorf("find the server's addresses: %w", err)
	}
	slices.SortFunc(list, netip.Addr.Compare)
	return append([]netip.Addr{netip.AddrFrom4([4]byte{127, 0, 0, 1})}, slices.Compact(list)...), nil
}

// inside are the beginnings of the names of interfaces that lead to containers
// and virtual machines on the server itself. Something of theirs may answer
// questions there.
var inside = []string{"docker", "br-", "veth", "podman", "cni", "virbr", "vnet", "lxc", "lxd", "incus"}

// OwnAddresses returns the node's own addresses that others can reach, private
// ones among them, in no order.
func OwnAddresses() ([]netip.Addr, error) {
	interfaces, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	var out []netip.Addr
	for _, i := range interfaces {
		if i.Flags&net.FlagLoopback != 0 || i.Flags&net.FlagUp == 0 || slices.ContainsFunc(inside, func(p string) bool { return strings.HasPrefix(i.Name, p) }) {
			continue
		}
		list, err := i.Addrs()
		if err != nil {
			return nil, err
		}
		for _, a := range list {
			if n, ok := a.(*net.IPNet); ok {
				if ip, ok := netip.AddrFromSlice(n.IP); ok && ip.IsGlobalUnicast() {
					out = append(out, ip.Unmap())
				}
			}
		}
	}
	return out, nil
}
