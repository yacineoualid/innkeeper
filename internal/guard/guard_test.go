// SPDX-License-Identifier: AGPL-3.0-only

package guard

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	guardv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/guard/v1"
	"github.com/yacineoualid/innkeeper/gen/go/innkeeper/guard/v1/guardv1connect"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/lately/latelytest"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
	"github.com/yacineoualid/innkeeper/internal/store/storetest"
)

var bg = context.Background()

const stranger = "192.0.2.7"

// harness is a service with the main server and another one.
type harness struct {
	*testing.T
	st          *store.Store
	svc         *Service
	now         time.Time
	main, other uuid.UUID
	user        uuid.UUID
	woken       int
	changed     []uuid.UUID // sites
}

func newHarness(t *testing.T) *harness {
	h := &harness{T: t, st: storetest.New(t), now: time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)}
	latelytest.Watch(t, h.st)
	h.svc = New(h.st, Config{
		Ports: []uint32{8443, 8444}, Now: func() time.Time { return h.now }, Notify: func(uuid.UUID) { h.woken++ },
		SiteChanged: func(_ context.Context, _ pgx.Tx, site uuid.UUID) error {
			h.changed = append(h.changed, site)
			return nil
		},
	}, slog.New(slog.DiscardHandler))
	h.main, h.other = h.addNode("main", "control", "edge"), h.addNode("web-2", "web")
	h.one(&h.user, "INSERT INTO users (email, name, webauthn_handle, created_at) VALUES ('ada@example.com', 'Ada', 'x', now()) RETURNING id")
	return h
}

func (h *harness) one(into any, sql string, args ...any) {
	h.Helper()
	if err := h.st.Pool().QueryRow(bg, sql, args...).Scan(into); err != nil {
		h.Fatal(err)
	}
}

func (h *harness) exec(sql string, args ...any) {
	h.Helper()
	if _, err := h.st.Pool().Exec(bg, sql, args...); err != nil {
		h.Fatal(err)
	}
}

func (h *harness) addNode(name string, roles ...string) uuid.UUID {
	h.Helper()
	id := uuid.New()
	if _, err := h.st.Queries().InsertNode(bg, db.InsertNodeParams{ID: id, Name: name, Roles: roles, Now: h.now, CertSerial: name, CertExpiresAt: h.now, Facts: []byte("{}")}); err != nil {
		h.Fatal(err)
	}
	return id
}

func (h *harness) ctx() context.Context {
	return auth.WithPrincipal(bg, &auth.Principal{UserID: h.user, Role: auth.RoleOwner})
}

// fail has the other server report failed connections.
func (h *harness) fail(address string, n uint32) {
	h.Helper()
	h.record(&agentv1.SignInAttempts{Address: address, Failed: n})
}

func (h *harness) record(a ...*agentv1.SignInAttempts) {
	h.Helper()
	if err := h.svc.Record(bg, h.other, &agentv1.SignInReport{Attempts: a}); err != nil {
		h.Fatal(err)
	}
}

func (h *harness) get() *guardv1.GetGuardResponse {
	h.Helper()
	r, err := h.svc.GetGuard(bg, nil)
	if err != nil {
		h.Fatal(err)
	}
	return r
}

// bans names the active bans, the newest first, with how long they last.
func (h *harness) bans() string {
	h.Helper()
	var out []string
	for _, b := range h.get().GetBans() {
		out = append(out, b.GetAddress()+" "+b.GetEndsAt().AsTime().Sub(b.GetBeganAt().AsTime()).String())
	}
	return strings.Join(out, ", ")
}

func (h *harness) spared() string {
	h.Helper()
	var out []string
	for _, s := range h.get().GetSpared() {
		out = append(out, fmt.Sprintf("%s %d %s", s.GetAddress(), s.GetFailures(), strings.TrimPrefix(s.GetReason().String(), "SPARED_REASON_")))
	}
	return strings.Join(out, ", ")
}

