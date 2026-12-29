// SPDX-License-Identifier: AGPL-3.0-only

package guard

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strings"
	"time"
	"unicode"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	guardv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/guard/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/firewall"
	"github.com/yacineoualid/innkeeper/internal/hosting/site"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

const (
	maxShown, maxShownEnded = 500, 100
	maxNever                = 200
	maxNote                 = 100
)

var services = map[string]guardv1.SignInService{
	SSH: guardv1.SignInService_SIGN_IN_SERVICE_SSH, Panel: guardv1.SignInService_SIGN_IN_SERVICE_PANEL,
	Servers: guardv1.SignInService_SIGN_IN_SERVICE_SERVERS, Mail: guardv1.SignInService_SIGN_IN_SERVICE_MAIL, FTP: guardv1.SignInService_SIGN_IN_SERVICE_FTP,
}

// The reasons why an address is spared, as the database has them.
const reasonServer = "server"

var reasons = map[string]guardv1.SparedReason{
	reasonServer: guardv1.SparedReason_SPARED_REASON_SERVER, "listed": guardv1.SparedReason_SPARED_REASON_LISTED,
	"panel": guardv1.SparedReason_SPARED_REASON_PANEL, "ssh": guardv1.SparedReason_SPARED_REASON_SSH,
	"old_server": guardv1.SparedReason_SPARED_REASON_OLD_SERVER,
}

// GetGuard returns the bans, and what else is known of failed sign-ins.
func (s *Service) GetGuard(ctx context.Context, _ *guardv1.GetGuardRequest) (*guardv1.GetGuardResponse, error) {
	out, err := s.guard(ctx, s.store.Queries())
	if err != nil {
		return nil, s.fail(ctx, "read the bans", err)
	}
	return out, nil
}

func (s *Service) guard(ctx context.Context, q *db.Queries) (*guardv1.GetGuardResponse, error) {
	now := s.now()
	out := &guardv1.GetGuardResponse{Settings: &guardv1.GuardSettings{}}
	var err error
	if out.Settings.On, err = q.GuardEnabled(ctx); err != nil {
		return nil, err
	}
	never, err := q.ListNeverBanned(ctx)
	if err != nil {
		return nil, err
	}
	for _, n := range never {
		out.Settings.Never = append(out.Settings.Never, &guardv1.NeverBanned{Address: name(n.Network), Note: n.Note})
	}
	bans, err := q.ListActiveBans(ctx, db.ListActiveBansParams{Now: now, MaxRows: maxShown})
	if err != nil {
		return nil, err
	}
	for _, b := range bans {
		out.Bans = append(out.Bans, ban(db.ListEndedBansRow(b)))
	}
	count, err := q.CountActiveBans(ctx, now)
	if err != nil {
		return nil, err
	}
	out.Banned = capped(count)
	ended, err := q.ListEndedBans(ctx, db.ListEndedBansParams{Now: now, MaxRows: maxShownEnded})
	if err != nil {
		return nil, err
	}
	for _, b := range ended {
		out.Ended = append(out.Ended, ban(b))
	}
	spared, err := q.ListSpared(ctx, db.ListSparedParams{Since: now.Add(-keepFor), MaxRows: maxShownEnded})
	if err != nil {
		return nil, err
	}
	for _, r := range spared {
		out.Spared = append(out.Spared, &guardv1.Spared{
			Address: name(r.Network), Service: services[r.Service], Server: r.Server, Failures: capped(r.Failures),
			At: timestamppb.New(r.At), Reason: reasons[r.Reason],
		})
	}
	counts, err := q.SignInFailuresByService(ctx, now.Add(-24*time.Hour))
	if err != nil {
		return nil, err
	}
	for _, c := range counts {
		out.LastDay = append(out.LastDay, &guardv1.FailedSignIns{Service: services[c.Service], Count: uint64(max(c.Failures, 0))}) //nolint:gosec // not negative
	}
	out.Problems, out.PasswordServers, err = servers(ctx, q)
	return out, err
}

func capped(n int64) uint32 { return uint32(min(max(n, 0), 1<<31)) } //nolint:gosec // capped

func ban(b db.ListEndedBansRow) *guardv1.Ban {
	out := &guardv1.Ban{
		Id: b.ID.String(), Address: name(b.Network), Service: services[b.Service], Server: b.Server, Failures: capped(int64(b.Failures)),
		BeganAt: timestamppb.New(b.BeganAt), EndsAt: timestamppb.New(b.EndsAt),
	}
	if b.LiftedAt != nil {
		out.LiftedAt = timestamppb.New(*b.LiftedAt)
	}
	return out
}

