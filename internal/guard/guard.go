// SPDX-License-Identifier: AGPL-3.0-only

// Package guard counts failed sign-ins to the servers and the panel, and bans
// the addresses that fail again and again (ADR-0029, decisions 12 to 17). It
// decides for all servers, and each of them gets every ban.
package guard

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"slices"
	"sync/atomic"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/gen/go/innkeeper/guard/v1/guardv1connect"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/hosting/ftp"
	"github.com/yacineoualid/innkeeper/internal/hosting/post"
	"github.com/yacineoualid/innkeeper/internal/nodes"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

const (
	// kind is the kind of the object with the bans, whose ID is the server's.
	kind = "guard"

	// window is the time in which failures count together.
	window = 10 * time.Minute
	// remember is how long an earlier ban makes the next one longer, and how
	// long an address stays trusted after somebody signed in from it.
	remember = 30 * 24 * time.Hour
	// keepFor is how long bans and counts are kept.
	keepFor = 90 * 24 * time.Hour

	// lookEvery is how often the servers' bans are compared with what they
	// should be, besides after each change.
	lookEvery = time.Minute
	// gather is the least time between two changes of the servers' bans, so
	// that a flood of them is a few changes.
	gather = time.Second

	// maxBans is how many bans the servers get, the newest ones, and maxKept how
	// many are kept, with those that are over.
	maxBans, maxKept = 10_000, 100_000
	// perTx is how many addresses a transaction looks at.
	perTx = 100
)

// bansFor is how long the first ban of an address lasts, the second one, and so
// on.
var bansFor = []time.Duration{15 * time.Minute, time.Hour, 6 * time.Hour, 24 * time.Hour, 7 * 24 * time.Hour}

// What can be signed in to.
const (
	SSH     = "ssh"
	Panel   = "panel"
	Servers = "servers"
	Mail    = "mail"
	FTP     = "ftp"
)

// limits are how many failures within the window lead to a ban. A phone with an
// old password tries again and again by itself, with several connections each
// time, and an office has many behind one address.
var limits = map[string]int64{SSH: 5, Panel: 10, Servers: 10, Mail: 30, FTP: 30}

// trustedRoles are the roles whose sign-ins to the panel make an address one
// that is never banned.
var trustedRoles = []string{auth.RoleOwner, auth.RoleSysadmin}

// Config configures the service.
type Config struct {
	// Notify wakes a server's stream after its bans changed; nil does nothing,
	// and the server finds out by itself soon.
	Notify func(node uuid.UUID)
	// Ports are those that a banned address cannot reach on the main server,
	// besides SSH: the panel's and the agents'.
	Ports []uint32
	// SiteChanged brings a site's settings to its server.
	SiteChanged func(ctx context.Context, tx pgx.Tx, site uuid.UUID) error
	// Now is the clock; nil means time.Now.
	Now func() time.Time
}

// Service serves innkeeper.guard.v1.GuardService.
type Service struct {
	store *store.Store
	cfg   Config
	log   *slog.Logger
	wake  chan struct{}
	// banned is until when each network is banned, as SyncAll last read it.
	banned atomic.Pointer[map[netip.Prefix]time.Time]
}

var _ guardv1connect.GuardServiceHandler = (*Service)(nil)

// New returns the service.
func New(st *store.Store, cfg Config, log *slog.Logger) *Service {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Notify == nil {
		cfg.Notify = func(uuid.UUID) {}
	}
	return &Service{store: st, cfg: cfg, log: log, wake: make(chan struct{}, 1)}
}

// Register adds the service to the web API server.
func (s *Service) Register(server *connect.Server) {
	guardv1connect.RegisterGuardServiceHandler(server, s)
}

// now is the time as the database keeps it.
func (s *Service) now() time.Time { return s.cfg.Now().UTC().Truncate(time.Microsecond) }

// attempts are those from one network since the last time.
type attempts struct {
	network netip.Prefix
	service string
	node    *uuid.UUID
	failed  int32
	// trusted is set if somebody who is not a project signed in, and own if the
	// address is the server's.
	trusted, own bool
}

// Failed counts a failed sign-in to the panel, or to the port for servers.
func (s *Service) Failed(ctx context.Context, service string, addr netip.Addr) {
	if !addr.IsValid() {
		return
	}
	// The count outlives a caller that hangs up.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if err := s.count(ctx, []attempts{{network: auth.Network(addr), service: service, failed: 1, own: addr.IsLoopback()}}); err != nil {
		s.log.ErrorContext(ctx, "could not count a failed sign-in", "error", err)
	}
}

// Interceptor counts the calls to the panel whose error is, as wrong says, that
// of a failed sign-in, for callers who are not signed in. A page of another site
// can have its visitors' browsers make some calls, which must not get them
// banned: browsers say so.
func (s *Service) Interceptor(wrong func(error) bool) connect.ServerInterceptor {
	return func(next connect.ServerFunc) connect.ServerFunc {
		return func(ctx context.Context, spec connect.Spec, stream connect.ServerStream) error {
			err := next(ctx, spec, stream)
			if err != nil && wrong(err) {
				if _, signedIn := auth.PrincipalFrom(ctx); !signedIn && !fromAnotherSite(ctx) {
					s.Failed(ctx, Panel, auth.PeerAddr(ctx))
				}
			}
			return err
		}
	}
}

