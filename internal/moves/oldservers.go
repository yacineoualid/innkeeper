// SPDX-License-Identifier: AGPL-3.0-only

package moves

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"golang.org/x/crypto/ssh"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/types/known/timestamppb"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	movesv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/moves/v1"
	planv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/plan/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/hosting/account"
	"github.com/yacineoualid/innkeeper/internal/hosting/process"
	"github.com/yacineoualid/innkeeper/internal/hosting/site"
	"github.com/yacineoualid/innkeeper/internal/migrate/oldserver"
	"github.com/yacineoualid/innkeeper/internal/plans"
	"github.com/yacineoualid/innkeeper/internal/setup"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// oldServers is the OldServerService.
type oldServers struct{ *Service }

var (
	errNoOldServer = connect.NewError(connect.CodeNotFound, "there is no such old server")
	errNotSignedIn = connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
)

// meetTimeout is a little more than the agent takes.
const meetTimeout = 25 * time.Second

func precondition(format string, args ...any) error {
	return connect.NewError(connect.CodeFailedPrecondition, fmt.Sprintf(format, args...))
}

func (s oldServers) row(ctx context.Context, raw string) (db.ListOldServersRow, error) {
	id, err := uuid.Parse(raw)
	if err != nil || id == uuid.Nil {
		return db.ListOldServersRow{}, errNoOldServer
	}
	rows, err := s.store.Queries().ListOldServers(ctx, id)
	if err == nil && len(rows) == 0 {
		err = errNoOldServer
	}
	if err != nil {
		return db.ListOldServersRow{}, err
	}
	return rows[0], nil
}

func lockOldServer(ctx context.Context, q *db.Queries, id uuid.UUID) (db.OldServer, error) {
	o, err := q.LockOldServer(ctx, id)
	if store.IsNotFound(err) {
		return o, errNoOldServer
	}
	return o, err
}

// one is an old server as people see it.
func (s oldServers) one(ctx context.Context, id uuid.UUID) (*movesv1.OldServer, error) {
	r, err := s.row(ctx, id.String())
	if err != nil {
		return nil, s.fail(ctx, "read an old server", err)
	}
	out, err := s.messages(ctx, []db.ListOldServersRow{r})
	if err != nil {
		return nil, s.fail(ctx, "read an old server", err)
	}
	return out[0], nil
}

var troubleMessages = map[string]movesv1.OldServerTrouble{
	"away": movesv1.OldServerTrouble_OLD_SERVER_TROUBLE_AWAY, "other": movesv1.OldServerTrouble_OLD_SERVER_TROUBLE_OTHER, "not_let_in": movesv1.OldServerTrouble_OLD_SERVER_TROUBLE_NOT_LET_IN,
	"no_panel": movesv1.OldServerTrouble_OLD_SERVER_TROUBLE_NO_PANEL, "else": movesv1.OldServerTrouble_OLD_SERVER_TROUBLE_ELSE, troubleNoRoom: movesv1.OldServerTrouble_OLD_SERVER_TROUBLE_NO_ROOM,
}

// messages makes them of rows, with how many of their accounts are in each state.
func (s oldServers) messages(ctx context.Context, rows []db.ListOldServersRow) ([]*movesv1.OldServer, error) {
	q := s.store.Queries()
	counts, err := q.CountOldServerMoves(ctx)
	if err != nil {
		return nil, err
	}
	where, err := q.CountOldServerStands(ctx)
	if err != nil {
		return nil, err
	}
	stand := stands(where)
	ipv4, ipv6, err := setup.PublicAddresses(ctx, q)
	if err != nil {
		return nil, err
	}
	out := make([]*movesv1.OldServer, len(rows))
	for i, r := range rows {
		o := r.OldServer
		m := &movesv1.OldServer{
			Id: o.ID.String(), NodeId: o.NodeID.String(), NodeName: r.NodeName, Host: o.Host, Port: uint32(o.Port), KeyLine: keyLine(o, ipv4, ipv6), Software: o.Software, //nolint:gosec // a port
			ConfirmedAt: timeOf(o.ConfirmedAt), Trouble: troubleMessages[o.Trouble], Problem: o.Problem, Looking: o.Look != nil, LookedAt: timeOf(o.LookedAt),
			AtOnce: uint32(o.AtOnce), MegabytesPerSecond: uint32(o.MegabytesPerSecond), Paused: o.Paused, Nightly: o.Nightly, SwitchesHeld: o.SwitchesHeld, //nolint:gosec // checked by the table
		}
		m.Fingerprint, m.KeyKind = fingerprint(o.HostKey)
		l, err := readList(o)
		if err != nil {
			return nil, err
		}
		m.Panel, m.System, m.Accounts = strings.TrimSpace(l.Panel+" "+l.Version), l.System, uint32(len(l.Accounts)) //nolint:gosec // bounded by the agent
		for _, c := range counts {
			if *c.OldServerID == o.ID {
				m.Counts = append(m.Counts, &movesv1.OldServerCount{State: stateMessages[c.State], Accounts: uint32(c.N)}) //nolint:gosec // a count
			}
		}
		m.Stands = stand[o.ID]
		slices.SortFunc(m.GetCounts(), func(a, b *movesv1.OldServerCount) int { return cmp.Compare(a.GetState(), b.GetState()) })
		out[i] = m
	}
	return out, nil
}

