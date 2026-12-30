// SPDX-License-Identifier: AGPL-3.0-only

// Package moves brings the accounts of other servers here (ADR-0060). Their
// archives lie in a folder of a server, whose agent reads them. This is the
// control plane's side: the list of what becomes of an account, the project that
// it becomes, and going live.
package moves

import (
	"bytes"
	"cmp"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/types/known/timestamppb"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	movesv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/moves/v1"
	"github.com/yacineoualid/innkeeper/gen/go/innkeeper/moves/v1/movesv1connect"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/hosting"
	"github.com/yacineoualid/innkeeper/internal/hosting/process"
	"github.com/yacineoualid/innkeeper/internal/hosting/suspend"
	"github.com/yacineoualid/innkeeper/internal/migrate/cpmove"
	"github.com/yacineoualid/innkeeper/internal/migrate/plan"
	"github.com/yacineoualid/innkeeper/internal/nodes"
	"github.com/yacineoualid/innkeeper/internal/plans"
	"github.com/yacineoualid/innkeeper/internal/secrets"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// Config configures the service.
type Config struct {
	// Keyring seals what archives have that is secret.
	Keyring *secrets.Keyring
	// Ask asks a server's agent, as nodes.Service.Ask does.
	Ask func(ctx context.Context, node uuid.UUID, req *agentv1.AgentRequest, timeout time.Duration) (*agentv1.AgentResponse, error)
	// Projects makes projects; it is the hosting service.
	Projects *hosting.Service
	// Filled is called when a project has got its data, so that it is backed up;
	// nil for nobody.
	Filled func()
	// Emails reports whether emails can be sent. Tell has one sent to a customer's owners, in
	// their language, as notices.Service.TellInTheirs does, and TellStaff one to somebody of
	// the staff. Host is who hosts a customer. All may be nil.
	Emails    func(ctx context.Context, q *db.Queries) (bool, error)
	Tell      func(ctx context.Context, tx pgx.Tx, q *db.Queries, customer uuid.UUID, subject, text string) (bool, error)
	TellStaff func(ctx context.Context, tx pgx.Tx, q *db.Queries, user uuid.UUID, subject, text string) (bool, error)
	Host      func(ctx context.Context, q *db.Queries, customer uuid.UUID) (suspend.Host, error)
	// PublicURL is the panel's address, for links.
	PublicURL string
	// Now is the clock, and Location where its nights are; nil means the server's.
	Now      func() time.Time
	Location *time.Location
}

// Service moves accounts.
type Service struct {
	store *store.Store
	cfg   Config
	log   *slog.Logger
	wake  chan struct{}
	// look wakes who looks where domains lead.
	look chan struct{}
	// plans makes plans for the packages of old servers.
	plans *plans.Service
}

// New returns the service. Run follows the moves.
func New(st *store.Store, cfg Config, log *slog.Logger) *Service {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Location == nil {
		cfg.Location = time.Local
	}
	return &Service{store: st, cfg: cfg, log: log, wake: make(chan struct{}, 1), look: make(chan struct{}, 1), plans: plans.New(st, plans.Config{Now: cfg.Now}, log)}
}

// Register adds the service to the web API server.
func (s *Service) Register(server *connect.Server) {
	movesv1connect.RegisterMoveServiceHandler(server, s)
	movesv1connect.RegisterOldServerServiceHandler(server, oldServers{s})
	movesv1connect.RegisterSwitchServiceHandler(server, switches{s})
	movesv1connect.RegisterBringServiceHandler(server, bringing{Service: s, seen: &seenDomains{}})
}

// The states of a move, as the database has them.
const (
	stateWaiting  = "waiting"
	stateLooking  = "looking"
	stateLooked   = "looked"
	stateUnusable = "unusable"
	stateMoving   = "moving"
	stateFailed   = "failed"
	stateMoved    = "moved"
	stateLive     = "live"
	stateGivenUp  = "given_up"
)

var stateMessages = map[string]movesv1.MoveState{
	stateWaiting: movesv1.MoveState_MOVE_STATE_WAITING,
	stateLooking: movesv1.MoveState_MOVE_STATE_LOOKING, stateLooked: movesv1.MoveState_MOVE_STATE_LOOKED, stateUnusable: movesv1.MoveState_MOVE_STATE_UNUSABLE,
	stateMoving: movesv1.MoveState_MOVE_STATE_MOVING, stateFailed: movesv1.MoveState_MOVE_STATE_FAILED, stateMoved: movesv1.MoveState_MOVE_STATE_MOVED,
	stateLive: movesv1.MoveState_MOVE_STATE_LIVE, stateGivenUp: movesv1.MoveState_MOVE_STATE_GIVEN_UP,
}

// stateOf is what a page says of a move. One that was looked into, and goes on by itself, waits for nobody, although it is a
// moment until it does.
func stateOf(state string, byItself bool) movesv1.MoveState {
	if state == stateLooked && byItself {
		state = stateLooking
	}
	return stateMessages[state]
}

var (
	errNoMove   = connect.NewError(connect.CodeNotFound, "there is no such move")
	errNoServer = connect.NewError(connect.CodeNotFound, "there is no such server, or it has no websites")
)

func (s *Service) fail(ctx context.Context, what string, err error) error {
	var ce *connect.Error
	if errors.As(err, &ce) {
		return ce
	}
	s.log.ErrorContext(ctx, what, "error", err)
	return connect.NewError(connect.CodeInternal, "internal error")
}

// Wake has the moves looked at now.
func (s *Service) Wake() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// oldAgent is said of a server whose agent does not know of moves.
const oldAgent = "The server's agent is too old for this: update the innkeeper-agent package on it."

// answered is why a server did not do what it was asked, as an error for people,
// or nil.
func answered(resp *agentv1.AgentResponse, err error) error {
	switch {
	case errors.Is(err, nodes.ErrOffline):
		return connect.NewError(connect.CodeFailedPrecondition, "the server is not connected")
	case errors.Is(err, nodes.ErrBusy), errors.Is(err, context.DeadlineExceeded):
		return connect.NewError(connect.CodeFailedPrecondition, "the server did not answer in time; try again")
	case err != nil:
		return err
	}
	switch e := resp.GetError(); e.GetCode() {
	case agentv1.AgentError_CODE_UNSPECIFIED:
		return nil
	case agentv1.AgentError_CODE_UNSUPPORTED:
		return connect.NewError(connect.CodeFailedPrecondition, strings.ToLower(oldAgent[:1])+strings.TrimSuffix(oldAgent[1:], "."))
	case agentv1.AgentError_CODE_NOT_FOUND:
		return connect.NewError(connect.CodeNotFound, e.GetMessage())
	default:
		return connect.NewError(connect.CodeFailedPrecondition, e.GetMessage())
	}
}

// maxListed is how many moves are listed.
const maxListed = 1000

// ListMoves implements movesv1connect.MoveServiceHandler.
func (s *Service) ListMoves(ctx context.Context, _ *movesv1.ListMovesRequest) (*movesv1.ListMovesResponse, error) {
	q := s.store.Queries()
	servers, err := q.WebServers(ctx)
	if err != nil {
		return nil, s.fail(ctx, "list the servers", err)
	}
	rows, err := q.ListMoves(ctx, maxListed)
	if err != nil {
		return nil, s.fail(ctx, "list the moves", err)
	}
	out := &movesv1.ListMovesResponse{Folders: make([]*movesv1.ServerFolder, len(servers))}
	var wg sync.WaitGroup
	for i, n := range servers {
		wg.Go(func() { out.Folders[i] = s.folder(ctx, n.ID, n.Name) })
	}
	wg.Wait()
	slices.SortFunc(out.GetFolders(), func(a, b *movesv1.ServerFolder) int { return cmp.Compare(a.GetNodeName(), b.GetNodeName()) })
	for _, r := range rows {
		out.Moves = append(out.Moves, &movesv1.Move{
			Id: r.ID.String(), NodeId: r.NodeID.String(), Archive: r.Arrival, State: stateOf(r.State, r.ByItself), Problem: r.Problem, AccountName: r.AccountName, Domain: r.Domain,
			ProjectId: idOf(r.AccountID), ProjectName: r.ProjectName, ProjectRemoved: r.ProjectRemoved, BytesRead: uint64(r.BytesRead), Bytes: uint64(r.Bytes), At: r.At, //nolint:gosec // never negative
			CreatedAt: timestamppb.New(r.CreatedAt), StartedAt: timeOf(r.StartedAt), EndedAt: timeOf(r.EndedAt), LiveAt: timeOf(r.LiveAt),
			OldServerId: idOf(r.OldServerID), OldServerHost: r.OldServerHost, Again: r.Again, FetchedAt: timeOf(r.FetchedAt), GivingUp: r.GivingUp,
		})
		if m := out.GetMoves()[len(out.GetMoves())-1]; r.IntoID != nil {
			m.Brought, m.Archive, m.ProjectId = true, r.BroughtName, r.IntoID.String()
		}
	}
	if err := errors.Join(s.comparisons(ctx, out.GetMoves()...), s.switchesOf(ctx, out.GetMoves()...)); err != nil {
		return nil, s.fail(ctx, "list how moves compare", err)
	}
	return out, nil
}

func idOf(id *uuid.UUID) string {
	if id == nil {
		return ""
	}
	return id.String()
}

func timeOf(t *time.Time) *timestamppb.Timestamp {
	if t == nil {
		return nil
	}
	return timestamppb.New(*t)
}

// folder asks a server for its archives.
func (s *Service) folder(ctx context.Context, id uuid.UUID, name string) *movesv1.ServerFolder {
	out := &movesv1.ServerFolder{NodeId: id.String(), NodeName: name}
	resp, err := s.cfg.Ask(ctx, id, &agentv1.AgentRequest{Body: &agentv1.AgentRequest_ListArrivals{ListArrivals: &agentv1.ListArrivalsRequest{}}}, 5*time.Second)
	if err := answered(resp, err); err != nil {
		var ce *connect.Error
		if !errors.As(err, &ce) {
			s.log.ErrorContext(ctx, "ask a server for its archives", "node", id, "error", err)
			ce = connect.NewError(connect.CodeInternal, "the server could not be asked")
		}
		out.Problem = sentence(ce.Message())
		return out
	}
	l := resp.GetListArrivals()
	out.Folder, out.More = l.GetFolder(), l.GetMore()
	for _, a := range l.GetArrivals() {
		out.Archives = append(out.Archives, &movesv1.Archive{Name: a.GetName(), Bytes: a.GetBytes(), ModifiedAt: a.GetModifiedAt(), Folder: a.GetFolder(), Parts: a.GetParts()})
	}
	return out
}

func sentence(s string) string {
	if s = strings.TrimSpace(s); s == "" {
		return ""
	}
	s = strings.ToUpper(s[:1]) + s[1:]
	if !strings.HasSuffix(s, ".") {
		s += "."
	}
	return s
}

// webServer returns the ID of a server that has websites.
func webServer(ctx context.Context, q *db.Queries, raw string) (uuid.UUID, error) {
	id, err := uuid.Parse(raw)
	if err != nil {
		return id, errNoServer
	}
	servers, err := q.WebServers(ctx)
	if err != nil {
		return id, err
	}
	if !slices.ContainsFunc(servers, func(n db.WebServersRow) bool { return n.ID == id }) {
		return id, errNoServer
	}
	return id, nil
}

// LookIntoArchive implements movesv1connect.MoveServiceHandler.
func (s *Service) LookIntoArchive(ctx context.Context, req *movesv1.LookIntoArchiveRequest) (*movesv1.LookIntoArchiveResponse, error) {
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	if req.GetArchive() == "" || len(req.GetArchive()) > 255 || strings.ContainsAny(req.GetArchive(), "/\x00") {
		return nil, connect.NewError(connect.CodeInvalidArgument, "choose an archive")
	}
	ip, now := auth.PeerAddr(ctx), s.cfg.Now()
	var made db.Move
	err := s.store.Tx(ctx, func(q *db.Queries) error {
		node, err := webServer(ctx, q, req.GetNodeId())
		if err != nil {
			return err
		}
		if err := q.ForgetLook(ctx, db.ForgetLookParams{NodeID: node, Arrival: req.GetArchive()}); err != nil {
			return err
		}
		made, err = q.InsertMove(ctx, db.InsertMoveParams{NodeID: node, Arrival: req.GetArchive(), CreatedBy: &p.UserID, Now: now})
		if store.IsUniqueViolation(err) {
			return connect.NewError(connect.CodeFailedPrecondition, "this archive is being moved: try that again, or give it up first")
		}
		if err != nil {
			return err
		}
		_, err = audit.Append(ctx, q, now, audit.Event{
			Action: audit.ActionArchiveLooked, ActorUserID: &p.UserID, ActorIP: &ip, TargetType: "move", TargetID: made.ID.String(),
			Details: map[string]string{"archive": made.Arrival, "node": node.String()},
		})
		return err
	})
	if err != nil {
		return nil, s.fail(ctx, "look into an archive", err)
	}
	s.Wake()
	m, err := s.one(ctx, made.ID)
	if err != nil {
		return nil, err
	}
	return &movesv1.LookIntoArchiveResponse{Move: m}, nil
}

func (s *Service) row(ctx context.Context, raw string) (db.GetMoveRow, error) {
	id, err := uuid.Parse(raw)
	if err != nil {
		return db.GetMoveRow{}, errNoMove
	}
	r, err := s.store.Queries().GetMove(ctx, id)
	if store.IsNotFound(err) {
		return r, errNoMove
	}
	return r, err
}

func (s *Service) one(ctx context.Context, id uuid.UUID) (*movesv1.Move, error) {
	r, err := s.row(ctx, id.String())
	if err != nil {
		return nil, s.fail(ctx, "read a move", err)
	}
	m := moveMessage(r)
	if err := errors.Join(s.comparisons(ctx, m), s.switchesOf(ctx, m)); err != nil {
		return nil, s.fail(ctx, "read how a move compares", err)
	}
	return m, nil
}

func moveMessage(r db.GetMoveRow) *movesv1.Move {
	m := r.Move
	out := &movesv1.Move{
		Id: m.ID.String(), NodeId: m.NodeID.String(), Archive: m.Arrival, State: stateOf(m.State, m.ByItself), Problem: m.Problem, AccountName: m.AccountName, Domain: m.Domain,
		ProjectId: idOf(m.AccountID), ProjectName: r.ProjectName, ProjectRemoved: r.ProjectRemoved, BytesRead: uint64(m.BytesRead), Bytes: uint64(m.Bytes), At: m.At, //nolint:gosec // never negative
		CreatedAt: timestamppb.New(m.CreatedAt), StartedAt: timeOf(m.StartedAt), EndedAt: timeOf(m.EndedAt), LiveAt: timeOf(m.LiveAt),
		OldServerId: idOf(m.OldServerID), OldServerHost: r.OldServerHost, Again: m.Again, FetchedAt: timeOf(m.FetchedAt), GivingUp: m.GivingUp,
	}
	if m.IntoID != nil {
		out.Brought, out.Archive, out.ProjectId = true, r.BroughtName, m.IntoID.String()
	}
	return out
}

func contentsAAD(id uuid.UUID) []byte { return []byte("innkeeper/move/" + id.String()) }

// archived is what an archive has.
type archived struct {
	manifest *cpmove.Manifest
	contents *cpmove.Contents
}

// maxUnpacked bounds what the agent's JSON comes to.
const maxUnpacked = 256 << 20

func unpack(b []byte, v any) error {
	z, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		return err
	}
	return json.NewDecoder(io.LimitReader(z, maxUnpacked)).Decode(v)
}

