// SPDX-License-Identifier: AGPL-3.0-only

// Package mailserver is the mail server of a node (ADR-0037): the system's own
// Postfix and Dovecot, and ik-mail beside them. The agent writes all their
// settings, which can be made again at any time from what the control plane has.
package mailserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/yacineoualid/innkeeper/internal/agent/sysfile"
	"github.com/yacineoualid/innkeeper/internal/hosting/post"
	"github.com/yacineoualid/innkeeper/internal/maild"
)

// The systemd units.
const (
	OwnService     = "innkeeper-mail.service"
	DovecotService = "dovecot.service"
	postfixService = "postfix.service"
	// On Ubuntu, postfix.service is always well, and this one does the work.
	postfixInstance = "postfix@-.service"
)

// PostfixServices are the units that take mail and send it, on both systems.
func PostfixServices() []string { return []string{postfixService, postfixInstance, OwnService} }

const (
	queue      = "/var/spool/postfix"
	postfixBin = "/usr/sbin/postfix"
	// kickBin tells a service of Postfix that there is something to do.
	kickBin    = "/usr/sbin/postkick"
	dovecotBin = "/usr/sbin/dovecot"
	ownUser    = "innkeeper-mail"
)

// Runner runs a program and waits for it; webstack.ExecRunner is one.
type Runner interface {
	Run(ctx context.Context, env []string, name string, args ...string) error
}

// OS is the node's operating system, from /etc/os-release.
type OS struct {
	ID        string
	IDLike    []string
	VersionID string
}

// layout is what differs between the systems.
type layout struct {
	packages []string
	// sieved is Dovecot's program by which webmail changes a mailbox's rules, and
	// sievedPackage has it.
	sieved, sievedPackage string
	apt                   bool
	// chroot says that Postfix's programs see nothing but its queue, as Ubuntu has
	// it. On AlmaLinux SELinux keeps them apart.
	chroot bool
	// level is Postfix's compatibility level: the newest that it knows.
	level string
	// roots has the certificate authorities that the system trusts.
	roots string
}

func layoutOf(o OS) (layout, error) {
	switch {
	case o.ID == "ubuntu":
		return layout{
			packages: []string{"postfix", "dovecot-core", "dovecot-imapd", "dovecot-pop3d", "dovecot-lmtpd", "dovecot-sieve", "libsasl2-modules"},
			sieved:   "/usr/lib/dovecot/managesieve-login", sievedPackage: "dovecot-managesieved",
			apt: true, chroot: true, level: "3.6", roots: "/etc/ssl/certs/ca-certificates.crt",
		}, nil
	case o.ID == "almalinux" || o.ID == "rocky" || o.ID == "rhel" || slices.Contains(o.IDLike, "rhel"):
		if major, _, _ := strings.Cut(o.VersionID, "."); major != "9" {
			return layout{}, fmt.Errorf("a mail server needs Enterprise Linux 9, not %s", o.VersionID)
		}
		return layout{
			packages: []string{"postfix", "dovecot", "dovecot-pigeonhole", "cyrus-sasl-plain"},
			sieved:   "/usr/libexec/dovecot/managesieve-login", sievedPackage: "dovecot-pigeonhole",
			level: "2", roots: "/etc/pki/tls/certs/ca-bundle.crt",
		}, nil
	}
	return layout{}, fmt.Errorf("a mail server is not supported on %s %s yet", o.ID, o.VersionID)
}

// Settings are all that a mail server is to know.
type Settings struct {
	// Host is the server's name.
	Host string
	// Contact gets mail to the server itself; empty for nobody.
	Contact  string
	Seal     []byte
	Relay    *Relay
	Projects []maild.Project
	Domains  []Domain
	// Look says that Rspamd looks at what comes in, and at what goes out.
	Look bool
	// Webmail says that the projects' webmail runs on the server (ADR-0039).
	Webmail bool
	// Stopped are the mailboxes, by their addresses, and the projects, by their
	// names, that cannot send for now.
	Stopped []string
}

// Relay is another server that takes all mail that goes out.
type Relay struct {
	Host           string
	Port           uint32
	User, Password string
}

func (r Relay) at() string { return "[" + r.Host + "]:" + strconv.Itoa(int(r.Port)) }

