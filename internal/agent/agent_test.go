// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/yacineoualid/innkeeper/internal/nodes"
	"github.com/yacineoualid/innkeeper/internal/pki"
	"github.com/yacineoualid/innkeeper/internal/secrets"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
	"github.com/yacineoualid/innkeeper/internal/store/storetest"
)

var bg = context.Background()

// controlPlane is a node service with its agent listener on loopback.
type controlPlane struct {
	t       *testing.T
	st      *store.Store
	svc     *nodes.Service
	address string
}

func newControlPlane(t *testing.T, cfg nodes.Config) *controlPlane {
	t.Helper()
	st := storetest.New(t)
	kek := make([]byte, secrets.KeySize)
	_, _ = rand.Read(kek)
	keyring, err := secrets.NewKeyring(kek)
	if err != nil {
		t.Fatal(err)
	}
	var lc net.ListenConfig
	ln, err := lc.Listen(bg, "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	cfg.AgentAddress = ln.Addr().String()
	svc, err := nodes.New(bg, st, keyring, cfg, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(bg)
	done := make(chan error, 1)
	go func() { done <- svc.ServeAgents(ctx, ln) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("ServeAgents: %v", err)
		}
	})
	return &controlPlane{t: t, st: st, svc: svc, address: cfg.AgentAddress}
}

func (c *controlPlane) token() string {
	c.t.Helper()
	tok, _, err := nodes.IssueJoinToken(bg, c.st, c.address, []string{"web"}, nil, nil, time.Now())
	if err != nil {
		c.t.Fatal(err)
	}
	return tok.String()
}

func (c *controlPlane) node(id uuid.UUID) db.Node {
	c.t.Helper()
	n, err := c.st.Queries().GetNode(bg, id)
	if err != nil {
		c.t.Fatal(err)
	}
	return n
}

var testFacts = Facts{
	Hostname:  "web-1",
	OS:        OSRelease{ID: "debian", VersionID: "13", PrettyName: "Debian GNU/Linux 13 (trixie)"},
	Kernel:    "6.12.0",
	Arch:      "amd64",
	CPUs:      2,
	CgroupV2:  true,
	Supported: true,
}

func TestJoin(t *testing.T) {
	cp := newControlPlane(t, nodes.Config{})
	dir := filepath.Join(t.TempDir(), "agent")
	tok := cp.token()

	id, err := Join(bg, tok, JoinOptions{StateDir: dir, Facts: testFacts})
	if err != nil {
		t.Fatal(err)
	}
	if id.Address != cp.address || !id.CA.Equal(cp.svc.CA()) {
		t.Errorf("identity %+v", id)
	}
	if n := cp.node(id.NodeID); n.Name != "web-1" || n.CertSerial != pki.Serial(id.Cert) {
		t.Errorf("node %+v", n)
	}
	for _, f := range []string{nodeFile, keyPairFile, caFile} {
		info, err := os.Stat(filepath.Join(dir, f))
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o600 {
			t.Errorf("%s has mode %v, want 0600", f, info.Mode().Perm())
		}
	}
	if info, err := os.Stat(dir); err != nil || info.Mode().Perm() != 0o700 {
		t.Errorf("state directory: %v %v, want mode 0700", info.Mode().Perm(), err)
	}
	loaded, err := LoadIdentity(dir)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.NodeID != id.NodeID || loaded.Address != id.Address || !loaded.Cert.Equal(id.Cert) ||
		!loaded.CA.Equal(id.CA) || !loaded.Key.Equal(id.Key) {
		t.Error("the saved identity differs")
	}

	// Joining again needs --force and a new token.
	if _, err := Join(bg, cp.token(), JoinOptions{StateDir: dir, Facts: testFacts}); !errors.Is(err, ErrAlreadyJoined) {
		t.Errorf("second join = %v, want ErrAlreadyJoined", err)
	}
	if _, err := Join(bg, tok, JoinOptions{StateDir: dir, Force: true, Facts: testFacts}); err == nil ||
		!strings.Contains(err.Error(), "already used") {
		t.Errorf("join with a used token = %v", err)
	}
	if again, _ := LoadIdentity(dir); again == nil || again.NodeID != id.NodeID {
		t.Error("a failed join changed the state")
	}
	forced, err := Join(bg, cp.token(), JoinOptions{StateDir: dir, Force: true, Facts: testFacts})
	if err != nil {
		t.Fatal(err)
	}
	if forced.NodeID == id.NodeID {
		t.Error("joining again kept the node ID")
	}
}

