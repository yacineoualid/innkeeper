// SPDX-License-Identifier: AGPL-3.0-only

// Package firewall keeps what somebody chose for the servers' firewalls, and
// brings it to the servers (ADR-0029, decisions 9 to 11). The ports that
// Innkeeper itself needs come from what each server does.
package firewall

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	firewallv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/firewall/v1"
	"github.com/yacineoualid/innkeeper/gen/go/innkeeper/firewall/v1/firewallv1connect"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/hosting/ftp"
	"github.com/yacineoualid/innkeeper/internal/hosting/post"
	"github.com/yacineoualid/innkeeper/internal/nodes"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

const (
	// Kind is the kind of the firewall's object, whose ID is the server's.
	Kind = "firewall"
	// trialTime is how long a server tries other settings before it goes back.
	trialTime = 2 * time.Minute
	// syncEvery is how often the servers' rules are compared with what they
	// should be: the port for other servers opens while one may join.
	syncEvery = 10 * time.Second

	maxPorts = 50
	maxFrom  = 50
	maxNote  = 100
)

// Nodes is what the service needs of the servers; *nodes.Service is it.
type Nodes interface {
	Ask(ctx context.Context, node uuid.UUID, req *agentv1.AgentRequest, timeout time.Duration) (*agentv1.AgentResponse, error)
	Notify(node uuid.UUID)
}

// Config configures the service.
type Config struct {
	// PanelPort is the panel's port if it can be reached from outside, or 0.
	PanelPort uint32
	// AgentPort is the port that the servers' agents connect to.
	AgentPort uint32
	// Now is the clock; nil means time.Now.
	Now func() time.Time
}

// Service serves innkeeper.firewall.v1.FirewallService.
type Service struct {
	store *store.Store
	nodes Nodes
	cfg   Config
	log   *slog.Logger
}

var _ firewallv1connect.FirewallServiceHandler = (*Service)(nil)

// New returns the service.
func New(st *store.Store, n Nodes, cfg Config, log *slog.Logger) *Service {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	return &Service{store: st, nodes: n, cfg: cfg, log: log}
}

// Register adds the service to the web API server.
func (s *Service) Register(server *connect.Server) {
	firewallv1connect.RegisterFirewallServiceHandler(server, s)
}

// Run brings the servers' rules up to date until ctx ends.
func (s *Service) Run(ctx context.Context) {
	tick := time.NewTicker(syncEvery)
	defer tick.Stop()
	for {
		if err := s.syncAll(ctx); err != nil && ctx.Err() == nil {
			s.log.ErrorContext(ctx, "bring the firewalls up to date", "error", err)
		}
		select {
		case <-tick.C:
		case <-ctx.Done():
			return
		}
	}
}

func (s *Service) syncAll(ctx context.Context) error {
	servers, err := s.store.Queries().ListNodes(ctx, false)
	if err != nil {
		return err
	}
	for _, n := range servers {
		if err := s.Sync(ctx, n.ID); err != nil {
			return err
		}
	}
	return nil
}

// Sync brings a server's firewall object up to date. It is a nodes.ConnectFunc.
func (s *Service) Sync(ctx context.Context, node uuid.UUID) error {
	changed := false
	err := s.store.Tx(ctx, func(q *db.Queries) error {
		removed, err := nodes.LockNode(ctx, q, node)
		if err != nil || removed {
			return err
		}
		changed, err = s.place(ctx, q, node)
		return err
	})
	if err != nil {
		return fmt.Errorf("update the firewall of server %s: %w", node, err)
	}
	if changed {
		s.nodes.Notify(node)
	}
	return nil
}

