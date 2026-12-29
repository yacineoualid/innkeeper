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
	"github.com/yacineoualid/innkeeper/internal/agent/mailserver"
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

// signIns follows what sshd and the mail server say of attempts to sign in to the
// node, until the stream takes it (ADR-0029, decision 12).
type signIns struct {
	now func() time.Time
	log *slog.Logger
	// follow calls line with each new message of sshd's, until ctx ends or it
	// cannot go on, and followMail with those of Postfix and Dovecot.
	follow, followMail func(ctx context.Context, line func(string)) error
	// mail gets everything that the mail server says, too; nil for nobody.
	mail func(line string)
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
	failed, mail uint32
	ftp          uint32
	trusted, own bool
}

func newSignIns() *signIns {
	return &signIns{
		now: time.Now, log: slog.Default(), follow: followSSHD, followMail: followMail, account: isHostingAccount, own: ownAddresses,
		unsent: map[netip.Addr]*attemptsFrom{}, ready: make(chan struct{}, 1),
	}
}

func (s *signIns) run(ctx context.Context) {
	var wg sync.WaitGroup
	wg.Go(func() { s.keepFollowing(ctx, "sshd", s.follow, s.read) })
	if s.followMail != nil {
		wg.Go(func() { s.keepFollowing(ctx, "the mail server", s.followMail, s.readMail) })
	}
	wg.Wait()
}

func (s *signIns) keepFollowing(ctx context.Context, whom string, follow func(context.Context, func(string)) error, read func(context.Context, string)) {
	wait := time.Second
	for ctx.Err() == nil {
		began := time.Now()
		err := follow(ctx, func(m string) { read(ctx, m) })
		if ctx.Err() != nil {
			return
		}
		if time.Since(began) > time.Minute {
			wait = time.Second
		}
		s.log.Warn("cannot follow what "+whom+" says; trying again", "error", err, "retry_in", wait)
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

// What Postfix says of a wrong password, and Dovecot at the end of a connection with
// some. The name of the other side's machine comes from its own DNS, and has no
// brackets. The user name in Dovecot's line may be anything, a whole such line too,
// so only what Dovecot wrote behind it counts.
var (
	postfixRefused = regexp.MustCompile(`^warning: [\w.-]+\[([0-9A-Fa-f:.]+)\]: SASL [\w-]+ authentication failed`)
	dovecotRefused = regexp.MustCompile(`^(?:imap|pop3)-login: .*\(auth failed, (\d{1,6}) attempts.*, rip=([0-9A-Fa-f:.]+), lip=[0-9A-Fa-f:.]+(?:, (?:TLS|secured|session=<[\w+/=]*>)[^,]*)*$`)
)

// readMail reads one message of Postfix's or Dovecot's.
func (s *signIns) readMail(ctx context.Context, m string) {
	if s.mail != nil {
		s.mail(m)
	}
	address, n := "", uint64(1)
	if f := postfixRefused.FindStringSubmatch(m); f != nil {
		address = f[1]
	} else if f := dovecotRefused.FindStringSubmatch(m); f != nil {
		address = f[2]
		n, _ = strconv.ParseUint(f[1], 10, 32)
	}
	if a, err := netip.ParseAddr(address); err == nil {
		s.note(ctx, a.Unmap(), func(t *attemptsFrom) { t.mail += uint32(min(n, 1000)) }) //nolint:gosec // capped
	}
}

func peerOf(address, port string) (netip.AddrPort, bool) {
	a, err := netip.ParseAddr(address)
	p, perr := strconv.ParseUint(port, 10, 16)
	return netip.AddrPortFrom(a.Unmap(), uint16(p)), err == nil && perr == nil
}

func (s *signIns) add(ctx context.Context, peer netip.AddrPort, trusted bool) {
	if trusted {
		s.note(ctx, peer.Addr(), func(t *attemptsFrom) { t.trusted = true })
		return
	}
	// Each connection counts once, whatever sshd says of its end.
	s.mu.Lock()
	again := slices.Contains(s.last[:], peer)
	if !again {
		s.last[s.next%len(s.last)] = peer
		s.next++
	}
	s.mu.Unlock()
	if !again {
		s.note(ctx, peer.Addr(), func(t *attemptsFrom) { t.failed++ })
	}
}

// note remembers something of an address, and has it sent soon.
// failedFTP notes a password for an FTP account that was wrong (ADR-0062).
func (s *signIns) failedFTP(from netip.Addr) {
	s.note(context.Background(), from.Unmap(), func(t *attemptsFrom) { t.ftp++ })
}

func (s *signIns) note(ctx context.Context, a netip.Addr, what func(*attemptsFrom)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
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
	what(t)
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
		out.Attempts = append(out.Attempts, &agentv1.SignInAttempts{Address: a.String(), Failed: t.failed, Trusted: t.trusted, Own: t.own, MailFailed: t.mail, FtpFailed: t.ftp})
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
		n.mail += t.GetMailFailed()
		n.ftp += t.GetFtpFailed()
		n.trusted = n.trusted || t.GetTrusted()
	}
}

// followSSHD follows the messages of the node's sshd. The journal itself notes
// the unit and the user of whoever writes a line, so the lines of a project,
// which can say anything, are not among them.
func followSSHD(ctx context.Context, line func(string)) error {
	const root = "_UID=0"
	return followJournal(ctx, line, root, "_SYSTEMD_UNIT=ssh.service", "+", root, "_SYSTEMD_UNIT=sshd.service")
}

// followMail follows those of the node's Postfix and Dovecot, in whose units no
// project runs anything.
func followMail(ctx context.Context, line func(string)) error {
	var of []string
	for _, u := range append(mailserver.PostfixServices(), mailserver.DovecotService) {
		if len(of) > 0 {
			of = append(of, "+")
		}
		of = append(of, "_SYSTEMD_UNIT="+u)
	}
	return followJournal(ctx, line, of...)
}

func followJournal(ctx context.Context, line func(string), of ...string) error {
	// Once nobody reads, journalctl has to end, or it would go on for ever.
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	return readJournal(ctx, append([]string{
		"--follow", "--lines=0", "--quiet", "--no-pager", "--output=json", "--output-fields=MESSAGE",
	}, of...), func(r io.Reader) error {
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