func (s *Service) archived(m db.Move) (archived, error) {
	out := archived{&cpmove.Manifest{}, &cpmove.Contents{}}
	if err := unpack(m.Manifest, out.manifest); err != nil {
		return out, fmt.Errorf("read what the archive has: %w", err)
	}
	if s.cfg.Keyring == nil {
		return out, errors.New("no key-encryption key to open secrets with")
	}
	b, err := s.cfg.Keyring.Open(m.ContentsSealed, contentsAAD(m.ID))
	if err != nil {
		return out, fmt.Errorf("open what the archive has: %w", err)
	}
	if err := unpack(b, out.contents); err != nil {
		return out, fmt.Errorf("read what the archive has: %w", err)
	}
	return out, nil
}

// chosen are the choices for a move, checked.
type chosen struct {
	message        *movesv1.MoveChoices
	customer, plan *uuid.UUID
}

func choices(c *movesv1.MoveChoices) (chosen, error) {
	out := chosen{message: c}
	bad := func(why string) (chosen, error) { return out, connect.NewError(connect.CodeInvalidArgument, why) }
	if out.message == nil {
		out.message = &movesv1.MoveChoices{}
	}
	if len(c.GetLeaveOut()) > 10000 || len(c.GetProjectName()) > 100 {
		return bad("that is more than an account has")
	}
	if _, err := process.ParseSchedule("@daily", c.GetTimeZone()); err != nil {
		return bad(err.Error())
	}
	for _, x := range []struct {
		raw  string
		to   **uuid.UUID
		what string
	}{{c.GetCustomerId(), &out.customer, "customer"}, {c.GetPlanId(), &out.plan, "plan"}} {
		if x.raw == "" {
			continue
		}
		id, err := uuid.Parse(x.raw)
		if err != nil {
			return bad("the " + x.what + "'s ID is not valid")
		}
		*x.to = &id
	}
	return out, nil
}

