// SPDX-License-Identifier: AGPL-3.0-only

package oldservertest

import (
	"context"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"encoding/binary"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"testing"

	"golang.org/x/crypto/ssh"

	"github.com/yacineoualid/innkeeper/internal/migrate/oldserver"
)

// Server answers over SSH on the loopback, and runs what it is told in a World, as the
// test's own user.
type Server struct {
	World *World
	// Address is where it answers.
	Address string

	mu       sync.Mutex
	keys     map[string]bool
	host     []ssh.Signer
	noise    string
	commands []string
	open     map[net.Conn]bool
	refuse   func(command string) bool
}

// runuser stands for the program that runs others as another user: here, everything is one
// user's.
const runuser = "#!/bin/sh\n[ \"$1\" = -u ] && [ \"$3\" = -- ] || { echo 'runuser: used in another way' >&2; exit 1; }\nshift 3\nexec \"$@\"\n"

// getent knows the World's accounts, and mktemp says where its folder is as if the World
// were the root.
const (
	getent = "#!/bin/sh\n[ \"$1\" = passwd ] || exit 1\ngrep \"^$2:\" \"$HOME/etc/passwd\" || exit 2\n"
	mktemp = "#!/bin/sh\nd=$(/usr/bin/mktemp \"$@\") || exit 1\necho \"${d#\"$HOME\"}\"\n"
)

// crontab keeps crontabs in the World, and hostname says what it is called.
const (
	crontab  = "#!/bin/sh\n[ \"$1\" = -u ] || exit 1\nd=\"$HOME/var/spool/cron\"\ncase $3 in\n-l) [ -f \"$d/$2\" ] && exec cat \"$d/$2\"; echo \"no crontab for $2\" >&2; exit 1 ;;\n-) mkdir -p \"$d\"; exec cat >\"$d/$2\" ;;\nesac\nexit 1\n"
	hostname = "#!/bin/sh\necho old.example\n"
)

// Serve starts a server for a test.
func Serve(t testing.TB, w *World) *Server {
	t.Helper()
	bin := filepath.Join(w.Dir, "test-bin")
	if err := os.MkdirAll(bin, 0o755); err != nil { //nolint:gosec // a test's own
		t.Fatal(err)
	}
	for name, program := range map[string]string{"runuser": runuser, "getent": getent, "mktemp": mktemp, "crontab": crontab, "hostname": hostname, "exim": "#!/bin/sh\nexec \"$HOME/usr/sbin/exim\" \"$@\"\n"} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte(program), 0o755); err != nil { //nolint:gosec // as above
			t.Fatal(err)
		}
	}
	l, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{World: w, Address: l.Addr().String(), keys: map[string]bool{}, open: map[net.Conn]bool{}}
	s.NewHostKey(t, ssh.KeyAlgoED25519)
	var wg sync.WaitGroup
	wg.Go(func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			s.mu.Lock()
			s.open[c] = true
			s.mu.Unlock()
			wg.Go(func() { s.serve(t.Context(), c) })
		}
	})
	t.Cleanup(func() {
		_ = l.Close()
		s.Cut()
		wg.Wait()
	})
	return s
}

// Reacher is a way that leads to this server, whatever its name and address.
func (s *Server) Reacher() oldserver.Reacher {
	return oldserver.Reacher{
		Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, s.Address)
		},
		Resolve: func(context.Context, string) ([]netip.Addr, error) {
			return []netip.Addr{netip.MustParseAddr("192.0.2.7")}, nil
		},
	}
}

// NewHostKey gives it another host key, of a kind.
func (s *Server) NewHostKey(t testing.TB, kinds ...string) {
	t.Helper()
	var all []ssh.Signer
	for _, kind := range kinds {
		var key any
		var err error
		switch kind {
		case ssh.KeyAlgoED25519:
			_, key, err = ed25519.GenerateKey(rand.Reader)
		case ssh.KeyAlgoECDSA256:
			key, err = ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		default:
			key, err = rsa.GenerateKey(rand.Reader, 2048)
		}
		if err != nil {
			t.Fatal(err)
		}
		signer, err := ssh.NewSignerFromKey(key)
		if err != nil {
			t.Fatal(err)
		}
		all = append(all, signer)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.host = all
}

// Let lets a key in, as a line of authorized_keys has it.
func (s *Server) Let(t testing.TB, line string) {
	t.Helper()
	k, _, _, _, err := ssh.ParseAuthorizedKey([]byte(line))
	if err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.keys[string(k.Marshal())] = true
}

// Noise is what root's own settings there write before each command.
func (s *Server) Noise(text string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.noise = text
}

// Refuse has commands fail as those of a server do that is out of order; nil for none.
func (s *Server) Refuse(f func(command string) bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.refuse = f
}

// Commands are those that ran, as the shell got them.
func (s *Server) Commands() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.commands...)
}

