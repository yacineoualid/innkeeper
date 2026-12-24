// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/netip"
	"os/user"
	"regexp"
	"slices"
	"strconv"
	"sync"
	"time"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/hosting/account"
)

const (
	// signInWindow is how long an attempt is worth telling while the control
	// plane is away: it counts those of 10 minutes.
	signInWindow = 10 * time.Minute
	// maxAttempts is how many addresses are remembered until the stream takes
	// them, and maxAttemptsSent how many go into a message.
	maxAttempts, maxAttemptsSent = 10_000, 1000
	// gatherSignIns is how long attempts are gathered, so that a flood of them
	// is a few messages.
	gatherSignIns = time.Second
	// maxJournalLine is more than the longest line of sshd's as JSON.
	maxJournalLine = 64 << 10
)

// signIns follows what sshd says of attempts to sign in to the node, until the
// stream takes it (ADR-0029, decision 12).
type signIns struct {
	now func() time.Time
	log *slog.Logger
	// follow calls line with each new message of sshd's, until ctx ends or it
	// cannot go on.
	follow func(ctx context.Context, line func(string)) error
	// account reports whether a user is a hosting account.
	account func(name string) (bool, error)
	// own are the node's own addresses.
	own func() []netip.Addr

	mu      sync.Mutex
	unsent  map[netip.Addr]*attemptsFrom
	last    [64]netip.AddrPort // connections that were counted
	next    int
	waiting bool
	ready   chan struct{}
}

// attemptsFrom are the attempts from one address that were not sent yet.
type attemptsFrom struct {
	last         time.Time
	failed       uint32
	trusted, own bool
}

func newSignIns() *signIns {
	return &signIns{
		now: time.Now, log: slog.Default(), follow: followSSHD, account: isHostingAccount, own: ownAddresses,
		unsent: map[netip.Addr]*attemptsFrom{}, ready: make(chan struct{}, 1),
	}
}

func (s *signIns) run(ctx context.Context) {
	wait := time.Second
	for ctx.Err() == nil {
		began := time.Now()
		err := s.follow(ctx, func(m string) { s.read(ctx, m) })
		if ctx.Err() != nil {
			return
		}
		if time.Since(began) > time.Minute {
			wait = time.Second
		}
		s.log.Warn("cannot follow what sshd says; trying again", "error", err, "retry_in", wait)
		sleep(ctx, wait)
		wait = min(2*wait, 5*time.Minute)
	}
}

// The last line that sshd writes about a connection that never signed in. The
// user name comes from the other side and may be anything, a whole such line
// too, so only what sshd wrote behind it counts: the pattern is greedy up to
// the last address.
var (
	failedSignIn = regexp.MustCompile(`^(?:Connection (?:closed|reset) by|Disconnected from|Disconnecting) (?:authenticating|invalid) user .*` +
		` ([0-9A-Fa-f:.]+)(?:%[\w.-]+)? port (\d{1,5})(?:: Too many authentication failures)?(?: \[preauth\])?$`)
	acceptedSignIn = regexp.MustCompile(`^Accepted \S+ for (\S+) from ([0-9A-Fa-f:.]+)(?:%[\w.-]+)? port (\d{1,5}) ssh2(?:$|:)`)
)

// read reads one message of sshd's.
func (s *signIns) read(ctx context.Context, m string) {
	if f := failedSignIn.FindStringSubmatch(m); f != nil {
		if peer, ok := peerOf(f[1], f[2]); ok {
			s.add(ctx, peer, false)
		}
		return
	}
	f := acceptedSignIn.FindStringSubmatch(m)
	if f == nil {
		return
	}
	peer, ok := peerOf(f[2], f[3])
	if !ok {
		return
	}
	if hosted, err := s.account(f[1]); err != nil || hosted {
		return
	}
	s.add(ctx, peer, true)
}

func peerOf(address, port string) (netip.AddrPort, bool) {
	a, err := netip.ParseAddr(address)
	p, perr := strconv.ParseUint(port, 10, 16)
	return netip.AddrPortFrom(a.Unmap(), uint16(p)), err == nil && perr == nil
}