func TestJoinChecksThePinnedCA(t *testing.T) {
	cp := newControlPlane(t, nodes.Config{})
	tok, err := pki.ParseJoinToken(cp.token())
	if err != nil {
		t.Fatal(err)
	}
	other, err := pki.NewCA(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	tok.CAFingerprint = other.Fingerprint()
	dir := t.TempDir()
	_, err = Join(bg, tok.String(), JoinOptions{StateDir: dir, Facts: testFacts})
	if err == nil || !strings.Contains(err.Error(), "join token") {
		t.Errorf("join with another CA pinned = %v", err)
	}
	if _, err := LoadIdentity(dir); !errors.Is(err, ErrNotJoined) {
		t.Errorf("after a failed join: %v, want ErrNotJoined", err)
	}
	if _, err := Join(bg, "ikjoin_nonsense", JoinOptions{StateDir: dir}); err == nil {
		t.Error("joined with a bad token")
	}
}

func TestLoadIdentity(t *testing.T) {
	cp := newControlPlane(t, nodes.Config{})
	dir := t.TempDir()
	if _, err := LoadIdentity(dir); !errors.Is(err, ErrNotJoined) {
		t.Fatalf("empty directory: %v, want ErrNotJoined", err)
	}
	if _, err := Join(bg, cp.token(), JoinOptions{StateDir: dir, Facts: testFacts}); err != nil {
		t.Fatal(err)
	}
	good, err := os.ReadFile(filepath.Join(dir, keyPairFile))
	if err != nil {
		t.Fatal(err)
	}
	for name, damage := range map[string]func(){
		"bad node.json": func() { write(t, filepath.Join(dir, nodeFile), "{") },
		"bad node ID":   func() { write(t, filepath.Join(dir, nodeFile), `{"node_id":"x","address":"a:1"}`) },
		"another node":  func() { write(t, filepath.Join(dir, nodeFile), `{"node_id":"`+uuid.NewString()+`","address":"a:1"}`) },
		"no key":        func() { write(t, filepath.Join(dir, keyPairFile), "") },
		"no CA":         func() { _ = os.Remove(filepath.Join(dir, caFile)) },
	} {
		id := mustIdentity(t, dir)
		damage()
		if _, err := LoadIdentity(dir); err == nil || errors.Is(err, ErrNotJoined) {
			t.Errorf("%s: LoadIdentity = %v, want an error", name, err)
		}
		// Restore.
		if err := id.Save(dir); err != nil {
			t.Fatal(err)
		}
		write(t, filepath.Join(dir, keyPairFile), string(good))
	}
}

func mustIdentity(t *testing.T, dir string) *Identity {
	t.Helper()
	id, err := LoadIdentity(dir)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func write(t *testing.T, path, s string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(s), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestParseKeyPairChecksTheMatch(t *testing.T) {
	cp := newControlPlane(t, nodes.Config{})
	dir := t.TempDir()
	id, err := Join(bg, cp.token(), JoinOptions{StateDir: dir, Facts: testFacts})
	if err != nil {
		t.Fatal(err)
	}
	other, err := pki.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	if err := saveKeyPair(dir, other, id.Cert); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadIdentity(dir); err == nil || !strings.Contains(err.Error(), "does not match") {
		t.Errorf("LoadIdentity with a mismatched key = %v", err)
	}
}

// fakeClock is a settable clock.
type fakeClock struct {
	mu sync.Mutex
	d  time.Duration
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return time.Now().Add(c.d)
}

func (c *fakeClock) Set(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.d = d
}

// factsSource is a settable source of facts.
type factsSource struct {
	mu sync.Mutex
	f  Facts
}

func (s *factsSource) Get() Facts {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.f
}

func (s *factsSource) Set(f Facts) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.f = f
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// TestAgent runs the agent against the control plane: it waits to be
// joined, connects, reports facts, renews its certificate, notices its
// removal and connects again once joined again.
func TestAgent(t *testing.T) {
	cp := newControlPlane(t, nodes.Config{HeartbeatInterval: 100 * time.Millisecond})
	dir := t.TempDir()
	clock := &fakeClock{}
	facts := &factsSource{f: testFacts}
	a := New(Config{StateDir: dir, Facts: facts.Get, Now: clock.Now, PollInterval: 20 * time.Millisecond}, slog.New(slog.DiscardHandler))
	ctx, cancel := context.WithCancel(bg)
	done := make(chan error, 1)
	go func() { done <- a.Run(ctx) }()
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("Run: %v", err)
		}
	}()

	// It waits to be joined, then connects within the poll interval.
	time.Sleep(50 * time.Millisecond)
	if cp.svc.Connected() != 0 {
		t.Fatal("connected before joining")
	}
	id, err := Join(bg, cp.token(), JoinOptions{StateDir: dir, Facts: testFacts})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the agent to connect", func() bool { return cp.svc.Connected() == 1 && cp.node(id.NodeID).LastSeenAt != nil })

	// New facts are reported at the next heartbeat.
	changed := testFacts
	changed.Kernel = "6.13.0"
	facts.Set(changed)
	waitFor(t, "the new facts", func() bool { return bytes.Contains(cp.node(id.NodeID).Facts, []byte("6.13.0")) })

	// Past two thirds of the certificate's lifetime, it renews.
	first := pki.Serial(id.Cert)
	clock.Set(21 * 24 * time.Hour)
	waitFor(t, "a renewal", func() bool { return cp.node(id.NodeID).CertSerial != first })
	clock.Set(0)
	time.Sleep(300 * time.Millisecond) // let a renewal in flight finish
	saved := mustIdentity(t, dir)
	if pki.Serial(saved.Cert) == first || pki.Serial(saved.Cert) != cp.node(id.NodeID).CertSerial {
		t.Errorf("saved serial %s, node serial %s, first %s", pki.Serial(saved.Cert), cp.node(id.NodeID).CertSerial, first)
	}
	if cp.svc.Connected() != 1 {
		t.Error("the stream ended at renewal")
	}

	// Removed, it disconnects and stays away.
	if _, err := cp.st.Queries().RemoveNode(bg, db.RemoveNodeParams{ID: id.NodeID, Now: time.Now()}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the stream to close", func() bool { return cp.svc.Connected() == 0 })
	time.Sleep(200 * time.Millisecond)
	if cp.svc.Connected() != 0 {
		t.Error("a removed node reconnected")
	}

	// Joined again, it connects as the new node.
	again, err := Join(bg, cp.token(), JoinOptions{StateDir: dir, Force: true, Facts: testFacts})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the agent to reconnect", func() bool { return cp.node(again.NodeID).LastSeenAt != nil })
}

// busyOnItsOwn counts how often its own work began.
type busyOnItsOwn struct {
	echoSites
	began atomic.Int32
}

func (b *busyOnItsOwn) background(ctx context.Context) {
	b.began.Add(1)
	<-ctx.Done()
}

// What works on its own does so once, however many kinds of objects it is there for:
// otherwise the mail server's spam filter was looked after twice.
func TestBackgroundWorkIsDoneOnce(t *testing.T) {
	both, other := &busyOnItsOwn{}, &busyOnItsOwn{}
	a := New(Config{
		StateDir: t.TempDir(), Facts: func() Facts { return testFacts },
		Reconcilers: map[string]Reconciler{"server": both, "domain": both, "zone": other},
	}, slog.New(slog.DiscardHandler))
	w := a.startWorker(t.Context(), uuid.New())
	waitFor(t, "both to work", func() bool { return both.began.Load() > 0 && other.began.Load() > 0 })
	time.Sleep(50 * time.Millisecond)
	w.stop()
	if n, m := both.began.Load(), other.began.Load(); n != 1 || m != 1 {
		t.Errorf("began %d and %d times", n, m)
	}
}

// TestAgentNoticesANewIdentity checks that joining again while connected
// moves the stream to the new node.
func TestAgentNoticesANewIdentity(t *testing.T) {
	cp := newControlPlane(t, nodes.Config{HeartbeatInterval: 50 * time.Millisecond})
	dir := t.TempDir()
	id, err := Join(bg, cp.token(), JoinOptions{StateDir: dir, Facts: testFacts})
	if err != nil {
		t.Fatal(err)
	}
	a := New(Config{StateDir: dir, Facts: func() Facts { return testFacts }, PollInterval: 20 * time.Millisecond}, slog.New(slog.DiscardHandler))
	ctx, cancel := context.WithCancel(bg)
	done := make(chan error, 1)
	go func() { done <- a.Run(ctx) }()
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("Run: %v", err)
		}
	}()
	waitFor(t, "the agent to connect", func() bool { return cp.node(id.NodeID).LastSeenAt != nil })

	again, err := Join(bg, cp.token(), JoinOptions{StateDir: dir, Force: true, Facts: testFacts})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the agent to connect as the new node", func() bool { return cp.node(again.NodeID).LastSeenAt != nil })
}