// spec returns what a server was told, and the object's generation.
func (h *harness) spec(node uuid.UUID) (*agentv1.GuardSpec, int64) {
	h.Helper()
	row, err := h.st.Queries().GetNodeObject(bg, db.GetNodeObjectParams{NodeID: node, Kind: kind, ObjectID: node})
	if err != nil {
		h.Fatal(err)
	}
	o := &agentv1.DesiredObject{}
	if err := proto.Unmarshal(row.Spec, o); err != nil {
		h.Fatal(err)
	}
	return o.GetGuard(), row.Generation
}

func (h *harness) sync() {
	h.Helper()
	if err := h.svc.SyncAll(bg); err != nil {
		h.Fatal(err)
	}
}

// Mailboxes are counted apart, and with more patience: phones try by themselves.
func TestMailSignIns(t *testing.T) {
	h := newHarness(t)
	h.record(&agentv1.SignInAttempts{Address: stranger, MailFailed: 29})
	h.fail(stranger, 4)
	if got := h.bans(); got != "" {
		t.Errorf("after 29 wrong passwords, and 4 over SSH: %s", got)
	}
	h.record(&agentv1.SignInAttempts{Address: stranger, MailFailed: 1})
	b := h.get().GetBans()
	if len(b) != 1 || b[0].GetFailures() != 30 || b[0].GetServer() != "web-2" || b[0].GetService() != guardv1.SignInService_SIGN_IN_SERVICE_MAIL {
		t.Fatalf("after 30: %v", b)
	}
	h.sync()
	if s, _ := h.spec(h.other); len(s.GetPorts()) != 0 {
		t.Errorf("a server without mail closes %v", s.GetPorts())
	}
	if _, err := h.st.Pool().Exec(bg, `WITH a AS (INSERT INTO hosting_accounts (name, node_id, cpu_percent, memory_bytes, processes, created_at, updated_at)
		VALUES ('shop', $1, 100, 1073741824, 100, now(), now()) RETURNING id)
		INSERT INTO mail_domains (account_id, name, selector, public_key, private_key, created_at, updated_at) SELECT id, 'example.com', 'ik1', 'p', 'x', now(), now() FROM a`, h.other); err != nil {
		t.Fatal(err)
	}
	h.sync()
	if s, _ := h.spec(h.other); fmt.Sprint(s.GetPorts()) != "[465 587 993 995]" {
		t.Errorf("a server with mail closes %v", s.GetPorts())
	}
}

// FTP programs try by themselves, too.
func TestFTPSignIns(t *testing.T) {
	h := newHarness(t)
	h.record(&agentv1.SignInAttempts{Address: stranger, FtpFailed: 29, MailFailed: 29})
	if got := h.bans(); got != "" {
		t.Errorf("after 29 wrong passwords each: %s", got)
	}
	h.record(&agentv1.SignInAttempts{Address: stranger, FtpFailed: 1})
	if b := h.get().GetBans(); len(b) != 1 || b[0].GetFailures() != 30 || b[0].GetService() != guardv1.SignInService_SIGN_IN_SERVICE_FTP {
		t.Fatalf("after 30: %v", b)
	}
	if _, err := h.st.Pool().Exec(bg, `INSERT INTO node_objects (node_id, kind, object_id, generation, spec, revision, deleted) VALUES ($1, 'ftp_server', $1, 1, '', 1, false)`, h.other); err != nil {
		t.Fatal(err)
	}
	h.sync()
	if s, _ := h.spec(h.other); fmt.Sprint(s.GetPorts()) != "[21 990]" {
		t.Errorf("a server with FTP closes %v", s.GetPorts())
	}
}

