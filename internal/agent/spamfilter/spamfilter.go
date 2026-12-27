// SPDX-License-Identifier: AGPL-3.0-only

// Package spamfilter is what looks at a mail server's incoming mail (ADR-0038):
// Rspamd from its makers' packages, a small Redis for what it learned, and a
// resolver of its own. ik-mail asks it and decides.
package spamfilter

import (
	"context"
	_ "embed" // the key of Rspamd's packages
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/yacineoualid/innkeeper/internal/agent/sysfile"
	"github.com/yacineoualid/innkeeper/internal/maild"
)

// The systemd units.
const (
	Service      = "rspamd.service"
	storeService = "innkeeper-spam-store.service"
	dnsService   = "innkeeper-spam-dns.service"
)

// Services are the units that have to run.
func Services() []string { return []string{Service, storeService, dnsService} }

const (
	rspamdBin = "/usr/bin/rspamd"
	// user is Rspamd's, on both systems.
	user = "_rspamd"
	// resolver is where Rspamd's own resolver answers: at an address of the
	// server itself that nobody else uses, at the only port at which SELinux lets
	// it.
	resolver = "127.0.0.55"
)

// signingKey is the key of rspamd.com's packages:
// 3FA347D5E599BE4595CA2576FFA232EDBF21E25E, "Vsevolod Stakhov (Rspamd packages
// key)", fetched from https://rspamd.com/apt-stable/gpg.key on 2026-12-26.
//
//go:embed keys/rspamd.asc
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

// layout is what differs between the systems.
type layout struct {
	apt      bool
	packages []string
	files    map[string]string // of the repository
	keyFile  string
	// others are services that come with the packages and are not wanted.
	others []string
	// store is the folder of Redis's data below /var/lib, and of its socket below
	// /run. SELinux knows those of Redis's own packages alone.
	store string
}

const header = "# Written by innkeeper-agent (ADR-0038); changes here are overwritten.\n"

func layoutOf(o OS) (layout, error) {
	switch {
	case o.ID == "ubuntu":
		if o.Codename == "" {
			return layout{}, errors.New("/etc/os-release names no VERSION_CODENAME")
		}
		const key = "/etc/apt/keyrings/innkeeper-rspamd.asc"
		return layout{
			apt: true, packages: []string{"rspamd", "redis-server", "unbound"}, keyFile: key, store: "innkeeper-spam",
			others: []string{"redis-server.service", "unbound.service", "unbound-resolvconf.service"},
			files: map[string]string{
				"/etc/apt/sources.list.d/innkeeper-rspamd.sources": header + `Types: deb
URIs: https://rspamd.com/apt-stable/
Suites: ` + o.Codename + `
Components: main
Signed-By: ` + key + "\n",
				// Nothing but Rspamd comes from there.
				"/etc/apt/preferences.d/innkeeper-rspamd": header + `Package: *
Pin: origin rspamd.com
Pin-Priority: -1

Package: rspamd*
Pin: origin rspamd.com
Pin-Priority: 600
`,
			},
		}, nil
	case o.ID == "almalinux" || o.ID == "rocky" || o.ID == "rhel" || slices.Contains(o.IDLike, "rhel"):
		if major, _, _ := strings.Cut(o.VersionID, "."); major != "9" {
			return layout{}, fmt.Errorf("a spam filter needs Enterprise Linux 9, not %s", o.VersionID)
		}
		const key = "/etc/pki/rpm-gpg/RPM-GPG-KEY-innkeeper-rspamd"
		return layout{
			packages: []string{"rspamd", "redis", "unbound"}, keyFile: key, store: "redis/innkeeper",
			files: map[string]string{
				"/etc/yum.repos.d/innkeeper-rspamd.repo": header + `[innkeeper-rspamd]
name=Rspamd for Enterprise Linux 9 (for Innkeeper)
baseurl=https://rspamd.com/rpm-stable/centos-9/$basearch/
enabled=1
gpgcheck=1
gpgkey=file://` + key + `
includepkgs=rspamd*
`,
			},
		}, nil
	}
	return layout{}, fmt.Errorf("a spam filter is not supported on %s %s yet", o.ID, o.VersionID)
}