// keyLine is the line that lets our key in, from here alone, and for commands alone.
func keyLine(o db.OldServer, ipv4, ipv6 string) string {
	if o.PublicKey == "" {
		return ""
	}
	var from []string
	add := func(a string) {
		if a != "" && !slices.Contains(from, a) {
			from = append(from, a)
		}
	}
	own, err := netip.ParseAddr(o.FromAddress)
	switch {
	case err == nil && own.IsGlobalUnicast() && !own.IsPrivate() && !carrier.Contains(own):
		add(o.FromAddress)
	case err == nil && (ipv4 != "" || ipv6 != ""):
		// Behind a translation of addresses, the old server sees the public one; within one
		// data centre, the private one.
		add(o.FromAddress)
		add(ipv4)
		add(ipv6)
	}
	options := "restrict"
	if len(from) > 0 {
		options += `,from="` + strings.Join(from, ",") + `"`
	}
	return options + " " + o.PublicKey + " innkeeper"
}

// carrier is for the networks of providers, behind their translation of addresses.
var carrier = netip.MustParsePrefix("100.64.0.0/10")

// fingerprint is that of a host key, as ssh-keygen says it, and the key's kind.
func fingerprint(key string) (sum, kind string) {
	k, _, _, _, err := ssh.ParseAuthorizedKey([]byte(key))
	if err != nil {
		return "", ""
	}
	switch t := k.Type(); {
	case t == ssh.KeyAlgoED25519:
		kind = "ED25519"
	case strings.HasPrefix(t, "ecdsa-"):
		kind = "ECDSA"
	default:
		kind = "RSA"
	}
	return ssh.FingerprintSHA256(k), kind
}

// ListOldServers implements movesv1connect.OldServerServiceHandler.
func (s oldServers) ListOldServers(ctx context.Context, _ *movesv1.ListOldServersRequest) (*movesv1.ListOldServersResponse, error) {
	rows, err := s.store.Queries().ListOldServers(ctx, uuid.Nil)
	if err != nil {
		return nil, s.fail(ctx, "list the old servers", err)
	}
	out, err := s.messages(ctx, rows)
	if err != nil {
		return nil, s.fail(ctx, "list the old servers", err)
	}
	return &movesv1.ListOldServersResponse{Servers: out}, nil
}

func (s oldServers) event(ctx context.Context, q *db.Queries, o db.OldServer, action string, p *auth.Principal, ip netip.Addr, now time.Time, details map[string]string) error {
	if details == nil {
		details = map[string]string{}
	}
	details["host"] = o.Host
	_, err := audit.Append(ctx, q, now, audit.Event{Action: action, ActorUserID: &p.UserID, ActorIP: &ip, TargetType: "old_server", TargetID: o.ID.String(), Details: details})
	return err
}

// ConnectOldServer implements movesv1connect.OldServerServiceHandler.
func (s oldServers) ConnectOldServer(ctx context.Context, req *movesv1.ConnectOldServerRequest) (*movesv1.ConnectOldServerResponse, error) {
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, errNotSignedIn
	}
	host, port := strings.TrimSuffix(strings.TrimSpace(req.GetHost()), "."), cmp.Or(req.GetPort(), 22)
	if port > 65535 {
		return nil, connect.NewError(connect.CodeInvalidArgument, "the port is not valid")
	}
	if err := (oldserver.Server{Host: host, Port: uint16(port)}).Check(); err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err.Error())
	}
	ip, now := auth.PeerAddr(ctx), s.cfg.Now()
	var made db.OldServer
	err := s.store.Tx(ctx, func(q *db.Queries) error {
		node, err := webServer(ctx, q, req.GetNodeId())
		if err != nil {
			return err
		}
		made, err = q.InsertOldServer(ctx, db.InsertOldServerParams{NodeID: node, Host: host, Port: int32(port), CreatedBy: &p.UserID, Now: now}) //nolint:gosec // checked above
		if store.IsUniqueViolation(err) {
			return connect.NewError(connect.CodeAlreadyExists, "this server is in the list already")
		}
		if err != nil {
			return err
		}
		return s.event(ctx, q, made, audit.ActionOldServerConnected, p, ip, now, map[string]string{"node": node.String()})
	})
	if err != nil {
		return nil, s.fail(ctx, "connect an old server", err)
	}
	if err := s.meet(ctx, made); err != nil {
		// Without a key there is nothing to go on with.
		if _, derr := s.store.Queries().DeleteOldServer(ctx, made.ID); derr != nil {
			s.log.ErrorContext(ctx, "remove an old server again", "error", derr)
		}
		return nil, s.fail(ctx, "meet an old server", err)
	}
	out, err := s.one(ctx, made.ID)
	if err != nil {
		return nil, err
	}
	return &movesv1.ConnectOldServerResponse{Server: out}, nil
}