// An old server that leads visitors and mail on to a project is one address for all of them
// (ADR-0064).
func TestOldServerIsSpared(t *testing.T) {
	h := newHarness(t)
	const old, others = "203.0.113.77", "203.0.113.78"
	h.exec(`INSERT INTO hosting_accounts (name, node_id, cpu_percent, memory_bytes, processes, created_at, updated_at, led_from)
		VALUES ('shop', $1, 100, 1073741824, 100, now(), now(), ARRAY[$2, '2001:db8:7::1']::inet[])`, h.other, old)
	h.fail(old, 50)
	h.fail(others, 50)
	h.fail("2001:db8:7::99", 50) // the same network of 64 bits, as one has it
	if got := h.bans(); !strings.HasPrefix(got, others+" ") || strings.Contains(got, ",") {
		t.Errorf("banned: %s", got)
	}
	if got := h.spared(); !strings.Contains(got, old+" 50 OLD_SERVER") || !strings.Contains(got, "2001:db8:7::/64 50 OLD_SERVER") {
		t.Errorf("spared: %s", got)
	}
	h.exec(`UPDATE hosting_accounts SET led_from = '{}'`)
	h.fail(old, 50)
	if got := h.bans(); !strings.Contains(got, old+" ") {
		t.Errorf("once it leads nobody any longer: %s", got)
	}
}

func TestBans(t *testing.T) {
	h := newHarness(t)
	h.fail(stranger, 2)
	h.now = h.now.Add(9 * time.Minute)
	h.fail(stranger, 2)
	if got := h.bans(); got != "" {
		t.Errorf("after 4 failures: %s", got)
	}
	// The first two are too long ago by now.
	h.now = h.now.Add(2 * time.Minute)
	h.fail(stranger, 2)
	if got := h.bans(); got != "" {
		t.Errorf("after 4 failures within 10 minutes: %s", got)
	}
	h.fail(stranger, 1)
	b := h.get().GetBans()
	if len(b) != 1 || b[0].GetAddress() != stranger || b[0].GetFailures() != 5 || b[0].GetServer() != "web-2" || b[0].GetService() != guardv1.SignInService_SIGN_IN_SERVICE_SSH ||
		h.bans() != stranger+" 15m0s" {
		t.Fatalf("after 5: %v", b)
	}
	// What was under way counts for nothing.
	h.fail(stranger, 50)
	if h.now = h.now.Add(15 * time.Minute); h.bans() != "" || len(h.get().GetEnded()) != 1 {
		t.Errorf("after the ban: %s", h.bans())
	}
	h.fail(stranger, 4)
	if got := h.bans(); got != "" {
		t.Errorf("4 failures after the ban: %s", got)
	}
	// Whoever comes back stays out longer.
	for _, want := range []string{"1h0m0s", "6h0m0s", "24h0m0s", "168h0m0s", "168h0m0s"} {
		h.fail(stranger, 5)
		if got := h.bans(); got != stranger+" "+want {
			t.Errorf("banned %q, want %s", got, want)
		}
		h.now = h.now.Add(7 * 24 * time.Hour)
	}
	h.now = h.now.Add(31 * 24 * time.Hour)
	h.fail(stranger, 5)
	if got := h.bans(); got != stranger+" 15m0s" {
		t.Errorf("a month later: %q", got)
	}
	if n := h.get().GetLastDay(); len(n) != 1 || n[0].GetCount() != 5 {
		t.Errorf("failures of the last day: %v", n)
	}
	if n := h.get().GetBanned(); n != 1 {
		t.Errorf("%d are banned", n)
	}
	h.now = h.now.Add(100 * 24 * time.Hour)
	if err := h.svc.forget(bg); err != nil {
		t.Fatal(err)
	}
	if r := h.get(); len(r.GetEnded()) != 0 {
		t.Errorf("kept for ever: %v", r.GetEnded())
	}
	h.exec("INSERT INTO bans (network, service, failures, began_at, ends_at) SELECT '192.0.2.9', 'ssh', 5, $1::timestamptz + i * interval '1 second', $1 FROM generate_series(1, 20) i", h.now)
	if err := h.st.Queries().DeleteSurplusBans(bg, 15); err != nil {
		t.Fatal(err)
	}
	var n int
	if h.one(&n, "SELECT count(*) FROM bans WHERE began_at > $1::timestamptz + interval '5 seconds'", h.now); n != 15 {
		t.Errorf("%d of 20 bans are kept", n)
	}
	if h.one(&n, "SELECT count(*) FROM bans"); n != 15 {
		t.Errorf("%d bans are kept", n)
	}
}