// Domain is a domain with mail here.
type Domain struct {
	Name string
	// Account and UID are its project's Linux user.
	Account  string
	UID      uint32
	Receives bool
	// LedFrom are the addresses of an old server that brings its mail, too (ADR-0064).
	LedFrom []netip.Addr
	// Closed says that its project is suspended (ADR-0044): nobody signs in to its
	// mailboxes or sends from them, and mail comes in.
	Closed   bool
	Boxes    []Box
	Forwards []maild.Forward
	Rest     string
	Selector string
	Key      string
}

// Box is a mailbox.
type Box struct {
	ID, Name string
	Size     uint64
	// Passwords are hashes that Dovecot knows.
	Passwords []string
	// Rule is how its mail is sorted.
	Rule maild.Rule
}

// Check says what is wrong with a domain. What it lets through can stand in the
// files of Postfix, Dovecot and ik-mail.
func (d Domain) Check() error {
	if _, err := post.UserID(d.UID); err != nil {
		return err
	}
	if d.Account == "" || strings.ContainsAny(d.Account, "/:\n") || strings.HasPrefix(d.Account, ".") {
		return fmt.Errorf("%q is no project's user", d.Account)
	}
	for _, b := range d.Boxes {
		if name, err := post.CheckName(b.Name); err != nil || name != b.Name {
			return fmt.Errorf("%q is not a mailbox's name", b.Name)
		}
		if b.ID == "" || strings.ContainsAny(b.ID, "/:\n.") {
			return fmt.Errorf("%q is not a mailbox's ID", b.ID)
		}
		if err := b.Rule.Check(); err != nil {
			return fmt.Errorf("the rules of %s: %w", b.Name, err)
		}
		for _, h := range b.Passwords {
			if strings.ContainsAny(h, ":\n\r") {
				return fmt.Errorf("a password of %s has no hash that Dovecot knows", b.Name)
			}
		}
	}
	for _, f := range d.Forwards {
		if name, err := post.CheckName(f.Name); err != nil || name != f.Name {
			return fmt.Errorf("%q is not an address's name", f.Name)
		}
		for _, to := range f.To {
			if a, err := post.CheckAddress(to); err != nil || a != to {
				return fmt.Errorf("%q is not an address", to)
			}
		}
	}
	if d.Rest != "" {
		if a, err := post.CheckAddress(d.Rest); err != nil || a != d.Rest {
			return fmt.Errorf("%q is not an address", d.Rest)
		}
	}
	return nil
}

// known is what ik-mail gets.
func (s Settings) known() maild.World {
	w := maild.World{Host: s.Host, Contact: s.Contact, Seal: s.Seal, Projects: s.Projects, Look: s.Look, Stopped: slices.Clone(s.Stopped)}
	for _, d := range s.Domains {
		if d.Closed {
			// What signed in before may be sending still.
			w.Stopped = append(w.Stopped, d.Account)
			for _, b := range d.Boxes {
				w.Stopped = append(w.Stopped, b.Name+"@"+d.Name)
			}
		}
		in := maild.Domain{Name: d.Name, Project: d.Account, Receives: d.Receives, LedFrom: d.LedFrom, Forwards: d.Forwards, Rest: d.Rest, Selector: d.Selector, Key: d.Key}
		for _, b := range d.Boxes {
			in.Boxes = append(in.Boxes, b.Name)
			if in.Rules == nil {
				in.Rules = map[string]maild.Rule{}
			}
			in.Rules[b.Name] = b.Rule
		}
		w.Domains = append(w.Domains, in)
	}
	return w
}

// What is to be done after files changed, for sysfile.Todo.
const (
	restartPostfix = "restart-postfix"
	restartDovecot = "restart-dovecot"
	reloadBoth     = "reload-mail"
	reloadPostfix  = "reload-postfix"
)

// Server installs Postfix and Dovecot and gives them their settings.
type Server struct {
	// Root is where the file system starts: "/" on a server, a temporary directory
	// in tests.
	Root string
	OS   OS
	Run  Runner
	// Free says why nobody can listen at a port, or nil; nil tries.
	Free func(ctx context.Context, port uint32) error
	// Chown gives a file to a user and a group, by name or number; nil runs chown.
	Chown func(ctx context.Context, owner, path string) error
	// Now is the clock; nil means time.Now.
	Now func() time.Time
	// Pause waits for a moment; nil does.
	Pause func(ctx context.Context, d time.Duration)

	mu    sync.Mutex
	ready bool
	// closed are the mailboxes whose sessions were ended, as their project is
	// suspended.
	closed map[string]bool
	// labelled says that SELinux knows the store.
	labelled bool
	// last are the settings that were last seen to be in place, when, and what
	// there was to say.
	last   string
	at     time.Time
	result error
	// panel are the passwords of mailboxes that are open from the panel (opened.go).
	panel map[string]string
}

