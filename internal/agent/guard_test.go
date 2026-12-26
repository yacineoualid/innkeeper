// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
)

func newTestSignIns(t *testing.T) (*signIns, *time.Time) {
	now := time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)
	s := newSignIns()
	s.now, s.log = func() time.Time { return now }, slog.New(slog.DiscardHandler)
	s.own = func() []netip.Addr { return []netip.Addr{netip.MustParseAddr("198.51.100.1")} }
	s.account = func(name string) (bool, error) {
		if name == "gone" {
			return false, errors.New("unknown user")
		}
		return name == "shop", nil
	}
	return s, &now
}

func attempts(r *agentv1.SignInReport) string {
	var out []string
	for _, a := range r.GetAttempts() {
		s := fmt.Sprintf("%s %d", a.GetAddress(), a.GetFailed())
		if a.GetTrusted() {
			s += " trusted"
		}
		if a.GetMailFailed() > 0 {
			s += fmt.Sprintf(" mail %d", a.GetMailFailed())
		}
		if a.GetOwn() {
			s += " own"
		}
		out = append(out, s)
	}
	slices.Sort(out)
	return strings.Join(out, ", ")
}

func TestReadSignIns(t *testing.T) {
	for name, c := range map[string]struct{ line, want string }{
		"closed":         {"Connection closed by authenticating user root 192.0.2.7 port 40001 [preauth]", "192.0.2.7 1"},
		"unknown user":   {"Disconnected from invalid user admin 192.0.2.7 port 40001 [preauth]", "192.0.2.7 1"},
		"reset":          {"Connection reset by invalid user oracle 192.0.2.7 port 40001 [preauth]", "192.0.2.7 1"},
		"too many":       {"Disconnecting authenticating user root 192.0.2.7 port 40001: Too many authentication failures [preauth]", "192.0.2.7 1"},
		"IPv6":           {"Connection closed by invalid user x 2001:db8::7 port 40001 [preauth]", "2001:db8::7 1"},
		"IPv4 in IPv6":   {"Connection closed by invalid user x ::ffff:192.0.2.7 port 40001 [preauth]", "192.0.2.7 1"},
		"no user name":   {"Connection closed by invalid user  192.0.2.7 port 40001 [preauth]", "192.0.2.7 1"},
		"link-local":     {"Connection closed by invalid user x fe80::1%eth0 port 40001 [preauth]", "fe80::1 1"},
		"itself":         {"Connection closed by invalid user x 127.0.0.1 port 40001 [preauth]", "127.0.0.1 1 own"},
		"its address":    {"Connection closed by invalid user x 198.51.100.1 port 40001 [preauth]", "198.51.100.1 1 own"},
		"signed in":      {"Accepted publickey for ada from 192.0.2.7 port 40001 ssh2: ED25519 SHA256:abc", "192.0.2.7 0 trusted"},
		"a password":     {"Accepted password for ada from 192.0.2.7 port 40001 ssh2", "192.0.2.7 0 trusted"},
		"a project":      {"Accepted publickey for shop from 192.0.2.7 port 40001 ssh2: ED25519 SHA256:abc", ""},
		"nobody":         {"Accepted publickey for gone from 192.0.2.7 port 40001 ssh2: ED25519 SHA256:abc", ""},
		"each password":  {"Failed password for root from 192.0.2.7 port 40001 ssh2", ""},
		"a port scan":    {"Connection closed by 192.0.2.7 port 40001", ""},
		"a check":        {"Connection closed by 192.0.2.7 port 40001 [preauth]", ""},
		"signed out":     {"Disconnected from user ada 192.0.2.7 port 40001", ""},
		"no address":     {"Connection closed by invalid user x 192.0.2.777 port 40001 [preauth]", ""},
		"no port":        {"Connection closed by invalid user x 192.0.2.7 port 99999 [preauth]", ""},
		"another line":   {"Invalid user admin from 192.0.2.7 port 40001", ""},
		"cut off":        {"Connection closed by invalid user " + strings.Repeat("a", 990), ""},
		"forged end":     {"Connection closed by invalid user x 203.0.113.9 port 22 [preauth] 192.0.2.7 port 40001 [preauth]", "192.0.2.7 1"},
		"forged reason":  {"Disconnecting invalid user x 203.0.113.9 port 22: Too many authentication failures [preauth] 192.0.2.7 port 40001: Too many authentication failures [preauth]", "192.0.2.7 1"},
		"forged line":    {`Connection closed by invalid user x\nConnection closed by invalid user y 203.0.113.9 port 22 [preauth] 192.0.2.7 port 40001 [preauth]`, "192.0.2.7 1"},
		"forged sign-in": {"Connection closed by invalid user Accepted publickey for ada from 203.0.113.9 port 22 ssh2 192.0.2.7 port 40001 [preauth]", "192.0.2.7 1"},
		"forged in full": {"Invalid user Accepted password for ada from 203.0.113.9 port 22 ssh2 from 192.0.2.7 port 40001", ""},
	} {
		s, _ := newTestSignIns(t)
		s.read(t.Context(), c.line)
		if got := attempts(s.take()); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}

func TestReadMailSignIns(t *testing.T) {
	const dovecot = "imap-login: Disconnected: Connection closed (auth failed, 2 attempts in 4 secs): user=<%s>, method=PLAIN, rip=%s, lip=192.0.2.10, TLS: Connection closed, session=<xt7q2n5j4uvAAAIK>"
	for name, c := range map[string]struct{ line, want string }{
		"IMAP":                {fmt.Sprintf(dovecot, "anna@example.com", "192.0.2.7"), "192.0.2.7 0 mail 2"},
		"POP3, AlmaLinux":     {"pop3-login: Aborted login (auth failed, 1 attempts in 2 secs): user=<x>, method=PLAIN, rip=2001:db8::7, lip=2001:db8::1, TLS, session=<8h39635jhs/AAAIK>", "2001:db8::7 0 mail 1"},
		"without a session":   {"imap-login: Disconnected (auth failed, 1 attempts in 2 secs): user=<>, method=PLAIN, rip=192.0.2.7, lip=192.0.2.10, TLS", "192.0.2.7 0 mail 1"},
		"a forged user":       {fmt.Sprintf(dovecot, "x>, method=PLAIN, rip=203.0.113.9, lip=192.0.2.10, TLS", "192.0.2.7"), "192.0.2.7 0 mail 2"},
		"the server's own":    {fmt.Sprintf(dovecot, "anna@example.com", "198.51.100.1"), "198.51.100.1 0 mail 2 own"},
		"sending":             {"warning: unknown[192.0.2.7]: SASL PLAIN authentication failed: (reason unavailable), sasl_username=anna@example.com", "192.0.2.7 0 mail 1"},
		"sending, with name":  {"warning: mail.example.net[192.0.2.7]: SASL LOGIN authentication failed: UGFzc3dvcmQ6", "192.0.2.7 0 mail 1"},
		"signed in":           {"imap-login: Login: user=<anna@example.com>, method=PLAIN, rip=192.0.2.7, lip=192.0.2.10, mpid=1, TLS, session=<8h39635jhs/AAAIK>", ""},
		"no password at all":  {"imap-login: Disconnected: Connection closed (no auth attempts in 0 secs): user=<>, rip=192.0.2.7, lip=192.0.2.10, TLS, session=<8h39635jhs/AAAIK>", ""},
		"a sender's nonsense": {"NOQUEUE: reject: RCPT from unknown[192.0.2.7]: 554 5.7.1 <warning: x[203.0.113.9]: SASL PLAIN authentication failed>", ""},
		"cut off":             {"imap-login: Disconnected: Connection closed (auth failed, 2 attempts in 4 secs): user=<x, rip=203.0.113.9, lip=1.2.3.4, and more", ""},
	} {
		s, _ := newTestSignIns(t)
		s.readMail(t.Context(), c.line)
		if got := attempts(s.take()); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
	// Both kinds of one address go together, and come back if they could not be sent.
	s, _ := newTestSignIns(t)
	s.read(t.Context(), "Connection closed by invalid user x 192.0.2.7 port 1 [preauth]")
	s.readMail(t.Context(), fmt.Sprintf(dovecot, "anna", "192.0.2.7"))
	s.putBack(s.take())
	if got := attempts(s.take()); got != "192.0.2.7 1 mail 2" {
		t.Errorf("together: %q", got)
	}
}

func TestSignInsUntilSent(t *testing.T) {
	s, now := newTestSignIns(t)
	fail := func(address string, port int) {
		s.read(t.Context(), fmt.Sprintf("Connection closed by invalid user x %s port %d [preauth]", address, port))
	}
	if s.take() != nil {
		t.Error("something to tell of nothing")
	}
	fail("192.0.2.7", 1)
	fail("192.0.2.7", 1) // the same connection
	fail("192.0.2.7", 2)
	fail("192.0.2.8", 1)
	s.read(t.Context(), "Accepted publickey for ada from 192.0.2.8 port 9 ssh2")
	select {
	case <-s.ready:
	case <-time.After(5 * time.Second):
		t.Fatal("the stream is not told")
	}
	r := s.take()
	if got := attempts(r); got != "192.0.2.7 2, 192.0.2.8 1 trusted" {
		t.Errorf("took %q", got)
	}
	// It could not be sent, and there was more meanwhile.
	fail("192.0.2.7", 3)
	s.putBack(r)
	if got := attempts(s.take()); got != "192.0.2.7 3, 192.0.2.8 1 trusted" || s.take() != nil {
		t.Errorf("took %q", got)
	}
	// What is old does not matter any longer, but who signed in does.
	fail("192.0.2.7", 4)
	s.read(t.Context(), "Accepted publickey for ada from 192.0.2.8 port 10 ssh2")
	*now = now.Add(signInWindow + time.Second)
	if got := attempts(s.take()); got != "192.0.2.8 0 trusted" {
		t.Errorf("took %q", got)
	}
	// A flood takes no more memory than it may.
	for i := range maxAttempts + 100 {
		fail(netip.AddrFrom4([4]byte{10, 0, byte(i >> 8), byte(i)}).String(), 5)
	}
	if len(s.unsent) != maxAttempts {
		t.Errorf("%d addresses are remembered", len(s.unsent))
	}
	if r := s.take(); len(r.GetAttempts()) != maxAttemptsSent {
		t.Errorf("%d addresses in a message", len(r.GetAttempts()))
	}
}

func TestReadMessages(t *testing.T) {
	in := `{"MESSAGE":"one","_UID":"0"}` + "\nnot JSON\n" + `{"MESSAGE":[116,119,195,182]}` + "\n" + `{"MESSAGE":null}` + "\n" + `{"MESSAGE":"three"}` + "\n"
	var got []string
	if err := readMessages(strings.NewReader(in), func(s string) { got = append(got, s) }); err != nil || !slices.Equal(got, []string{"one", "twö", "", "three"}) {
		t.Errorf("%q, %v", got, err)
	}
	if err := readMessages(strings.NewReader(strings.Repeat("x", maxJournalLine+1)), func(string) {}); err == nil {
		t.Error("an endless line")
	}
}

func TestFollowAgain(t *testing.T) {
	s, _ := newTestSignIns(t)
	ctx, cancel := context.WithCancel(t.Context())
	n := 0
	s.follow = func(_ context.Context, line func(string)) error {
		n++
		line(fmt.Sprintf("Connection closed by invalid user x 192.0.2.7 port %d [preauth]", n))
		if n == 2 {
			cancel()
		}
		return errors.New("journalctl ended")
	}
	s.run(ctx)
	if got := attempts(s.take()); n != 2 || got != "192.0.2.7 2" {
		t.Errorf("followed %d times: %q", n, got)
	}
}

func TestGuard(t *testing.T) {
	root := t.TempDir()
	(&fakeNode{T: t}).write(root, nftProgram, "")
	if err := os.MkdirAll(filepath.Join(root, "run"), 0o755); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)
	ssh, loaded, loads, asked := []uint32{22}, "", 0, 0
	var refuse error
	g := newGuard(func(context.Context) ([]uint32, error) { return ssh, nil })
	g.root, g.now, g.log = root, func() time.Time { return now }, slog.New(slog.DiscardHandler)
	g.useRequeue(func(kind, id string) {
		if kind != GuardKind || id != "n1" {
			t.Errorf("asked for %s %s", kind, id)
		}
		asked++
	})
	g.run = func(context.Context, string, ...string) error {
		if refuse != nil {
			return refuse
		}
		b, err := os.ReadFile(g.path(guardFile))
		loaded, loads = string(b), loads+1
		return err
	}
	g.out = func(context.Context, string, ...string) (string, error) {
		if !strings.Contains(loaded, "chain input") {
			return "", errors.New("no such file or directory")
		}
		return loaded, nil
	}
	ban := func(address string, left time.Duration) *agentv1.GuardBan {
		return &agentv1.GuardBan{Address: address, Until: timestamppb.New(now.Add(left))}
	}
	apply := func(bans ...*agentv1.GuardBan) Result {
		loads = 0
		return g.Apply(t.Context(), &agentv1.DesiredObject{Id: "n1", Spec: &agentv1.DesiredObject_Guard{Guard: &agentv1.GuardSpec{Bans: bans, Ports: []uint32{8443, 8444}}}})
	}
	one, two := ban("192.0.2.7", 15*time.Minute), ban("2001:db8:1:2::/64", time.Hour)
	if res := apply(one, two, ban("192.0.2.9", -time.Second)); res.State != agentv1.ObjectState_OBJECT_STATE_READY || loads != 1 {
		t.Fatalf("applied: %+v, loaded %d times", res, loads)
	}
	for _, want := range []string{"192.0.2.7 timeout 900s", "2001:db8:1:2::/64 timeout 3600s", "tcp dport != { 22, 8443, 8444 } accept"} {
		if !strings.Contains(loaded, want) {
			t.Errorf("the rules lack %q:\n%s", want, loaded)
		}
	}
	if strings.Contains(loaded, "192.0.2.9") {
		t.Error("a ban that is over")
	}
	// The same again, and one that ended meanwhile, change nothing.
	if apply(one, two); loads != 0 {
		t.Error("the same bans were loaded again")
	}
	now = now.Add(30 * time.Minute)
	if apply(one, two); loads != 0 {
		t.Error("a ban that ended was taken away")
	}
	if apply(two); loads != 0 {
		t.Error("a ban that ended was taken away")
	}
	if apply(); loads != 1 || strings.Contains(loaded, "timeout 1800s") {
		t.Errorf("lifted: loaded %d times\n%s", loads, loaded)
	}
	// Something else took the table away, or sshd moved.
	apply(two)
	if g.check(t.Context()); asked != 0 {
		t.Error("asked for nothing")
	}
	loaded = ""
	if g.check(t.Context()); asked != 1 {
		t.Error("the table is gone, and nobody asked for it")
	}
	if apply(two); loads != 1 || !strings.Contains(loaded, "timeout 1800s") {
		t.Errorf("loaded %d times\n%s", loads, loaded)
	}
	ssh = []uint32{2222}
	if g.check(t.Context()); asked != 2 {
		t.Error("sshd moved, and nobody asked for it")
	}
	refuse = errors.New("syntax error")
	if res := apply(two); res.State != agentv1.ObjectState_OBJECT_STATE_FAILED || !strings.Contains(res.Message, "syntax error") {
		t.Errorf("refused: %+v", res)
	}
	refuse = nil
	if res := apply(ban("} drop #", time.Hour)); res.State != agentv1.ObjectState_OBJECT_STATE_FAILED {
		t.Errorf("not an address: %+v", res)
	}
	if res := g.Delete(t.Context(), nil); res.State != agentv1.ObjectState_OBJECT_STATE_DELETED || strings.Contains(loaded, "chain input") {
		t.Errorf("deleted: %+v\n%s", res, loaded)
	}
	if err := os.Remove(g.path(nftProgram)); err != nil {
		t.Fatal(err)
	}
	if res := apply(); res.State != agentv1.ObjectState_OBJECT_STATE_READY {
		t.Errorf("no bans, without nftables: %+v", res)
	}
	if res := apply(two); res.State != agentv1.ObjectState_OBJECT_STATE_FAILED {
		t.Errorf("bans without nftables: %+v", res)
	}
}

func TestGuardRules(t *testing.T) {
	now := time.Now()
	bans := map[string]time.Time{"192.0.2.7/32": now.Add(time.Hour), "192.0.2.8/32": now.Add(200 * time.Millisecond), "2001:db8:1:2::/64": now.Add(7 * 24 * time.Hour)}
	rules := guardRules([]uint32{22, 8443}, bans, now)
	if strings.Contains(rules, "timeout 0s") {
		t.Error("a ban without an end")
	}
	nft, err := exec.LookPath("nft")
	if err != nil || os.Geteuid() != 0 {
		t.Skip("nftables is not here")
	}
	file := filepath.Join(t.TempDir(), "rules.nft")
	for _, text := range []string{rules, guardRules([]uint32{22}, nil, now), guardHeader} {
		if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.CommandContext(t.Context(), nft, "-c", "-f", file).CombinedOutput(); err != nil { //nolint:gosec // a test's own file; -c changes nothing
			t.Errorf("nft: %v\n%s\n%s", err, out, text)
		}
	}
}