func TestNetworks(t *testing.T) {
	h := newHarness(t)
	// One machine has a whole /64, and mapped IPv4 is IPv4.
	h.record(&agentv1.SignInAttempts{Address: "2001:db8:1:2::1", Failed: 2}, &agentv1.SignInAttempts{Address: "2001:db8:1:2:ffff::9", Failed: 3},
		&agentv1.SignInAttempts{Address: "2001:db8:1:3::1", Failed: 4}, &agentv1.SignInAttempts{Address: "::ffff:192.0.2.7", Failed: 5}, &agentv1.SignInAttempts{Address: "nonsense", Failed: 50})
	if got := h.bans(); strings.Count(got, ",") != 1 || !strings.Contains(got, "2001:db8:1:2::/64 15m0s") || !strings.Contains(got, "192.0.2.7 15m0s") {
		t.Errorf("banned %q", got)
	}
}

func TestPanel(t *testing.T) {
	h := newHarness(t)
	for range 9 {
		h.svc.Failed(bg, Panel, netip.MustParseAddr(stranger))
	}
	// Failures over SSH are counted apart, as those are easier to make.
	h.fail(stranger, 4)
	if got := h.bans(); got != "" {
		t.Errorf("too early: %q", got)
	}
	// Through the interceptor, for those who are not signed in alone.
	wrong := errors.New("wrong")
	call := h.svc.Interceptor(func(err error) bool { return errors.Is(err, wrong) })
	run := func(ctx context.Context, err error) {
		if got := call(func(context.Context, connect.Spec, connect.ServerStream) error { return err })(ctx, connect.Spec{}, nil); !errors.Is(got, err) {
			t.Errorf("the error became %v", got)
		}
	}
	run(bg, wrong) // without an address
	run(bg, errors.New("another"))
	run(bg, nil)
	run(h.ctx(), wrong)
	h.svc.Failed(bg, Panel, netip.Addr{})
	if got := h.bans(); got != "" {
		t.Errorf("too early: %q", got)
	}
	h.svc.Failed(bg, Panel, netip.MustParseAddr(stranger))
	if b := h.get().GetBans(); len(b) != 1 || b[0].GetService() != guardv1.SignInService_SIGN_IN_SERVICE_PANEL || b[0].GetServer() != "" {
		t.Errorf("after 10: %v", b)
	}
	for range 10 {
		h.svc.Failed(bg, Servers, netip.MustParseAddr("192.0.2.8"))
		h.svc.Failed(bg, Panel, netip.MustParseAddr("127.0.0.1"))
	}
	if got := h.spared(); !strings.Contains(h.bans(), "192.0.2.8") || strings.Contains(h.bans(), "127.0.0.1") || got != "127.0.0.1 10 SERVER" {
		t.Errorf("banned %q, spared %q", h.bans(), got)
	}
}