// New returns the Server for a real server.
func New(o OS, run Runner) *Server { return &Server{Root: "/", OS: o, Run: run} }

func (s *Server) path(p string) string { return filepath.Join(s.Root, p) }

func (s *Server) exists(p string) bool {
	_, err := os.Stat(s.path(p))
	return err == nil
}

func (s *Server) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// Installed reports whether both programs are on the server.
func (s *Server) Installed() bool { return s.exists(postfixBin) && s.exists(dovecotBin) }

// NoCertificateError says that the server has only a certificate of its own
// making.
type NoCertificateError struct{ Host string }

func (e NoCertificateError) Error() string {
	return "there is no certificate for " + e.Host + " yet, so mail programs warn of the server. The name has to lead here, and the certificate comes by itself"
}

// Ensure makes sure that the mail server is installed, runs, and knows its
// settings. Everything works after a NoCertificateError as well.
//
// Each domain asks for the same, so it does nothing if all was in place a moment
// ago.
func (s *Server) Ensure(ctx context.Context, want Settings) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, err := json.Marshal(want)
	if err != nil {
		return err
	}
	if s.last == string(b) && s.now().Sub(s.at) < lookAgainAfter && !s.now().Before(s.at) {
		return s.result
	}
	s.last = ""
	err = s.ensure(ctx, want)
	if none := (NoCertificateError{}); err == nil || errors.As(err, &none) {
		s.last, s.at, s.result = string(b), s.now(), err
	}
	return err
}

// lookAgainAfter is for how long Ensure believes what it saw.
const lookAgainAfter = 30 * time.Second

func (s *Server) ensure(ctx context.Context, want Settings) error {
	lay, err := layoutOf(s.OS)
	if err != nil {
		return err
	}
	if !s.ready {
		if err := s.nobodyElse(ctx); err != nil {
			return err
		}
		if !s.Installed() {
			if err := s.install(ctx, lay); err != nil {
				return fmt.Errorf("install Postfix and Dovecot: %w", err)
			}
		}
	}
	if want.Webmail && !s.exists(lay.sieved) {
		if err := s.packages(ctx, lay, lay.sievedPackage); err != nil {
			return fmt.Errorf("install %s: %w", lay.sievedPackage, err)
		}
	}
	todo := sysfile.Todo(s.path(sysfile.TodoDir))
	if err := s.folders(ctx, want); err != nil {
		return err
	}
	trusted, err := s.certificate(todo, want.Host)
	if err != nil {
		return fmt.Errorf("the mail server's certificate: %w", err)
	}
	if err := s.scripts(ctx, want); err != nil {
		return fmt.Errorf("the mailboxes' rules: %w", err)
	}
	if err := s.files(ctx, todo, lay, want); err != nil {
		return err
	}
	if err := s.start(ctx, todo); err != nil {
		return err
	}
	s.endSessions(ctx, want)
	s.ready = true
	if !trusted {
		return NoCertificateError{want.Host}
	}
	return nil
}

// files writes everything that the three programs read.
func (s *Server) files(ctx context.Context, todo sysfile.Todo, lay layout, want Settings) error {
	known, err := json.MarshalIndent(want.known(), "", " ")
	if err != nil {
		return err
	}
	relay := header
	if r := want.Relay; r != nil && r.User != "" {
		relay += r.at() + " " + r.User + ":" + r.Password + "\n"
	}
	users, passwords := accounts(want)
	opened, err := s.openedFile(want)
	if err != nil {
		return err
	}
	ipv6 := s.exists("/proc/net/if_inet6")
	type file struct {
		path, body string
		mode       fs.FileMode
		owner      string
		then       []string
	}
	list := []file{
		// ik-mail and Dovecot see by themselves that these are others.
		{maild.File, string(known), 0o640, "root:" + ownUser, s.afterKnown(want)},
		{usersFile, users, 0o640, "root:dovecot", nil},
		{relayFile, relay, 0o600, "", []string{restartPostfix}},
		{hideFile, hide, 0o644, "", []string{restartPostfix}},
		{dovecotFile, dovecotConf(want, ipv6), 0o644, "", []string{restartDovecot}},
		{openedPasswords, opened, 0o640, "root:dovecot", nil},
		{masterFile, masterConf(lay, want.Webmail), 0o644, "", []string{restartPostfix}},
		{mainFile, mainConf(lay, want, ipv6), 0o644, "", []string{restartPostfix}},
	}
	for n, p := range passwords {
		list = append(list, file{passwordFile + strconv.Itoa(n+1), p, 0o640, "root:dovecot", nil})
	}
	for _, f := range list {
		if old, err := os.ReadFile(s.path(f.path)); err == nil && string(old) == f.body {
			continue
		}
		if err := todo.Add(f.then...); err != nil {
			return err
		}
		// With its owner before it takes the old one's place: a program that reads
		// it in between must not find it closed.
		made := f.path + ".innkeeper-next"
		if err := sysfile.Write(s.path(made), []byte(f.body), f.mode); err != nil {
			return err
		}
		if f.owner != "" {
			if err := s.chown(ctx, f.owner, made); err != nil {
				return err
			}
		}
		if err := s.laterThan(made, f.path); err != nil {
			return err
		}
		if err := os.Rename(s.path(made), s.path(f.path)); err != nil {
			return err
		}
	}
	return nil
}