// servers returns those that could not use the bans, and the names of those that
// take passwords over SSH, which the report on their firewall has.
func servers(ctx context.Context, q *db.Queries) (problems []*guardv1.GuardProblem, passwords []string, err error) {
	bans, err := q.ListLiveNodeObjects(ctx, kind)
	if err != nil {
		return nil, nil, err
	}
	firewalls, err := q.ListLiveNodeObjects(ctx, firewall.Kind)
	if err != nil {
		return nil, nil, err
	}
	all, err := q.ListNodes(ctx, false)
	if err != nil {
		return nil, nil, err
	}
	names := map[uuid.UUID]string{}
	for _, n := range all {
		names[n.ID] = n.Name
	}
	for _, o := range bans {
		if server, ok := names[o.NodeID]; ok && o.State == "failed" {
			problems = append(problems, &guardv1.GuardProblem{NodeId: o.NodeID.String(), Server: server, Message: o.Message})
		}
	}
	for _, o := range firewalls {
		r := &agentv1.FirewallReport{}
		if err := proto.Unmarshal(o.Report, r); err != nil {
			return nil, nil, err
		}
		if server, ok := names[o.NodeID]; ok && r.GetSshPasswords() {
			passwords = append(passwords, server)
		}
	}
	slices.Sort(passwords)
	return problems, passwords, nil
}

// clean checks a list of addresses that are never banned.
func clean(in []*guardv1.NeverBanned) ([]db.AddNeverBannedParams, error) {
	bad := func(format string, args ...any) error {
		return connect.NewError(connect.CodeInvalidArgument, fmt.Sprintf(format, args...))
	}
	if len(in) > maxNever {
		return nil, bad("name at most %d addresses, or use networks", maxNever)
	}
	var out []db.AddNeverBannedParams
	for _, n := range in {
		p, err := ParseAddress(n.GetAddress())
		if err != nil {
			return nil, bad("%v", err)
		}
		note := strings.TrimSpace(n.GetNote())
		if len([]rune(note)) > maxNote || strings.ContainsFunc(note, unicode.IsControl) {
			return nil, bad("%s: say in one line of at most %d characters whose it is", name(p), maxNote)
		}
		if slices.ContainsFunc(out, func(o db.AddNeverBannedParams) bool { return o.Network == p }) {
			return nil, bad("%s is in the list twice", name(p))
		}
		out = append(out, db.AddNeverBannedParams{Network: p, Note: note})
	}
	return out, nil
}

// ParseAddress reads an address or a network.
func ParseAddress(s string) (netip.Prefix, error) {
	s = strings.TrimSpace(s)
	if a, err := netip.ParseAddr(s); err == nil && a.Zone() == "" {
		a = a.Unmap()
		return netip.PrefixFrom(a, a.BitLen()), nil
	}
	p, err := netip.ParsePrefix(s)
	if err != nil {
		return p, fmt.Errorf("%q is not an address such as 192.0.2.7, or a network such as 192.0.2.0/24", s)
	}
	if p.Bits() == 0 {
		return p, errors.New("that is every address there is: to ban nobody, turn the bans off")
	}
	return p.Masked(), nil
}

// SetGuard turns bans on or off, and says who is never banned.
func (s *Service) SetGuard(ctx context.Context, req *guardv1.SetGuardRequest) (*guardv1.SetGuardResponse, error) {
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, errSignIn
	}
	never, err := clean(req.GetSettings().GetNever())
	if err != nil {
		return nil, err
	}
	ip, now, on := auth.PeerAddr(ctx), s.now(), req.GetSettings().GetOn()
	err = s.store.Tx(ctx, func(q *db.Queries) error {
		if _, err := q.LockGuard(ctx); err != nil {
			return err
		}
		if err := q.SetGuardEnabled(ctx, on); err != nil {
			return err
		}
		if !on {
			if err := q.LiftAllBans(ctx, now); err != nil {
				return err
			}
		}
		if err := q.ClearNeverBanned(ctx); err != nil {
			return err
		}
		names := make([]string, 0, len(never))
		for _, n := range never {
			names = append(names, name(n.Network))
			if err := q.AddNeverBanned(ctx, n); err != nil {
				return err
			}
			if _, err := q.LiftBansOf(ctx, db.LiftBansOfParams{Now: now, Network: n.Network}); err != nil {
				return err
			}
		}
		details := map[string]string{"on": fmt.Sprint(on), "never_banned": "none"}
		if len(names) > 0 {
			details["never_banned"] = strings.Join(names, " ")
		}
		_, err := audit.Append(ctx, q, now, audit.Event{Action: audit.ActionGuardChanged, ActorUserID: &p.UserID, ActorIP: &ip, Details: details})
		return err
	})
	if err != nil {
		return nil, s.fail(ctx, "change the settings of bans", err)
	}
	s.changed()
	return &guardv1.SetGuardResponse{}, nil
}