// TestAnotherSite shows that a page of another site cannot get its visitors
// banned: it can have their browsers call some methods of the panel.
func TestAnotherSite(t *testing.T) {
	h := newHarness(t)
	rpc := connect.NewServer(h.svc.Interceptor(func(error) bool { return true }))
	h.svc.Register(rpc)
	mux := http.NewServeMux()
	connecthttp.Mount(mux, rpc)
	srv := httptest.NewServer(mux)
	defer srv.Close()
	for site, want := range map[string]uint64{"cross-site": 0, "same-site": 0, "same-origin": 1, "none": 1, "": 1} {
		h.exec("DELETE FROM sign_in_failure_hours")
		ctx, info := connect.NewClientContext(bg)
		if site != "" {
			info.RequestHeader().Set("Sec-Fetch-Site", site)
		}
		c := guardv1connect.NewGuardServiceClient(connect.NewClient(connecthttp.NewTransport(srv.Client(), srv.URL)))
		if _, err := c.LiftBan(ctx, &guardv1.LiftBanRequest{}); connect.CodeOf(err) != connect.CodeUnauthenticated {
			t.Fatal(err)
		}
		var got uint64
		for _, n := range h.get().GetLastDay() {
			got += n.GetCount()
		}
		if got != want {
			t.Errorf("from %q: counted %d times, want %d", site, got, want)
		}
	}
}

func TestSpared(t *testing.T) {
	h := newHarness(t)
	h.exec("UPDATE nodes SET last_address = '198.51.100.1' WHERE id = $1", h.main)
	h.exec("UPDATE nodes SET last_address = '198.51.100.2', removed_at = now() WHERE id = $1", h.addNode("gone", "web"))
	var org uuid.UUID
	h.one(&org, "INSERT INTO organizations (name, kind, created_at) VALUES ('Host', 'host', now()) RETURNING id")
	member := func(email, role, address string, ago time.Duration) {
		t.Helper()
		var id uuid.UUID
		h.one(&id, "INSERT INTO users (email, name, webauthn_handle, created_at) VALUES ($1, 'x', convert_to($1, 'UTF8'), now()) RETURNING id", email)
		h.exec("INSERT INTO memberships (user_id, organization_id, role) VALUES ($1, $2, $3)", id, org, role)
		at := h.now.Add(-ago)
		h.exec("INSERT INTO sessions (token_hash, user_id, created_at, last_seen_at, verified_at, expires_at, revoked_at, ip_address) VALUES (convert_to($1, 'UTF8'), $2, $3, $3, $3, $3, $3, $4)", email, id, at, address)
	}
	member("owner@example.com", auth.RoleOwner, "203.0.113.1", 29*24*time.Hour)
	member("admin@example.com", auth.RoleSysadmin, "2001:db8:5:5::1", time.Hour)
	member("support@example.com", auth.RoleSupport, "203.0.113.3", time.Hour)
	member("long-ago@example.com", auth.RoleOwner, "203.0.113.4", 31*24*time.Hour)
	h.record(&agentv1.SignInAttempts{Address: "203.0.113.5", Trusted: true})
	if _, err := h.svc.SetGuard(h.ctx(), &guardv1.SetGuardRequest{Settings: &guardv1.GuardSettings{On: true, Never: []*guardv1.NeverBanned{{Address: "203.0.113.96/28", Note: "The office"}}}}); err != nil {
		t.Fatal(err)
	}
	for _, a := range []string{"198.51.100.1", "198.51.100.2", "203.0.113.1", "2001:db8:5:5::7", "203.0.113.3", "203.0.113.4", "203.0.113.5", "203.0.113.100"} {
		h.now = h.now.Add(time.Second)
		h.fail(a, 6)
	}
	h.now = h.now.Add(time.Second)
	h.record(&agentv1.SignInAttempts{Address: "198.51.100.9", Failed: 7, Own: true})
	h.fail("203.0.113.1", 5) // again
	if got, want := h.spared(), "198.51.100.9 7 SERVER, 203.0.113.1 11 PANEL, 203.0.113.100 6 LISTED, 203.0.113.5 6 SSH, 2001:db8:5:5::/64 6 PANEL, 198.51.100.1 6 SERVER"; got != want {
		t.Errorf("spared %q\nwant   %q", got, want)
	}
	if got := h.bans(); got != "203.0.113.4 15m0s, 203.0.113.3 15m0s, 198.51.100.2 15m0s" {
		t.Errorf("banned %q", got)
	}
}