// files are the settings of all three programs, by their paths.
func files(lay layout, names string, ipv6, selinux bool) map[string]string {
	own := func(more string) string { return header + more }
	socket := "/run/" + lay.store + "/redis.sock"
	do6 := "no"
	if ipv6 {
		do6 = "yes"
	}
	// Without a context, SELinux leaves Redis in systemd's own, as it may gain no
	// rights. That one may not write below /var/lib/redis.
	context := ""
	if selinux {
		context = "SELinuxContext=system_u:system_r:unconfined_service_t:s0\n"
	}
	const over = "/etc/rspamd/override.d/"
	return map[string]string{
		// One process does all the work. It is the one that learns, and it looks at
		// messages just as well.
		//
		// The socket has the group that Rspamd runs in, ik-mail's. It is not named
		// here: Rspamd looks groups up with room for 1024 bytes, and finds none if a
		// line of /etc/group is longer, as that of the projects' users is from some
		// 60 projects on.
		over + "worker-controller.inc": own(`count = 1;
bind_socket = "` + maild.JudgeSocket + ` mode=0660";
`),
		over + "worker-normal.inc": own("enabled = false;\n"),
		over + "worker-proxy.inc":  own("enabled = false;\n"),
		over + "worker-fuzzy.inc":  own("enabled = false;\n"),
		over + "logging.inc": own(`type = "console";
systemd = true;
level = "warning";
`),
		over + "options.inc":  own("dns {\n  nameserver = \"" + names + ":53:1\";\n  timeout = 1s;\n  retransmits = 2;\n}\n"),
		over + "redis.conf":   own(`servers = "` + socket + "\";\n"),
		over + "actions.conf": own(fmt.Sprintf("reject = %d;\nadd_header = %d;\ngreylist = null;\n", maild.RefuseFrom, maild.JunkFrom)),
		// ik-mail signs, and nobody is made to wait.
		over + "greylist.conf":       own("enabled = false;\n"),
		over + "dkim_signing.conf":   own("enabled = false;\n"),
		over + "arc.conf":            own("enabled = false;\n"),
		over + "ratelimit.conf":      own("enabled = false;\n"),
		over + "milter_headers.conf": own("enabled = false;\n"),
		over + "history_redis.conf":  own("enabled = false;\n"),
		// What Rspamd's makers offer besides, such as a store of others' spam, is not
		// for commercial use, and they want to be asked before it is built into
		// something. So nothing goes there. The lists of others stay on.
		over + "fuzzy_check.conf": own("enabled = false;\n"),
		over + "asn.conf":         own("enabled = false;\n"),
		over + "rbl.conf":         own("rbls {\n  RSPAMD_EMAILBL { enabled = false; }\n  RSPAMD_URIBL { enabled = false; }\n}\n"),

		"/etc/systemd/system/" + Service + ".d/50-innkeeper.conf": own(`[Unit]
Wants=` + storeService + ` ` + dnsService + `
After=` + storeService + ` ` + dnsService + `

[Service]
# ik-mail comes in by its group, which the socket gets from here. The other is for
# Redis.
Group=` + mailUser + `
SupplementaryGroups=` + user + `
# Its lists of names come with the package.
Environment=RSPAMD_MAPS_MIRROR=/usr/share/rspamd/none
MemoryHigh=400M
MemoryMax=600M
StateDirectory=rspamd
LogsDirectory=rspamd
NoNewPrivileges=yes
CapabilityBoundingSet=
ProtectSystem=strict
ProtectHome=yes
PrivateTmp=yes
PrivateDevices=yes
ProtectProc=invisible
ProtectKernelTunables=yes
ProtectKernelModules=yes
ProtectKernelLogs=yes
ProtectControlGroups=yes
ProtectClock=yes
ProtectHostname=yes
RestrictNamespaces=yes
RestrictRealtime=yes
RestrictSUIDSGID=yes
RestrictAddressFamilies=AF_UNIX AF_INET AF_INET6 AF_NETLINK
LockPersonality=yes
SystemCallArchitectures=native
`),
		"/etc/systemd/system/" + storeService: own(`[Unit]
Description=What Innkeeper's spam filter learned (Redis)
Before=` + Service + `

[Service]
User=redis
Group=` + user + `
RuntimeDirectory=` + lay.store + `
RuntimeDirectoryMode=0750
ReadWritePaths=/var/lib/` + lay.store + `
# By way of a program that has no domain of its own in SELinux, as Redis has.
ExecStart=/usr/bin/setpriv --nnp /usr/bin/redis-server --port 0 --unixsocket ` + socket + ` --unixsocketperm 770 --dir /var/lib/` + lay.store + ` --save "900 1" --maxmemory 64mb --maxmemory-policy volatile-ttl --daemonize no --logfile "" --loglevel warning --databases 1
Restart=always
RestartSec=1s
NoNewPrivileges=yes
CapabilityBoundingSet=
ProtectSystem=strict
ProtectHome=yes
PrivateTmp=yes
PrivateDevices=yes
PrivateNetwork=yes
ProtectKernelTunables=yes
ProtectKernelModules=yes
ProtectControlGroups=yes
RestrictNamespaces=yes
RestrictSUIDSGID=yes
RestrictAddressFamilies=AF_UNIX
LockPersonality=yes
SystemCallArchitectures=native
` + context + `
[Install]
WantedBy=multi-user.target
`),
		// Lists of senders of spam do not answer the big public resolvers.
		"/etc/unbound/innkeeper.conf": own(`server:
  interface: ` + resolver + `
  port: 53
  access-control: 127.0.0.0/8 allow
  do-ip6: ` + do6 + `
  username: "unbound"
  chroot: ""
  directory: "/etc/unbound"
  pidfile: ""
  use-syslog: no
  logfile: ""
  verbosity: 0
  num-threads: 1
  msg-cache-size: 4m
  rrset-cache-size: 8m
  key-cache-size: 1m
  neg-cache-size: 1m
  module-config: "iterator"
  hide-identity: yes
  hide-version: yes
remote-control:
  control-enable: no

# For names that only your own network knows.
include: "/etc/unbound/innkeeper.d/*.conf"
`),
		// Unbound does not start if there is no file at all.
		"/etc/unbound/innkeeper.d/00-innkeeper.conf": own("# Yours go beside this one.\n"),
		"/etc/systemd/system/" + dnsService: own(`[Unit]
Description=The resolver of Innkeeper's spam filter (Unbound)
After=network.target
Before=` + Service + `

[Service]
ExecStart=/usr/sbin/unbound -d -p -c /etc/unbound/innkeeper.conf
Restart=always
RestartSec=1s
NoNewPrivileges=yes
CapabilityBoundingSet=CAP_NET_BIND_SERVICE CAP_SETUID CAP_SETGID
ProtectSystem=strict
ProtectHome=yes
PrivateTmp=yes
PrivateDevices=yes
ProtectKernelModules=yes
ProtectControlGroups=yes
RestrictNamespaces=yes
RestrictSUIDSGID=yes
LockPersonality=yes
SystemCallArchitectures=native

[Install]
WantedBy=multi-user.target
`),
	}
}