// place writes a server's firewall object if it is not as it should be. q's
// transaction holds the server's lock.
func (s *Service) place(ctx context.Context, q *db.Queries, node uuid.UUID) (bool, error) {
	n, err := q.GetNode(ctx, node)
	if err != nil {
		return false, err
	}
	f, err := q.GetFirewall(ctx, node)
	if store.IsNotFound(err) {
		// A new server.
		on, err := protojson.Marshal(&firewallv1.FirewallSettings{On: true})
		if err != nil {
			return false, err
		}
		if err := q.AddFirewall(ctx, db.AddFirewallParams{NodeID: node, Settings: on, Now: s.cfg.Now()}); err != nil {
			return false, err
		}
		if f, err = q.GetFirewall(ctx, node); err != nil {
			return false, err
		}
	} else if err != nil {
		return false, err
	}
	settings, err := read(f.Settings)
	if err != nil {
		return false, err
	}
	rules, err := s.rules(ctx, q, n)
	if err != nil {
		return false, err
	}
	firewall := spec(settings, rules, f.Cautious, f.ChosenAt)
	opened, err := readInside(f.Inside)
	if err != nil {
		return false, err
	}
	for _, a := range opened {
		firewall.Inside = append(firewall.Inside, a.GetAddress())
	}
	want := &agentv1.DesiredObject{Spec: &agentv1.DesiredObject_Firewall{Firewall: firewall}}
	row, err := q.GetNodeObject(ctx, db.GetNodeObjectParams{NodeID: node, Kind: Kind, ObjectID: node})
	obj := nodes.Object{Kind: Kind, ID: node, Generation: 1, Spec: want}
	switch {
	case store.IsNotFound(err):
	case err != nil:
		return false, err
	default:
		have := &agentv1.DesiredObject{}
		if err := proto.Unmarshal(row.Spec, have); err != nil {
			return false, err
		}
		if !row.Deleted && proto.Equal(have, want) {
			return false, nil
		}
		obj.Generation = row.Generation + 1
	}
	return nodes.Put(ctx, q, node, obj)
}

// rules returns the ports that Innkeeper keeps open on a server by itself. SSH
// is not among them: the server finds its port.
func (s *Service) rules(ctx context.Context, q *db.Queries, n db.Node) ([]*firewallv1.FirewallRule, error) {
	var out []*firewallv1.FirewallRule
	add := func(port uint32, protocol firewallv1.Protocol, purpose firewallv1.RulePurpose) {
		if port != 0 {
			out = append(out, &firewallv1.FirewallRule{Port: port, Protocol: protocol, Purpose: purpose})
		}
	}
	const tcp, udp = firewallv1.Protocol_PROTOCOL_TCP, firewallv1.Protocol_PROTOCOL_UDP
	if slices.Contains(n.Roles, "edge") {
		add(80, tcp, firewallv1.RulePurpose_RULE_PURPOSE_SITES)
		add(443, tcp, firewallv1.RulePurpose_RULE_PURPOSE_SITES)
		add(443, udp, firewallv1.RulePurpose_RULE_PURPOSE_SITES)
	}
	if slices.Contains(n.Roles, "dns") {
		zones, err := q.CountZones(ctx)
		if err != nil {
			return nil, err
		}
		if zones > 0 {
			add(53, tcp, firewallv1.RulePurpose_RULE_PURPOSE_DNS)
			add(53, udp, firewallv1.RulePurpose_RULE_PURPOSE_DNS)
		}
	}
	mail, err := q.MailDomainsOnNode(ctx, n.ID)
	if err != nil {
		return nil, err
	}
	if len(mail) > 0 {
		for _, p := range post.Ports {
			add(p, tcp, firewallv1.RulePurpose_RULE_PURPOSE_MAIL)
		}
	}
	ftpOn, err := q.FtpOnNode(ctx, n.ID)
	if err != nil {
		return nil, err
	}
	if ftpOn {
		add(ftp.Port, tcp, firewallv1.RulePurpose_RULE_PURPOSE_FTP)
		add(ftp.PortTLS, tcp, firewallv1.RulePurpose_RULE_PURPOSE_FTP)
		out = append(out, &firewallv1.FirewallRule{Port: ftp.FirstDataPort, LastPort: ftp.LastDataPort, Protocol: tcp, Purpose: firewallv1.RulePurpose_RULE_PURPOSE_FTP})
	}
	if slices.Contains(n.Roles, "control") {
		add(s.cfg.PanelPort, tcp, firewallv1.RulePurpose_RULE_PURPOSE_PANEL)
		others, err := q.CountServersToJoin(ctx, db.CountServersToJoinParams{NodeID: n.ID, Now: s.cfg.Now()})
		if err != nil {
			return nil, err
		}
		if others > 0 {
			add(s.cfg.AgentPort, tcp, firewallv1.RulePurpose_RULE_PURPOSE_SERVERS)
		}
	}
	return out, nil
}