// meet asks our server who answers there, and for our key. That nobody answers is no
// error: it is written down.
func (s oldServers) meet(ctx context.Context, o db.OldServer) error {
	at := oldServerOf(o)
	at.HostKey = ""
	resp, err := s.cfg.Ask(ctx, o.NodeID, &agentv1.AgentRequest{Body: &agentv1.AgentRequest_MeetOldServer{MeetOldServer: &agentv1.MeetOldServerRequest{Server: at}}}, meetTimeout)
	if err := answered(resp, err); err != nil {
		return err
	}
	met := resp.GetMeetOldServer()
	return s.store.Queries().MetOldServer(ctx, db.MetOldServerParams{
		ID: o.ID, PublicKey: met.GetKey(), FromAddress: met.GetFrom(), HostKey: met.GetHostKey(), Software: met.GetSoftware(), Problem: sentence(met.GetProblem()), Trouble: troubles[met.GetTrouble()],
	})
}

// MeetOldServer implements movesv1connect.OldServerServiceHandler.
func (s oldServers) MeetOldServer(ctx context.Context, req *movesv1.MeetOldServerRequest) (*movesv1.MeetOldServerResponse, error) {
	r, err := s.row(ctx, req.GetId())
	if err == nil {
		err = s.meet(ctx, r.OldServer)
	}
	if err != nil {
		return nil, s.fail(ctx, "meet an old server", err)
	}
	s.Wake()
	out, err := s.one(ctx, r.OldServer.ID)
	if err != nil {
		return nil, err
	}
	return &movesv1.MeetOldServerResponse{Server: out}, nil
}

// change does something with an old server.
func (s oldServers) change(ctx context.Context, raw, what string, do func(tx pgx.Tx, q *db.Queries, o db.OldServer, p *auth.Principal, ip netip.Addr, now time.Time) error) (uuid.UUID, error) {
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return uuid.Nil, errNotSignedIn
	}
	id, err := uuid.Parse(raw)
	if err != nil {
		return id, errNoOldServer
	}
	ip, now := auth.PeerAddr(ctx), s.cfg.Now()
	if err := s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		o, err := lockOldServer(ctx, q, id)
		if err != nil {
			return err
		}
		return do(tx, q, o, p, ip, now)
	}); err != nil {
		return id, s.fail(ctx, what, err)
	}
	s.Wake()
	return id, nil
}

// ConfirmOldServer implements movesv1connect.OldServerServiceHandler.
func (s oldServers) ConfirmOldServer(ctx context.Context, req *movesv1.ConfirmOldServerRequest) (*movesv1.ConfirmOldServerResponse, error) {
	id, err := s.change(ctx, req.GetId(), "confirm an old server", func(_ pgx.Tx, q *db.Queries, o db.OldServer, p *auth.Principal, ip netip.Addr, now time.Time) error {
		sum, _ := fingerprint(o.HostKey)
		if sum == "" {
			return precondition("the old server has not answered yet")
		}
		if req.GetFingerprint() != sum {
			return precondition("another key answers there by now: compare its fingerprint again")
		}
		if err := q.ConfirmOldServer(ctx, db.ConfirmOldServerParams{ID: o.ID, Now: &now}); err != nil {
			return err
		}
		if err := q.BeginOldServerLook(ctx, o.ID); err != nil {
			return err
		}
		return s.event(ctx, q, o, audit.ActionOldServerConfirmed, p, ip, now, map[string]string{"fingerprint": sum})
	})
	if err != nil {
		return nil, err
	}
	out, err := s.one(ctx, id)
	if err != nil {
		return nil, err
	}
	return &movesv1.ConfirmOldServerResponse{Server: out}, nil
}

// LookAtOldServer implements movesv1connect.OldServerServiceHandler.
func (s oldServers) LookAtOldServer(ctx context.Context, req *movesv1.LookAtOldServerRequest) (*movesv1.LookAtOldServerResponse, error) {
	id, err := s.change(ctx, req.GetId(), "look at an old server", func(_ pgx.Tx, q *db.Queries, o db.OldServer, _ *auth.Principal, _ netip.Addr, _ time.Time) error {
		if o.ConfirmedAt == nil {
			return precondition("compare the old server's fingerprint first")
		}
		return q.BeginOldServerLook(ctx, o.ID)
	})
	if err != nil {
		return nil, err
	}
	out, err := s.one(ctx, id)
	if err != nil {
		return nil, err
	}
	return &movesv1.LookAtOldServerResponse{Server: out}, nil
}