func fromAnotherSite(ctx context.Context) bool {
	info, ok := connect.CallInfoForServerContext(ctx)
	if !ok {
		return false
	}
	from := info.RequestHeader().Get("Sec-Fetch-Site")
	return from == "cross-site" || from == "same-site"
}

// Record counts what a server says of sign-ins over SSH and FTP, and to mailboxes. It is a
// nodes.SignInsFunc.
func (s *Service) Record(ctx context.Context, node uuid.UUID, r *agentv1.SignInReport) error {
	// Several addresses of a report may be of one network.
	type of struct {
		network netip.Prefix
		service string
	}
	index := map[of]int{}
	var all []attempts
	add := func(n netip.Prefix, service string, failed uint32, trusted, own bool) {
		i, ok := index[of{n, service}]
		if !ok {
			i = len(all)
			index[of{n, service}] = i
			all = append(all, attempts{network: n, service: service, node: &node})
		}
		all[i].failed += int32(min(failed, 1_000_000)) //nolint:gosec // capped
		all[i].trusted = all[i].trusted || trusted
		all[i].own = all[i].own || own
	}
	for _, a := range r.GetAttempts() {
		addr, err := netip.ParseAddr(a.GetAddress())
		if err != nil {
			continue
		}
		n, own := auth.Network(addr), a.GetOwn() || addr.IsLoopback()
		if a.GetFailed() > 0 || a.GetTrusted() {
			add(n, SSH, a.GetFailed(), a.GetTrusted(), own)
		}
		if a.GetMailFailed() > 0 {
			add(n, Mail, a.GetMailFailed(), false, own)
		}
		if a.GetFtpFailed() > 0 {
			add(n, FTP, a.GetFtpFailed(), false, own)
		}
	}
	for part := range slices.Chunk(all, perTx) {
		if err := s.count(ctx, part); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) count(ctx context.Context, all []attempts) error {
	now, banned := s.now(), false
	err := s.store.Tx(ctx, func(q *db.Queries) error {
		banned = false
		enabled, err := q.LockGuard(ctx)
		if err != nil {
			return err
		}
		for _, a := range all {
			if a.trusted {
				if err := q.RecordSSHSignIn(ctx, db.RecordSSHSignInParams{Network: a.network, At: now}); err != nil {
					return err
				}
			}
			if a.failed <= 0 {
				continue
			}
			if err := q.CountSignInFailures(ctx, db.CountSignInFailuresParams{At: now, Service: a.service, Failures: int64(a.failed)}); err != nil {
				return err
			}
			if !enabled {
				continue
			}
			is, err := s.judge(ctx, q, a, now)
			if err != nil {
				return err
			}
			banned = banned || is
		}
		return nil
	})
	if err == nil && banned {
		s.changed()
	}
	return err
}

// judge bans a network if it failed too often, unless it is one that is never
// banned.
func (s *Service) judge(ctx context.Context, q *db.Queries, a attempts, now time.Time) (bool, error) {
	// What was under way when the ban came does not count.
	if already, err := q.IsBanned(ctx, db.IsBannedParams{Network: a.network, Now: now}); err != nil || already {
		return false, err
	}
	if err := q.AddSignInFailures(ctx, db.AddSignInFailuresParams{Network: a.network, Service: a.service, At: now, Failures: a.failed}); err != nil {
		return false, err
	}
	n, err := q.SignInFailuresSince(ctx, db.SignInFailuresSinceParams{Network: a.network, Service: a.service, Since: now.Add(-window)})
	if err != nil || n < limits[a.service] {
		return false, err
	}
	if err := q.ForgetSignInFailures(ctx, a.network); err != nil {
		return false, err
	}
	why := reasonServer
	if !a.own {
		if why, err = q.WhyNeverBanned(ctx, db.WhyNeverBannedParams{Network: a.network, Since: now.Add(-remember), Roles: trustedRoles}); err != nil {
			return false, err
		}
	}
	if why != "" {
		return false, q.Spare(ctx, db.SpareParams{Network: a.network, Reason: why, Service: a.service, NodeID: a.node, Failures: n, At: now})
	}
	before, err := q.CountBansSince(ctx, db.CountBansSinceParams{Network: a.network, Since: now.Add(-remember)})
	if err != nil {
		return false, err
	}
	lasts := bansFor[min(before, int64(len(bansFor)-1))]
	s.log.InfoContext(ctx, "banned an address after failed sign-ins", "address", name(a.network), "service", a.service, "failures", n, "for", lasts)
	return true, q.InsertBan(ctx, db.InsertBanParams{
		Network: a.network, Service: a.service, NodeID: a.node, Failures: int32(min(n, 1_000_000_000)), //nolint:gosec // capped
		BeganAt: now, EndsAt: now.Add(lasts),
	})
}

// name writes a network as people know it: an address without its size.
func name(p netip.Prefix) string {
	if p.IsSingleIP() {
		return p.Addr().String()
	}
	return p.String()
}

// Banned reports whether an address is banned now. The panel's visitors come
// through the edge, on the port of the sites, so the servers' firewalls cannot
// keep them from it.
func (s *Service) Banned(addr netip.Addr) bool {
	bans := s.banned.Load()
	if bans == nil {
		return false
	}
	until, is := (*bans)[auth.Network(addr)]
	return is && s.now().Before(until)
}

// read keeps the bans that last, for Banned.
func (s *Service) read(ctx context.Context) error {
	bans, err := s.store.Queries().ListActiveBans(ctx, db.ListActiveBansParams{Now: s.now(), MaxRows: maxBans})
	if err != nil {
		return err
	}
	m := make(map[netip.Prefix]time.Time, len(bans))
	for _, b := range bans {
		if b.EndsAt.After(m[b.Network]) {
			m[b.Network] = b.EndsAt
		}
	}
	s.banned.Store(&m)
	return nil
}

// changed has the servers' bans brought up to date soon.
func (s *Service) changed() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// Run brings the bans to the servers, and forgets what is old, until ctx ends.
func (s *Service) Run(ctx context.Context) {
	tick := time.NewTicker(lookEvery)
	defer tick.Stop()
	for {
		if err := s.SyncAll(ctx); err != nil && ctx.Err() == nil {
			s.log.ErrorContext(ctx, "bring the bans to the servers", "error", err)
		}
		// The more bans there are, the longer the list that each server gets.
		n, err := s.store.Queries().CountActiveBans(ctx, s.now())
		if err != nil {
			n = 0
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(gather * time.Duration(1+min(n, maxBans)/500)):
		}
		select {
		case <-s.wake:
		case <-tick.C:
			if err := s.forget(ctx); err != nil && ctx.Err() == nil {
				s.log.ErrorContext(ctx, "forget old bans", "error", err)
			}
		case <-ctx.Done():
			return
		}
	}
}

func (s *Service) forget(ctx context.Context) error {
	q, now := s.store.Queries(), s.now()
	return errors.Join(q.DeleteOldSignInFailures(ctx, now.Add(-window)), q.DeleteOldGuardRecords(ctx, now.Add(-keepFor)), q.DeleteSurplusBans(ctx, maxKept))
}

// SyncAll brings the bans to all servers, and to Banned.
func (s *Service) SyncAll(ctx context.Context) error {
	if err := s.read(ctx); err != nil {
		return err
	}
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

// Sync brings the bans to a server. It is a nodes.ConnectFunc.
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
		return fmt.Errorf("bring the bans to server %s: %w", node, err)
	}
	if changed {
		s.cfg.Notify(node)
	}
	return nil
}