// plan makes the list for choices, with what is so now on a server, and with what the
// project has already; nil if there is none.
func (s *Service) plan(ctx context.Context, q *db.Queries, node uuid.UUID, a archived, c chosen, had *plan.Had) (*plan.Plan, error) {
	return s.planFor(ctx, q, node, a, c, had, nil)
}

// into is an empty project that an account is to fill. Unless somebody of the staff asks, whoever
// reads the list is not told what others here have.
type into struct {
	project db.HostingAccount
	staff   bool
}

func (s *Service) planFor(ctx context.Context, q *db.Queries, node uuid.UUID, a archived, c chosen, had *plan.Had, to *into) (*plan.Plan, error) {
	f := plan.Facts{Now: s.cfg.Now(), Had: had}
	facts := func() error { return s.cfg.Projects.PlanFacts(ctx, q, c.plan, &f) }
	if to != nil {
		facts = func() error { return s.cfg.Projects.ProjectFacts(ctx, q, to.project, &f) }
	}
	if err := facts(); err != nil {
		return nil, err
	}
	if had != nil {
		f.NoSSH = false // the project itself says so, when a key is added
	}
	var err error
	if f.ProjectTaken, err = q.ProjectNameTaken(ctx, cmp.Or(c.message.GetProjectName(), a.manifest.Account.User)); err != nil {
		return nil, err
	}
	f.ProjectTaken = f.ProjectTaken && to == nil
	if f.NameServers, err = s.cfg.Projects.HaveNameServers(ctx, q); err != nil {
		return nil, err
	}
	names := make([]string, 0, len(a.manifest.Zones))
	for _, z := range a.manifest.Zones {
		names = append(names, z.Domain)
	}
	taken, err := q.ZonesTaken(ctx, names)
	if err != nil {
		return nil, err
	}
	f.ZoneTaken = func(d string) bool { return slices.Contains(taken, d) }
	if f.NoMail, err = s.cfg.Projects.NoMailOn(ctx, q, node); err != nil {
		return nil, err
	}
	if f.FTPOn, err = q.FtpOnNode(ctx, node); err != nil {
		return nil, err
	}
	var asked error
	where := hosting.Comer{Customer: c.customer}
	if to != nil {
		where.Project, where.Quiet = to.project.Name, !to.staff
	}
	f.Customer = where.Quiet
	whose := func(forMail bool) func(string) string {
		return func(d string) string {
			why, err := s.cfg.Projects.WhatStands(ctx, q, where, d, forMail)
			asked = errors.Join(asked, err)
			return why
		}
	}
	f.Whose, f.WhoseMail = whose(false), whose(true)
	p := plan.Make(a.manifest, a.contents, plan.Choices{Project: c.message.GetProjectName(), LeaveOut: c.message.GetLeaveOut(), TimeZone: c.message.GetTimeZone()}, f)
	return p, asked
}

