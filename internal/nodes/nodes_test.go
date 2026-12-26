// SPDX-License-Identifier: AGPL-3.0-only

package nodes

import (
	"context"
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"github.com/google/uuid"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1/agentv1connect"
	nodev1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/node/v1"
	"github.com/yacineoualid/innkeeper/gen/go/innkeeper/node/v1/nodev1connect"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/pki"
	"github.com/yacineoualid/innkeeper/internal/secrets"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
	"github.com/yacineoualid/innkeeper/internal/store/storetest"
	"github.com/yacineoualid/innkeeper/internal/version"
)

var bg = context.Background()

// clock is a settable clock that starts at the real time, so TLS accepts
// the certificates made with it, rounded to the database's microseconds.
type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *clock) Add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

// harness is a node service with its agent listener on a loopback port.
type harness struct {
	t       *testing.T
	st      *store.Store
	svc     *Service
	keyring *secrets.Keyring
	clock   *clock
	console consoleHandler
	url     string
	stop    func()

	ownerID uuid.UUID
	owner   context.Context
}

const testAgentAddress = "localhost:8444"

func newKeyring(t *testing.T) *secrets.Keyring {
	t.Helper()
	kek := make([]byte, secrets.KeySize)
	_, _ = rand.Read(kek)
	k, err := secrets.NewKeyring(kek)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func newHarness(t *testing.T, cfg Config) *harness {
	t.Helper()
	h := &harness{t: t, st: storetest.New(t), keyring: newKeyring(t), clock: &clock{t: time.Now().UTC().Truncate(time.Microsecond)}}
	cfg.AgentAddress = testAgentAddress
	cfg.Now = h.clock.Now
	svc, err := New(bg, h.st, h.keyring, cfg, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	h.svc = svc
	h.console = consoleHandler{svc}

	if err := h.st.Pool().QueryRow(bg,
		`INSERT INTO users (email, name, webauthn_handle, created_at) VALUES ('owner@example.com', 'Olive Owner', 'h', now()) RETURNING id`,
	).Scan(&h.ownerID); err != nil {
		t.Fatal(err)
	}
	h.owner = auth.WithPrincipal(bg, &auth.Principal{UserID: h.ownerID, Name: "Olive Owner", Role: auth.RoleOwner})

	var lc net.ListenConfig
	ln, err := lc.Listen(bg, "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	h.url = "https://" + ln.Addr().String() + "/rpc"
	ctx, cancel := context.WithCancel(bg)
	done := make(chan error, 1)
	go func() { done <- svc.ServeAgents(ctx, ln) }()
	var once sync.Once
	h.stop = func() {
		once.Do(func() {
			cancel()
			if err := <-done; err != nil {
				t.Errorf("ServeAgents: %v", err)
			}
		})
	}
	t.Cleanup(h.stop)
	return h
}

// client returns a Connect client for the agent listener over HTTP/2.
func (h *harness) client(conf *tls.Config) *connect.Client {
	var protocols http.Protocols
	protocols.SetHTTP2(true)
	tr := &http.Transport{TLSClientConfig: conf, Protocols: &protocols}
	h.t.Cleanup(tr.CloseIdleConnections)
	return connect.NewClient(connecthttp.NewTransport(&http.Client{Transport: tr}, h.url))
}

// token makes a join token through the console.
func (h *harness) token(roles ...nodev1.NodeRole) pki.JoinToken {
	h.t.Helper()
	res, err := h.console.CreateJoinToken(h.owner, &nodev1.CreateJoinTokenRequest{Roles: roles})
	if err != nil {
		h.t.Fatal(err)
	}
	tok, err := pki.ParseJoinToken(res.GetToken())
	if err != nil {
		h.t.Fatal(err)
	}
	return tok
}

// node is an enrolled node's key and certificate.
type node struct {
	id   uuid.UUID
	key  *ecdsa.PrivateKey
	cert *x509.Certificate
	ca   *x509.Certificate
}

func (n node) tlsConfig() *tls.Config {
	pool := x509.NewCertPool()
	pool.AddCert(n.ca)
	return &tls.Config{
		MinVersion:   tls.VersionTLS13,
		RootCAs:      pool,
		Certificates: []tls.Certificate{{Certificate: [][]byte{n.cert.Raw}, PrivateKey: n.key, Leaf: n.cert}},
	}
}

func csr(t *testing.T) (*ecdsa.PrivateKey, []byte) {
	t.Helper()
	key, err := pki.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	req, err := pki.CertificateRequest(key, "test")
	if err != nil {
		t.Fatal(err)
	}
	return key, req
}

func (h *harness) enrollClient(tok pki.JoinToken) agentv1connect.EnrollmentServiceClient {
	return agentv1connect.NewEnrollmentServiceClient(h.client(tok.PinnedTLSConfig()))
}

// enroll enrols a node with tok and checks the answer.
func (h *harness) enroll(tok pki.JoinToken, hostname string) node {
	h.t.Helper()
	key, req := csr(h.t)
	res, err := h.enrollClient(tok).Enroll(bg, &agentv1.EnrollRequest{
		Secret:             tok.Secret,
		CertificateRequest: req,
		AgentVersion:       "dev",
		Facts:              &nodev1.NodeFacts{Hostname: hostname, OsId: "debian", OsVersion: "13", Cpus: 2, CgroupV2: true, Supported: true},
	})
	if err != nil {
		h.t.Fatalf("Enroll: %v", err)
	}
	id, err := uuid.Parse(res.GetNodeId())
	if err != nil {
		h.t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(res.GetCertificate())
	if err != nil {
		h.t.Fatal(err)
	}
	ca, err := x509.ParseCertificate(res.GetCaCertificate())
	if err != nil {
		h.t.Fatal(err)
	}
	return node{id: id, key: key, cert: cert, ca: ca}
}

func (h *harness) agent(n node) agentv1connect.AgentServiceClient {
	return agentv1connect.NewAgentServiceClient(h.client(n.tlsConfig()))
}

// open opens n's stream and says hello.
func (h *harness) open(n node) (agentv1connect.AgentServiceConnectClientStream, *agentv1.Welcome) {
	h.t.Helper()
	stream, err := h.agent(n).Connect(bg)
	if err != nil {
		h.t.Fatal(err)
	}
	h.t.Cleanup(func() { _ = stream.Close() })
	if err := stream.Send(hello("dev")); err != nil {
		h.t.Fatal(err)
	}
	res, err := stream.Receive()
	if err != nil {
		h.t.Fatalf("Connect: %v", err)
	}
	if res.GetWelcome() == nil {
		h.t.Fatalf("first message = %v, want a welcome", res)
	}
	return stream, res.GetWelcome()
}

func hello(agentVersion string) *agentv1.ConnectRequest {
	return &agentv1.ConnectRequest{Message: &agentv1.ConnectRequest_Hello{Hello: &agentv1.Hello{
		AgentVersion: agentVersion,
		Facts:        &nodev1.NodeFacts{Hostname: "web-1", OsId: "debian", OsVersion: "13", Kernel: "6.12", Cpus: 4},
	}}}
}

var heartbeat = &agentv1.ConnectRequest{Message: &agentv1.ConnectRequest_Heartbeat{Heartbeat: &agentv1.Heartbeat{}}}

func code(err error) connect.Code {
	var ce *connect.Error
	if errors.As(err, &ce) {
		return ce.Code()
	}
	return 0
}

// receiveError waits for the stream to end and returns why.
func receiveError(t *testing.T, stream agentv1connect.AgentServiceConnectClientStream) error {
	t.Helper()
	errc := make(chan error, 1)
	go func() {
		for {
			if _, err := stream.Receive(); err != nil {
				errc <- err
				return
			}
		}
	}()
	select {
	case err := <-errc:
		return err
	case <-time.After(10 * time.Second):
		t.Fatal("the stream did not end")
		return nil
	}
}

func (h *harness) getNode(id uuid.UUID) db.Node {
	h.t.Helper()
	n, err := h.st.Queries().GetNode(bg, id)
	if err != nil {
		h.t.Fatal(err)
	}
	return n
}

// auditEvent returns the newest event with action.
func (h *harness) auditEvent(action string) (db.ListAuditEventsNewestFirstRow, map[string]string) {
	h.t.Helper()
	rows, err := h.st.Queries().ListAuditEventsNewestFirst(bg, db.ListAuditEventsNewestFirstParams{MaxCount: 50})
	if err != nil {
		h.t.Fatal(err)
	}
	for _, r := range rows {
		if r.Action == action {
			details := map[string]string{}
			if err := json.Unmarshal(r.Details, &details); err != nil {
				h.t.Fatal(err)
			}
			return r, details
		}
	}
	h.t.Fatalf("no %s event in the audit log", action)
	return db.ListAuditEventsNewestFirstRow{}, nil
}

func TestConsoleRules(t *testing.T) {
	methods := nodev1.File_innkeeper_node_v1_node_proto.Services().ByName("NodeService").Methods()
	tests := map[string]auth.Rule{
		"ListNodes":       {Permission: auth.PermNodesRead},
		"ListJoinTokens":  {Permission: auth.PermNodesRead},
		"CreateJoinToken": {Permission: auth.PermNodesManage, StepUp: true},
		"CancelJoinToken": {Permission: auth.PermNodesManage},
		"RemoveNode":      {Permission: auth.PermNodesManage, StepUp: true},
		"RestartNode":     {Permission: auth.PermNodesManage, StepUp: true},
	}
	if methods.Len() != len(tests) {
		t.Errorf("NodeService has %d methods, the test knows %d", methods.Len(), len(tests))
	}
	for name, want := range tests {
		got := auth.RuleOf(methods.ByName(protoreflect.Name(name)))
		if got.Permission != want.Permission || got.StepUp != want.StepUp {
			t.Errorf("%s: rule %+v, want %+v", name, got, want)
		}
	}
	for _, svc := range []protoreflect.ServiceDescriptor{
		agentv1.File_innkeeper_agent_v1_agent_proto.Services().ByName("EnrollmentService"),
		agentv1.File_innkeeper_agent_v1_agent_proto.Services().ByName("AgentService"),
	} {
		for i := range svc.Methods().Len() {
			md := svc.Methods().Get(i)
			if err := auth.RuleOf(md).Check(); err != nil {
				t.Errorf("%s: %v", md.FullName(), err)
			}
		}
	}
}

func TestNewKeepsTheCA(t *testing.T) {
	st := storetest.New(t)
	keyring := newKeyring(t)
	log := slog.New(slog.DiscardHandler)
	cfg := Config{AgentAddress: testAgentAddress}
	first, err := New(bg, st, keyring, cfg, log)
	if err != nil {
		t.Fatal(err)
	}
	again, err := New(bg, st, keyring, cfg, log)
	if err != nil {
		t.Fatal(err)
	}
	if !first.CA().Equal(again.CA()) {
		t.Error("a second start made a new CA")
	}
	fp, err := CAFingerprint(bg, st.Queries())
	if err != nil || fp != pki.Fingerprint(first.CA()) {
		t.Errorf("CAFingerprint = %q, %v; want the CA's", fp, err)
	}

	_, err = New(bg, st, newKeyring(t), cfg, log)
	if err == nil || !strings.Contains(err.Error(), "restore the key file") {
		t.Errorf("New with another key = %v, want advice to restore the key file", err)
	}
	if _, err := New(bg, st, keyring, Config{AgentAddress: "no-port"}, log); err == nil {
		t.Error("New accepted an agent address without a port")
	}
}

func TestCAFingerprintNeedsACA(t *testing.T) {
	st := storetest.New(t)
	if _, err := CAFingerprint(bg, st.Queries()); err == nil || !strings.Contains(err.Error(), "start innkeeper-core once") {
		t.Errorf("CAFingerprint = %v, want advice to start the control plane", err)
	}
}

func TestJoinTokens(t *testing.T) {
	h := newHarness(t, Config{})
	res, err := h.console.CreateJoinToken(h.owner, &nodev1.CreateJoinTokenRequest{
		Roles: []nodev1.NodeRole{nodev1.NodeRole_NODE_ROLE_DATABASE, nodev1.NodeRole_NODE_ROLE_WEB, nodev1.NodeRole_NODE_ROLE_WEB},
	})
	if err != nil {
		t.Fatal(err)
	}
	wantRoles := []nodev1.NodeRole{nodev1.NodeRole_NODE_ROLE_WEB, nodev1.NodeRole_NODE_ROLE_DATABASE}
	if got := res.GetJoinToken().GetRoles(); !slices.Equal(got, wantRoles) {
		t.Errorf("roles = %v, want %v", got, wantRoles)
	}
	if got := res.GetJoinToken().GetCreatedByName(); got != "Olive Owner" {
		t.Errorf("created by %q", got)
	}
	if !strings.HasPrefix(res.GetToken(), "ikjoin_") {
		t.Errorf("token %q lacks the ikjoin_ prefix", res.GetToken())
	}
	tok, err := pki.ParseJoinToken(res.GetToken())
	if err != nil {
		t.Fatal(err)
	}
	if tok.Address != testAgentAddress || tok.CAFingerprint != pki.Fingerprint(h.svc.CA()) {
		t.Errorf("token = %+v, want the agent address and the CA's fingerprint", tok)
	}
	if exp := res.GetJoinToken().GetExpiresAt().AsTime(); !exp.Equal(h.clock.Now().Add(JoinTokenLifetime)) {
		t.Errorf("expires at %v", exp)
	}

	ev, details := h.auditEvent(audit.ActionJoinTokenCreated)
	if ev.ActorUserID == nil || *ev.ActorUserID != h.ownerID || ev.TargetID != res.GetJoinToken().GetId() {
		t.Errorf("audit event %+v", ev)
	}
	if want := map[string]string{"roles": "web,database", "via": "console"}; !maps.Equal(details, want) {
		t.Errorf("audit details %v, want %v", details, want)
	}

	list, err := h.console.ListJoinTokens(h.owner, &nodev1.ListJoinTokensRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if len(list.GetJoinTokens()) != 1 || list.GetJoinTokens()[0].GetId() != res.GetJoinToken().GetId() ||
		list.GetJoinTokens()[0].GetCreatedByName() != "Olive Owner" {
		t.Errorf("ListJoinTokens = %v", list)
	}

	for name, roles := range map[string][]nodev1.NodeRole{
		"no role":      nil,
		"unknown role": {nodev1.NodeRole(99)},
		"unspecified":  {nodev1.NodeRole_NODE_ROLE_UNSPECIFIED},
	} {
		if _, err := h.console.CreateJoinToken(h.owner, &nodev1.CreateJoinTokenRequest{Roles: roles}); code(err) != connect.CodeInvalidArgument {
			t.Errorf("%s: CreateJoinToken = %v, want InvalidArgument", name, err)
		}
	}

	// Cancelling hides the token, once.
	id := res.GetJoinToken().GetId()
	if _, err := h.console.CancelJoinToken(h.owner, &nodev1.CancelJoinTokenRequest{Id: id}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.console.CancelJoinToken(h.owner, &nodev1.CancelJoinTokenRequest{Id: id}); code(err) != connect.CodeNotFound {
		t.Errorf("second cancel = %v, want NotFound", err)
	}
	if _, err := h.console.CancelJoinToken(h.owner, &nodev1.CancelJoinTokenRequest{Id: "nope"}); code(err) != connect.CodeInvalidArgument {
		t.Errorf("cancel with a bad ID = %v, want InvalidArgument", err)
	}
	if ev, _ := h.auditEvent(audit.ActionJoinTokenCancelled); ev.TargetID != id {
		t.Errorf("cancel audit event %+v", ev)
	}
	if _, err := h.enrollClient(tok).Enroll(bg, enrollRequest(t, tok)); code(err) != connect.CodeNotFound {
		t.Errorf("Enroll with a cancelled token = %v, want NotFound", err)
	}

	// Expired tokens are not listed and cannot be used.
	expiring := h.token(nodev1.NodeRole_NODE_ROLE_WEB)
	h.clock.Add(JoinTokenLifetime + time.Second)
	list, err = h.console.ListJoinTokens(h.owner, &nodev1.ListJoinTokensRequest{})
	if err != nil || len(list.GetJoinTokens()) != 0 {
		t.Errorf("ListJoinTokens after expiry = %v, %v; want none", list, err)
	}
	if _, err := h.enrollClient(expiring).Enroll(bg, enrollRequest(t, expiring)); code(err) != connect.CodeNotFound {
		t.Errorf("Enroll with an expired token = %v, want NotFound", err)
	}
}

func TestIssueJoinTokenOnTheServer(t *testing.T) {
	h := newHarness(t, Config{})
	tok, row, err := IssueJoinToken(bg, h.st, testAgentAddress, []string{"web"}, nil, nil, h.clock.Now())
	if err != nil {
		t.Fatal(err)
	}
	ev, details := h.auditEvent(audit.ActionJoinTokenCreated)
	if ev.ActorUserID != nil || ev.TargetID != row.ID.String() || details["via"] != "server" {
		t.Errorf("audit event %+v %v, want one from the server", ev, details)
	}
	n := h.enroll(tok, "db-1")
	_, details = h.auditEvent(audit.ActionNodeEnrolled)
	if details["token_created_by"] != "server" || details["name"] != "db-1" {
		t.Errorf("enrolment details %v", details)
	}
	if got := h.getNode(n.id).Roles; len(got) != 1 || got[0] != "web" {
		t.Errorf("roles %v", got)
	}
	if _, _, err := IssueJoinToken(bg, h.st, testAgentAddress, []string{"mail"}, nil, nil, h.clock.Now()); err == nil {
		t.Error("IssueJoinToken accepted an unknown role")
	}
}

func enrollRequest(t *testing.T, tok pki.JoinToken) *agentv1.EnrollRequest {
	_, req := csr(t)
	return &agentv1.EnrollRequest{Secret: tok.Secret, CertificateRequest: req, AgentVersion: "dev"}
}

func TestEnroll(t *testing.T) {
	h := newHarness(t, Config{NodeLifetime: 24 * time.Hour})
	tok := h.token(nodev1.NodeRole_NODE_ROLE_WEB, nodev1.NodeRole_NODE_ROLE_DNS)
	c := h.enrollClient(tok)

	// A bad certificate request does not use the token up.
	bad := enrollRequest(t, tok)
	bad.CertificateRequest = []byte("not a CSR")
	if _, err := c.Enroll(bg, bad); code(err) != connect.CodeInvalidArgument {
		t.Errorf("Enroll with a bad CSR = %v, want InvalidArgument", err)
	}
	wrong := 0
	h.svc.OnWrongToken(func(_ context.Context, addr netip.Addr) {
		if !addr.IsLoopback() {
			t.Errorf("a wrong token from %v", addr)
		}
		wrong++
	})
	for _, secret := range []string{"", "!!!", strings.Repeat("A", 43)} {
		req := enrollRequest(t, tok)
		req.Secret = secret
		if _, err := c.Enroll(bg, req); code(err) != connect.CodeNotFound {
			t.Errorf("Enroll with secret %q = %v, want NotFound", secret, err)
		}
	}

	if wrong != 3 {
		t.Errorf("told of %d wrong tokens", wrong)
	}

	n := h.enroll(tok, "web-1")
	if !n.ca.Equal(h.svc.CA()) {
		t.Error("Enroll returned another CA")
	}
	if id, ok := pki.NodeID(n.cert); !ok || id != n.id {
		t.Errorf("certificate names node %v, want %v", id, n.id)
	}
	if want := h.clock.Now().Add(24 * time.Hour); n.cert.NotAfter.Sub(want).Abs() > time.Second {
		t.Errorf("certificate valid until %v, want %v", n.cert.NotAfter, want)
	}
	if _, err := n.cert.Verify(x509.VerifyOptions{Roots: h.svc.ca.Pool(), KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}); err != nil {
		t.Errorf("node certificate does not verify: %v", err)
	}

	// The token is single use.
	if _, err := c.Enroll(bg, enrollRequest(t, tok)); code(err) != connect.CodeNotFound {
		t.Errorf("second Enroll = %v, want NotFound", err)
	}

	row := h.getNode(n.id)
	if row.Name != "web-1" || row.CertSerial != pki.Serial(n.cert) || row.LastAddress == nil || row.LastAddress.String() != "127.0.0.1" {
		t.Errorf("node row %+v", row)
	}
	list, err := h.console.ListNodes(h.owner, &nodev1.ListNodesRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if len(list.GetNodes()) != 1 {
		t.Fatalf("ListNodes = %v", list)
	}
	got := list.GetNodes()[0]
	if got.GetStatus() != nodev1.NodeStatus_NODE_STATUS_WAITING || got.GetFacts().GetOsId() != "debian" ||
		!got.GetFacts().GetCgroupV2() || got.GetAgentVersion() != "dev" ||
		!slices.Equal(got.GetRoles(), []nodev1.NodeRole{nodev1.NodeRole_NODE_ROLE_WEB, nodev1.NodeRole_NODE_ROLE_DNS}) {
		t.Errorf("node %v", got)
	}

	ev, details := h.auditEvent(audit.ActionNodeEnrolled)
	if ev.TargetID != n.id.String() || details["token_created_by"] != h.ownerID.String() || details["name"] != "web-1" {
		t.Errorf("audit event %+v %v", ev, details)
	}
	if ev.ActorIp == nil || ev.ActorIp.String() != "127.0.0.1" {
		t.Errorf("audit event address %v", ev.ActorIp)
	}
}

func TestEnrollIsRateLimited(t *testing.T) {
	h := newHarness(t, Config{EnrollLimiter: auth.NewLimiter(1, time.Hour, nil)})
	tok := h.token(nodev1.NodeRole_NODE_ROLE_WEB)
	c := h.enrollClient(tok)
	req := enrollRequest(t, tok)
	req.Secret = ""
	if _, err := c.Enroll(bg, req); code(err) != connect.CodeNotFound {
		t.Fatalf("first Enroll = %v, want NotFound", err)
	}
	if _, err := c.Enroll(bg, enrollRequest(t, tok)); code(err) != connect.CodeResourceExhausted {
		t.Errorf("second Enroll = %v, want ResourceExhausted", err)
	}
}

func TestStream(t *testing.T) {
	h := newHarness(t, Config{HeartbeatInterval: 5 * time.Second})
	n := h.enroll(h.token(nodev1.NodeRole_NODE_ROLE_WEB), "web-1")
	kept := make(chan uuid.UUID, 1)
	h.svc.OnMetrics(func(_ context.Context, node uuid.UUID, r *agentv1.MetricsReport) error {
		if len(r.GetSamples()) == 1 {
			kept <- node
		}
		return errors.New("the disk is full")
	})
	tried := make(chan string, 1)
	h.svc.OnSignIns(func(_ context.Context, node uuid.UUID, r *agentv1.SignInReport) error {
		tried <- fmt.Sprint(node, " ", r.GetAttempts()[0].GetAddress())
		return errors.New("the disk is full")
	})
	stream, welcome := h.open(n)
	if welcome.GetNodeId() != n.id.String() || welcome.GetHeartbeatInterval().AsDuration() != 5*time.Second ||
		welcome.GetControlPlaneVersion() != version.Version {
		t.Errorf("welcome %v", welcome)
	}
	row := h.getNode(n.id)
	if row.LastSeenAt == nil || nodeMessage(row, h.clock.Now()).GetFacts().GetKernel() != "6.12" {
		t.Errorf("after hello: node %+v, facts %s", row, row.Facts)
	}
	if h.svc.Connected() != 1 {
		t.Errorf("Connected = %d, want 1", h.svc.Connected())
	}

	h.clock.Add(time.Minute)
	if err := stream.Send(heartbeat); err != nil {
		t.Fatal(err)
	}
	// Numbers that cannot be kept do not end the stream.
	if err := stream.Send(&agentv1.ConnectRequest{Message: &agentv1.ConnectRequest_Metrics{Metrics: &agentv1.MetricsReport{
		Samples: []*agentv1.MetricsSample{{}},
	}}}); err != nil {
		t.Fatal(err)
	}
	if err := stream.Send(&agentv1.ConnectRequest{Message: &agentv1.ConnectRequest_SignIns{SignIns: &agentv1.SignInReport{
		Attempts: []*agentv1.SignInAttempts{{Address: "192.0.2.7", Failed: 1}},
	}}}); err != nil {
		t.Fatal(err)
	}
	if err := stream.Send(&agentv1.ConnectRequest{Message: &agentv1.ConnectRequest_FactsChanged{FactsChanged: &agentv1.FactsChanged{
		Facts: &nodev1.NodeFacts{Hostname: "web-1", Kernel: "6.13", Cpus: 8},
	}}}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the new facts", func() bool {
		return nodeMessage(h.getNode(n.id), h.clock.Now()).GetFacts().GetKernel() == "6.13"
	})
	select {
	case node := <-kept:
		if node != n.id {
			t.Errorf("numbers of %v", node)
		}
	default:
		t.Error("the numbers were not passed on")
	}
	select {
	case got := <-tried:
		if got != n.id.String()+" 192.0.2.7" {
			t.Errorf("sign-ins of %s", got)
		}
	default:
		t.Error("the failed sign-ins were not passed on")
	}
	if seen := h.getNode(n.id).LastSeenAt; seen == nil || !seen.Equal(h.clock.Now()) {
		t.Errorf("last seen %v, want %v", seen, h.clock.Now())
	}
	list, err := h.console.ListNodes(h.owner, &nodev1.ListNodesRequest{})
	if err != nil || list.GetNodes()[0].GetStatus() != nodev1.NodeStatus_NODE_STATUS_ONLINE {
		t.Errorf("ListNodes = %v, %v; want the node online", list, err)
	}
	h.clock.Add(OnlineWindow)
	list, err = h.console.ListNodes(h.owner, &nodev1.ListNodesRequest{})
	if err != nil || list.GetNodes()[0].GetStatus() != nodev1.NodeStatus_NODE_STATUS_OFFLINE {
		t.Errorf("ListNodes = %v, %v; want the node offline", list, err)
	}

	// Hanging up ends the stream cleanly.
	if err := stream.CloseSend(); err != nil {
		t.Fatal(err)
	}
	if err := receiveError(t, stream); !errors.Is(err, io.EOF) {
		t.Errorf("after CloseSend: %v, want EOF", err)
	}
	waitFor(t, "the stream to be forgotten", func() bool { return h.svc.Connected() == 0 })
}

func TestStreamNeedsHello(t *testing.T) {
	h := newHarness(t, Config{})
	n := h.enroll(h.token(nodev1.NodeRole_NODE_ROLE_WEB), "web-1")
	stream, err := h.agent(n).Connect(bg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = stream.Close() }()
	if err := stream.Send(heartbeat); err != nil {
		t.Fatal(err)
	}
	if err := receiveError(t, stream); code(err) != connect.CodeInvalidArgument {
		t.Errorf("stream without hello: %v, want InvalidArgument", err)
	}

	stream, _ = h.open(n)
	if err := stream.Send(hello("dev")); err != nil {
		t.Fatal(err)
	}
	if err := receiveError(t, stream); code(err) != connect.CodeInvalidArgument {
		t.Errorf("second hello: %v, want InvalidArgument", err)
	}
}

func TestStreamChecksTheAgentVersion(t *testing.T) {
	h := newHarness(t, Config{})
	n := h.enroll(h.token(nodev1.NodeRole_NODE_ROLE_WEB), "web-1")
	saved := version.Version
	version.Version = "1.4.0"
	t.Cleanup(func() { version.Version = saved })

	stream, err := h.agent(n).Connect(bg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = stream.Close() }()
	if err := stream.Send(hello("1.2.0")); err != nil {
		t.Fatal(err)
	}
	if err := receiveError(t, stream); code(err) != connect.CodeFailedPrecondition {
		t.Errorf("old agent: %v, want FailedPrecondition", err)
	}
	// Development builds are always accepted.
	if _, w := h.open(n); w.GetControlPlaneVersion() != "1.4.0" {
		t.Errorf("welcome %v", w)
	}
}

func TestStreamEndsWhenQuiet(t *testing.T) {
	h := newHarness(t, Config{HeartbeatInterval: 50 * time.Millisecond})
	n := h.enroll(h.token(nodev1.NodeRole_NODE_ROLE_WEB), "web-1")
	stream, _ := h.open(n)
	if err := receiveError(t, stream); code(err) != connect.CodeDeadlineExceeded {
		t.Errorf("quiet stream: %v, want DeadlineExceeded", err)
	}
}

func TestNewStreamReplacesTheOld(t *testing.T) {
	h := newHarness(t, Config{})
	n := h.enroll(h.token(nodev1.NodeRole_NODE_ROLE_WEB), "web-1")
	old, _ := h.open(n)
	current, _ := h.open(n)
	if err := receiveError(t, old); code(err) != connect.CodeAborted {
		t.Errorf("old stream: %v, want Aborted", err)
	}
	if err := current.Send(heartbeat); err != nil {
		t.Errorf("heartbeat on the new stream: %v", err)
	}
	if h.svc.Connected() != 1 {
		t.Errorf("Connected = %d, want 1", h.svc.Connected())
	}
}

func TestShutdownClosesStreams(t *testing.T) {
	h := newHarness(t, Config{})
	n := h.enroll(h.token(nodev1.NodeRole_NODE_ROLE_WEB), "web-1")
	stream, _ := h.open(n)
	go h.stop()
	if err := receiveError(t, stream); code(err) != connect.CodeUnavailable {
		t.Errorf("stream at shutdown: %v, want Unavailable", err)
	}
}

func TestNodeMethodsNeedACertificate(t *testing.T) {
	h := newHarness(t, Config{})
	tok := h.token(nodev1.NodeRole_NODE_ROLE_WEB)
	n := h.enroll(tok, "web-1")

	// Without a certificate.
	anon := agentv1connect.NewAgentServiceClient(h.client(tok.PinnedTLSConfig()))
	_, req := csr(t)
	if _, err := anon.RenewCertificate(bg, &agentv1.RenewCertificateRequest{CertificateRequest: req}); code(err) != connect.CodeUnauthenticated {
		t.Errorf("RenewCertificate without a certificate = %v, want Unauthenticated", err)
	}

	// With a certificate from another CA: TLS refuses it.
	other, err := pki.NewCA(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	key, req := csr(t)
	forged, err := other.SignNode(req, n.id, time.Now(), time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	impostor := node{id: n.id, key: key, cert: forged, ca: n.ca}
	if _, err := h.agent(impostor).RenewCertificate(bg, &agentv1.RenewCertificateRequest{CertificateRequest: req}); err == nil {
		t.Error("a certificate from another CA was accepted")
	}

	// The console API is not served here.
	console := nodev1connect.NewNodeServiceClient(h.client(n.tlsConfig()))
	if _, err := console.ListNodes(bg, &nodev1.ListNodesRequest{}); code(err) != connect.CodeUnimplemented {
		t.Errorf("ListNodes on the agent listener = %v, want Unimplemented", err)
	}
}

func TestRenewCertificate(t *testing.T) {
	h := newHarness(t, Config{})
	first := h.enroll(h.token(nodev1.NodeRole_NODE_ROLE_WEB), "web-1")

	renew := func(with node) (node, error) {
		key, req := csr(t)
		res, err := h.agent(with).RenewCertificate(bg, &agentv1.RenewCertificateRequest{CertificateRequest: req})
		if err != nil {
			return node{}, err
		}
		cert, err := x509.ParseCertificate(res.GetCertificate())
		if err != nil {
			t.Fatal(err)
		}
		return node{id: with.id, key: key, cert: cert, ca: with.ca}, nil
	}

	if _, err := h.agent(first).RenewCertificate(bg, &agentv1.RenewCertificateRequest{CertificateRequest: []byte("junk")}); code(err) != connect.CodeInvalidArgument {
		t.Errorf("renew with a bad CSR = %v, want InvalidArgument", err)
	}
	second, err := renew(first)
	if err != nil {
		t.Fatal(err)
	}
	if id, _ := pki.NodeID(second.cert); id != first.id {
		t.Errorf("renewed certificate names %v", id)
	}
	row := h.getNode(first.id)
	if row.CertSerial != pki.Serial(second.cert) || row.PrevCertSerial == nil || *row.PrevCertSerial != pki.Serial(first.cert) {
		t.Errorf("serials %q, %v", row.CertSerial, row.PrevCertSerial)
	}

	// The old certificate still connects until the next renewal, but may
	// not renew again.
	h.open(first)
	h.open(second)
	if _, err := renew(first); code(err) != connect.CodeFailedPrecondition {
		t.Errorf("renew with the previous certificate = %v, want FailedPrecondition", err)
	}

	if _, err := renew(second); err != nil {
		t.Fatal(err)
	}
	stream, err := h.agent(first).Connect(bg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = stream.Close() }()
	_ = stream.Send(hello("dev"))
	if err := receiveError(t, stream); code(err) != connect.CodePermissionDenied {
		t.Errorf("connect with a replaced certificate: %v, want PermissionDenied", err)
	}
}

// TestCertificatesAfterARestore: a server renewed its certificate after the
// backup that the database was put back from.
func TestCertificatesAfterARestore(t *testing.T) {
	h := newHarness(t, Config{})
	enrolled := h.enroll(h.token(nodev1.NodeRole_NODE_ROLE_WEB), "web-1")
	sign := func(now time.Time) node {
		t.Helper()
		key, req := csr(t)
		cert, err := h.svc.ca.SignNode(req, enrolled.id, now, pki.NodeLifetime)
		if err != nil {
			t.Fatal(err)
		}
		return node{id: enrolled.id, key: key, cert: cert, ca: enrolled.ca}
	}
	refused := func(n node) bool {
		t.Helper()
		stream, err := h.agent(n).Connect(bg)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = stream.Close() }()
		_ = stream.Send(hello("dev"))
		if m, err := stream.Receive(); err == nil && m.GetWelcome() != nil {
			return false
		} else if err != nil && code(err) != connect.CodePermissionDenied {
			t.Fatal(err)
		}
		return true
	}
	now := time.Now()
	older, first, renewed, later := sign(now.Add(-9*time.Hour)), sign(now.Add(-7*time.Hour)), sign(now.Add(-5*time.Hour)), sign(now.Add(-time.Hour))
	if _, err := h.st.Pool().Exec(bg, "UPDATE nodes SET cert_serial = $1, cert_expires_at = $2", pki.Serial(first.cert), first.cert.NotAfter); err != nil {
		t.Fatal(err)
	}
	if !refused(renewed) {
		t.Error("a certificate that the database does not know was accepted")
	}
	if err := h.st.Tx(bg, func(q *db.Queries) error { return h.svc.Restored(bg, q, now.Add(-3*time.Hour)) }); err != nil {
		t.Fatal(err)
	}
	for name, n := range map[string]node{"older than the one that is known": older, "from after the restore": later} {
		if !refused(n) {
			t.Errorf("one was accepted that is %s", name)
		}
	}
	if refused(first) || refused(renewed) {
		t.Error("the server is refused")
	}
	if n := h.getNode(first.id); n.CertSerial != pki.Serial(renewed.cert) || n.PrevCertSerial == nil || *n.PrevCertSerial != pki.Serial(first.cert) || !n.CertExpiresAt.Equal(renewed.cert.NotAfter) {
		t.Errorf("the node is %+v", n)
	}

	// The server that the database was put back on keeps the one that it has.
	other := h.enroll(h.token(nodev1.NodeRole_NODE_ROLE_WEB), "web-2")
	if err := h.st.Tx(bg, func(q *db.Queries) error {
		for name, bad := range map[string][]byte{"another server's": other.cert.Raw, "the authority's": h.svc.CA().Raw, "none": []byte("x")} {
			if err := h.svc.KeepCertificate(bg, q, enrolled.id, bad); err == nil {
				t.Errorf("a certificate was kept that is %s", name)
			}
		}
		return h.svc.KeepCertificate(bg, q, enrolled.id, later.cert.Raw)
	}); err != nil {
		t.Fatal(err)
	}
	if refused(later) || !refused(renewed) {
		t.Error("the one that it has is not the only one")
	}

	// A server that takes a node's place gets one of its own.
	var fresh node
	if err := h.st.Tx(bg, func(q *db.Queries) error {
		key, cert, err := h.svc.NewCertificate(bg, q, first.id)
		fresh = node{id: first.id, key: key, cert: cert, ca: first.ca}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if refused(fresh) || !refused(first) || !refused(later) {
		t.Error("the new certificate is not the only one")
	}
	if err := h.st.Tx(bg, func(q *db.Queries) error {
		_, _, err := h.svc.NewCertificate(bg, q, uuid.New())
		return err
	}); err == nil {
		t.Error("a server that is not there got a certificate")
	}
}

func TestRemoveNode(t *testing.T) {
	h := newHarness(t, Config{})
	n := h.enroll(h.token(nodev1.NodeRole_NODE_ROLE_WEB), "web-1")
	stream, _ := h.open(n)

	res, err := h.console.RemoveNode(h.owner, &nodev1.RemoveNodeRequest{Id: n.id.String()})
	if err != nil {
		t.Fatal(err)
	}
	if res.GetNode().GetStatus() != nodev1.NodeStatus_NODE_STATUS_REMOVED || res.GetNode().GetRemovedAt() == nil {
		t.Errorf("removed node %v", res.GetNode())
	}
	if err := receiveError(t, stream); code(err) != connect.CodePermissionDenied {
		t.Errorf("stream of a removed node: %v, want PermissionDenied", err)
	}
	ev, details := h.auditEvent(audit.ActionNodeRemoved)
	if ev.TargetID != n.id.String() || ev.ActorUserID == nil || *ev.ActorUserID != h.ownerID || details["name"] != "web-1" {
		t.Errorf("audit event %+v %v", ev, details)
	}

	// It cannot come back with its certificate.
	again, err := h.agent(n).Connect(bg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = again.Close() }()
	_ = again.Send(hello("dev"))
	if err := receiveError(t, again); code(err) != connect.CodePermissionDenied {
		t.Errorf("reconnect of a removed node: %v, want PermissionDenied", err)
	}
	_, req := csr(t)
	if _, err := h.agent(n).RenewCertificate(bg, &agentv1.RenewCertificateRequest{CertificateRequest: req}); code(err) != connect.CodePermissionDenied {
		t.Errorf("renewal of a removed node: %v, want PermissionDenied", err)
	}

	if _, err := h.console.RemoveNode(h.owner, &nodev1.RemoveNodeRequest{Id: n.id.String()}); code(err) != connect.CodeFailedPrecondition {
		t.Errorf("second removal = %v, want FailedPrecondition", err)
	}
	if _, err := h.console.RemoveNode(h.owner, &nodev1.RemoveNodeRequest{Id: uuid.NewString()}); code(err) != connect.CodeNotFound {
		t.Errorf("removal of an unknown node = %v, want NotFound", err)
	}
	if _, err := h.console.RemoveNode(h.owner, &nodev1.RemoveNodeRequest{}); code(err) != connect.CodeInvalidArgument {
		t.Errorf("removal without an ID = %v, want InvalidArgument", err)
	}

	list, err := h.console.ListNodes(h.owner, &nodev1.ListNodesRequest{})
	if err != nil || len(list.GetNodes()) != 0 {
		t.Errorf("ListNodes = %v, %v; want no nodes", list, err)
	}
	list, err = h.console.ListNodes(h.owner, &nodev1.ListNodesRequest{IncludeRemoved: true})
	if err != nil || len(list.GetNodes()) != 1 {
		t.Errorf("ListNodes with removed = %v, %v; want the node", list, err)
	}
}

// A node removed by another control plane process loses its stream at its
// next heartbeat.
func TestRemovalSeenAtTheNextHeartbeat(t *testing.T) {
	h := newHarness(t, Config{})
	n := h.enroll(h.token(nodev1.NodeRole_NODE_ROLE_WEB), "web-1")
	stream, _ := h.open(n)
	if _, err := h.st.Queries().RemoveNode(bg, db.RemoveNodeParams{ID: n.id, Now: h.clock.Now()}); err != nil {
		t.Fatal(err)
	}
	if err := stream.Send(heartbeat); err != nil {
		t.Fatal(err)
	}
	if err := receiveError(t, stream); code(err) != connect.CodePermissionDenied {
		t.Errorf("stream after removal elsewhere: %v, want PermissionDenied", err)
	}
}

func TestFactsAreTrimmed(t *testing.T) {
	long := strings.Repeat("x", 1000)
	list := make([]string, 100)
	for i := range list {
		list[i] = long
	}
	b, err := factsJSON(&nodev1.NodeFacts{Hostname: long, Problems: list, CgroupControllers: list})
	if err != nil {
		t.Fatal(err)
	}
	var f struct {
		Hostname          string   `json:"hostname"`
		Problems          []string `json:"problems"`
		CgroupControllers []string `json:"cgroupControllers"`
	}
	if err := json.Unmarshal(b, &f); err != nil {
		t.Fatal(err)
	}
	if len(f.Hostname) != maxFactString || len(f.Problems) != maxFactList || len(f.CgroupControllers) != maxFactList ||
		len(f.Problems[0]) != maxFactString {
		t.Errorf("facts not trimmed: hostname %d, problems %d, controllers %d", len(f.Hostname), len(f.Problems), len(f.CgroupControllers))
	}
	if _, err := factsJSON(nil); err != nil {
		t.Error(err)
	}
}

// TestFactsAreKept: what a server says of itself is kept by name, so a new field
// is easily forgotten.
func TestFactsAreKept(t *testing.T) {
	f := &nodev1.NodeFacts{}
	fillIn(t, f.ProtoReflect())
	b, err := factsJSON(f)
	if err != nil {
		t.Fatal(err)
	}
	kept := &nodev1.NodeFacts{}
	if err := protojson.Unmarshal(b, kept); err != nil {
		t.Fatal(err)
	}
	if !proto.Equal(kept, f) {
		t.Errorf("kept %v of %v", kept, f)
	}
}

// fillIn sets every field of a message.
func fillIn(t *testing.T, m protoreflect.Message) {
	t.Helper()
	fields := m.Descriptor().Fields()
	for i := range fields.Len() {
		fd := fields.Get(i)
		var v protoreflect.Value
		switch fd.Kind() { //nolint:exhaustive // the kinds that facts have
		case protoreflect.StringKind:
			v = protoreflect.ValueOfString("x")
		case protoreflect.BoolKind:
			v = protoreflect.ValueOfBool(true)
		case protoreflect.Int32Kind:
			v = protoreflect.ValueOfInt32(7)
		case protoreflect.Uint32Kind:
			v = protoreflect.ValueOfUint32(7)
		case protoreflect.Uint64Kind:
			v = protoreflect.ValueOfUint64(7)
		case protoreflect.Int64Kind:
			v = protoreflect.ValueOfInt64(7)
		case protoreflect.MessageKind:
			if !fd.IsList() {
				fillIn(t, m.Mutable(fd).Message())
				continue
			}
			t.Fatalf("%s is a list of messages, which this test does not know", fd.FullName())
		default:
			t.Fatalf("%s is of a kind that this test does not know", fd.FullName())
		}
		if fd.IsList() {
			l := m.NewField(fd)
			l.List().Append(v)
			v = l
		}
		m.Set(fd, v)
	}
}

func TestNodeName(t *testing.T) {
	tests := map[string]string{
		"web-1.example.com": "web-1.example.com",
		"":                  "unnamed server",
		"bad\x1bname":       "unnamed server",
		long(254):           "unnamed server",
	}
	for in, want := range tests {
		if got := nodeName(&nodev1.NodeFacts{Hostname: in}); got != want {
			t.Errorf("nodeName(%q) = %q, want %q", in, got, want)
		}
	}
}

func long(n int) string { return strings.Repeat("a", n) }

func TestCheckRoles(t *testing.T) {
	got, err := CheckRoles([]string{"dns", "web", "dns"})
	if err != nil || strings.Join(got, ",") != "web,dns" {
		t.Errorf("CheckRoles = %v, %v", got, err)
	}
	for _, bad := range [][]string{nil, {}, {"mail"}, {"web", ""}} {
		if _, err := CheckRoles(bad); err == nil {
			t.Errorf("CheckRoles(%q) accepted", bad)
		}
	}
	if len(RoleIDs()) != len(nodev1.NodeRole_name)-1 {
		t.Errorf("%d roles, but the API has %d", len(RoleIDs()), len(nodev1.NodeRole_name)-1)
	}
}

func TestDefaultAgentAddress(t *testing.T) {
	for host, want := range map[string]string{
		"":                  "localhost:8444",
		"panel.example.com": "panel.example.com:8444",
		"2001:db8::1":       "[2001:db8::1]:8444",
	} {
		if got := DefaultAgentAddress(host); got != want {
			t.Errorf("DefaultAgentAddress(%q) = %q, want %q", host, got, want)
		}
	}
}

func TestServerCertificateIsRenewed(t *testing.T) {
	h := newHarness(t, Config{})
	first, err := h.svc.serverCertificate()
	if err != nil {
		t.Fatal(err)
	}
	if err := first.Leaf.VerifyHostname("localhost"); err != nil {
		t.Error(err)
	}
	if again, _ := h.svc.serverCertificate(); again != first {
		t.Error("the certificate was replaced too early")
	}
	h.clock.Add(pki.ServerLifetime * 2 / 3)
	if renewed, _ := h.svc.serverCertificate(); renewed == first {
		t.Error("the certificate was not renewed at two thirds of its lifetime")
	}
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