// afterKnown is what is to be done once ik-mail knows something else. Postfix asks
// it each time for mailboxes and addresses. But its processes remember for up to
// 100 seconds which domains are here, and would refuse mail for good that has just
// begun to come here.
func (s *Server) afterKnown(want Settings) []string {
	var old maild.World
	if b, err := os.ReadFile(s.path(maild.File)); err != nil || json.Unmarshal(b, &old) != nil {
		return nil // Postfix is still to be started
	}
	which := func(w maild.World) string {
		out := []string{w.Host}
		for _, d := range w.Domains {
			out = append(out, fmt.Sprint(d.Name, d.Receives))
		}
		slices.Sort(out)
		return strings.Join(out, " ")
	}
	if which(old) == which(want.known()) {
		return nil
	}
	return []string{reloadPostfix}
}

// laterThan gives a file a time in a later second than the one that it replaces.
// Dovecot sees by the second and the size that a file is another one, and would go
// on with a password that was taken back.
func (s *Server) laterThan(made, old string) error {
	was, err := os.Stat(s.path(old))
	if err != nil {
		return nil //nolint:nilerr // there is none yet
	}
	now, err := os.Stat(s.path(made))
	if err != nil {
		return err
	}
	if at := was.ModTime().Truncate(time.Second).Add(time.Second); now.ModTime().Before(at) {
		return os.Chtimes(s.path(made), at, at)
	}
	return nil
}

func (s *Server) chown(ctx context.Context, owner, path string) error {
	if s.Chown != nil {
		return s.Chown(ctx, owner, path)
	}
	return s.Run.Run(ctx, nil, "chown", "-h", owner, "--", s.path(path))
}

// start has all three run with the settings that are there now.
func (s *Server) start(ctx context.Context, todo sysfile.Todo) error {
	if !s.ready {
		if err := s.Run.Run(ctx, nil, "systemctl", "enable", OwnService, DovecotService, postfixService); err != nil {
			return err
		}
	}
	if err := s.Run.Run(ctx, nil, "systemctl", "start", OwnService); err != nil {
		return err
	}
	for _, p := range []struct{ service, restart string }{{DovecotService, restartDovecot}, {postfixService, restartPostfix}} {
		if todo.Has(p.restart) {
			if err := s.Run.Run(ctx, nil, "systemctl", "restart", p.service); err != nil {
				return err
			}
			if err := todo.Done(p.restart); err != nil {
				return err
			}
			continue
		}
		if err := s.Run.Run(ctx, nil, "systemctl", "start", p.service); err != nil {
			return err
		}
	}
	if err := todo.Do(reloadBoth, func() error {
		return s.reload(ctx, DovecotService, postfixService)
	}); err != nil {
		return err
	}
	return todo.Do(reloadPostfix, func() error { return s.reload(ctx, postfixService) })
}

// reload has services read their settings again, Postfix among them. Postfix ends its queue
// manager by that, and begins another one with the next message. One that came in at this very
// moment would wait for it, up to five minutes. So the next queue manager begins now.
func (s *Server) reload(ctx context.Context, services ...string) error {
	if err := s.Run.Run(ctx, nil, "systemctl", append([]string{"reload"}, services...)...); err != nil {
		return err
	}
	// The one of before has to be gone, or it takes the message for nothing.
	if s.Pause != nil {
		s.Pause(ctx, time.Second)
	} else {
		select {
		case <-ctx.Done():
		case <-time.After(time.Second):
		}
	}
	// Without it, a message comes later, and nothing else is wrong.
	_ = s.Run.Run(ctx, nil, kickBin, "public", "qmgr", "I")
	return nil
}