func (s *signIns) add(ctx context.Context, peer netip.AddrPort, trusted bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !trusted {
		// Each connection counts once, whatever sshd says of its end.
		if slices.Contains(s.last[:], peer) {
			return
		}
		s.last[s.next%len(s.last)] = peer
		s.next++
	}
	now, a := s.now(), peer.Addr()
	t := s.unsent[a]
	if t == nil {
		if len(s.unsent) >= maxAttempts {
			s.forget(now)
			if len(s.unsent) >= maxAttempts {
				return
			}
		}
		t = &attemptsFrom{own: a.IsLoopback() || slices.Contains(s.own(), a)}
		s.unsent[a] = t
	}
	t.last = now
	if trusted {
		t.trusted = true
	} else {
		t.failed++
	}
	if !s.waiting {
		s.waiting = true
		time.AfterFunc(gatherSignIns, func() {
			if ctx.Err() == nil {
				s.wake()
			}
		})
	}
}

// forget drops what is too old to matter. The caller holds s.mu.
func (s *signIns) forget(now time.Time) {
	for a, t := range s.unsent {
		if !t.trusted && now.Sub(t.last) > signInWindow {
			delete(s.unsent, a)
		}
	}
}

func (s *signIns) wake() {
	select {
	case s.ready <- struct{}{}:
	default:
	}
}

// take returns attempts to send, or nil. If they could not be sent, give them to
// putBack.
func (s *signIns) take() *agentv1.SignInReport {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.waiting = false
	s.forget(s.now())
	out := &agentv1.SignInReport{}
	for a, t := range s.unsent {
		if len(out.Attempts) == maxAttemptsSent {
			break
		}
		out.Attempts = append(out.Attempts, &agentv1.SignInAttempts{Address: a.String(), Failed: t.failed, Trusted: t.trusted, Own: t.own})
		delete(s.unsent, a)
	}
	if len(out.Attempts) == 0 {
		return nil
	}
	return out
}

func (s *signIns) putBack(r *agentv1.SignInReport) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, t := range r.GetAttempts() {
		a, err := netip.ParseAddr(t.GetAddress())
		if err != nil {
			continue
		}
		n := s.unsent[a]
		if n == nil {
			n = &attemptsFrom{last: s.now(), own: t.GetOwn()}
			s.unsent[a] = n
		}
		n.failed += t.GetFailed()
		n.trusted = n.trusted || t.GetTrusted()
	}
}

// followSSHD follows the messages of the node's sshd. The journal itself notes
// the unit and the user of whoever writes a line, so the lines of a project,
// which can say anything, are not among them.
func followSSHD(ctx context.Context, line func(string)) error {
	// Once nobody reads, journalctl has to end, or it would go on for ever.
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	const root = "_UID=0"
	return readJournal(ctx, []string{
		"--follow", "--lines=0", "--quiet", "--no-pager", "--output=json", "--output-fields=MESSAGE",
		root, "_SYSTEMD_UNIT=ssh.service", "+", root, "_SYSTEMD_UNIT=sshd.service",
	}, func(r io.Reader) error {
		defer cancel()
		return readMessages(r, line)
	})
}

// readMessages calls line with each message of journalctl's JSON output, until
// that ends.
func readMessages(r io.Reader, line func(string)) error {
	sc := bufio.NewScanner(r)
	sc.Buffer(nil, maxJournalLine)
	for sc.Scan() {
		var e struct {
			Message json.RawMessage `json:"MESSAGE"`
		}
		if json.Unmarshal(sc.Bytes(), &e) != nil {
			continue
		}
		var text string
		if json.Unmarshal(e.Message, &text) != nil {
			// What is not text comes as a list of its bytes.
			var raw []byte
			if json.Unmarshal(e.Message, &raw) != nil {
				continue
			}
			text = string(raw)
		}
		line(text)
	}
	return sc.Err()
}

func isHostingAccount(name string) (bool, error) {
	u, err := user.Lookup(name)
	if err != nil {
		return false, err
	}
	uid, err := strconv.ParseUint(u.Uid, 10, 32)
	return uid >= account.MinUID && uid <= account.MaxUID, err
}

func ownAddresses() []netip.Addr {
	list, err := net.InterfaceAddrs()
	if err != nil {
		return nil
	}
	var out []netip.Addr
	for _, a := range list {
		if p, err := netip.ParsePrefix(a.String()); err == nil {
			out = append(out, p.Addr().Unmap())
		}
	}
	return out
}