var partMessages = map[plan.Part]movesv1.MovePart{
	plan.Account: movesv1.MovePart_MOVE_PART_ACCOUNT, plan.Files: movesv1.MovePart_MOVE_PART_FILES, plan.Sites: movesv1.MovePart_MOVE_PART_SITES,
	plan.Databases: movesv1.MovePart_MOVE_PART_DATABASES, plan.Users: movesv1.MovePart_MOVE_PART_USERS, plan.Jobs: movesv1.MovePart_MOVE_PART_JOBS,
	plan.Keys: movesv1.MovePart_MOVE_PART_KEYS, plan.Certificates: movesv1.MovePart_MOVE_PART_CERTIFICATES, plan.DNS: movesv1.MovePart_MOVE_PART_DNS,
	plan.Mail: movesv1.MovePart_MOVE_PART_MAIL, plan.FTP: movesv1.MovePart_MOVE_PART_FTP, plan.Other: movesv1.MovePart_MOVE_PART_OTHER,
}

var wordMessages = map[plan.Word]movesv1.MoveWord{
	plan.Comes: movesv1.MoveWord_MOVE_WORD_COMES, plan.Changes: movesv1.MoveWord_MOVE_WORD_CHANGES, plan.Stays: movesv1.MoveWord_MOVE_WORD_STAYS, plan.Decide: movesv1.MoveWord_MOVE_WORD_DECIDE,
}