func spec(settings *firewallv1.FirewallSettings, rules []*firewallv1.FirewallRule, cautious bool, chosen time.Time) *agentv1.FirewallSpec {
	out := &agentv1.FirewallSpec{On: settings.GetOn(), Cautious: cautious, ChosenAt: timestamppb.New(chosen)}
	for _, r := range rules {
		out.Ports = append(out.Ports, &agentv1.FirewallPort{Port: r.GetPort(), LastPort: r.GetLastPort(), Protocol: r.GetProtocol()})
	}
	for _, p := range settings.GetPorts() {
		out.Ports = append(out.Ports, &agentv1.FirewallPort{Port: p.GetPort(), LastPort: p.GetLastPort(), Protocol: p.GetProtocol(), From: p.GetFrom()})
	}
	return out
}

func read(b []byte) (*firewallv1.FirewallSettings, error) {
	out := &firewallv1.FirewallSettings{}
	if len(b) == 0 {
		return out, nil
	}
	return out, protojson.UnmarshalOptions{DiscardUnknown: true}.Unmarshal(b, out)
}

var errNoServer = connect.NewError(connect.CodeNotFound, "no server has this ID, or it was removed")

// server returns a server that is not removed.
func (s *Service) server(ctx context.Context, q *db.Queries, id string) (db.Node, error) {
	node, err := uuid.Parse(id)
	if err != nil {
		return db.Node{}, connect.NewError(connect.CodeInvalidArgument, "a server ID is required")
	}
	n, err := q.GetNode(ctx, node)
	if store.IsNotFound(err) || err == nil && n.RemovedAt != nil {
		return db.Node{}, errNoServer
	}
	return n, err
}

// GetFirewall returns a server's firewall.
func (s *Service) GetFirewall(ctx context.Context, req *firewallv1.GetFirewallRequest) (*firewallv1.GetFirewallResponse, error) {
	q := s.store.Queries()
	n, err := s.server(ctx, q, req.GetNodeId())
	if err != nil {
		return nil, s.fail(ctx, "read the server", err)
	}
	out, err := s.firewall(ctx, q, n)
	if err != nil {
		return nil, s.fail(ctx, "read a server's firewall", err)
	}
	return out, nil
}