// GetOldServer implements movesv1connect.OldServerServiceHandler.
func (s oldServers) GetOldServer(ctx context.Context, req *movesv1.GetOldServerRequest) (*movesv1.GetOldServerResponse, error) {
	r, err := s.row(ctx, req.GetId())
	if err != nil {
		return nil, s.fail(ctx, "read an old server", err)
	}
	o, q := r.OldServer, s.store.Queries()
	out := &movesv1.GetOldServerResponse{}
	if out.Server, err = s.one(ctx, o.ID); err != nil {
		return nil, err
	}
	l, err := readList(o)
	if err != nil {
		return nil, s.fail(ctx, "read what an old server has", err)
	}
	out.Notes = l.Notes
	for _, h := range l.Homes {
		out.Spaces = append(out.Spaces, &movesv1.OldSpace{Folder: h.Folder, Bytes: uint64(max(h.Bytes, 0)), FreeBytes: uint64(max(h.Free, 0))}) //nolint:gosec // not negative
	}
	if out.Packages, err = s.packages(ctx, q, o, l); err != nil {
		return nil, s.fail(ctx, "read the packages of an old server", err)
	}
	if out.Accounts, err = s.accounts(ctx, q, o, l); err != nil {
		return nil, s.fail(ctx, "read the accounts of an old server", err)
	}
	if resp, _ := s.ask(ctx, o.NodeID, &agentv1.AgentRequest{Body: &agentv1.AgentRequest_ReadDiskSpace{ReadDiskSpace: &agentv1.ReadDiskSpaceRequest{}}}); resp.GetReadDiskSpace() != nil {
		free := room(resp.GetReadDiskSpace())
		out.RoomBytes = &free
	}
	if out.Need, err = s.need(ctx, q, o.ID); err != nil {
		return nil, s.fail(ctx, "read who still needs an old server", err)
	}
	// Those of its accounts that never came here.
	for _, a := range out.GetAccounts() {
		if a.GetMove() == nil {
			out.Need.Accounts++
		}
	}
	return out, nil
}

// packages are those that accounts have, and what was chosen for them.
func (s oldServers) packages(ctx context.Context, q *db.Queries, o db.OldServer, l *oldserver.List) ([]*movesv1.OldPackage, error) {
	rows, err := q.ListOldServerPackages(ctx, o.ID)
	if err != nil {
		return nil, err
	}
	count := map[string]uint32{}
	for _, a := range l.Accounts {
		if a.Package != "" {
			count[a.Package]++
		}
	}
	var out []*movesv1.OldPackage
	for name, n := range count {
		m := &movesv1.OldPackage{Name: name, Accounts: n, DiskMegabytes: oldserver.Unlimited, TrafficMegabytes: oldserver.Unlimited, AddonDomains: oldserver.Unlimited, Mailboxes: oldserver.Unlimited, Databases: oldserver.Unlimited}
		if i := slices.IndexFunc(l.Packages, func(k oldserver.Package) bool { return k.Name == name }); i >= 0 {
			k := l.Packages[i]
			m.DiskMegabytes, m.TrafficMegabytes, m.AddonDomains, m.Mailboxes, m.Databases = k.DiskMB, k.TrafficMB, k.Addons, k.Mailboxes, k.Databases
		}
		if i := slices.IndexFunc(rows, func(r db.ListOldServerPackagesRow) bool { return r.Name == name }); i >= 0 {
			m.PlanId, m.PlanName, m.WithoutPlan = idOf(rows[i].PlanID), rows[i].PlanName, rows[i].PlanID == nil
		}
		out = append(out, m)
	}
	slices.SortFunc(out, func(a, b *movesv1.OldPackage) int { return strings.Compare(a.GetName(), b.GetName()) })
	return out, nil
}

// accounts are those of the last list, with what became of them here and what will make
// trouble (ADR-0063, decision 7).
func (s oldServers) accounts(ctx context.Context, q *db.Queries, o db.OldServer, l *oldserver.List) ([]*movesv1.OldAccount, error) {
	rows, err := q.OldServerMoves(ctx, &o.ID)
	if err != nil {
		return nil, err
	}
	var names, domains []string
	owns := map[string]uint32{}
	for _, a := range l.Accounts {
		names = append(names, a.User)
		domains = append(append(domains, a.Domain), a.Domains...)
		if a.Owner != a.User {
			owns[a.Owner]++
		}
	}
	takenNames, err := q.ProjectNamesTaken(ctx, names)
	if err != nil {
		return nil, err
	}
	takenDomains, err := q.DomainsTaken(ctx, domains)
	if err != nil {
		return nil, err
	}
	taken := map[string]bool{}
	for _, d := range takenDomains {
		taken[d] = true
	}
	out := make([]*movesv1.OldAccount, len(l.Accounts))
	for i, a := range l.Accounts {
		m := &movesv1.OldAccount{
			User: a.User, Domain: a.Domain, Domains: a.Domains, Package: a.Package, Owner: a.Owner, Bytes: uint64(max(a.Bytes, 0)), LimitBytes: uint64(max(a.Limit, 0)), //nolint:gosec // not negative
			Suspended: a.Suspended, PhpVersions: a.PHP, Owns: owns[a.User],
		}
		if j := slices.IndexFunc(rows, func(r db.OldServerMovesRow) bool { return r.OldUser == a.User }); j >= 0 {
			r := rows[j]
			m.Move = &movesv1.Move{
				Id: r.ID.String(), NodeId: r.NodeID.String(), Archive: r.Arrival, State: stateOf(r.State, r.ByItself), Problem: r.Problem, AccountName: r.AccountName, Domain: r.Domain,
				ProjectId: idOf(r.AccountID), ProjectName: r.ProjectName, ProjectRemoved: r.ProjectRemoved, BytesRead: uint64(r.BytesRead), Bytes: uint64(r.Bytes), At: r.At, //nolint:gosec // never negative
				CreatedAt: timestamppb.New(r.CreatedAt), StartedAt: timeOf(r.StartedAt), EndedAt: timeOf(r.EndedAt), LiveAt: timeOf(r.LiveAt),
				OldServerId: o.ID.String(), OldServerHost: o.Host, Again: r.Again, FetchedAt: timeOf(r.FetchedAt),
			}
		}
		if m.GetMove() == nil || m.GetMove().GetProjectId() == "" {
			m.Notes = notes(a, slices.Contains(takenNames, a.User), taken)
		}
		out[i] = m
	}
	var here []*movesv1.Move
	for _, m := range out {
		if m.GetMove() != nil {
			here = append(here, m.GetMove())
		}
	}
	return out, s.rest(ctx, here...)
}