// place writes a server's object if its bans are not those that last now. q's
// transaction holds the server's lock.
func (s *Service) place(ctx context.Context, q *db.Queries, node uuid.UUID) (bool, error) {
	n, err := q.GetNode(ctx, node)
	if err != nil {
		return false, err
	}
	now := s.now()
	bans, err := q.ListActiveBans(ctx, db.ListActiveBansParams{Now: now, MaxRows: maxBans})
	if err != nil {
		return false, err
	}
	want := &agentv1.GuardSpec{}
	for _, b := range bans {
		want.Bans = append(want.Bans, &agentv1.GuardBan{Address: name(b.Network), Until: timestamppb.New(b.EndsAt)})
	}
	if slices.Contains(n.Roles, "control") {
		want.Ports = slices.Clone(s.cfg.Ports)
	}
	// Where mail programs sign in. Other servers go on bringing mail.
	mail, err := q.MailDomainsOnNode(ctx, node)
	if err != nil {
		return false, err
	}
	if len(mail) > 0 {
		want.Ports = append(want.Ports, post.SignInPorts...)
	}
	ftpOn, err := q.FtpOnNode(ctx, node)
	if err != nil {
		return false, err
	}
	if ftpOn {
		want.Ports = append(want.Ports, ftp.Port, ftp.PortTLS)
	}
	row, err := q.GetNodeObject(ctx, db.GetNodeObjectParams{NodeID: node, Kind: kind, ObjectID: node})
	obj := nodes.Object{Kind: kind, ID: node, Generation: 1, Spec: &agentv1.DesiredObject{Spec: &agentv1.DesiredObject_Guard{Guard: want}}}
	switch {
	case store.IsNotFound(err):
	case err != nil:
		return false, err
	default:
		have := &agentv1.DesiredObject{}
		if err := proto.Unmarshal(row.Spec, have); err != nil {
			return false, err
		}
		// The server ends a ban by itself, so those that are over need no
		// change.
		last := have.GetGuard()
		if last != nil {
			last.Bans = slices.DeleteFunc(last.Bans, func(b *agentv1.GuardBan) bool { return !b.GetUntil().AsTime().After(now) })
		}
		if !row.Deleted && proto.Equal(last, want) {
			return false, nil
		}
		obj.Generation = row.Generation + 1
	}
	return nodes.Put(ctx, q, node, obj)
}
