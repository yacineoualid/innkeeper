// SPDX-License-Identifier: AGPL-3.0-only

package firewall

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	firewallv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/firewall/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/nodes"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
	"github.com/yacineoualid/innkeeper/internal/store/storetest"
)

var bg = context.Background()

const (
	tcp = firewallv1.Protocol_PROTOCOL_TCP
	udp = firewallv1.Protocol_PROTOCOL_UDP
)

// harness is a service with one server, whose agent answers as the test says.
type harness struct {
	*testing.T
	st    *store.Store
	svc   *Service
	now   time.Time
	node  uuid.UUID
	user  uuid.UUID
	asked []*agentv1.AgentRequest
	woken int
	// answer is the agent's; nil says yes to everything.
	answer func(*agentv1.AgentRequest) (*agentv1.AgentResponse, error)
}

func (h *harness) Ask(_ context.Context, node uuid.UUID, req *agentv1.AgentRequest, _ time.Duration) (*agentv1.AgentResponse, error) {
	if node != h.node {
		h.Errorf("asked server %s", node)
	}
	h.asked = append(h.asked, req)
	if h.answer != nil {
		return h.answer(req)
	}
	return &agentv1.AgentResponse{}, nil
}

func (h *harness) Notify(uuid.UUID) { h.woken++ }

func newHarness(t *testing.T, roles ...string) *harness {
	h := &harness{T: t, st: storetest.New(t), now: time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)}
	h.svc = New(h.st, h, Config{PanelPort: 8443, AgentPort: 8444, Now: func() time.Time { return h.now }}, slog.New(slog.DiscardHandler))
	h.node = h.addNode("web-1", roles...)
	if err := h.st.Pool().QueryRow(bg, "INSERT INTO users (email, name, webauthn_handle, created_at) VALUES ('ada@example.com', 'Ada', 'x', now()) RETURNING id").Scan(&h.user); err != nil {
		t.Fatal(err)
	}
	h.sync()
	return h
}

func (h *harness) addNode(name string, roles ...string) uuid.UUID {
	h.Helper()
	id := uuid.New()
	if _, err := h.st.Queries().InsertNode(bg, db.InsertNodeParams{ID: id, Name: name, Roles: roles, Now: h.now, CertSerial: name, CertExpiresAt: h.now, Facts: []byte("{}")}); err != nil {
		h.Fatal(err)
	}
	return id
}

func (h *harness) sync() {
	h.Helper()
	if err := h.svc.Sync(bg, h.node); err != nil {
		h.Fatal(err)
	}
}

func (h *harness) ctx() context.Context {
	return auth.WithPrincipal(bg, &auth.Principal{UserID: h.user, Role: auth.RoleOwner})
}

// spec returns what the server was told, and the object's generation.
func (h *harness) spec() (*agentv1.FirewallSpec, int64) {
	h.Helper()
	row, err := h.st.Queries().GetNodeObject(bg, db.GetNodeObjectParams{NodeID: h.node, Kind: Kind, ObjectID: h.node})
	if err != nil {
		h.Fatal(err)
	}
	o := &agentv1.DesiredObject{}
	if err := proto.Unmarshal(row.Spec, o); err != nil {
		h.Fatal(err)
	}
	return o.GetFirewall(), row.Generation
}

func ports(s *agentv1.FirewallSpec) string {
	var out []string
	for _, p := range s.GetPorts() {
		port := strconv.Itoa(int(p.GetPort()))
		if p.GetLastPort() != 0 {
			port += "-" + strconv.Itoa(int(p.GetLastPort()))
		}
		out = append(out, fmt.Sprintf("%s/%s", port, map[firewallv1.Protocol]string{tcp: "tcp", udp: "udp"}[p.GetProtocol()]))
	}
	return strings.Join(out, " ")
}

// says has the server report on what it was told last.
func (h *harness) says(state, reason string, r *agentv1.FirewallReport) {
	h.Helper()
	b, err := proto.Marshal(r)
	if err != nil {
		h.Fatal(err)
	}
	if _, err := h.st.Pool().Exec(bg, "UPDATE node_objects SET observed_generation = generation, state = $1, reason = $2, message = 'why', report = $3 WHERE kind = 'firewall'", state, reason, b); err != nil {
		h.Fatal(err)
	}
}