func TestBackoff(t *testing.T) {
	var b backoff
	want := []time.Duration{1, 2, 4, 8, 16, 32, 60, 60}
	for i, w := range want {
		full := w * time.Second
		d := b.next()
		if d < full/2 || d > full {
			t.Errorf("attempt %d: %v, want between %v and %v", i, d, full/2, full)
		}
	}
	b.reset()
	if d := b.next(); d > time.Second {
		t.Errorf("after reset: %v", d)
	}
}

func TestRenewalDue(t *testing.T) {
	cp := newControlPlane(t, nodes.Config{})
	id, err := Join(bg, cp.token(), JoinOptions{StateDir: t.TempDir(), Facts: testFacts})
	if err != nil {
		t.Fatal(err)
	}
	if renewalDue(id.Cert, time.Now()) {
		t.Error("a new certificate is due for renewal")
	}
	if !renewalDue(id.Cert, time.Now().Add(21*24*time.Hour)) {
		t.Error("a certificate 21 days old is not due for renewal")
	}
}

func TestFactsProto(t *testing.T) {
	p := testFacts.Proto()
	if p.GetHostname() != "web-1" || p.GetOsId() != "debian" || p.GetOsVersion() != "13" ||
		p.GetOsName() != "Debian GNU/Linux 13 (trixie)" || p.GetCpus() != 2 || !p.GetCgroupV2() || !p.GetSupported() {
		t.Errorf("Proto = %v", p)
	}
}