// LiftBan ends a ban before its time.
func (s *Service) LiftBan(ctx context.Context, req *guardv1.LiftBanRequest) (*guardv1.LiftBanResponse, error) {
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, errSignIn
	}
	id, err := uuid.Parse(req.GetId())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, "the ID of a ban is required")
	}
	ip, now := auth.PeerAddr(ctx), s.now()
	err = s.store.Tx(ctx, func(q *db.Queries) error {
		if _, err := q.LockGuard(ctx); err != nil {
			return err
		}
		network, err := q.LiftBan(ctx, db.LiftBanParams{ID: id, Now: now})
		if store.IsNotFound(err) {
			return connect.NewError(connect.CodeNotFound, "this ban is over already")
		}
		if err != nil {
			return err
		}
		_, err = audit.Append(ctx, q, now, audit.Event{
			Action: audit.ActionBanLifted, ActorUserID: &p.UserID, ActorIP: &ip, TargetType: "ban", TargetID: id.String(),
			Details: map[string]string{"address": name(network)},
		})
		return err
	})
	if err != nil {
		return nil, s.fail(ctx, "lift a ban", err)
	}
	s.changed()
	return &guardv1.LiftBanResponse{}, nil
}

// Unban lifts the bans of an address on the server itself, where there is no
// user to name, and returns how many there were.
func (s *Service) Unban(ctx context.Context, address netip.Prefix) (int, error) {
	now, lifted := s.now(), 0
	err := s.store.Tx(ctx, func(q *db.Queries) error {
		if _, err := q.LockGuard(ctx); err != nil {
			return err
		}
		networks, err := q.LiftBansOf(ctx, db.LiftBansOfParams{Now: now, Network: address})
		if err != nil {
			return err
		}
		lifted = len(networks)
		for _, n := range networks {
			if _, err := audit.Append(ctx, q, now, audit.Event{
				Action: audit.ActionBanLifted, TargetType: "ban", Details: map[string]string{"address": name(n), "by": "server command"},
			}); err != nil {
				return err
			}
			if err := q.ForgetSignInFailures(ctx, n); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return lifted, s.SyncAll(ctx)
}

var (
	errSignIn = connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	errNoSite = connect.NewError(connect.CodeNotFound, "no site has this ID")
	errSiteID = connect.NewError(connect.CodeInvalidArgument, "the site ID is not valid")
)

// GetSiteSignIns says whether failed sign-ins to a site's WordPress are slowed
// down.
func (s *Service) GetSiteSignIns(ctx context.Context, req *guardv1.GetSiteSignInsRequest) (*guardv1.GetSiteSignInsResponse, error) {
	id, err := uuid.Parse(req.GetSiteId())
	if err != nil {
		return nil, errSiteID
	}
	row, err := s.store.Queries().GetSiteSignIns(ctx, id)
	if store.IsNotFound(err) {
		return nil, errNoSite
	}
	if err != nil {
		return nil, s.fail(ctx, "read a site", err)
	}
	return &guardv1.GetSiteSignInsResponse{Limited: row.SignInsLimited, Applies: row.Kind != site.KindStatic}, nil
}

// SetSiteSignIns turns that off for a site, or on again.
func (s *Service) SetSiteSignIns(ctx context.Context, req *guardv1.SetSiteSignInsRequest) (*guardv1.SetSiteSignInsResponse, error) {
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, errSignIn
	}
	id, err := uuid.Parse(req.GetSiteId())
	if err != nil {
		return nil, errSiteID
	}
	ip, now := auth.PeerAddr(ctx), s.now()
	err = s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		if _, err := q.GetSiteSignIns(ctx, id); store.IsNotFound(err) {
			return errNoSite
		} else if err != nil {
			return err
		}
		changed, err := q.SetSiteSignIns(ctx, db.SetSiteSignInsParams{ID: id, Limited: req.GetLimited(), Now: now})
		if store.IsNotFound(err) {
			return nil // it is so already
		}
		if err != nil {
			return err
		}
		if _, err := audit.Append(ctx, q, now, audit.Event{
			Action: audit.ActionSiteSignInsLimited, ActorUserID: &p.UserID, ActorIP: &ip, TargetType: "site", TargetID: id.String(),
			Details: map[string]string{"name": changed, "limited": fmt.Sprint(req.GetLimited())},
		}); err != nil {
			return err
		}
		return s.cfg.SiteChanged(ctx, tx, id)
	})
	if err != nil {
		return nil, s.fail(ctx, "change a site's sign-ins", err)
	}
	return &guardv1.SetSiteSignInsResponse{}, nil
}

// fail logs an unexpected error and returns a plain one.
func (s *Service) fail(ctx context.Context, what string, err error) error {
	var ce *connect.Error
	if errors.As(err, &ce) {
		return err
	}
	s.log.ErrorContext(ctx, what, "error", err)
	return connect.NewError(connect.CodeInternal, "internal error")
}