// endSessions signs everybody out of the mailboxes that were closed since it last
// looked. Whoever had signed in could read on otherwise.
func (s *Server) endSessions(ctx context.Context, want Settings) {
	closed := map[string]bool{}
	for _, d := range want.Domains {
		if !d.Closed {
			continue
		}
		for _, b := range d.Boxes {
			address := b.Name + "@" + d.Name
			if !s.closed[address] {
				// It fails where nobody is signed in. If it fails for another reason,
				// whoever is in can read on, and send nothing.
				_ = s.Run.Run(ctx, nil, "doveadm", "kick", address)
			}
			closed[address] = true
		}
	}
	s.closed = closed
}

// Stop turns the mail server off, when the last domain is gone. What is in the
// queue stays there.
func (s *Server) Stop(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.Installed() || !s.exists(maild.File) {
		return nil
	}
	s.ready, s.last = false, ""
	return s.Run.Run(ctx, nil, "systemctl", "disable", "--now", postfixService, DovecotService, OwnService)
}

// packages installs packages of the system's.
func (s *Server) packages(ctx context.Context, lay layout, names ...string) error {
	if !lay.apt {
		return s.Run.Run(ctx, nil, "dnf", append([]string{"install", "-y", "-q", "--setopt=install_weak_deps=False"}, names...)...)
	}
	env := []string{"DEBIAN_FRONTEND=noninteractive"}
	if err := s.Run.Run(ctx, env, "apt-get", "update", "-q"); err != nil {
		return err
	}
	return s.Run.Run(ctx, env, "apt-get", append([]string{"install", "-y", "-q", "--no-install-recommends", "-o", "Dpkg::Options::=--force-confold"}, names...)...)
}

func (s *Server) install(ctx context.Context, lay layout) error {
	if !lay.apt {
		return s.packages(ctx, lay, lay.packages...)
	}
	// Ubuntu's packages ask what kind of server it is to be, and start what they
	// install with settings of their own. Neither is wanted.
	units := []string{DovecotService, postfixService}
	var masked []string
	for _, u := range units {
		unit := s.path("/etc/systemd/system/" + u)
		if err := sysfile.MkdirAll(filepath.Dir(unit)); err != nil {
			return err
		}
		switch err := os.Symlink("/dev/null", unit); {
		case err == nil:
			masked = append(masked, unit)
		case !errors.Is(err, fs.ErrExist):
			return err
		default:
			if to, lerr := os.Readlink(unit); lerr == nil && to == "/dev/null" {
				masked = append(masked, unit)
			}
		}
	}
	err := s.installDebs(ctx, lay)
	for _, unit := range masked {
		err = errors.Join(err, os.Remove(unit))
	}
	return errors.Join(err, s.Run.Run(ctx, nil, "systemctl", "daemon-reload"))
}

func (s *Server) installDebs(ctx context.Context, lay layout) error {
	env := []string{"DEBIAN_FRONTEND=noninteractive"}
	answer := s.path("/run/innkeeper/postfix.debconf")
	if err := sysfile.Write(answer, []byte("postfix postfix/main_mailer_type select No configuration\n"), 0o600); err != nil {
		return err
	}
	defer func() { _ = os.Remove(answer) }()
	if err := s.Run.Run(ctx, env, "debconf-set-selections", answer); err != nil {
		return err
	}
	return s.packages(ctx, lay, lay.packages...)
}

// ErrTaken says that another mail server is on the server.
var ErrTaken = errors.New("another mail server is on this server")

// nobodyElse returns an ErrTaken if there is a mail server that is not Innkeeper's.
func (s *Server) nobodyElse(ctx context.Context) error {
	if b, err := os.ReadFile(s.path(mainFile)); err == nil && strings.HasPrefix(string(b), header) {
		return nil // the ports are its own programs'
	}
	free := s.Free
	if free == nil {
		free = tryPort
	}
	for _, p := range post.Ports {
		if err := free(ctx, p); errors.Is(err, syscall.EADDRINUSE) {
			return fmt.Errorf("%w: port %d is taken. Stop it, or remove the domains with mail here", ErrTaken, p)
		}
	}
	return nil
}

func tryPort(ctx context.Context, port uint32) error {
	ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp", ":"+strconv.Itoa(int(port)))
	if err != nil {
		return err
	}
	return ln.Close()
}