func (h *harness) get() *firewallv1.GetFirewallResponse {
	h.Helper()
	res, err := h.svc.GetFirewall(bg, &firewallv1.GetFirewallRequest{NodeId: h.node.String()})
	if err != nil {
		h.Fatal(err)
	}
	return res
}

func (h *harness) set(on bool, ports ...*firewallv1.OwnPort) error {
	_, err := h.svc.SetFirewall(h.ctx(), &firewallv1.SetFirewallRequest{NodeId: h.node.String(), Settings: &firewallv1.FirewallSettings{On: on, Ports: ports}})
	return err
}

func (h *harness) events() []string {
	h.Helper()
	rows, err := h.st.Pool().Query(bg, "SELECT details->>'on' || ' ' || (details->>'ports') FROM audit_events WHERE action = $1 ORDER BY id", audit.ActionFirewallChanged)
	if err != nil {
		h.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			h.Fatal(err)
		}
		out = append(out, s)
	}
	return out
}

func TestNewServer(t *testing.T) {
	h := newHarness(t, "control", "edge", "web")
	s, gen := h.spec()
	if !s.GetOn() || !s.GetCautious() || ports(s) != "80/tcp 443/tcp 443/udp 8443/tcp" || h.woken != 1 {
		t.Errorf("a new server's: %v, open %s, woken %d times", s, ports(s), h.woken)
	}
	if h.sync(); h.woken != 1 {
		t.Error("the same again woke the server")
	}
	// While another server may join, its agent must get in.
	token := func(expires time.Duration) {
		t.Helper()
		if _, err := h.st.Queries().InsertJoinToken(bg, db.InsertJoinTokenParams{TokenHash: []byte(expires.String()), Roles: []string{}, Now: h.now, ExpiresAt: h.now.Add(expires)}); err != nil {
			t.Fatal(err)
		}
	}
	token(time.Hour)
	if err := h.svc.syncAll(bg); err != nil {
		t.Fatal(err)
	}
	if s, now := h.spec(); ports(s) != "80/tcp 443/tcp 443/udp 8443/tcp 8444/tcp" || now != gen+1 {
		t.Errorf("with a token: open %s, generation %d", ports(s), now)
	}
	h.now = h.now.Add(2 * time.Hour)
	if h.sync(); true {
		if s, _ := h.spec(); strings.Contains(ports(s), "8444") {
			t.Errorf("the token ran out: open %s", ports(s))
		}
	}
	// Mail comes in once a project of the server has a domain with mail.
	if _, err := h.st.Pool().Exec(bg, `WITH a AS (INSERT INTO hosting_accounts (name, node_id, cpu_percent, memory_bytes, processes, created_at, updated_at)
		VALUES ('shop', $1, 100, 1073741824, 100, now(), now()) RETURNING id)
		INSERT INTO mail_domains (account_id, name, selector, public_key, private_key, created_at, updated_at) SELECT id, 'example.com', 'ik1', 'p', 'x', now(), now() FROM a`, h.node); err != nil {
		t.Fatal(err)
	}
	if h.sync(); true {
		if s, _ := h.spec(); !strings.Contains(ports(s), "25/tcp 465/tcp 587/tcp 993/tcp 995/tcp") {
			t.Errorf("with mail: open %s", ports(s))
		}
	}
	// FTP has its ports as long as it is on.
	turnFTP := func(off bool) string {
		t.Helper()
		if _, err := h.st.Pool().Exec(bg, `INSERT INTO node_objects (node_id, kind, object_id, generation, spec, revision, deleted) VALUES ($1, 'ftp_server', $1, 1, '', 1, $2)
			ON CONFLICT (node_id, kind, object_id) DO UPDATE SET deleted = excluded.deleted`, h.node, off); err != nil {
			t.Fatal(err)
		}
		h.sync()
		s, _ := h.spec()
		return ports(s)
	}
	if got := turnFTP(false); !strings.Contains(got, "21/tcp 990/tcp 30000-30099/tcp") {
		t.Errorf("with FTP: open %s", got)
	}
	if rules := h.get().GetRules(); !slices.ContainsFunc(rules, func(r *firewallv1.FirewallRule) bool {
		return r.GetPurpose() == firewallv1.RulePurpose_RULE_PURPOSE_FTP && r.GetPort() == 30000 && r.GetLastPort() == 30099
	}) {
		t.Errorf("the rules shown: %v", rules)
	}
	if got := turnFTP(true); strings.Contains(got, "990") {
		t.Errorf("with FTP off again: open %s", got)
	}
	other := h.addNode("web-2", "web")
	if h.sync(); true {
		if s, _ := h.spec(); !strings.Contains(ports(s), "8444/tcp") {
			t.Errorf("with another server: open %s", ports(s))
		}
	}
	h.node = other
	h.sync()
	if s, _ := h.spec(); ports(s) != "" || !s.GetOn() {
		t.Errorf("the other server's: %v", s)
	}
}

