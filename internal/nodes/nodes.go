// SPDX-License-Identifier: AGPL-3.0-only

// Package nodes is the control plane's side of the servers in an
// installation (ADR-0012): the internal CA, join tokens, enrollment, the
// agent listener and its stream, and the console's NodeService.
package nodes

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"sync"
	"time"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/types/known/timestamppb"

	nodev1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/node/v1"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/pki"
	"github.com/yacineoualid/innkeeper/internal/secrets"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

const (
	// DefaultAgentPort is the port of the agent listener.
	DefaultAgentPort = "8444"
	// DefaultAgentListen is the address the agent listener binds.
	DefaultAgentListen = ":" + DefaultAgentPort
	// JoinTokenLifetime is how long a join token can be used.
	JoinTokenLifetime = time.Hour
	// HeartbeatInterval is how often agents send a heartbeat.
	HeartbeatInterval = 30 * time.Second
	// OnlineWindow is how recent a node's last heartbeat must be for it to
	// count as online.
	OnlineWindow = 3 * HeartbeatInterval

	caKeyAAD = "innkeeper/ca-key"
)

// Config configures the node service.
type Config struct {
	// AgentAddress is the host:port that nodes dial. It goes into join
	// tokens and the agent listener's certificate.
	AgentAddress string
	// Now is the clock; nil means time.Now.
	Now func() time.Time
	// NodeLifetime is how long node certificates are valid; zero means
	// pki.NodeLifetime. Tests shorten it.
	NodeLifetime time.Duration
	// HeartbeatInterval is what agents are told; zero means
	// HeartbeatInterval. Tests shorten it.
	HeartbeatInterval time.Duration
	// EnrollLimiter caps enrollment calls per client address; nil means the
	// defaults of the public API (ADR-0009).
	EnrollLimiter *auth.Limiter
}

// Service manages the installation's nodes.
type Service struct {
	store *store.Store
	ca    *pki.CA
	// keyring opens the secrets of the desired state as it is sent.
	keyring *secrets.Keyring
	cfg     Config
	log     *slog.Logger
	conns   *registry
	// deleted holds what to do when a node confirms it removed an object,
	// by kind.
	deleted map[string]DeletedFunc
	// ready is what to do when a node reports an object ready, by kind.
	ready map[string]ReadyFunc
	// onConnect runs when a node's stream opens, before its desired state
	// is sent.
	onConnect []ConnectFunc
	// metrics keeps what nodes measure; nil forgets it.
	metrics MetricsFunc
	// signIns and wrongToken are told of attempts to sign in; nil forgets them.
	signIns    SignInsFunc
	wrongToken func(ctx context.Context, addr netip.Addr)

	certMu     sync.Mutex
	serverCert *tls.Certificate
}

// New loads the installation's CA, or makes it at the first start, and
// returns the service. The CA's key is sealed with keyring.
func New(ctx context.Context, st *store.Store, keyring *secrets.Keyring, cfg Config, log *slog.Logger) (*Service, error) {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.NodeLifetime == 0 {
		cfg.NodeLifetime = pki.NodeLifetime
	}
	if cfg.HeartbeatInterval == 0 {
		cfg.HeartbeatInterval = HeartbeatInterval
	}
	if cfg.EnrollLimiter == nil {
		cfg.EnrollLimiter = auth.NewLimiter(auth.DefaultPublicBurst, auth.DefaultPublicRefill, nil)
	}
	if _, _, err := net.SplitHostPort(cfg.AgentAddress); err != nil {
		return nil, fmt.Errorf("agent address %q: %w", cfg.AgentAddress, err)
	}
	ca, err := loadCA(ctx, st.Queries(), keyring, cfg.Now(), log)
	if err != nil {
		return nil, err
	}
	return &Service{store: st, ca: ca, keyring: keyring, cfg: cfg, log: log, conns: newRegistry()}, nil
}

// CA returns the installation's CA certificate.
func (s *Service) CA() *x509.Certificate { return s.ca.Cert }

// loadCA reads the CA, or makes and stores it if there is none.
func loadCA(ctx context.Context, q *db.Queries, keyring *secrets.Keyring, now time.Time, log *slog.Logger) (*pki.CA, error) {
	row, err := q.GetCertificateAuthority(ctx)
	if store.IsNotFound(err) {
		if err := createCA(ctx, q, keyring, now, log); err != nil {
			return nil, err
		}
		// Read it back: another process may have stored its CA first.
		row, err = q.GetCertificateAuthority(ctx)
	}
	if err != nil {
		return nil, fmt.Errorf("read the CA: %w", err)
	}
	keyDER, err := keyring.Open(row.SealedKey, []byte(caKeyAAD))
	if errors.Is(err, secrets.ErrWrongKey) {
		return nil, errors.New("the internal CA in the database was sealed with another key-encryption key: " +
			"restore the key file from your backup; a new key cannot open it")
	}
	if err != nil {
		return nil, fmt.Errorf("open the CA key: %w", err)
	}
	return pki.LoadCA(row.Certificate, keyDER)
}