// notes say what will make trouble with an account that is not here yet. Its list says
// the rest, once its archive is here.
func notes(a oldserver.Account, nameTaken bool, taken map[string]bool) []*movesv1.OldAccountNote {
	var out []*movesv1.OldAccountNote
	add := func(kind movesv1.OldAccountNoteKind, format string, args ...any) {
		out = append(out, &movesv1.OldAccountNote{Kind: kind, Text: fmt.Sprintf(format, args...)})
	}
	const decide, know = movesv1.OldAccountNoteKind_OLD_ACCOUNT_NOTE_KIND_DECIDE, movesv1.OldAccountNoteKind_OLD_ACCOUNT_NOTE_KIND_KNOW
	switch {
	case account.CheckName(a.User) != nil:
		add(decide, "A project cannot be called %s: it needs another name.", a.User)
	case nameTaken:
		add(decide, "There is a project called %s already: it needs another name.", a.User)
	}
	var here []string
	for _, d := range append([]string{a.Domain}, a.Domains...) {
		if taken[d] {
			here = append(here, d)
		}
	}
	switch n := len(here); {
	case n == 1:
		add(decide, "%s is here already.", here[0])
	case n > 1:
		add(decide, "%s and %d more of its domains are here already.", here[0], n-1)
	}
	for _, v := range a.PHP {
		if !slices.ContainsFunc(site.PHPVersions, func(p site.PHPVersion) bool { return p.Version == v }) {
			add(know, "It has sites with PHP %s, which is not here. The list says what they get.", v)
		}
	}
	if a.Mail == "mdbox" {
		add(know, "Its mail is kept in another way (mdbox): the mailboxes come empty. Fetch their mail with their passwords.")
	}
	if len(a.Elsewhere) > 0 {
		add(know, "A part of it, such as its mail, is on another server of cPanel's: %s.", strings.Join(a.Elsewhere, ", "))
	}
	if a.Owner != "" && a.Owner != "root" && a.Owner != a.User {
		add(know, "It belongs to the reseller %s.", a.Owner)
	}
	if a.Suspended {
		add(know, "It is suspended, and will be so here. If its customer may come back, let it go on there before you switch it over: until then, cPanel has other passwords for its databases.")
	}
	return out
}

// ChangeOldServer implements movesv1connect.OldServerServiceHandler.
func (s oldServers) ChangeOldServer(ctx context.Context, req *movesv1.ChangeOldServerRequest) (*movesv1.ChangeOldServerResponse, error) {
	if n := req.GetAtOnce(); n < 1 || n > 5 {
		return nil, connect.NewError(connect.CodeInvalidArgument, "one to five accounts can be fetched at once")
	}
	if req.GetMegabytesPerSecond() > 10000 {
		return nil, connect.NewError(connect.CodeInvalidArgument, "the speed must be at most 10,000 MB a second")
	}
	id, err := s.change(ctx, req.GetId(), "change an old server", func(_ pgx.Tx, q *db.Queries, o db.OldServer, p *auth.Principal, ip netip.Addr, now time.Time) error {
		n, err := q.ChangeOldServer(ctx, db.ChangeOldServerParams{
			ID: o.ID, AtOnce: int32(req.GetAtOnce()), MegabytesPerSecond: int32(req.GetMegabytesPerSecond()), Paused: req.GetPaused(), Nightly: req.GetNightly(), //nolint:gosec // checked above
		})
		if err != nil {
			return err
		}
		return s.event(ctx, q, n, audit.ActionOldServerChanged, p, ip, now, map[string]string{
			"at_once": strconv.Itoa(int(n.AtOnce)), "megabytes_per_second": strconv.Itoa(int(n.MegabytesPerSecond)), "paused": strconv.FormatBool(n.Paused), "nightly": strconv.FormatBool(n.Nightly),
		})
	})
	if err != nil {
		return nil, err
	}
	out, err := s.one(ctx, id)
	if err != nil {
		return nil, err
	}
	return &movesv1.ChangeOldServerResponse{Server: out}, nil
}