// GetMove implements movesv1connect.MoveServiceHandler.
func (s *Service) GetMove(ctx context.Context, req *movesv1.GetMoveRequest) (*movesv1.GetMoveResponse, error) {
	r, err := s.row(ctx, req.GetId())
	if err != nil {
		return nil, s.fail(ctx, "read a move", err)
	}
	out := &movesv1.GetMoveResponse{Move: moveMessage(r)}
	if r.Move.State != stateLooked || r.Move.AccountID != nil {
		if err := errors.Join(s.comparisons(ctx, out.GetMove()), s.switchesOf(ctx, out.GetMove()), s.found(ctx, r.Move.ID, out)); err != nil {
			return nil, s.fail(ctx, "read how a move compares", err)
		}
		return out, s.kept(ctx, r.Move, out)
	}
	chose := req.GetChoices()
	if chose == nil {
		// What was chosen for it in the queue.
		chose = &movesv1.MoveChoices{}
		if err := protojson.Unmarshal(r.Move.Choices, chose); err != nil {
			return nil, s.fail(ctx, "read the choices of a move", err)
		}
	}
	c, err := choices(chose)
	if err != nil {
		return nil, err
	}
	a, err := s.archived(r.Move)
	if err != nil {
		return nil, s.fail(ctx, "read an archive", err)
	}
	var to *into
	if r.Move.IntoID != nil {
		project, err := s.store.Queries().GetHostingAccount(ctx, *r.Move.IntoID)
		if err != nil {
			return nil, s.fail(ctx, "read the project of a move", err)
		}
		to, c.customer, c.message.ProjectName = &into{project: project, staff: true}, project.CustomerID, project.Name
	}
	p, err := s.planFor(ctx, s.store.Queries(), r.Move.NodeID, a, c, nil, to)
	if err != nil {
		return nil, s.fail(ctx, "make the list of a move", err)
	}
	if c.message.GetProjectName() == "" {
		c.message.ProjectName = p.Project
	}
	out.Choices, out.Undecided = c.message, p.Undecided()
	for _, l := range p.Lines {
		out.Lines = append(out.Lines, &movesv1.MoveLine{Part: partMessages[l.Part], Name: l.Name, Word: wordMessages[l.Word], Text: l.Why})
	}
	return out, nil
}

// kept adds what is written down of a move that began.
func (s *Service) kept(ctx context.Context, m db.Move, out *movesv1.GetMoveResponse) error {
	list := &movesv1.GetMoveResponse{}
	err := errors.Join(protojson.Unmarshal(m.Lines, list), func() error {
		out.Choices = &movesv1.MoveChoices{}
		return protojson.Unmarshal(m.Choices, out.GetChoices())
	}())
	out.Lines = list.GetLines()
	if len(m.Result) > 0 && err == nil {
		out.Report = &movesv1.MoveReport{}
		err = protojson.Unmarshal(m.Result, out.GetReport())
	}
	if len(m.Changes) > 0 && err == nil {
		err = protojson.Unmarshal(m.Changes, list)
		out.Changes = list.GetChanges()
	}
	if len(m.AgainResult) > 0 && err == nil {
		out.AgainReport = &movesv1.MoveReport{}
		err = protojson.Unmarshal(m.AgainResult, out.GetAgainReport())
	}
	if err != nil {
		return s.fail(ctx, "read what is written down of a move", err)
	}
	return nil
}

// order is what a server is asked for, and what is done with its answer.
type order struct {
	// Request is a StartMoveRequest without its ID.
	Request json.RawMessage `json:"request"`
	// Users are the names here of the users whose password is looked for or new,
	// by those in the archive.
	Users map[string]string `json:"users,omitempty"`
	// New are the users whose password cannot be found.
	New []string `json:"new,omitempty"`
	// Names are those of databases and users that are other ones here.
	Names []renamed `json:"names,omitempty"`
}