// mailUser is ik-mail's user and group.
const mailUser = "innkeeper-mail"

const (
	reloadUnits    = "reload-spam-units"
	restartFilter  = "restart-rspamd"
	restartStore   = "restart-spam-store"
	restartNames   = "restart-spam-dns"
	defaultTimeout = 60 * time.Second
	namesTimeout   = 10 * time.Second
)

// Server installs the three programs and gives them their settings.
type Server struct {
	// Root is where the file system starts: "/" on a server, a temporary directory
	// in tests.
	Root string
	OS   OS
	Run  Runner
	// Ask sends Rspamd a question; nil means over its socket.
	Ask func(ctx context.Context, path string, into any) error
	// Names asks a resolver something that each has to know; nil asks for the names
	// of the DNS's root.
	Names func(ctx context.Context, resolver netip.Addr) error
	// Wait is how long Ensure waits for Rspamd to answer after it started; zero
	// means a minute. NamesWait is that for its resolver; zero means ten seconds.
	Wait, NamesWait time.Duration

	mu    sync.Mutex
	ready bool
	// names is the resolver that Rspamd asks.
	names string
}

// New returns the Server for a real server.
func New(o OS, run Runner) *Server { return &Server{Root: "/", OS: o, Run: run} }

func (s *Server) path(p string) string { return filepath.Join(s.Root, p) }

func (s *Server) exists(p string) bool {
	_, err := os.Stat(s.path(p))
	return err == nil
}

// Installed reports whether all three programs are on the server.
func (s *Server) Installed() bool {
	return s.exists(rspamdBin) && s.exists("/usr/bin/redis-server") && s.exists("/usr/sbin/unbound")
}