func (s *Service) firewall(ctx context.Context, q *db.Queries, n db.Node) (*firewallv1.GetFirewallResponse, error) {
	out := &firewallv1.GetFirewallResponse{State: firewallv1.FirewallState_FIREWALL_STATE_APPLYING, Settings: &firewallv1.FirewallSettings{}}
	f, err := q.GetFirewall(ctx, n.ID)
	if store.IsNotFound(err) {
		return out, nil // it has not connected yet
	}
	if err != nil {
		return nil, err
	}
	if out.Settings, err = read(f.Settings); err != nil {
		return nil, err
	}
	if out.Inside, err = readInside(f.Inside); err != nil {
		return nil, err
	}
	if out.Customers, err = q.HasCustomers(ctx); err != nil {
		return nil, err
	}
	if f.TrialAt != nil && s.cfg.Now().Before(f.TrialAt.Add(trialTime)) {
		if out.Trial, err = read(f.Trial); err != nil {
			return nil, err
		}
		out.TrialUntil = timestamppb.New(f.TrialAt.Add(trialTime))
	}
	rules, err := s.rules(ctx, q, n)
	if err != nil {
		return nil, err
	}
	row, err := q.GetNodeObject(ctx, db.GetNodeObjectParams{NodeID: n.ID, Kind: Kind, ObjectID: n.ID})
	placed := !store.IsNotFound(err)
	if err != nil && placed {
		return nil, err
	}
	report := &agentv1.FirewallReport{}
	if len(row.Report) > 0 {
		if err := proto.Unmarshal(row.Report, report); err != nil {
			return nil, err
		}
	}
	for _, p := range report.GetSshPorts() {
		out.Rules = append(out.Rules, &firewallv1.FirewallRule{Port: p, Protocol: firewallv1.Protocol_PROTOCOL_TCP, Purpose: firewallv1.RulePurpose_RULE_PURPOSE_SSH})
	}
	out.Rules = append(out.Rules, rules...)
	if !placed || row.ObservedGeneration < row.Generation {
		return out, nil
	}
	switch {
	case row.State == "failed":
		out.State, out.Message = firewallv1.FirewallState_FIREWALL_STATE_FAILED, row.Message
	case report.GetOther() != "":
		out.State, out.Other = firewallv1.FirewallState_FIREWALL_STATE_OTHER, report.GetOther()
		for _, p := range report.GetOtherClosed() {
			r := &firewallv1.FirewallRule{Port: p.GetPort(), LastPort: p.GetLastPort(), Protocol: p.GetProtocol()}
			for _, known := range out.GetRules() {
				if known.GetPort() == p.GetPort() && known.GetProtocol() == p.GetProtocol() {
					r.Purpose = known.GetPurpose()
				}
			}
			out.OtherClosed = append(out.OtherClosed, r)
		}
	case row.Reason == "TurnedOffHere":
		out.State = firewallv1.FirewallState_FIREWALL_STATE_OFF_THERE
	case row.Reason == "OthersListen":
		out.State = firewallv1.FirewallState_FIREWALL_STATE_UNDECIDED
	case report.GetOn():
		out.State = firewallv1.FirewallState_FIREWALL_STATE_ON
	default:
		out.State = firewallv1.FirewallState_FIREWALL_STATE_OFF
	}
	return out, nil
}

// ask asks a server, and turns what it says into an error for people.
func (s *Service) ask(ctx context.Context, node uuid.UUID, req *agentv1.AgentRequest) (*agentv1.AgentResponse, error) {
	resp, err := s.nodes.Ask(ctx, node, req, 30*time.Second)
	if err != nil {
		return nil, err
	}
	if e := resp.GetError(); e != nil {
		if e.GetCode() == agentv1.AgentError_CODE_UNSUPPORTED {
			return nil, connect.NewError(connect.CodeFailedPrecondition, "the server's agent is older than the control plane: update innkeeper-agent there")
		}
		return nil, connect.NewError(connect.CodeFailedPrecondition, e.GetMessage())
	}
	return resp, nil
}