type renamed struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// naming adds the names of an account that change on its way here. known are passwords of
// users that were found the times before.
func (o *order) naming(req *agentv1.StartMoveRequest, what *plan.Plan, known map[string]string) {
	o.Names, req.Names = nil, nil
	changes := false
	for _, n := range what.Names() {
		if r := (renamed{n.From, n.To}); n.From != n.To && !slices.Contains(o.Names, r) {
			o.Names = append(o.Names, r)
		}
		changes = changes || n.From != n.To && !n.ByHand
		to := n.To
		if n.ByHand {
			to = n.From // but its password may be in the settings of a site
		}
		if to != n.From || n.User {
			req.Names = append(req.Names, &agentv1.MoveName{From: n.From, To: to, User: n.User, Verifier: cmp.Or(n.Verifier, known[n.From])})
		}
	}
	if !changes {
		req.Names = nil
	}
}

// StartMove implements movesv1connect.MoveServiceHandler.
func (s *Service) StartMove(ctx context.Context, req *movesv1.StartMoveRequest) (*movesv1.StartMoveResponse, error) {
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	c, err := choices(req.GetChoices())
	if err != nil {
		return nil, err
	}
	id, err := uuid.Parse(req.GetId())
	if err != nil {
		return nil, errNoMove
	}
	ip, now := auth.PeerAddr(ctx), s.cfg.Now()
	var landed hosting.Landed
	err = s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		m, err := lockMove(ctx, q, id)
		if err != nil {
			return err
		}
		if m.State != stateLooked || m.AccountID != nil {
			return connect.NewError(connect.CodeFailedPrecondition, "the list of this archive is not there, or it was moved already")
		}
		if m.BroughtID != nil {
			return errBringsNow
		}
		a, err := s.archived(m)
		if err != nil {
			return err
		}
		what, err := s.plan(ctx, q, m.NodeID, a, c, nil)
		if err != nil {
			return err
		}
		landed, err = s.begin(ctx, tx, q, m, c, what, p.UserID, ip, now)
		return err
	})
	if err != nil {
		return nil, s.fail(ctx, "start a move", err)
	}
	s.log.InfoContext(ctx, "an account is moved here", "move", id, "project", landed.Project.Name)
	s.Wake()
	m, err := s.one(ctx, id)
	if err != nil {
		return nil, err
	}
	return &movesv1.StartMoveResponse{Move: m}, nil
}

// begin makes the project of a move whose list is there, and has its server asked.
func (s *Service) begin(ctx context.Context, tx pgx.Tx, q *db.Queries, m db.Move, c chosen, what *plan.Plan, by uuid.UUID, ip netip.Addr, now time.Time) (hosting.Landed, error) {
	landed, err := s.cfg.Projects.Land(ctx, tx, q, hosting.Landing{Node: m.NodeID, Customer: c.customer, Plan: c.plan, What: what, By: by, IP: ip, Arriving: m.OldUser != ""})
	if err != nil {
		return landed, err
	}
	c.message.ProjectName = what.Project
	row := db.BeginMoveParams{ID: m.ID, AccountID: &landed.Project.ID, Sites: landed.Sites, Jobs: landed.Jobs, Now: &now}
	o, asked := s.order(m, what, landed.Boxes)
	if row.OrderSealed, err = s.sealOrder(m.ID, o, asked); err != nil {
		return landed, err
	}
	if m.OldUser != "" {
		if row.HadSealed, err = s.sealHad(m.ID, plan.First(what)); err != nil {
			return landed, err
		}
	}
	list := &movesv1.GetMoveResponse{}
	for _, l := range what.Lines {
		list.Lines = append(list.Lines, &movesv1.MoveLine{Part: partMessages[l.Part], Name: l.Name, Word: wordMessages[l.Word], Text: l.Why})
	}
	if row.Lines, err = protojson.Marshal(list); err != nil {
		return landed, err
	}
	if row.Choices, err = protojson.Marshal(c.message); err != nil {
		return landed, err
	}
	if err := q.BeginMove(ctx, row); err != nil {
		return landed, err
	}
	return landed, s.happened(ctx, q, m, audit.ActionMoveStarted, landed.Project.Name, by, ip, now)
}

func (s *Service) happened(ctx context.Context, q *db.Queries, m db.Move, action, project string, by uuid.UUID, ip netip.Addr, now time.Time) error {
	_, err := audit.Append(ctx, q, now, audit.Event{
		Action: action, ActorUserID: &by, ActorIP: &ip, TargetType: "move", TargetID: m.ID.String(),
		Details: map[string]string{"archive": m.Arrival, "account": m.AccountName, "project": project},
	})
	return err
}

func lockMove(ctx context.Context, q *db.Queries, id uuid.UUID) (db.Move, error) {
	m, err := q.LockMove(ctx, id)
	if store.IsNotFound(err) {
		return m, errNoMove
	}
	return m, err
}