func TestSync(t *testing.T) {
	h := newHarness(t)
	h.sync()
	s, gen := h.spec(h.main)
	if !slices.Equal(s.GetPorts(), []uint32{8443, 8444}) || len(s.GetBans()) != 0 || h.woken != 2 {
		t.Errorf("the main server's: %v, woken %d times", s, h.woken)
	}
	if s, _ := h.spec(h.other); len(s.GetPorts()) != 0 {
		t.Errorf("the other server's: %v", s)
	}
	h.fail(stranger, 5)
	select {
	case <-h.svc.wake:
	default:
		t.Error("the servers do not get the ban at once")
	}
	h.sync()
	for _, node := range []uuid.UUID{h.main, h.other} {
		if s, now := h.spec(node); len(s.GetBans()) != 1 || s.GetBans()[0].GetAddress() != stranger || !s.GetBans()[0].GetUntil().AsTime().Equal(h.now.Add(15*time.Minute)) || now != gen+1 {
			t.Errorf("with a ban: %v, generation %d", s, now)
		}
	}
	// The servers end a ban by themselves.
	h.woken = 0
	if h.sync(); h.woken != 0 {
		t.Error("the same again woke the servers")
	}
	h.now = h.now.Add(time.Hour)
	if h.sync(); h.woken != 0 {
		t.Error("the end of a ban woke the servers")
	}
	if err := h.svc.Sync(bg, uuid.New()); err == nil {
		t.Error("a server that does not exist")
	}

	h.exec("UPDATE node_objects SET state = 'failed', message = 'no nftables' WHERE kind = 'guard' AND node_id = $1", h.other)
	if p := h.get().GetProblems(); len(p) != 1 || p[0].GetServer() != "web-2" || p[0].GetMessage() != "no nftables" {
		t.Errorf("problems %v", p)
	}
	report, err := proto.Marshal(&agentv1.FirewallReport{SshPorts: []uint32{22}, SshPasswords: true})
	if err != nil {
		t.Fatal(err)
	}
	if got := h.get().GetPasswordServers(); len(got) != 0 {
		t.Errorf("servers that take passwords: %q", got)
	}
	h.exec("INSERT INTO node_objects (node_id, kind, object_id, generation, spec, revision, report) SELECT node_id, 'firewall', node_id, 1, '', 1000, $2 FROM node_objects WHERE kind = 'guard' AND node_id = $1", h.main, report)
	if got := h.get().GetPasswordServers(); !slices.Equal(got, []string{"main"}) {
		t.Errorf("servers that take passwords: %q", got)
	}
}

// TestBanned: who is banned, for the visitors who come through the edge.
func TestBanned(t *testing.T) {
	h := newHarness(t)
	is := func(address string, want bool) {
		t.Helper()
		if err := h.svc.SyncAll(bg); err != nil {
			t.Fatal(err)
		}
		if got := h.svc.Banned(netip.MustParseAddr(address)); got != want {
			t.Errorf("%s is banned: %t", address, got)
		}
	}
	if h.svc.Banned(netip.MustParseAddr(stranger)) {
		t.Error("banned before the bans were read")
	}
	is(stranger, false)
	h.fail(stranger, 5)
	h.fail("2001:db8:1:2::1", 5)
	is(stranger, true)
	is("192.0.2.200", false)
	is("2001:db8:1:2:ffff::7", true) // its whole network
	is("2001:db8:1:3::1", false)
	// It ends by itself, without the bans being read again.
	h.now = h.now.Add(15 * time.Minute)
	if h.svc.Banned(netip.MustParseAddr(stranger)) {
		t.Error("banned for ever")
	}
	h.fail(stranger, 5)
	is(stranger, true)
	p, err := ParseAddress(stranger)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.svc.Unban(bg, p); err != nil {
		t.Fatal(err)
	}
	is(stranger, false)
}