// createCA makes a CA and stores it, unless another process stored one
// first.
func createCA(ctx context.Context, q *db.Queries, keyring *secrets.Keyring, now time.Time, log *slog.Logger) error {
	ca, err := pki.NewCA(now)
	if err != nil {
		return err
	}
	keyDER, err := ca.KeyDER()
	if err != nil {
		return err
	}
	sealed, err := keyring.Seal(keyDER, []byte(caKeyAAD))
	if err != nil {
		return fmt.Errorf("seal the CA key: %w", err)
	}
	n, err := q.InsertCertificateAuthority(ctx, db.InsertCertificateAuthorityParams{
		Certificate: ca.Cert.Raw, SealedKey: sealed, Now: now,
	})
	if err != nil {
		return fmt.Errorf("store the CA: %w", err)
	}
	if n == 1 {
		log.Info("created the internal certificate authority", "fingerprint", ca.Fingerprint())
	}
	return nil
}

// CAFingerprint returns the fingerprint of the installation's CA, for join
// tokens. It needs the database only, not the key-encryption key.
func CAFingerprint(ctx context.Context, q *db.Queries) (string, error) {
	row, err := q.GetCertificateAuthority(ctx)
	if store.IsNotFound(err) {
		return "", errors.New("the control plane has not made its certificate authority yet: start innkeeper-core once")
	}
	if err != nil {
		return "", fmt.Errorf("read the CA: %w", err)
	}
	cert, err := x509.ParseCertificate(row.Certificate)
	if err != nil {
		return "", fmt.Errorf("read the CA: %w", err)
	}
	return pki.Fingerprint(cert), nil
}

// DefaultAgentAddress returns the agent address for a public URL's host,
// or localhost without one.
func DefaultAgentAddress(publicHost string) string {
	if publicHost == "" {
		publicHost = "localhost"
	}
	return net.JoinHostPort(publicHost, DefaultAgentPort)
}

// serverCertificate returns the agent listener's certificate, making a new
// one when two thirds of the old one's lifetime has passed.
func (s *Service) serverCertificate() (*tls.Certificate, error) {
	s.certMu.Lock()
	defer s.certMu.Unlock()
	now := s.cfg.Now()
	if c := s.serverCert; c != nil {
		lifetime := c.Leaf.NotAfter.Sub(c.Leaf.NotBefore)
		if now.Before(c.Leaf.NotBefore.Add(lifetime * 2 / 3)) {
			return c, nil
		}
	}
	host, _, _ := net.SplitHostPort(s.cfg.AgentAddress)
	hosts := []string{"localhost", "127.0.0.1", "::1"}
	if host != "" && host != "localhost" && host != "127.0.0.1" && host != "::1" {
		hosts = append([]string{host}, hosts...)
	}
	c, err := s.ca.ServerCertificate(hosts, now, pki.ServerLifetime)
	if err != nil {
		return nil, err
	}
	s.serverCert = c
	return c, nil
}

// Roles, in the order of plan §4.4, with their names in the database and on
// the command line.
var roles = []struct {
	role nodev1.NodeRole
	id   string
}{
	{nodev1.NodeRole_NODE_ROLE_CONTROL, "control"},
	{nodev1.NodeRole_NODE_ROLE_EDGE, "edge"},
	{nodev1.NodeRole_NODE_ROLE_WEB, "web"},
	{nodev1.NodeRole_NODE_ROLE_DATABASE, "database"},
	{nodev1.NodeRole_NODE_ROLE_MAIL_MX, "mail-mx"},
	{nodev1.NodeRole_NODE_ROLE_MAIL_STORE, "mail-store"},
	{nodev1.NodeRole_NODE_ROLE_MAIL_OUT, "mail-out"},
	{nodev1.NodeRole_NODE_ROLE_DNS, "dns"},
	{nodev1.NodeRole_NODE_ROLE_BACKUP, "backup"},
	{nodev1.NodeRole_NODE_ROLE_BUILD, "build"},
	{nodev1.NodeRole_NODE_ROLE_GATEWAY, "gateway"},
}

// RoleIDs returns the names of all roles.
func RoleIDs() []string {
	out := make([]string, len(roles))
	for i, r := range roles {
		out[i] = r.id
	}
	return out
}

// CheckRoles checks role names and returns them without repeats, in the
// usual order. At least one is needed.
func CheckRoles(ids []string) ([]string, error) {
	want := map[string]bool{}
	for _, id := range ids {
		if !isRole(id) {
			return nil, fmt.Errorf("unknown role %q; the roles are %v", id, RoleIDs())
		}
		want[id] = true
	}
	var out []string
	for _, r := range roles {
		if want[r.id] {
			out = append(out, r.id)
		}
	}
	if len(out) == 0 {
		return nil, errors.New("choose at least one role")
	}
	return out, nil
}

func isRole(id string) bool {
	for _, r := range roles {
		if r.id == id {
			return true
		}
	}
	return false
}