// ChoosePlan implements movesv1connect.OldServerServiceHandler.
func (s oldServers) ChoosePlan(ctx context.Context, req *movesv1.ChoosePlanRequest) (*movesv1.ChoosePlanResponse, error) {
	var plan *uuid.UUID
	if req.GetPlanId() != "" {
		id, err := uuid.Parse(req.GetPlanId())
		if err != nil {
			return nil, connect.NewError(connect.CodeInvalidArgument, "the plan's ID is not valid")
		}
		plan = &id
	}
	if req.GetPackage() == "" || len(req.GetPackage()) > 255 {
		return nil, connect.NewError(connect.CodeInvalidArgument, "choose a package")
	}
	_, err := s.change(ctx, req.GetId(), "choose a plan for a package", func(_ pgx.Tx, q *db.Queries, o db.OldServer, _ *auth.Principal, _ netip.Addr, _ time.Time) error {
		if plan != nil {
			if p, err := q.LockPlan(ctx, *plan); store.IsNotFound(err) || err == nil && p.ResellerID != nil {
				return connect.NewError(connect.CodeNotFound, "there is no such plan")
			} else if err != nil {
				return err
			}
		}
		return q.SaveOldServerPackage(ctx, db.SaveOldServerPackageParams{OldServerID: o.ID, Name: req.GetPackage(), PlanID: plan})
	})
	if err != nil {
		return nil, err
	}
	return &movesv1.ChoosePlanResponse{}, nil
}

// limitsOf are a package's limits as a plan has them. cPanel knows none for processors and
// memory: they are the usual ones.
func limitsOf(k oldserver.Package) []*planv1.Limit {
	out := []*planv1.Limit{
		{Kind: planv1.LimitKind_LIMIT_KIND_CPU, Most: number(account.DefaultCPUPercent)},
		{Kind: planv1.LimitKind_LIMIT_KIND_MEMORY, Most: number(account.DefaultMemoryBytes)},
		{Kind: planv1.LimitKind_LIMIT_KIND_PROCESSES, Most: number(account.DefaultProcesses)},
	}
	most := func(kind planv1.LimitKind, n int64, least, top uint64) {
		if n >= 0 {
			out = append(out, &planv1.Limit{Kind: kind, Most: number(int64(min(max(uint64(n), least), top)))}) //nolint:gosec // not negative, and bounded
		}
	}
	if k.DiskMB >= 0 {
		most(planv1.LimitKind_LIMIT_KIND_DISK_SPACE, k.DiskMB<<20, account.MinDiskBytes, account.MaxDiskBytes)
	}
	// The main domain is one, and here each subdomain has a site, too.
	if k.Addons >= 0 && k.Subdomains >= 0 {
		most(planv1.LimitKind_LIMIT_KIND_SITES, 1+k.Addons+k.Subdomains, 0, 100_000)
		if k.Aliases >= 0 {
			most(planv1.LimitKind_LIMIT_KIND_DOMAINS, 1+k.Addons+k.Subdomains+k.Aliases, 0, 100_000)
		}
	}
	most(planv1.LimitKind_LIMIT_KIND_DATABASES, k.Databases, 0, 100_000)
	most(planv1.LimitKind_LIMIT_KIND_MAILBOXES, k.Mailboxes, 0, 100_000)
	if k.MailHour > 0 {
		most(planv1.LimitKind_LIMIT_KIND_MAIL_RECIPIENTS, k.MailHour, 1, 1_000_000)
	}
	return out
}

func number(n int64) *uint64 {
	u := uint64(max(n, 0)) //nolint:gosec // not negative
	return &u
}

// MakePlans implements movesv1connect.OldServerServiceHandler.
func (s oldServers) MakePlans(ctx context.Context, req *movesv1.MakePlansRequest) (*movesv1.MakePlansResponse, error) {
	r, err := s.row(ctx, req.GetId())
	if err != nil {
		return nil, s.fail(ctx, "make plans of packages", err)
	}
	l, err := readList(r.OldServer)
	if err != nil {
		return nil, s.fail(ctx, "make plans of packages", err)
	}
	if len(req.GetPackages()) == 0 || len(req.GetPackages()) > 500 {
		return nil, connect.NewError(connect.CodeInvalidArgument, "choose packages")
	}
	out := &movesv1.MakePlansResponse{}
	for _, name := range req.GetPackages() {
		i := slices.IndexFunc(l.Packages, func(k oldserver.Package) bool { return k.Name == name })
		if i < 0 {
			return nil, precondition("what the package %s has is not known: choose a plan for it", name)
		}
		id, made, err := s.planFor(ctx, r.OldServer.Host, l.Packages[i])
		if err != nil {
			return nil, err
		}
		if made != "" {
			out.PlanNames = append(out.PlanNames, made)
		}
		if err := s.store.Queries().SaveOldServerPackage(ctx, db.SaveOldServerPackageParams{OldServerID: r.OldServer.ID, Name: name, PlanID: &id}); err != nil {
			return nil, s.fail(ctx, "make plans of packages", err)
		}
	}
	return out, nil
}

// maxPlanName is what a plan's name may have.
const maxPlanName = 60