// order writes what the server is to do.
func (s *Service) order(m db.Move, what *plan.Plan, boxes []hosting.LandedBox) (order, *agentv1.StartMoveRequest) {
	req := &agentv1.StartMoveRequest{Name: m.Arrival, Account: what.Project, OldHome: what.OldHome, Bytes: what.Bytes, Certificates: what.Certificates}
	if m.OldUser != "" {
		req.Name = "" // see ofServer
	}
	if m.BroughtID != nil {
		req.Name, req.Uploaded = "", m.BroughtID.String()
	}
	for _, d := range what.Databases {
		req.Databases = append(req.Databases, &agentv1.MoveDatabase{Engine: d.Engine, Name: d.From, To: d.Name})
	}
	for _, b := range boxes {
		if b.From != "" || b.Rules != "" {
			req.Mailboxes = append(req.Mailboxes, &agentv1.MoveMailbox{Name: b.From, To: b.ID.String(), Address: b.Address, Rules: b.Rules})
		}
	}
	o := order{Users: map[string]string{}}
	for _, u := range what.Users {
		switch {
		case u.Hash != nil:
			o.Users[u.From] = u.Name
			req.Passwords = append(req.Passwords, &agentv1.MovePassword{User: u.From, Hash: u.Hash})
		case u.Verifier == "":
			o.New = append(o.New, u.Name)
		}
	}
	o.naming(req, what, nil)
	return o, req
}

// sealOrder seals an order: it has hashes of passwords.
func (s *Service) sealOrder(move uuid.UUID, o order, req *agentv1.StartMoveRequest) ([]byte, error) {
	var err error
	if o.Request, err = protojson.Marshal(req); err != nil {
		return nil, err
	}
	b, err := json.Marshal(o)
	if err != nil {
		return nil, err
	}
	if s.cfg.Keyring == nil {
		return nil, errors.New("no key-encryption key to seal secrets with")
	}
	return s.cfg.Keyring.Seal(b, contentsAAD(move))
}

func (s *Service) readOrder(m db.Move) (order, *agentv1.StartMoveRequest, error) {
	var o order
	req := &agentv1.StartMoveRequest{}
	if s.cfg.Keyring == nil {
		return o, req, errors.New("no key-encryption key to open secrets with")
	}
	b, err := s.cfg.Keyring.Open(m.OrderSealed, contentsAAD(m.ID))
	if err != nil {
		return o, req, fmt.Errorf("open the order of a move: %w", err)
	}
	if err := json.Unmarshal(b, &o); err != nil {
		return o, req, err
	}
	return o, req, protojson.Unmarshal(o.Request, req)
}

// change does something with a move that is in one of some states.
func (s *Service) change(ctx context.Context, raw, what, action, wrong string, states []string, do func(tx pgx.Tx, q *db.Queries, m db.Move, a db.HostingAccount, p *auth.Principal, ip netip.Addr, now time.Time) error) error {
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	id, err := uuid.Parse(raw)
	if err != nil {
		return errNoMove
	}
	ip, now := auth.PeerAddr(ctx), s.cfg.Now()
	err = s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		// The project first, as everywhere.
		m, err := q.GetMove(ctx, id)
		if store.IsNotFound(err) {
			return errNoMove
		}
		if err != nil {
			return err
		}
		var a db.HostingAccount
		if m.Move.AccountID != nil {
			if a, err = q.LockHostingAccount(ctx, *m.Move.AccountID); err != nil {
				return err
			}
		}
		locked, err := lockMove(ctx, q, id)
		if err != nil {
			return err
		}
		if !slices.Contains(states, locked.State) {
			return connect.NewError(connect.CodeFailedPrecondition, wrong)
		}
		if err := do(tx, q, locked, a, p, ip, now); err != nil {
			return err
		}
		return s.happened(ctx, q, locked, action, a.Name, p.UserID, ip, now)
	})
	if err != nil {
		return s.fail(ctx, what, err)
	}
	s.Wake()
	return nil
}

// TryAgain implements movesv1connect.MoveServiceHandler.
func (s *Service) TryAgain(ctx context.Context, req *movesv1.TryAgainRequest) (*movesv1.TryAgainResponse, error) {
	var id uuid.UUID
	err := s.change(ctx, req.GetId(), "try a move again", audit.ActionMoveTriedAgain, "only a move that failed can be tried again", []string{stateFailed},
		func(_ pgx.Tx, q *db.Queries, m db.Move, a db.HostingAccount, _ *auth.Principal, _ netip.Addr, now time.Time) error {
			if a.RemovedAt != nil {
				return connect.NewError(connect.CodeFailedPrecondition, "its project was removed: give the move up, and look into the archive again")
			}
			if m.BroughtID != nil {
				return errBringsNow
			}
			id = m.ID
			if m.OldServerID != nil {
				return q.QueueMoveAgain(ctx, m.ID)
			}
			return q.MoveAgain(ctx, db.MoveAgainParams{ID: m.ID, Now: &now})
		})
	if err != nil {
		return nil, err
	}
	m, err := s.one(ctx, id)
	if err != nil {
		return nil, err
	}
	return &movesv1.TryAgainResponse{Move: m}, nil
}