// RoleIDsOf returns the names of roles, checked as by CheckRoles.
func RoleIDsOf(rs []nodev1.NodeRole) ([]string, error) {
	ids := make([]string, 0, len(rs))
	for _, role := range rs {
		id := ""
		for _, r := range roles {
			if r.role == role {
				id = r.id
			}
		}
		if id == "" {
			return nil, fmt.Errorf("unknown role %v", role)
		}
		ids = append(ids, id)
	}
	return CheckRoles(ids)
}

// RoleEnums returns the API values of role names, leaving out unknown ones.
func RoleEnums(ids []string) []nodev1.NodeRole {
	out := make([]nodev1.NodeRole, 0, len(ids))
	for _, id := range ids {
		for _, r := range roles {
			if r.id == id {
				out = append(out, r.role)
			}
		}
	}
	return out
}

// status works out whether a node is online.
func status(n db.Node, now time.Time) nodev1.NodeStatus {
	switch {
	case n.RemovedAt != nil:
		return nodev1.NodeStatus_NODE_STATUS_REMOVED
	case n.LastSeenAt == nil:
		return nodev1.NodeStatus_NODE_STATUS_WAITING
	case now.Sub(*n.LastSeenAt) < OnlineWindow:
		return nodev1.NodeStatus_NODE_STATUS_ONLINE
	default:
		return nodev1.NodeStatus_NODE_STATUS_OFFLINE
	}
}

func nodeMessage(n db.Node, now time.Time) *nodev1.Node {
	m := &nodev1.Node{
		Id:                   n.ID.String(),
		Name:                 n.Name,
		Roles:                RoleEnums(n.Roles),
		Status:               status(n, now),
		EnrolledAt:           timestamppb.New(n.EnrolledAt),
		AgentVersion:         n.AgentVersion,
		CertificateExpiresAt: timestamppb.New(n.CertExpiresAt),
		Facts:                &nodev1.NodeFacts{},
	}
	if n.LastSeenAt != nil {
		m.LastSeenAt = timestamppb.New(*n.LastSeenAt)
	}
	if n.RemovedAt != nil {
		m.RemovedAt = timestamppb.New(*n.RemovedAt)
	}
	if n.LastAddress != nil {
		m.Address = n.LastAddress.String()
	}
	// Facts are what the agent reported; anything unreadable is left out
	// rather than failing the whole list.
	_ = protojson.UnmarshalOptions{DiscardUnknown: true}.Unmarshal(n.Facts, m.Facts)
	return m
}

// Limits on what an agent may report, so a broken or hostile node cannot
// fill the database.
const (
	maxFactString = 256
	maxFactList   = 32
)

// factsJSON trims facts to sane sizes and encodes them for the database.
func factsJSON(f *nodev1.NodeFacts) ([]byte, error) {
	if f == nil {
		f = &nodev1.NodeFacts{}
	}
	trim := func(s string) string {
		if len(s) > maxFactString {
			return s[:maxFactString]
		}
		return s
	}
	trimList := func(l []string) []string {
		if len(l) > maxFactList {
			l = l[:maxFactList]
		}
		out := make([]string, len(l))
		for i, s := range l {
			out[i] = trim(s)
		}
		return out
	}
	c := &nodev1.NodeFacts{
		Hostname:          trim(f.GetHostname()),
		OsId:              trim(f.GetOsId()),
		OsVersion:         trim(f.GetOsVersion()),
		OsName:            trim(f.GetOsName()),
		Kernel:            trim(f.GetKernel()),
		Arch:              trim(f.GetArch()),
		Cpus:              f.GetCpus(),
		MemoryBytes:       f.GetMemoryBytes(),
		CgroupV2:          f.GetCgroupV2(),
		CgroupControllers: trimList(f.GetCgroupControllers()),
		Supported:         f.GetSupported(),
		Problems:          trimList(f.GetProblems()),
		SshHostKeys:       trimList(f.GetSshHostKeys()),
		SshPort:           f.GetSshPort(),
		Addresses:         trimList(f.GetAddresses()),
	}
	if u := f.GetSystemUpdates(); u != nil {
		c.SystemUpdates = &nodev1.SystemUpdates{
			LookedAt: u.GetLookedAt(), Waiting: u.GetWaiting(), WaitingSecurity: u.GetWaitingSecurity(),
			ByThemselves: u.GetByThemselves(), RestartWaits: u.GetRestartWaits(),
		}
		if c.SystemUpdates.LookedAt.CheckValid() != nil {
			c.SystemUpdates.LookedAt = nil
		}
	}
	if c.SshPort > 65535 {
		c.SshPort = 0
	}
	return protojson.Marshal(c)
}

// nodeName picks a name for a new node from its reported host name.
func nodeName(f *nodev1.NodeFacts) string {
	name := f.GetHostname()
	if name == "" || len(name) > 253 {
		return "unnamed server"
	}
	for _, r := range name {
		if r < 0x20 || r == 0x7f {
			return "unnamed server"
		}
	}
	return name
}