func TestStates(t *testing.T) {
	h := newHarness(t, "edge")
	if r := h.get(); r.GetState() != firewallv1.FirewallState_FIREWALL_STATE_APPLYING || len(r.GetRules()) != 3 {
		t.Errorf("before the server said anything: %v", r)
	}
	ssh := []uint32{22}
	for name, c := range map[string]struct {
		state, reason string
		report        *agentv1.FirewallReport
		want          firewallv1.FirewallState
	}{
		"on":        {"ready", "", &agentv1.FirewallReport{On: true, SshPorts: ssh}, firewallv1.FirewallState_FIREWALL_STATE_ON},
		"off":       {"ready", "", &agentv1.FirewallReport{SshPorts: ssh}, firewallv1.FirewallState_FIREWALL_STATE_OFF},
		"undecided": {"degraded", "OthersListen", &agentv1.FirewallReport{SshPorts: ssh}, firewallv1.FirewallState_FIREWALL_STATE_UNDECIDED},
		"there":     {"degraded", "TurnedOffHere", &agentv1.FirewallReport{SshPorts: ssh}, firewallv1.FirewallState_FIREWALL_STATE_OFF_THERE},
		"failed":    {"failed", "NoSSHPort", &agentv1.FirewallReport{SshPorts: ssh}, firewallv1.FirewallState_FIREWALL_STATE_FAILED},
		"other": {
			"ready", "", &agentv1.FirewallReport{SshPorts: ssh, Other: "ufw", OtherClosed: []*agentv1.FirewallPort{{Port: 443, Protocol: udp}, {Port: 22, Protocol: tcp}}},
			firewallv1.FirewallState_FIREWALL_STATE_OTHER,
		},
	} {
		h.says(c.state, c.reason, c.report)
		r := h.get()
		if r.GetState() != c.want || r.GetRules()[0].GetPort() != 22 || r.GetRules()[0].GetPurpose() != firewallv1.RulePurpose_RULE_PURPOSE_SSH {
			t.Errorf("%s: %v", name, r)
		}
		if name == "failed" && r.GetMessage() != "why" {
			t.Errorf("failed without a reason: %v", r)
		}
		if name == "other" && (r.GetOther() != "ufw" || r.GetOtherClosed()[0].GetPurpose() != firewallv1.RulePurpose_RULE_PURPOSE_SITES || r.GetOtherClosed()[1].GetPurpose() != firewallv1.RulePurpose_RULE_PURPOSE_SSH) {
			t.Errorf("beside ufw: %v", r)
		}
	}
}