// planFor returns a plan that has what a package has, and the name of one that it had to
// make. There may be a plan of the package's name: of another old server with the same
// packages, or one that has nothing to do with it. The limits tell them apart.
func (s oldServers) planFor(ctx context.Context, host string, k oldserver.Package) (uuid.UUID, string, error) {
	fail := func(err error) (uuid.UUID, string, error) {
		return uuid.Nil, "", s.fail(ctx, "make plans of packages", err)
	}
	want := limitsOf(k)
	for n := 0; ; n++ {
		end := ""
		switch {
		case n == 1:
			end = " from " + host
		case n > 1:
			end = fmt.Sprintf(" from %s %d", host, n)
		}
		name := []rune(k.Name)
		name = append(name[:min(len(name), max(maxPlanName-len([]rune(end)), 1))], []rune(end)...)
		full := strings.TrimSpace(string(name[:min(len(name), maxPlanName)]))
		id, err := s.store.Queries().PlanOfName(ctx, full)
		if store.IsNotFound(err) || n > 100 {
			made, err := s.plans.CreatePlan(ctx, &planv1.CreatePlanRequest{Name: full, Limits: want})
			if err != nil {
				return uuid.Nil, "", err
			}
			id, err := uuid.Parse(made.GetPlan().GetId())
			return id, made.GetPlan().GetName(), err
		}
		if err != nil {
			return fail(err)
		}
		has, err := plans.LimitsOfPlans(ctx, s.store.Queries(), id)
		if err != nil {
			return fail(err)
		}
		if fits(has[id].Messages(), want) {
			return id, "", nil
		}
	}
}

// ofPackages are the kinds of limits that packages have.
var ofPackages = []planv1.LimitKind{
	planv1.LimitKind_LIMIT_KIND_DISK_SPACE, planv1.LimitKind_LIMIT_KIND_SITES, planv1.LimitKind_LIMIT_KIND_DOMAINS, planv1.LimitKind_LIMIT_KIND_DATABASES, planv1.LimitKind_LIMIT_KIND_MAILBOXES,
}

// fits reports whether a plan has the limits of a package. Those that cPanel does not know
// can be others: people change them.
func fits(plan, want []*planv1.Limit) bool {
	of := func(all []*planv1.Limit, kind planv1.LimitKind) *uint64 {
		if i := slices.IndexFunc(all, func(l *planv1.Limit) bool { return l.GetKind() == kind }); i >= 0 {
			return all[i].Most
		}
		return nil
	}
	return !slices.ContainsFunc(ofPackages, func(kind planv1.LimitKind) bool {
		a, b := of(plan, kind), of(want, kind)
		return (a == nil) != (b == nil) || a != nil && *a != *b
	})
}

const maxQueued = 5000

func checkUsers(users []string) error {
	if len(users) == 0 || len(users) > maxQueued {
		return connect.NewError(connect.CodeInvalidArgument, "choose accounts")
	}
	for _, u := range users {
		if oldserver.CheckAccount(u) != nil {
			return connect.NewError(connect.CodeInvalidArgument, "an account's name is not valid")
		}
	}
	return nil
}