// Ensure makes sure that mail is looked at: that all is installed, has its
// settings, and runs.
func (s *Server) Ensure(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	lay, err := layoutOf(s.OS)
	if err != nil {
		return err
	}
	if !s.Installed() {
		if err := s.install(ctx, lay); err != nil {
			return fmt.Errorf("install Rspamd: %w", err)
		}
	}
	todo := sysfile.Todo(s.path(sysfile.TodoDir))
	write := func(names string) error {
		for p, body := range files(lay, names, s.exists("/proc/net/if_inet6"), s.exists("/sys/fs/selinux/enforce")) {
			then := []string{restartFilter}
			switch {
			case strings.HasPrefix(p, "/etc/unbound/"):
				then = []string{restartNames}
			case strings.HasSuffix(p, storeService):
				then = []string{reloadUnits, restartStore}
			case strings.HasSuffix(p, dnsService):
				then = []string{reloadUnits, restartNames}
			case strings.HasPrefix(p, "/etc/systemd/"):
				then = []string{reloadUnits, restartFilter}
			}
			if _, err := todo.Change(s.path(p), []byte(body), 0o644, then...); err != nil {
				return err
			}
		}
		return nil
	}
	if s.names == "" {
		s.names = resolver
	}
	if err := write(s.names); err != nil {
		return err
	}
	if err := todo.Do(reloadUnits, func() error { return s.Run.Run(ctx, nil, "systemctl", "daemon-reload") }); err != nil {
		return err
	}
	if !s.ready {
		// SELinux does not let systemd make a folder in Redis's own.
		if err := s.Run.Run(ctx, nil, "install", "-d", "-m", "0700", "-o", "redis", "-g", user, "/var/lib/"+lay.store); err != nil {
			return err
		}
		if err := s.Run.Run(ctx, nil, "systemctl", append([]string{"enable"}, Services()...)...); err != nil {
			return err
		}
	}
	start := func(service, restart string) (again bool, err error) {
		do := "start"
		if again = todo.Has(restart); again {
			do = "restart"
		}
		if err := s.Run.Run(ctx, nil, "systemctl", do, service); err != nil {
			return again, err
		}
		return again, todo.Done(restart)
	}
	// What Rspamd needs comes first.
	if _, err := start(storeService, restartStore); err != nil {
		return err
	}
	if _, err := start(dnsService, restartNames); err != nil {
		return err
	}
	if names := s.whoKnows(ctx); names != s.names {
		s.names = names
		if err := write(names); err != nil {
			return err
		}
	}
	started, err := start(Service, restartFilter)
	if err != nil {
		return err
	}
	if started || !s.ready {
		if err := s.waitReady(ctx); err != nil {
			return err
		}
	}
	s.ready = true
	return nil
}

// Stop turns all three off. What was learned stays.
func (s *Server) Stop(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.exists("/etc/systemd/system/" + storeService) {
		return nil
	}
	s.ready = false
	return s.Run.Run(ctx, nil, "systemctl", append([]string{"disable", "--now"}, Services()...)...)
}

func (s *Server) install(ctx context.Context, lay layout) error {
	list := map[string]string{lay.keyFile: string(signingKey)}
	for p, body := range lay.files {
		list[p] = body
	}
	for p, body := range list {
		if err := sysfile.Write(s.path(p), []byte(body), 0o644); err != nil {
			return err
		}
	}
	if !lay.apt {
		// Rspamd needs libraries from EPEL. AlmaLinux ships EPEL's release package in
		// its own signed repository.
		if err := s.Run.Run(ctx, nil, "dnf", "install", "-y", "-q", "epel-release"); err != nil {
			return err
		}
		return s.Run.Run(ctx, nil, "dnf", append([]string{"install", "-y", "-q", "--setopt=install_weak_deps=False"}, lay.packages...)...)
	}
	// Ubuntu's packages start what they install with settings of their own. Redis
	// and Unbound stay as they are if somebody had them before.
	mask := []string{Service}
	for _, u := range lay.others {
		if !s.exists("/usr/lib/systemd/system/" + u) {
			mask = append(mask, u)
		}
	}
	for _, u := range mask {
		unit := s.path("/etc/systemd/system/" + u)
		if err := sysfile.MkdirAll(filepath.Dir(unit)); err != nil {
			return err
		}
		if err := os.Symlink("/dev/null", unit); err != nil && !errors.Is(err, fs.ErrExist) {
			return err
		}
	}
	env := []string{"DEBIAN_FRONTEND=noninteractive"}
	err := s.Run.Run(ctx, env, "apt-get", "update", "-q")
	if err == nil {
		err = s.Run.Run(ctx, env, "apt-get", append([]string{"install", "-y", "-q", "--no-install-recommends", "-o", "Dpkg::Options::=--force-confold"}, lay.packages...)...)
	}
	for _, u := range mask {
		unit := s.path("/etc/systemd/system/" + u)
		if to, lerr := os.Readlink(unit); lerr == nil && to == "/dev/null" {
			err = errors.Join(err, os.Remove(unit))
		}
	}
	err = errors.Join(err, s.Run.Run(ctx, nil, "systemctl", "daemon-reload"))
	if err == nil && len(mask) > 1 {
		err = s.Run.Run(ctx, nil, "systemctl", append([]string{"disable"}, mask[1:]...)...)
	}
	return err
}