// Cut ends all connections.
func (s *Server) Cut() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for c := range s.open {
		_ = c.Close()
	}
}

func (s *Server) serve(ctx context.Context, c net.Conn) {
	defer func() {
		_ = c.Close()
		s.mu.Lock()
		delete(s.open, c)
		s.mu.Unlock()
	}()
	conf := &ssh.ServerConfig{ServerVersion: "SSH-2.0-OpenSSH_8.0", PublicKeyCallback: func(m ssh.ConnMetadata, k ssh.PublicKey) (*ssh.Permissions, error) {
		s.mu.Lock()
		defer s.mu.Unlock()
		if m.User() != "root" || !s.keys[string(k.Marshal())] {
			return nil, os.ErrPermission
		}
		return &ssh.Permissions{}, nil
	}}
	s.mu.Lock()
	for _, k := range s.host {
		conf.AddHostKey(k)
	}
	s.mu.Unlock()
	conn, chans, reqs, err := ssh.NewServerConn(c, conf)
	if err != nil {
		return
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var wg sync.WaitGroup
	defer wg.Wait()
	defer func() { _ = conn.Close() }()
	wg.Go(func() {
		for r := range reqs {
			_ = r.Reply(false, nil)
		}
	})
	for n := range chans {
		if n.ChannelType() != "session" {
			_ = n.Reject(ssh.Prohibited, "administratively prohibited")
			continue
		}
		ch, in, err := n.Accept()
		if err != nil {
			return
		}
		wg.Go(func() { s.session(ctx, ch, in) })
	}
	cancel()
}

// within are paths that commands name, which are in the World here.
var within = regexp.MustCompile(`(^|['" ])(/usr/local/cpanel/|/etc/apache2/conf\.d/|/etc/os-release|/home[0-9]*/|/home[0-9]*')`)

func (s *Server) session(ctx context.Context, ch ssh.Channel, in <-chan *ssh.Request) {
	defer func() { _ = ch.Close() }()
	for r := range in {
		if r.Type != "exec" || len(r.Payload) < 4 {
			_ = r.Reply(false, nil)
			continue
		}
		_ = r.Reply(true, nil)
		line := string(r.Payload[4:])
		s.mu.Lock()
		s.commands = append(s.commands, line)
		noise, refused := s.noise, s.refuse != nil && s.refuse(line)
		s.mu.Unlock()
		_, _ = ch.Write([]byte(noise))
		status := uint32(1)
		if refused {
			_, _ = ch.Stderr().Write([]byte("it is out of order\n"))
		} else {
			status = s.run(ctx, ch, in, within.ReplaceAllString(line, "${1}"+s.World.Dir+"${2}"))
		}
		_, _ = ch.SendRequest("exit-status", false, binary.BigEndian.AppendUint32(nil, status))
		return
	}
}

func (s *Server) run(ctx context.Context, ch ssh.Channel, in <-chan *ssh.Request, line string) uint32 {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		for r := range in { // until the other side closes the channel
			_ = r.Reply(false, nil)
		}
		cancel()
	}()
	cmd := exec.CommandContext(ctx, "/bin/sh", "-c", line) //nolint:gosec // what a test sends
	cmd.Env = []string{"PATH=" + filepath.Join(s.World.Dir, "test-bin") + ":/usr/sbin:/usr/bin:/sbin:/bin", "LANG=C.UTF-8", "HOME=" + s.World.Dir}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.Stdout, cmd.Stderr = ch, ch.Stderr()
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return 255
	}
	if err := cmd.Start(); err != nil {
		return 255
	}
	go func() {
		buf := make([]byte, 64<<10)
		for {
			n, err := ch.Read(buf)
			if n > 0 {
				if _, werr := stdin.Write(buf[:n]); werr != nil {
					return
				}
			}
			if err != nil {
				_ = stdin.Close()
				return
			}
		}
	}()
	_ = cmd.Wait()
	return uint32(cmd.ProcessState.ExitCode()) //nolint:gosec // a status, or -1
}

// Asked is what cPanel's programs were asked, one line for each.
func (s *Server) Asked(t testing.TB) []string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(s.World.Dir, "usr/local/cpanel/made-up/asked")) //nolint:gosec // a test's own
	if err != nil {
		return nil
	}
	return strings.Split(strings.TrimSpace(string(b)), "\n")
}