func TestSetFirewall(t *testing.T) {
	h := newHarness(t, "edge")
	h.says("degraded", "OthersListen", &agentv1.FirewallReport{SshPorts: []uint32{22}})
	game := &firewallv1.OwnPort{Port: 25565, LastPort: 25565, Protocol: tcp, From: []string{" 192.0.2.77/24 ", "2001:db8::1"}, Note: " Minecraft "}
	if err := h.set(true, game); err != nil {
		t.Fatal(err)
	}
	// The server tries it, and nothing is kept yet.
	try := h.asked[0].GetTryFirewall()
	if try.GetBackAfter().AsDuration() != 2*time.Minute || ports(try.GetSpec()) != "80/tcp 443/tcp 443/udp 25565/tcp" || !try.GetSpec().GetOn() || try.GetSpec().GetCautious() {
		t.Errorf("tried %v", try)
	}
	r := h.get()
	if p := r.GetTrial().GetPorts(); len(p) != 1 || p[0].GetLastPort() != 0 || p[0].GetNote() != "Minecraft" || !slices.Equal(p[0].GetFrom(), []string{"192.0.2.0/24", "2001:db8::1"}) ||
		!r.GetTrialUntil().AsTime().Equal(h.now.Add(2*time.Minute)) || len(r.GetSettings().GetPorts()) != 0 {
		t.Errorf("while it is tried: %v", r)
	}
	if s, _ := h.spec(); !s.GetCautious() || len(h.events()) != 0 {
		t.Errorf("kept already: %v, %q", s, h.events())
	}
	keep := func() error {
		_, err := h.svc.KeepFirewall(h.ctx(), &firewallv1.KeepFirewallRequest{NodeId: h.node.String()})
		return err
	}
	h.now = h.now.Add(time.Minute)
	if err := keep(); err != nil {
		t.Fatal(err)
	}
	s, _ := h.spec()
	if ports(s) != "80/tcp 443/tcp 443/udp 25565/tcp" || s.GetCautious() || !s.GetChosenAt().AsTime().Equal(h.now) || h.get().GetTrial() != nil {
		t.Errorf("kept: %v", s)
	}
	if got := h.events(); !slices.Equal(got, []string{"true 25565/tcp from 192.0.2.0/24 2001:db8::1"}) {
		t.Errorf("audit log %q", got)
	}
	h.says("ready", "", &agentv1.FirewallReport{On: true, SshPorts: []uint32{22}})

	// Opening more cannot lock anybody out, so it is kept at once.
	h.asked = nil
	if err := h.set(true, game, &firewallv1.OwnPort{Port: 6000, LastPort: 6010, Protocol: udp}); err != nil || len(h.asked) != 0 {
		t.Errorf("one port more: %v, asked %v", err, h.asked)
	}
	h.says("ready", "", &agentv1.FirewallReport{On: true})
	// Nobody pressed Keep: after two minutes, there is nothing to keep.
	if err := h.set(true); err != nil || len(h.asked) != 1 {
		t.Fatalf("two ports less: %v, asked %v", err, h.asked)
	}
	h.now = h.now.Add(2 * time.Minute)
	if err := keep(); connect.CodeOf(err) != connect.CodeFailedPrecondition || h.get().GetTrial() != nil {
		t.Errorf("too late: %v", err)
	}
	if s, _ := h.spec(); !strings.Contains(ports(s), "25565") {
		t.Errorf("after a trial that ran out: %v", s)
	}
	// Somebody goes back at once.
	if err := h.set(true); err != nil {
		t.Fatal(err)
	}
	if _, err := h.svc.UndoFirewall(h.ctx(), &firewallv1.UndoFirewallRequest{NodeId: h.node.String()}); err != nil || h.asked[len(h.asked)-1].GetEndFirewallTrial() == nil || h.get().GetTrial() != nil {
		t.Errorf("gone back: %v", err)
	}
	h.asked = nil
	if err := h.set(false, game); err != nil || len(h.asked) != 0 {
		t.Errorf("off: %v, asked %v", err, h.asked)
	}
	if s, _ := h.spec(); s.GetOn() || len(h.events()) != 3 {
		t.Errorf("off: %v, %q", s, h.events())
	}
}