// BringAccounts implements movesv1connect.OldServerServiceHandler.
func (s oldServers) BringAccounts(ctx context.Context, req *movesv1.BringAccountsRequest) (*movesv1.BringAccountsResponse, error) {
	if err := checkUsers(req.GetUsers()); err != nil {
		return nil, err
	}
	if _, err := process.ParseSchedule("@daily", req.GetTimeZone()); err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err.Error())
	}
	if req.GetCustomerId() != "" {
		if _, err := uuid.Parse(req.GetCustomerId()); err != nil {
			return nil, connect.NewError(connect.CodeInvalidArgument, "the customer's ID is not valid")
		}
	}
	out := &movesv1.BringAccountsResponse{}
	_, err := s.change(ctx, req.GetId(), "bring accounts", func(_ pgx.Tx, q *db.Queries, o db.OldServer, p *auth.Principal, ip netip.Addr, now time.Time) error {
		if o.ConfirmedAt == nil {
			return precondition("compare the old server's fingerprint first")
		}
		l, err := readList(o)
		if err != nil {
			return err
		}
		packages, err := q.ListOldServerPackages(ctx, o.ID)
		if err != nil {
			return err
		}
		if err := q.ForgetOldLooks(ctx, db.ForgetOldLooksParams{OldServerID: &o.ID, Users: req.GetUsers()}); err != nil {
			return err
		}
		rows, err := q.OldServerMoves(ctx, &o.ID)
		if err != nil {
			return err
		}
		undecided := []string{}
		for _, a := range l.Accounts {
			if !slices.Contains(req.GetUsers(), a.User) || slices.ContainsFunc(rows, func(r db.OldServerMovesRow) bool { return r.OldUser == a.User }) {
				continue
			}
			c := &movesv1.MoveChoices{CustomerId: req.GetCustomerId(), TimeZone: req.GetTimeZone()}
			if a.Package != "" {
				i := slices.IndexFunc(packages, func(k db.ListOldServerPackagesRow) bool { return k.Name == a.Package })
				if i < 0 {
					if !slices.Contains(undecided, a.Package) {
						undecided = append(undecided, a.Package)
					}
					continue
				}
				c.PlanId = idOf(packages[i].PlanID)
			}
			chose, err := protojson.Marshal(c)
			if err != nil {
				return err
			}
			if _, err := q.InsertOldMove(ctx, db.InsertOldMoveParams{NodeID: o.NodeID, OldUser: a.User, OldServerID: &o.ID, Choices: chose, Domain: a.Domain, CreatedBy: &p.UserID, Now: now}); err != nil {
				return err
			}
			out.Users = append(out.Users, a.User)
		}
		if len(undecided) > 0 {
			slices.Sort(undecided)
			return precondition("say first which plan the accounts of these packages get: %s", strings.Join(undecided, ", "))
		}
		if len(out.GetUsers()) == 0 {
			return precondition("all of these accounts are here already, or on their way")
		}
		return s.event(ctx, q, o, audit.ActionAccountsQueued, p, ip, now, map[string]string{"accounts": some(out.GetUsers())})
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// some are the first of many names, for the audit log.
func some(names []string) string {
	if n := len(names); n > 20 {
		return strings.Join(names[:20], ", ") + fmt.Sprintf(" and %d more", n-20)
	}
	return strings.Join(names, ", ")
}

// FetchChanges implements movesv1connect.OldServerServiceHandler.
func (s oldServers) FetchChanges(ctx context.Context, req *movesv1.FetchChangesRequest) (*movesv1.FetchChangesResponse, error) {
	if err := checkUsers(req.GetUsers()); err != nil {
		return nil, err
	}
	out := &movesv1.FetchChangesResponse{}
	_, err := s.change(ctx, req.GetId(), "fetch what has changed", func(_ pgx.Tx, q *db.Queries, o db.OldServer, p *auth.Principal, ip netip.Addr, now time.Time) error {
		if !req.GetOverwrite() {
			were, err := q.WereLive(ctx, db.WereLiveParams{OldServerID: &o.ID, Users: req.GetUsers()})
			if err != nil {
				return err
			}
			if len(were) > 0 {
				return precondition("the projects of these accounts were live here before somebody went back: %s. What was written here since would be overwritten", some(were))
			}
		}
		var err error
		if out.Users, err = q.QueueChanges(ctx, db.QueueChangesParams{OldServerID: &o.ID, Users: req.GetUsers(), Before: now.Add(time.Minute), Overwrite: req.GetOverwrite()}); err != nil {
			return err
		}
		if len(out.GetUsers()) == 0 {
			return precondition("nothing can be fetched again for these accounts: they are live, not here yet, or in the queue")
		}
		slices.Sort(out.GetUsers())
		return s.event(ctx, q, o, audit.ActionChangesQueued, p, ip, now, map[string]string{"accounts": some(out.GetUsers())})
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// ForgetOldServer implements movesv1connect.OldServerServiceHandler.
func (s oldServers) ForgetOldServer(ctx context.Context, req *movesv1.ForgetOldServerRequest) (*movesv1.ForgetOldServerResponse, error) {
	busy := func(q *db.Queries, id uuid.UUID) error {
		rows, err := q.OldServerMoves(ctx, &id)
		if err == nil && slices.ContainsFunc(rows, func(r db.OldServerMovesRow) bool {
			return r.State == stateLooking || r.State == stateMoving || r.State == stateLooked && r.ByItself
		}) {
			err = precondition("accounts are on their way from there: wait for them, or give them up")
		}
		if err != nil {
			return err
		}
		runs, err := q.SwitchesOfServerRun(ctx, id)
		if err == nil && runs {
			err = precondition("an account of it is being switched over: wait for that")
		}
		return err
	}
	r, err := s.row(ctx, req.GetId())
	if err == nil {
		err = busy(s.store.Queries(), r.OldServer.ID)
	}
	if err == nil {
		// The key goes first. If that does not work, the server stays in the list.
		resp, aerr := s.cfg.Ask(ctx, r.OldServer.NodeID, &agentv1.AgentRequest{Body: &agentv1.AgentRequest_ForgetOldServer{ForgetOldServer: &agentv1.ForgetOldServerRequest{Id: r.OldServer.ID.String()}}}, 0)
		err = answered(resp, aerr)
	}
	if err != nil {
		return nil, s.fail(ctx, "forget an old server", err)
	}
	_, err = s.change(ctx, req.GetId(), "forget an old server", func(tx pgx.Tx, q *db.Queries, o db.OldServer, p *auth.Principal, ip netip.Addr, now time.Time) error {
		if err := busy(q, o.ID); err != nil {
			return err
		}
		projects, err := q.ArrivingFrom(ctx, &o.ID)
		if err != nil {
			return err
		}
		for _, id := range projects {
			if err := s.cfg.Projects.EndArriving(ctx, tx, q, id); err != nil {
				return err
			}
		}
		// From now on, nobody comes by way of it.
		led, err := q.LedProjects(ctx, &o.ID)
		if err != nil {
			return err
		}
		for _, id := range led {
			if err := s.cfg.Projects.LeadFrom(ctx, tx, q, id, nil, nil); err != nil {
				return err
			}
		}
		if err := errors.Join(q.EndOldMoves(ctx, &o.ID), s.event(ctx, q, o, audit.ActionOldServerForgotten, p, ip, now, nil)); err != nil {
			return err
		}
		_, err = q.DeleteOldServer(ctx, o.ID)
		return err
	})
	if err != nil {
		return nil, err
	}
	return &movesv1.ForgetOldServerResponse{}, nil
}