func TestLift(t *testing.T) {
	h := newHarness(t)
	h.fail(stranger, 5)
	h.fail("192.0.2.8", 5)
	h.fail("2001:db8:1:2::1", 5)
	id := h.get().GetBans()[slices.IndexFunc(h.get().GetBans(), func(b *guardv1.Ban) bool { return b.GetAddress() == stranger })].GetId()
	if _, err := h.svc.LiftBan(h.ctx(), &guardv1.LiftBanRequest{Id: id}); err != nil {
		t.Fatal(err)
	}
	if got := h.bans(); strings.Contains(got, stranger) || h.get().GetEnded()[0].GetLiftedAt() == nil {
		t.Errorf("lifted: %q", got)
	}
	for id, want := range map[string]connect.Code{id: connect.CodeNotFound, uuid.NewString(): connect.CodeNotFound, "x": connect.CodeInvalidArgument} {
		if _, err := h.svc.LiftBan(h.ctx(), &guardv1.LiftBanRequest{Id: id}); connect.CodeOf(err) != want {
			t.Errorf("%s: %v", id, err)
		}
	}
	// A ban that was a mistake makes the next one no longer.
	h.fail(stranger, 5)
	if got := h.bans(); !strings.Contains(got, stranger+" 15m0s") {
		t.Errorf("again: %q", got)
	}
	// On the server itself.
	for address, want := range map[string]int{"2001:db8:1:2::77": 1, "192.0.2.0/24": 2, "192.0.2.99": 0} {
		p, err := ParseAddress(address)
		if err != nil {
			t.Fatal(err)
		}
		if n, err := h.svc.Unban(bg, p); err != nil || n != want {
			t.Errorf("unban %s: %d, %v", address, n, err)
		}
	}
	if s, _ := h.spec(h.other); h.bans() != "" || len(s.GetBans()) != 0 {
		t.Errorf("still banned: %q, %v", h.bans(), s)
	}
	var n int
	h.one(&n, "SELECT count(*) FROM audit_events WHERE action = $1", audit.ActionBanLifted)
	if n != 4 {
		t.Errorf("%d events", n)
	}
}