func TestSetFirewallRefuses(t *testing.T) {
	h := newHarness(t, "edge")
	p := func(port, last uint32, protocol firewallv1.Protocol, from ...string) *firewallv1.OwnPort {
		return &firewallv1.OwnPort{Port: port, LastPort: last, Protocol: protocol, From: from}
	}
	for name, c := range map[string]struct {
		want  string
		ports []*firewallv1.OwnPort
	}{
		"no port":        {"from 1 to 65535", []*firewallv1.OwnPort{p(0, 0, tcp)}},
		"too high":       {"from 1 to 65535", []*firewallv1.OwnPort{p(70000, 0, tcp)}},
		"backwards":      {"comes after the first", []*firewallv1.OwnPort{p(10, 5, tcp)}},
		"no protocol":    {"choose TCP or UDP", []*firewallv1.OwnPort{p(10, 0, 0)}},
		"not an address": {`"example.com" is not an address`, []*firewallv1.OwnPort{p(10, 0, tcp, "example.com")}},
		"everyone":       {"leave the addresses out", []*firewallv1.OwnPort{p(10, 0, tcp, "0.0.0.0/0")}},
		"twice":          {"in the list twice", []*firewallv1.OwnPort{p(10, 20, tcp), p(15, 0, tcp)}},
		"two lines":      {"in one line", []*firewallv1.OwnPort{{Port: 1, Protocol: tcp, Note: "a\nb"}}},
		"too many":       {"at most 50 ports", slices.Repeat([]*firewallv1.OwnPort{p(1, 0, tcp)}, 51)},
	} {
		if err := h.set(true, c.ports...); connect.CodeOf(err) != connect.CodeInvalidArgument || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// The same port over TCP and UDP is two.
	if err := h.set(true, p(53, 0, tcp), p(53, 0, udp)); err != nil {
		t.Error(err)
	}
	h.answer = func(*agentv1.AgentRequest) (*agentv1.AgentResponse, error) {
		return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_Error{Error: &agentv1.AgentError{Code: agentv1.AgentError_CODE_FAILED, Message: "the server's firewall is ufw"}}}, nil
	}
	if err := h.set(true); connect.CodeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "ufw") {
		t.Errorf("the server refuses: %v", err)
	}
	h.answer = func(*agentv1.AgentRequest) (*agentv1.AgentResponse, error) { return nil, nodes.ErrOffline }
	if err := h.set(true); connect.CodeOf(err) != connect.CodeUnavailable {
		t.Errorf("the server is away: %v", err)
	}
	for id, want := range map[string]connect.Code{"x": connect.CodeInvalidArgument, uuid.NewString(): connect.CodeNotFound} {
		if _, err := h.svc.GetFirewall(bg, &firewallv1.GetFirewallRequest{NodeId: id}); connect.CodeOf(err) != want {
			t.Errorf("server %s: %v", id, err)
		}
	}
}

func TestListListeners(t *testing.T) {
	h := newHarness(t, "edge")
	h.says("ready", "", &agentv1.FirewallReport{On: true, SshPorts: []uint32{22}})
	h.answer = func(*agentv1.AgentRequest) (*agentv1.AgentResponse, error) {
		return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_ReadListeners{ReadListeners: &agentv1.ReadListenersResponse{Listeners: []*firewallv1.Listener{
			{Port: 22, Protocol: tcp, Program: "sshd"}, {Port: 443, Protocol: tcp}, {Port: 3306, Protocol: tcp, Program: "mysqld"}, {Port: 6005, Protocol: udp},
		}}}}, nil
	}
	if err := h.set(true, &firewallv1.OwnPort{Port: 6000, LastPort: 6010, Protocol: udp}); err != nil {
		t.Fatal(err)
	}
	h.says("ready", "", &agentv1.FirewallReport{On: true, SshPorts: []uint32{22}})
	res, err := h.svc.ListListeners(bg, &firewallv1.ListListenersRequest{NodeId: h.node.String()})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, l := range res.GetListeners() {
		got = append(got, fmt.Sprintf("%d %t", l.GetListener().GetPort(), l.GetOpen()))
	}
	if want := []string{"3306 false", "22 true", "443 true", "6005 true"}; !slices.Equal(got, want) {
		t.Errorf("listeners %q, want %q", got, want)
	}
}

func TestPublicPortsClosed(t *testing.T) {
	h := newHarness(t, "control")
	h.svc.cfg.PanelPort = 0 // it is behind an SSH tunnel
	h.sync()
	if s, _ := h.spec(); ports(s) != "" {
		t.Errorf("open %s", ports(s))
	}
}