// ListListeners returns the programs on a server that can be reached.
func (s *Service) ListListeners(ctx context.Context, req *firewallv1.ListListenersRequest) (*firewallv1.ListListenersResponse, error) {
	q := s.store.Queries()
	n, err := s.server(ctx, q, req.GetNodeId())
	if err != nil {
		return nil, s.fail(ctx, "read the server", err)
	}
	f, err := s.firewall(ctx, q, n)
	if err != nil {
		return nil, s.fail(ctx, "read a server's firewall", err)
	}
	resp, err := s.ask(ctx, n.ID, &agentv1.AgentRequest{Body: &agentv1.AgentRequest_ReadListeners{ReadListeners: &agentv1.ReadListenersRequest{}}})
	if err != nil {
		return nil, s.fail(ctx, "ask a server for its listeners", err)
	}
	settings := f.GetSettings()
	if f.GetTrial() != nil {
		settings = f.GetTrial()
	}
	var open, closed []*firewallv1.ListenerState
	for _, l := range resp.GetReadListeners().GetListeners() {
		isOpen := slices.ContainsFunc(f.GetRules(), func(r *firewallv1.FirewallRule) bool {
			return r.GetPort() == l.GetPort() && r.GetProtocol() == l.GetProtocol()
		}) ||
			slices.ContainsFunc(settings.GetPorts(), func(p *firewallv1.OwnPort) bool {
				return p.GetProtocol() == l.GetProtocol() && p.GetPort() <= l.GetPort() && l.GetPort() <= max(p.GetPort(), p.GetLastPort())
			})
		m := &firewallv1.ListenerState{Listener: l, Open: isOpen}
		if isOpen {
			open = append(open, m)
		} else {
			closed = append(closed, m)
		}
	}
	return &firewallv1.ListListenersResponse{Listeners: append(closed, open...)}, nil
}

// clean checks settings, and writes addresses as they are kept.
func clean(in *firewallv1.FirewallSettings) (*firewallv1.FirewallSettings, error) {
	bad := func(format string, args ...any) error {
		return connect.NewError(connect.CodeInvalidArgument, fmt.Sprintf(format, args...))
	}
	out := &firewallv1.FirewallSettings{On: in.GetOn()}
	if len(in.GetPorts()) > maxPorts {
		return nil, bad("open at most %d ports, or use ranges", maxPorts)
	}
	for _, p := range in.GetPorts() {
		c := &firewallv1.OwnPort{Port: p.GetPort(), LastPort: p.GetLastPort(), Protocol: p.GetProtocol(), Note: strings.TrimSpace(p.GetNote())}
		if c.LastPort == c.Port {
			c.LastPort = 0
		}
		name := portName(c)
		switch {
		case c.Port == 0 || c.Port > 65535 || c.LastPort > 65535:
			return nil, bad("a port is a number from 1 to 65535")
		case c.LastPort != 0 && c.LastPort < c.Port:
			return nil, bad("%s: the last port of a range comes after the first", name)
		case c.Protocol != firewallv1.Protocol_PROTOCOL_TCP && c.Protocol != firewallv1.Protocol_PROTOCOL_UDP:
			return nil, bad("%s: choose TCP or UDP", name)
		case len([]rune(c.Note)) > maxNote || strings.ContainsFunc(c.Note, unicode.IsControl):
			return nil, bad("%s: say in one line of at most %d characters what it is for", name, maxNote)
		case len(p.GetFrom()) > maxFrom:
			return nil, bad("%s: name at most %d addresses, or use networks", name, maxFrom)
		}
		for _, raw := range p.GetFrom() {
			from, err := source(strings.TrimSpace(raw))
			if err != nil {
				return nil, bad("%s: %v", name, err)
			}
			c.From = append(c.From, from)
		}
		if slices.ContainsFunc(out.Ports, func(o *firewallv1.OwnPort) bool {
			return o.GetProtocol() == c.Protocol && o.GetPort() <= max(c.Port, c.LastPort) && c.Port <= max(o.GetPort(), o.GetLastPort())
		}) {
			return nil, bad("%s is in the list twice", name)
		}
		out.Ports = append(out.Ports, c)
	}
	return out, nil
}

func portName(p *firewallv1.OwnPort) string {
	s := "port " + strconv.FormatUint(uint64(p.GetPort()), 10)
	if p.GetLastPort() != 0 {
		s = fmt.Sprintf("ports %d to %d", p.GetPort(), p.GetLastPort())
	}
	return s
}