// whoKnows returns the resolver for Rspamd to ask: its own, or that of the system
// where the network lets nobody else ask the DNS. That one still finds signatures
// and SPF records.
func (s *Server) whoKnows(ctx context.Context) string {
	ask := s.Names
	if ask == nil {
		ask = askRoot
	}
	system := s.systemResolver()
	if s.ownKnows(ctx, ask) || !system.IsValid() || ask(ctx, system) != nil {
		return resolver
	}
	return system.String()
}

// ownKnows reports whether Rspamd's own resolver gets an answer. It takes a moment to
// listen after it started, and refuses who asks before: so it is asked for some time. With
// the system's resolver instead, Rspamd would have to start again at the next look, and
// learn nothing from the messages that somebody moves just then.
func (s *Server) ownKnows(ctx context.Context, ask func(ctx context.Context, resolver netip.Addr) error) bool {
	wait := s.NamesWait
	if wait == 0 {
		wait = namesTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	for {
		if ask(ctx, netip.MustParseAddr(resolver)) == nil {
			return true
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(wait / 50):
		}
	}
}

// Resolver asks the resolver that Rspamd asks: many lists do not answer the big public
// ones.
func (s *Server) Resolver(ctx context.Context) *net.Resolver {
	a, err := netip.ParseAddr(s.whoKnows(ctx))
	if err != nil {
		return net.DefaultResolver
	}
	return resolverAt(a)
}

func resolverAt(a netip.Addr) *net.Resolver {
	return &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, netip.AddrPortFrom(a, 53).String())
	}}
}

func askRoot(ctx context.Context, resolver netip.Addr) error {
	r := resolverAt(resolver)
	ctx, cancel := context.WithTimeout(ctx, namesTimeout)
	defer cancel()
	_, err := r.LookupNS(ctx, ".")
	return err
}

// systemResolver is the first name server of the system.
func (s *Server) systemResolver() netip.Addr {
	b, _ := os.ReadFile(s.path("/etc/resolv.conf"))
	for l := range strings.Lines(string(b)) {
		if f := strings.Fields(l); len(f) > 1 && f[0] == "nameserver" {
			if a, err := netip.ParseAddr(f[1]); err == nil && a.Is4() {
				return a
			}
		}
	}
	return netip.Addr{}
}

func (s *Server) waitReady(ctx context.Context) error {
	wait := s.Wait
	if wait == 0 {
		wait = defaultTimeout
	}
	deadline := time.Now().Add(wait)
	for {
		_, err := s.Learned(ctx)
		if err == nil {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("Rspamd does not answer: %w", err) //nolint:staticcheck // a name
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(300 * time.Millisecond):
		}
	}
}

// Knowledge is how many messages Rspamd learned from.
type Knowledge struct{ Spam, Good uint64 }

// Learned asks Rspamd how much it learned.
func (s *Server) Learned(ctx context.Context) (Knowledge, error) {
	ask := s.Ask
	if ask == nil {
		ask = overSocket
	}
	var said struct {
		Statfiles []struct {
			Symbol   string `json:"symbol"`
			Revision uint64 `json:"revision"`
		} `json:"statfiles"`
	}
	if err := ask(ctx, "/stat", &said); err != nil {
		return Knowledge{}, err
	}
	var k Knowledge
	for _, f := range said.Statfiles {
		switch f.Symbol {
		case "BAYES_SPAM":
			k.Spam += f.Revision
		case "BAYES_HAM":
			k.Good += f.Revision
		}
	}
	return k, nil
}

func overSocket(ctx context.Context, path string, into any) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	c := http.Client{Transport: &http.Transport{
		DisableKeepAlives: true,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", maild.JudgeSocket)
		},
	}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://rspamd"+path, http.NoBody)
	if err != nil {
		return err
	}
	resp, err := c.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("Rspamd says %s: %.200s", resp.Status, b) //nolint:staticcheck // a name
	}
	return json.Unmarshal(b, into)
}