// GiveUp implements movesv1connect.MoveServiceHandler.
func (s *Service) GiveUp(ctx context.Context, req *movesv1.GiveUpRequest) (*movesv1.GiveUpResponse, error) {
	if done, err := s.giveUpBrought(ctx, req.GetId()); done || err != nil {
		return &movesv1.GiveUpResponse{}, err
	}
	var gone db.Move
	err := s.change(ctx, req.GetId(), "give a move up", audit.ActionMoveGivenUp, "a move that is live is not given up: remove the project instead",
		[]string{stateWaiting, stateLooking, stateLooked, stateUnusable, stateMoving, stateFailed, stateMoved},
		func(tx pgx.Tx, q *db.Queries, m db.Move, a db.HostingAccount, p *auth.Principal, ip netip.Addr, now time.Time) error {
			gone = m
			if err := notSwitching(ctx, q, m.ID); err != nil {
				return err
			}
			if m.AccountID == nil {
				_, err := q.DeleteLook(ctx, m.ID)
				return err
			}
			if a.RemovedAt == nil {
				if err := s.cfg.Projects.RemoveProject(ctx, tx, q, a.ID, false, &p.UserID, &ip); err != nil {
					return err
				}
			}
			return q.GiveUpMove(ctx, db.GiveUpMoveParams{ID: m.ID, Now: &now})
		})
	if err != nil {
		return nil, err
	}
	s.deletePacked(ctx, gone)
	return &movesv1.GiveUpResponse{}, nil
}

// GoLive implements movesv1connect.MoveServiceHandler.
func (s *Service) GoLive(ctx context.Context, req *movesv1.GoLiveRequest) (*movesv1.GoLiveResponse, error) {
	var id uuid.UUID
	err := s.change(ctx, req.GetId(), "have a project go live", audit.ActionMoveLive, "only an account that is here whole can go live, and not while its changes are fetched", []string{stateMoved, stateWaiting},
		func(tx pgx.Tx, q *db.Queries, m db.Move, a db.HostingAccount, p *auth.Principal, ip netip.Addr, now time.Time) error {
			if m.BroughtID != nil {
				return errBringsNow
			}
			if m.State == stateWaiting && !m.Again {
				return connect.NewError(connect.CodeFailedPrecondition, "only an account that is here whole can go live")
			}
			if a.RemovedAt != nil {
				return connect.NewError(connect.CodeFailedPrecondition, "its project was removed")
			}
			if err := notSwitching(ctx, q, m.ID); err != nil {
				return err
			}
			id = m.ID
			// From now on, what people do here is worth more than what is over there.
			if err := s.cfg.Projects.EndArriving(ctx, tx, q, a.ID); err != nil {
				return err
			}
			if err := s.cfg.Projects.GoLive(ctx, tx, q, hosting.Landed{Project: a, Sites: m.Sites, Jobs: m.Jobs}, &p.UserID, &ip); err != nil {
				return err
			}
			return q.MoveLive(ctx, db.MoveLiveParams{ID: m.ID, Now: &now})
		})
	if err != nil {
		return nil, err
	}
	m, err := s.one(ctx, id)
	if err != nil {
		return nil, err
	}
	return &movesv1.GoLiveResponse{Move: m}, nil
}

// DeleteArchive implements movesv1connect.MoveServiceHandler.
func (s *Service) DeleteArchive(ctx context.Context, req *movesv1.DeleteArchiveRequest) (*movesv1.DeleteArchiveResponse, error) {
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	node, err := webServer(ctx, s.store.Queries(), req.GetNodeId())
	if err != nil {
		return nil, s.fail(ctx, "delete an archive", err)
	}
	open, err := s.store.Queries().OpenMoves(ctx)
	if err != nil {
		return nil, s.fail(ctx, "delete an archive", err)
	}
	if slices.ContainsFunc(open, func(r db.OpenMovesRow) bool {
		return r.Move.NodeID == node && r.Move.Arrival == req.GetArchive() && r.Move.State == stateMoving
	}) {
		return nil, connect.NewError(connect.CodeFailedPrecondition, "this archive is being moved")
	}
	resp, err := s.cfg.Ask(ctx, node, &agentv1.AgentRequest{Body: &agentv1.AgentRequest_DeleteArrival{DeleteArrival: &agentv1.DeleteArrivalRequest{Name: req.GetArchive()}}}, nodes.MaxRequestTimeout)
	if err := answered(resp, err); err != nil {
		return nil, s.fail(ctx, "delete an archive", err)
	}
	ip, now := auth.PeerAddr(ctx), s.cfg.Now()
	if err := s.store.Tx(ctx, func(q *db.Queries) error {
		if err := q.ForgetLook(ctx, db.ForgetLookParams{NodeID: node, Arrival: req.GetArchive()}); err != nil {
			return err
		}
		_, err := audit.Append(ctx, q, now, audit.Event{
			Action: audit.ActionArchiveDeleted, ActorUserID: &p.UserID, ActorIP: &ip, TargetType: "node", TargetID: node.String(), Details: map[string]string{"archive": req.GetArchive()},
		})
		return err
	}); err != nil {
		return nil, s.fail(ctx, "delete an archive", err)
	}
	return &movesv1.DeleteArchiveResponse{}, nil
}