func TestSetGuard(t *testing.T) {
	h := newHarness(t)
	set := func(on bool, never ...*guardv1.NeverBanned) error {
		_, err := h.svc.SetGuard(h.ctx(), &guardv1.SetGuardRequest{Settings: &guardv1.GuardSettings{On: on, Never: never}})
		return err
	}
	h.fail(stranger, 5)
	h.fail("192.0.2.200", 5)
	if err := set(true, &guardv1.NeverBanned{Address: " 192.0.2.7/25 ", Note: " Office "}, &guardv1.NeverBanned{Address: "::ffff:203.0.113.5"}); err != nil {
		t.Fatal(err)
	}
	r := h.get()
	if n := r.GetSettings().GetNever(); len(n) != 2 || n[0].GetAddress() != "192.0.2.0/25" || n[0].GetNote() != "Office" || n[1].GetAddress() != "203.0.113.5" || h.bans() != "192.0.2.200 15m0s" {
		t.Errorf("settings %v, banned %q", n, h.bans())
	}
	if err := set(false); err != nil || h.bans() != "" {
		t.Errorf("off: %v, banned %q", err, h.bans())
	}
	// They are counted all the same.
	if h.fail(stranger, 50); h.bans() != "" || h.get().GetLastDay()[0].GetCount() != 60 {
		t.Errorf("while off: %q, %v", h.bans(), h.get().GetLastDay())
	}
	if err := set(true); err != nil {
		t.Fatal(err)
	}
	if h.fail(stranger, 1); h.bans() != "" {
		t.Errorf("banned for what was before: %q", h.bans())
	}
	for name, c := range map[string]struct {
		want  string
		never []*guardv1.NeverBanned
	}{
		"no address": {"is not an address", []*guardv1.NeverBanned{{Address: "example.com"}}},
		"everyone":   {"turn the bans off", []*guardv1.NeverBanned{{Address: "::/0"}}},
		"twice":      {"twice", []*guardv1.NeverBanned{{Address: "192.0.2.1"}, {Address: "192.0.2.1/32"}}},
		"two lines":  {"one line", []*guardv1.NeverBanned{{Address: "192.0.2.1", Note: "a\nb"}}},
		"too many":   {"at most 200", slices.Repeat([]*guardv1.NeverBanned{{Address: "192.0.2.1"}}, 201)},
	} {
		if err := set(true, c.never...); connect.CodeOf(err) != connect.CodeInvalidArgument || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	var details string
	h.one(&details, "SELECT string_agg(details->>'on' || ' ' || (details->>'never_banned'), ', ' ORDER BY id) FROM audit_events WHERE action = $1", audit.ActionGuardChanged)
	if details != "true 192.0.2.0/25 203.0.113.5, false none, true none" {
		t.Errorf("audit log %q", details)
	}
}

func TestSiteSignIns(t *testing.T) {
	h := newHarness(t)
	var account, site uuid.UUID
	h.one(&account, "INSERT INTO hosting_accounts (node_id, name, uid, cpu_percent, memory_bytes, processes, created_at, updated_at) VALUES ($1, 'shop', 100000, 100, 1073741824, 100, now(), now()) RETURNING id", h.main)
	h.one(&site, "INSERT INTO sites (account_id, name, kind, created_at, updated_at) VALUES ($1, 'blog', 'static', now(), now()) RETURNING id", account)
	limited := func() bool {
		t.Helper()
		r, err := h.svc.GetSiteSignIns(bg, &guardv1.GetSiteSignInsRequest{SiteId: site.String()})
		if err != nil {
			t.Fatal(err)
		}
		return r.GetLimited()
	}
	set := func(id string, limited bool) error {
		_, err := h.svc.SetSiteSignIns(h.ctx(), &guardv1.SetSiteSignInsRequest{SiteId: id, Limited: limited})
		return err
	}
	if !limited() {
		t.Error("a new site's are not limited")
	}
	if err := errors.Join(set(site.String(), false), set(site.String(), false)); err != nil || limited() || !slices.Equal(h.changed, []uuid.UUID{site}) {
		t.Errorf("turned off: %v, changed %v", err, h.changed)
	}
	applies := func(kind string) bool {
		t.Helper()
		h.exec("UPDATE sites SET kind = $1, php_version = CASE WHEN $1 = 'php' THEN '8.3' ELSE '' END", kind)
		r, err := h.svc.GetSiteSignIns(bg, &guardv1.GetSiteSignInsRequest{SiteId: site.String()})
		if err != nil {
			t.Fatal(err)
		}
		return r.GetApplies()
	}
	if applies("static") || !applies("php") {
		t.Error("a WordPress may be on a PHP site, and not on a static one")
	}
	for id, want := range map[string]connect.Code{uuid.NewString(): connect.CodeNotFound, "x": connect.CodeInvalidArgument} {
		if err := set(id, true); connect.CodeOf(err) != want {
			t.Errorf("%s: %v", id, err)
		}
	}
}

func TestRun(t *testing.T) {
	h := newHarness(t)
	ctx, cancel := context.WithCancel(bg)
	done := make(chan struct{})
	go func() { h.svc.Run(ctx); close(done) }()
	defer func() { cancel(); <-done }()
	h.fail(stranger, 5)
	deadline := time.Now().Add(10 * time.Second)
	for {
		row, err := h.st.Queries().GetNodeObject(bg, db.GetNodeObjectParams{NodeID: h.other, Kind: kind, ObjectID: h.other})
		if err == nil && strings.Contains(string(row.Spec), stranger) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the server does not get the ban")
		}
		time.Sleep(50 * time.Millisecond)
	}
}