// source reads an address or a network, and writes it as it is kept.
func source(s string) (string, error) {
	if a, err := netip.ParseAddr(s); err == nil && a.Zone() == "" {
		return a.Unmap().String(), nil
	}
	p, err := netip.ParsePrefix(s)
	if err != nil {
		return "", fmt.Errorf("%q is not an address such as 192.0.2.7, or a network such as 192.0.2.0/24", s)
	}
	if p.Bits() == 0 {
		return "", errors.New("to open it for everyone, leave the addresses out")
	}
	return p.Masked().String(), nil
}

// closes reports whether settings close anything that others leave open. Such a
// change is tried first, as it may close the way to undo it.
func closes(old, now *firewallv1.FirewallSettings) bool {
	if !now.GetOn() {
		return false
	}
	if !old.GetOn() {
		return true
	}
	for _, p := range old.GetPorts() {
		if !slices.ContainsFunc(now.GetPorts(), func(o *firewallv1.OwnPort) bool {
			return o.GetProtocol() == p.GetProtocol() && o.GetPort() == p.GetPort() && o.GetLastPort() == p.GetLastPort() &&
				(len(o.GetFrom()) == 0 || slices.Equal(o.GetFrom(), p.GetFrom()))
		}) {
			return true
		}
	}
	return false
}

// SetFirewall has a server use other settings, for good if they close nothing.
func (s *Service) SetFirewall(ctx context.Context, req *firewallv1.SetFirewallRequest) (*firewallv1.SetFirewallResponse, error) {
	settings, err := clean(req.GetSettings())
	if err != nil {
		return nil, err
	}
	q := s.store.Queries()
	n, err := s.server(ctx, q, req.GetNodeId())
	if err != nil {
		return nil, s.fail(ctx, "read the server", err)
	}
	now, err := s.firewall(ctx, q, n)
	if err != nil {
		return nil, s.fail(ctx, "read a server's firewall", err)
	}
	old := now.GetSettings()
	if now.GetState() != firewallv1.FirewallState_FIREWALL_STATE_ON {
		old = &firewallv1.FirewallSettings{Ports: old.GetPorts()} // whatever they say, it is off
	}
	if !closes(old, settings) {
		return &firewallv1.SetFirewallResponse{}, s.fail(ctx, "keep a server's firewall", s.keep(ctx, n, settings))
	}
	rules, err := s.rules(ctx, q, n)
	if err != nil {
		return nil, s.fail(ctx, "read a server's rules", err)
	}
	began := s.cfg.Now()
	if _, err := s.ask(ctx, n.ID, &agentv1.AgentRequest{Body: &agentv1.AgentRequest_TryFirewall{TryFirewall: &agentv1.TryFirewallRequest{
		Spec: spec(settings, rules, false, began), BackAfter: durationpb.New(trialTime),
	}}}); err != nil {
		return nil, s.fail(ctx, "have a server try its firewall", err)
	}
	b, err := protojson.Marshal(settings)
	if err != nil {
		return nil, s.fail(ctx, "write the settings", err)
	}
	// The time since when they are tried is the one before the server was
	// asked: whoever keeps them must not be later than the server.
	if err := q.SetFirewallTrial(ctx, db.SetFirewallTrialParams{NodeID: n.ID, Trial: b, TrialAt: &began}); err != nil {
		return nil, s.fail(ctx, "write the settings", err)
	}
	return &firewallv1.SetFirewallResponse{}, nil
}

// keep makes settings the server's.
func (s *Service) keep(ctx context.Context, n db.Node, settings *firewallv1.FirewallSettings) error {
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	b, err := protojson.Marshal(settings)
	if err != nil {
		return err
	}
	ip, now := auth.PeerAddr(ctx), s.cfg.Now()
	err = s.store.Tx(ctx, func(q *db.Queries) error {
		if removed, err := nodes.LockNode(ctx, q, n.ID); err != nil {
			return err
		} else if removed {
			return errNoServer
		}
		if err := q.SetFirewallSettings(ctx, db.SetFirewallSettingsParams{NodeID: n.ID, Settings: b, Now: now}); err != nil {
			return err
		}
		if _, err := audit.Append(ctx, q, now, audit.Event{
			Action: audit.ActionFirewallChanged, ActorUserID: &p.UserID, ActorIP: &ip, TargetType: "node", TargetID: n.ID.String(),
			Details: map[string]string{"name": n.Name, "on": strconv.FormatBool(settings.GetOn()), "ports": describe(settings)},
		}); err != nil {
			return err
		}
		_, err := s.place(ctx, q, n.ID)
		return err
	})
	if err == nil {
		s.nodes.Notify(n.ID)
	}
	return err
}

// describe names the ports that somebody opened, for the audit log.
func describe(settings *firewallv1.FirewallSettings) string {
	var out []string
	for _, p := range settings.GetPorts() {
		s := strconv.FormatUint(uint64(p.GetPort()), 10)
		if p.GetLastPort() != 0 {
			s += "-" + strconv.FormatUint(uint64(p.GetLastPort()), 10)
		}
		s += "/" + strings.ToLower(strings.TrimPrefix(p.GetProtocol().String(), "PROTOCOL_"))
		if len(p.GetFrom()) > 0 {
			s += " from " + strings.Join(p.GetFrom(), " ")
		}
		out = append(out, s)
	}
	if len(out) == 0 {
		return "none"
	}
	return strings.Join(out, ", ")
}

var errNoTrial = connect.NewError(connect.CodeFailedPrecondition, "nothing is being tried: the server went back to its settings from before")

// KeepFirewall keeps the settings that a server tries.
func (s *Service) KeepFirewall(ctx context.Context, req *firewallv1.KeepFirewallRequest) (*firewallv1.KeepFirewallResponse, error) {
	q := s.store.Queries()
	n, err := s.server(ctx, q, req.GetNodeId())
	if err != nil {
		return nil, s.fail(ctx, "read the server", err)
	}
	f, err := s.firewall(ctx, q, n)
	if err != nil {
		return nil, s.fail(ctx, "read a server's firewall", err)
	}
	if f.GetTrial() == nil {
		return nil, errNoTrial
	}
	return &firewallv1.KeepFirewallResponse{}, s.fail(ctx, "keep a server's firewall", s.keep(ctx, n, f.GetTrial()))
}

// UndoFirewall has a server go back from the settings that it tries.
func (s *Service) UndoFirewall(ctx context.Context, req *firewallv1.UndoFirewallRequest) (*firewallv1.UndoFirewallResponse, error) {
	q := s.store.Queries()
	n, err := s.server(ctx, q, req.GetNodeId())
	if err != nil {
		return nil, s.fail(ctx, "read the server", err)
	}
	if _, err := s.ask(ctx, n.ID, &agentv1.AgentRequest{Body: &agentv1.AgentRequest_EndFirewallTrial{EndFirewallTrial: &agentv1.EndFirewallTrialRequest{}}}); err != nil {
		return nil, s.fail(ctx, "have a server go back to its firewall", err)
	}
	if err := q.SetFirewallTrial(ctx, db.SetFirewallTrialParams{NodeID: n.ID}); err != nil {
		return nil, s.fail(ctx, "forget what was tried", err)
	}
	return &firewallv1.UndoFirewallResponse{}, nil
}

// fail logs an unexpected error and returns a plain one; nil stays nil.
func (s *Service) fail(ctx context.Context, what string, err error) error {
	var ce *connect.Error
	if err == nil || errors.As(err, &ce) {
		return err
	}
	if errors.Is(err, nodes.ErrOffline) {
		return connect.NewError(connect.CodeUnavailable, "the server is not connected; try again when it is")
	}
	s.log.ErrorContext(ctx, what, "error", err)
	return connect.NewError(connect.CodeInternal, "internal error")
}
