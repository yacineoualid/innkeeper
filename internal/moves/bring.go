// SPDX-License-Identifier: AGPL-3.0-only

package moves

import (
	"cmp"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/netip"
	"path"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/types/known/timestamppb"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	movesv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/moves/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/hosting"
	"github.com/yacineoualid/innkeeper/internal/migrate/plan"
	"github.com/yacineoualid/innkeeper/internal/plans"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// bringing is for customers who bring their site themselves (ADR-0066): they upload the archive
// of their old host, and it fills an empty project of theirs. From then on, it is a move like
// any other. Whoever wrote the archive is a stranger, so nothing in it counts for more than what
// somebody enters in the panel.
type bringing struct {
	*Service
	seen *seenDomains
}

const (
	// mostBrought is the largest archive that can be uploaded, whatever the plan allows.
	mostBrought = 50 << 30
	// beginningSize is how much of a file is hashed to know it again.
	beginningSize = sha256.Size
	// maxSent is the longest part from a browser, and maxPart that for a server.
	maxSent = 1 << 20
	maxPart = 512 << 10
	// broughtADay is how many archives a customer can bring in a day.
	broughtADay = 5
	// keptUnused is for how long an archive stays that nothing came of, and keptOpen once the
	// project is open.
	keptUnused = 14 * 24 * time.Hour
	keptOpen   = 7 * 24 * time.Hour
	// broughtRemembered is for how long it is known that there was one.
	broughtRemembered = 30 * 24 * time.Hour
	maxBroughtName    = 200
)

// broughtPrefix begins what stands for the name of an archive that was brought. No file in a
// server's folder is called so.
const broughtPrefix = "brought/"

var (
	errNoBrought = connect.NewError(connect.CodeNotFound, "nothing was uploaded for this project")
	errBringsNow = connect.NewError(connect.CodeFailedPrecondition, "a customer brings this account: they say what becomes of it")
)

// caller is who asks, for the project that they name.
type caller struct {
	p       *auth.Principal
	ip      netip.Addr
	now     time.Time
	project uuid.UUID
	staff   bool
}

func (s bringing) caller(ctx context.Context, project string) (caller, error) {
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return caller{}, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	id, err := uuid.Parse(project)
	if err != nil {
		return caller{}, connect.NewError(connect.CodeInvalidArgument, "the project's ID is not valid")
	}
	return caller{p, auth.PeerAddr(ctx), s.cfg.Now(), id, p.Can(auth.PermProjectsManage)}, nil
}

// letIn reports whether customers may bring their sites.
func letIn(ctx context.Context, q *db.Queries) (bool, error) {
	set, err := q.BringSettings(ctx)
	if store.IsNotFound(err) {
		return true, nil
	}
	return set.LetIn, err
}

// notPossible is why nothing can be brought into a project now, as a sentence; empty if it can.
func (s bringing) notPossible(ctx context.Context, q *db.Queries, a db.HostingAccount, c caller) (string, error) {
	if !c.staff {
		if may, err := letIn(ctx, q); err != nil || !may {
			return "Sites are brought here by your host. Ask them.", err
		}
	}
	held, err := q.ListSuspensions(ctx, []uuid.UUID{a.ID})
	switch {
	case err != nil:
		return "", err
	case a.RemovedAt != nil:
		return "The project was removed.", nil
	case len(held) > 0:
		return "The project is suspended.", nil
	}
	return "", nil
}

// most is the largest archive that a project can take.
func most(l plans.Limits) uint64 {
	if disk, limited := l.Most(plans.DiskSpace); limited {
		return min(disk, mostBrought)
	}
	return mostBrought
}

var bringStates = map[string]movesv1.BringState{
	stateLooking: movesv1.BringState_BRING_STATE_LOOKING, stateLooked: movesv1.BringState_BRING_STATE_LOOKED, stateUnusable: movesv1.BringState_BRING_STATE_UNUSABLE,
	stateMoving: movesv1.BringState_BRING_STATE_FILLING, stateFailed: movesv1.BringState_BRING_STATE_FAILED, stateMoved: movesv1.BringState_BRING_STATE_FILLED,
	stateLive: movesv1.BringState_BRING_STATE_OPEN,
}

// brought is the archive of a project and its move, as far as there are any.
func brought(ctx context.Context, q *db.Queries, project uuid.UUID) (b *db.BroughtArchive, m *db.Move, err error) {
	x, err := q.BroughtOf(ctx, project)
	if err == nil {
		b = &x
	} else if !store.IsNotFound(err) {
		return nil, nil, err
	}
	y, err := q.BroughtMove(ctx, &project)
	if err == nil && (b == nil || y.BroughtID != nil && *y.BroughtID == b.ID) {
		m = &y
	} else if err != nil && !store.IsNotFound(err) {
		return nil, nil, err
	}
	return b, m, nil
}

// ReadBringing implements movesv1connect.BringServiceHandler.
func (s bringing) ReadBringing(ctx context.Context, req *movesv1.ReadBringingRequest) (*movesv1.ReadBringingResponse, error) {
	c, err := s.caller(ctx, req.GetProjectId())
	if err != nil {
		return nil, err
	}
	out, err := s.read(ctx, c, req.GetChoices())
	if err != nil {
		return nil, s.fail(ctx, "read what a customer brings", err)
	}
	return out, nil
}

func (s bringing) read(ctx context.Context, c caller, chose *movesv1.BringChoices) (*movesv1.ReadBringingResponse, error) {
	q := s.store.Queries()
	a, err := q.GetHostingAccount(ctx, c.project)
	if err != nil {
		return nil, notThere(err)
	}
	b, m, err := brought(ctx, q, a.ID)
	if err != nil {
		return nil, err
	}
	l, err := plans.OfProject(ctx, q, a.ID)
	if err != nil {
		return nil, err
	}
	out := &movesv1.ReadBringingResponse{MostBytes: most(l)}
	if out.NotPossible, err = s.notPossible(ctx, q, a, c); err != nil {
		return nil, err
	}
	if m == nil || m.AccountID == nil {
		if out.InTheWay, err = hosting.InTheWay(ctx, q, a.ID); err != nil {
			return nil, err
		}
	}
	if b != nil {
		out.Archive = &movesv1.Brought{Name: b.Name, Size: uint64(b.SizeBytes), Have: uint64(b.CameBytes), BegunAt: timestamppb.New(b.CreatedAt), DeletedOn: timeOf(b.DeleteOn)} //nolint:gosec // never negative
	}
	if m == nil {
		return out, nil
	}
	out.State, out.Problem, out.AccountName, out.Domain = bringStates[m.State], m.Problem, m.AccountName, m.Domain
	out.At, out.BytesRead, out.Bytes, out.OpenedAt = m.At, uint64(m.BytesRead), uint64(m.Bytes), timeOf(m.LiveAt) //nolint:gosec // never negative
	if m.GivingUp && m.State == stateMoving {
		out.State = movesv1.BringState_BRING_STATE_EMPTYING
	}
	switch {
	case m.State == stateLooked && m.AccountID == nil:
		what, err := s.list(ctx, q, a, *m, chose)
		if err != nil {
			return nil, err
		}
		out.Choices, out.Undecided = &movesv1.BringChoices{LeaveOut: chose.GetLeaveOut(), TimeZone: chose.GetTimeZone()}, what.Undecided()
		out.Lines = lineMessages(what.Lines)
	case m.AccountID != nil:
		whole := &movesv1.GetMoveResponse{Move: &movesv1.Move{Id: m.ID.String()}}
		if err := errors.Join(s.comparisons(ctx, whole.GetMove()), s.found(ctx, m.ID, whole), s.kept(ctx, *m, whole)); err != nil {
			return nil, err
		}
		out.Choices = &movesv1.BringChoices{LeaveOut: whole.GetChoices().GetLeaveOut(), TimeZone: whole.GetChoices().GetTimeZone()}
		out.Lines, out.Report, out.Refused = whole.GetLines(), whole.GetReport(), whole.GetChanges()
		out.Comparison, out.ComparedSites = whole.GetMove().GetComparison(), whole.GetComparedSites()
	}
	return out, nil
}

func notThere(err error) error {
	if store.IsNotFound(err) {
		return connect.NewError(connect.CodeNotFound, "there is no such project")
	}
	return err
}

func lineMessages(lines []plan.Line) []*movesv1.MoveLine {
	out := make([]*movesv1.MoveLine, 0, len(lines))
	for _, l := range lines {
		out = append(out, &movesv1.MoveLine{Part: partMessages[l.Part], Name: l.Name, Word: wordMessages[l.Word], Text: l.Why})
	}
	return out
}

// list makes the list of an archive for its project.
func (s bringing) list(ctx context.Context, q *db.Queries, a db.HostingAccount, m db.Move, chose *movesv1.BringChoices) (*plan.Plan, error) {
	c, err := choices(&movesv1.MoveChoices{ProjectName: a.Name, LeaveOut: chose.GetLeaveOut(), TimeZone: chose.GetTimeZone()})
	if err != nil {
		return nil, err
	}
	c.customer = a.CustomerID
	read, err := s.archived(m)
	if err != nil {
		return nil, err
	}
	p, _ := auth.PrincipalFrom(ctx)
	return s.planFor(ctx, q, m.NodeID, read, c, nil, &into{project: a, staff: p != nil && p.Can(auth.PermProjectsManage)})
}

// BeginUpload implements movesv1connect.BringServiceHandler.
func (s bringing) BeginUpload(ctx context.Context, req *movesv1.BeginUploadRequest) (*movesv1.BeginUploadResponse, error) {
	c, err := s.caller(ctx, req.GetProjectId())
	if err != nil {
		return nil, err
	}
	name := path.Base(strings.ReplaceAll(strings.TrimSpace(req.GetName()), `\`, "/"))
	if name == "" || name == "." || name == "/" || utf8.RuneCountInString(name) > maxBroughtName || !utf8.ValidString(name) || strings.ContainsFunc(name, func(r rune) bool { return r < ' ' || r == 0x7f }) || len(req.GetBeginning()) != beginningSize {
		return nil, connect.NewError(connect.CodeInvalidArgument, "choose the file again")
	}
	switch lower := strings.ToLower(name); {
	case strings.HasSuffix(lower, ".zip"), strings.HasSuffix(lower, ".sql"), strings.HasSuffix(lower, ".sql.gz"), strings.HasSuffix(lower, ".wpress"):
		return nil, connect.NewError(connect.CodeInvalidArgument, name+" is not a full backup of cPanel, whose name ends with .tar.gz: see how to make one")
	}
	var b db.BroughtArchive
	err = s.store.TxPgx(ctx, func(_ pgx.Tx, q *db.Queries) error {
		a, err := q.LockHostingAccount(ctx, c.project)
		if err != nil {
			return notThere(err)
		}
		if why, err := s.notPossible(ctx, q, a, c); err != nil || why != "" {
			return errors.Join(err, refused(why))
		}
		had, m, err := brought(ctx, q, a.ID)
		if err != nil {
			return err
		}
		if had != nil && had.DeleteOn != nil && !had.DeleteOn.After(c.now) {
			return connect.NewError(connect.CodeFailedPrecondition, "the archive before it is just being deleted: try again in a moment")
		}
		if had != nil {
			if m == nil && uint64(had.SizeBytes) == req.GetSize() && slices.Equal(had.Beginning, req.GetBeginning()) { //nolint:gosec // never negative
				b = *had // it goes on
				return nil
			}
			return connect.NewError(connect.CodeFailedPrecondition, "another archive is there for this project: give it up first, or choose the same file to go on")
		}
		if m != nil && m.State != stateLive {
			return connect.NewError(connect.CodeFailedPrecondition, "the project is being filled already")
		}
		way, err := hosting.InTheWay(ctx, q, a.ID)
		if err != nil {
			return err
		}
		if len(way) > 0 {
			return hosting.ErrInTheWay(way)
		}
		l, err := plans.OfProject(ctx, q, a.ID)
		if err != nil {
			return err
		}
		if n := most(l); req.GetSize() == 0 || req.GetSize() > n {
			return connect.NewError(connect.CodeInvalidArgument, fmt.Sprintf("the file has %d MB, and this project can take one of %d MB", req.GetSize()>>20, n>>20))
		}
		if !c.staff {
			n, err := q.CountBrought(ctx, db.CountBroughtParams{CustomerID: a.CustomerID, Since: c.now.Add(-24 * time.Hour)})
			switch {
			case err != nil:
				return err
			case n.Open > 0:
				return connect.NewError(connect.CodeFailedPrecondition, "you bring another site just now: finish that first, or give it up")
			case n.Begun >= broughtADay:
				return connect.NewError(connect.CodeResourceExhausted, fmt.Sprintf("you can bring %d archives in a day: go on tomorrow", broughtADay))
			}
		}
		until := c.now.Add(keptUnused)
		if b, err = q.InsertBrought(ctx, db.InsertBroughtParams{
			AccountID: a.ID, CustomerID: a.CustomerID, NodeID: a.NodeID, Name: name, SizeBytes: int64(req.GetSize()), Beginning: req.GetBeginning(), CreatedBy: &c.p.UserID, Now: c.now, DeleteOn: &until, //nolint:gosec // looked at above
		}); err != nil {
			return err
		}
		return s.noted(ctx, q, audit.ActionArchiveBrought, a, name, c)
	})
	if err != nil {
		return nil, s.fail(ctx, "begin to bring an archive", err)
	}
	have, err := s.send(ctx, b, 0, nil)
	if err != nil {
		return nil, s.fail(ctx, "begin to bring an archive", err)
	}
	if have >= uint64(b.SizeBytes) { //nolint:gosec // never negative
		// It was whole, and nobody heard of it.
		if err := s.whole(ctx, b, c); err != nil {
			return nil, s.fail(ctx, "look into an archive that was brought", err)
		}
	}
	return &movesv1.BeginUploadResponse{Have: have, UploadId: b.ID.String()}, nil
}

func refused(why string) error {
	if why == "" {
		return nil
	}
	return connect.NewError(connect.CodeFailedPrecondition, strings.ToLower(why[:1])+strings.TrimSuffix(why[1:], "."))
}

func (s bringing) noted(ctx context.Context, q *db.Queries, action string, a db.HostingAccount, name string, c caller) error {
	_, err := audit.Append(ctx, q, c.now, audit.Event{
		Action: action, ActorUserID: &c.p.UserID, ActorIP: &c.ip, TargetType: "hosting_account", TargetID: a.ID.String(), Details: map[string]string{"archive": name, "project": a.Name},
	})
	return err
}

// send gives the server a part of an archive, and returns how much it has.
func (s bringing) send(ctx context.Context, b db.BroughtArchive, offset uint64, data []byte) (uint64, error) {
	resp, err := s.cfg.Ask(ctx, b.NodeID, &agentv1.AgentRequest{Body: &agentv1.AgentRequest_UploadArchive{UploadArchive: &agentv1.UploadArchiveRequest{
		Id: b.ID.String(), Size: uint64(b.SizeBytes), Offset: offset, Data: data, //nolint:gosec // never negative
	}}}, 0)
	switch code := resp.GetError().GetCode(); {
	case err != nil || code == agentv1.AgentError_CODE_BUSY:
		if ctx.Err() == nil {
			s.log.WarnContext(ctx, "a server does not take a part of an archive", "node", b.NodeID, "error", errors.Join(err, errors.New(resp.GetError().GetMessage())))
		}
		return 0, connect.NewError(connect.CodeUnavailable, "the server does not answer just now: what is there stays, and you can go on later")
	case code == agentv1.AgentError_CODE_UNSUPPORTED:
		return 0, connect.NewError(connect.CodeFailedPrecondition, "the project's server has to be updated first: ask your host")
	case resp.GetError() != nil:
		return 0, connect.NewError(connect.CodeAborted, resp.GetError().GetMessage())
	}
	return resp.GetUploadArchive().GetHave(), nil
}

// UploadPart implements movesv1connect.BringServiceHandler.
func (s bringing) UploadPart(ctx context.Context, req *movesv1.UploadPartRequest) (*movesv1.UploadPartResponse, error) {
	c, err := s.caller(ctx, req.GetProjectId())
	if err != nil {
		return nil, err
	}
	data := req.GetData()
	if len(data) == 0 || len(data) > maxSent {
		return nil, connect.NewError(connect.CodeInvalidArgument, "send between 1 byte and 1 MiB at a time")
	}
	q := s.store.Queries()
	b, m, err := brought(ctx, q, c.project)
	if err == nil && (b == nil || m != nil || b.ID.String() != req.GetUploadId()) {
		err = errNoBrought
	}
	if err != nil {
		return nil, s.fail(ctx, "take a part of an archive", err)
	}
	have, at := uint64(0), req.GetOffset()
	for len(data) > 0 {
		part := data[:min(len(data), maxPart)]
		if have, err = s.send(ctx, *b, at, part); err != nil {
			return nil, s.fail(ctx, "take a part of an archive", err)
		}
		if at += uint64(len(part)); have != at {
			break // the server is somewhere else: the answer says where
		}
		data = data[len(part):]
	}
	if have < uint64(b.SizeBytes) { //nolint:gosec // never negative
		until := c.now.Add(keptUnused)
		if err := q.SetBroughtCame(ctx, db.SetBroughtCameParams{ID: b.ID, CameBytes: int64(have), DeleteOn: &until}); err != nil { //nolint:gosec // at most mostBrought
			return nil, s.fail(ctx, "take a part of an archive", err)
		}
		return &movesv1.UploadPartResponse{Have: have}, nil
	}
	if err := s.whole(ctx, *b, c); err != nil {
		return nil, s.fail(ctx, "look into an archive that was brought", err)
	}
	return &movesv1.UploadPartResponse{Have: have}, nil
}

// whole has a server look into an archive that is there.
func (s bringing) whole(ctx context.Context, b db.BroughtArchive, c caller) error {
	err := s.store.Tx(ctx, func(q *db.Queries) error {
		until := c.now.Add(keptUnused)
		if err := q.SetBroughtCame(ctx, db.SetBroughtCameParams{ID: b.ID, CameBytes: b.SizeBytes, DeleteOn: &until}); err != nil {
			return err
		}
		_, err := q.InsertBroughtMove(ctx, db.InsertBroughtMoveParams{NodeID: b.NodeID, Arrival: broughtPrefix + b.ID.String(), BroughtID: &b.ID, IntoID: &b.AccountID, CreatedBy: &c.p.UserID, Now: c.now})
		if store.IsUniqueViolation(err) {
			return errAlready // another request had the last part, too
		}
		return err
	})
	if errors.Is(err, errAlready) {
		return nil
	}
	if err == nil {
		s.Wake()
	}
	return err
}

var errAlready = errors.New("it is being looked into already")

// withMove does something with a project and the move that fills it, if that is in one of some states.
func (s bringing) withMove(ctx context.Context, project, what, wrong string, states []string, do func(tx pgx.Tx, q *db.Queries, a db.HostingAccount, m db.Move, c caller) error) error {
	c, err := s.caller(ctx, project)
	if err != nil {
		return err
	}
	err = s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		a, err := q.LockHostingAccount(ctx, c.project)
		if err != nil {
			return notThere(err)
		}
		_, m, err := brought(ctx, q, a.ID)
		if err != nil {
			return err
		}
		if m == nil {
			return errNoBrought
		}
		locked, err := lockMove(ctx, q, m.ID)
		if err != nil {
			return err
		}
		if !slices.Contains(states, locked.State) || a.RemovedAt != nil {
			return connect.NewError(connect.CodeFailedPrecondition, wrong)
		}
		return do(tx, q, a, locked, c)
	})
	if err != nil {
		return s.fail(ctx, what, err)
	}
	s.Wake()
	return nil
}

// FillProject implements movesv1connect.BringServiceHandler.
func (s bringing) FillProject(ctx context.Context, req *movesv1.FillProjectRequest) (*movesv1.FillProjectResponse, error) {
	c, err := s.caller(ctx, req.GetProjectId())
	if err != nil {
		return nil, err
	}
	// Whose the domains are is asked of the DNS, which takes its time.
	q := s.store.Queries()
	a, err := q.GetHostingAccount(ctx, c.project)
	if err != nil {
		return nil, s.fail(ctx, "fill a project", notThere(err))
	}
	if _, m, err := brought(ctx, q, a.ID); err != nil {
		return nil, s.fail(ctx, "fill a project", err)
	} else if m != nil && m.State == stateLooked && m.AccountID == nil {
		what, err := s.list(ctx, q, a, *m, req.GetChoices())
		if err == nil {
			err = s.cfg.Projects.ClaimFor(ctx, a, what)
		}
		if err != nil {
			return nil, s.fail(ctx, "fill a project", err)
		}
	}
	err = s.withMove(ctx, req.GetProjectId(), "fill a project", "the list of this archive is not there, or the project was filled from it already", []string{stateLooked},
		func(tx pgx.Tx, q *db.Queries, a db.HostingAccount, m db.Move, c caller) error {
			if m.AccountID != nil {
				return connect.NewError(connect.CodeFailedPrecondition, "the project was filled from it already")
			}
			if why, err := s.notPossible(ctx, q, a, c); err != nil || why != "" {
				return errors.Join(err, refused(why))
			}
			what, err := s.list(ctx, q, a, m, req.GetChoices())
			if err != nil {
				return err
			}
			return s.fill(ctx, tx, q, a, m, what, req.GetChoices(), c)
		})
	if err != nil {
		return nil, err
	}
	return &movesv1.FillProjectResponse{}, nil
}

// fill makes in a project what its archive has, and has the server asked for the data.
func (s bringing) fill(ctx context.Context, tx pgx.Tx, q *db.Queries, a db.HostingAccount, m db.Move, what *plan.Plan, chose *movesv1.BringChoices, c caller) error {
	got, had, err := s.cfg.Projects.Fill(ctx, tx, q, hosting.Filling{Project: a, What: what, By: c.p.UserID, IP: c.ip})
	if err != nil {
		return err
	}
	// What a door refused does not come.
	comes := *what
	comes.Databases, comes.Users = got.Databases, got.Users
	comes.Certificates = slices.Clone(what.Certificates)
	row := db.BeginMoveParams{ID: m.ID, AccountID: &a.ID, Sites: append([]uuid.UUID{}, got.Sites...), Jobs: append([]uuid.UUID{}, got.Jobs...), Now: &c.now}
	o, asked := s.order(m, &comes, got.Boxes)
	if row.OrderSealed, err = s.sealOrder(m.ID, o, asked); err != nil {
		return err
	}
	if row.Lines, err = protojson.Marshal(&movesv1.GetMoveResponse{Lines: lineMessages(what.Lines)}); err != nil {
		return err
	}
	if row.Choices, err = protojson.Marshal(&movesv1.MoveChoices{ProjectName: a.Name, LeaveOut: chose.GetLeaveOut(), TimeZone: chose.GetTimeZone()}); err != nil {
		return err
	}
	if err := errors.Join(q.BeginMove(ctx, row), q.SetHadDomain(ctx, db.SetHadDomainParams{ID: m.ID, HadDomain: had}), q.KeepBrought(ctx, db.KeepBroughtParams{ID: *m.BroughtID})); err != nil {
		return err
	}
	if len(got.Changes) > 0 {
		changes, err := addChanges(nil, got.Changes, c.now)
		if err != nil {
			return err
		}
		if err := q.SetMoveChanges(ctx, db.SetMoveChangesParams{ID: m.ID, Changes: changes}); err != nil {
			return err
		}
	}
	return s.happened(ctx, q, m, audit.ActionMoveStarted, a.Name, c.p.UserID, c.ip, c.now)
}

// FillAgain implements movesv1connect.BringServiceHandler.
func (s bringing) FillAgain(ctx context.Context, req *movesv1.FillAgainRequest) (*movesv1.FillAgainResponse, error) {
	err := s.withMove(ctx, req.GetProjectId(), "fill a project again", "only what broke off can be tried again", []string{stateFailed},
		func(_ pgx.Tx, q *db.Queries, a db.HostingAccount, m db.Move, c caller) error {
			if _, err := q.BroughtOf(ctx, a.ID); store.IsNotFound(err) {
				return connect.NewError(connect.CodeFailedPrecondition, "the archive was deleted: give it up, and upload it again")
			} else if err != nil {
				return err
			}
			return errors.Join(q.MoveAgain(ctx, db.MoveAgainParams{ID: m.ID, Now: &c.now}), q.KeepBrought(ctx, db.KeepBroughtParams{ID: *m.BroughtID}),
				s.happened(ctx, q, m, audit.ActionMoveTriedAgain, a.Name, c.p.UserID, c.ip, c.now))
		})
	if err != nil {
		return nil, err
	}
	return &movesv1.FillAgainResponse{}, nil
}

// OpenProject implements movesv1connect.BringServiceHandler.
func (s bringing) OpenProject(ctx context.Context, req *movesv1.OpenProjectRequest) (*movesv1.OpenProjectResponse, error) {
	err := s.withMove(ctx, req.GetProjectId(), "open a project that was filled", "only a project that has all of the account can be opened", []string{stateMoved},
		func(tx pgx.Tx, q *db.Queries, a db.HostingAccount, m db.Move, c caller) error {
			if err := s.cfg.Projects.GoLive(ctx, tx, q, hosting.Landed{Project: a, Sites: m.Sites, Jobs: m.Jobs}, &c.p.UserID, &c.ip); err != nil {
				return err
			}
			until := c.now.Add(keptOpen)
			return errors.Join(q.MoveLive(ctx, db.MoveLiveParams{ID: m.ID, Now: &c.now}), q.KeepBrought(ctx, db.KeepBroughtParams{ID: *m.BroughtID, DeleteOn: &until}),
				s.happened(ctx, q, m, audit.ActionMoveLive, a.Name, c.p.UserID, c.ip, c.now))
		})
	if err != nil {
		return nil, err
	}
	return &movesv1.OpenProjectResponse{}, nil
}

// GiveUpBringing implements movesv1connect.BringServiceHandler.
func (s bringing) GiveUpBringing(ctx context.Context, req *movesv1.GiveUpBringingRequest) (*movesv1.GiveUpBringingResponse, error) {
	c, err := s.caller(ctx, req.GetProjectId())
	if err != nil {
		return nil, err
	}
	if err := s.giveUp(ctx, c); err != nil {
		return nil, s.fail(ctx, "give up what was brought", err)
	}
	return &movesv1.GiveUpBringingResponse{}, nil
}

// giveUp forgets an archive. A project that was filled from it is emptied, unless it is open.
func (s bringing) giveUp(ctx context.Context, c caller) error {
	err := s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		a, err := q.LockHostingAccount(ctx, c.project)
		if err != nil {
			return notThere(err)
		}
		b, m, err := brought(ctx, q, a.ID)
		if err != nil {
			return err
		}
		name := ""
		if b != nil {
			name = b.Name
			// Its server is asked soon, and again if it does not answer.
			if err := q.KeepBrought(ctx, db.KeepBroughtParams{ID: b.ID, DeleteOn: &c.now}); err != nil {
				return err
			}
		}
		switch {
		case b == nil && (m == nil || m.State == stateLive):
			return errNoBrought
		case m == nil:
			return s.noted(ctx, q, audit.ActionMoveGivenUp, a, name, c)
		}
		locked, err := lockMove(ctx, q, m.ID)
		if err != nil {
			return err
		}
		switch {
		case locked.AccountID == nil:
			_, err := q.DropBroughtLook(ctx, locked.BroughtID)
			return errors.Join(err, s.noted(ctx, q, audit.ActionMoveGivenUp, a, name, c))
		case locked.State == stateLive:
			return nil // only the archive goes
		case locked.GivingUp && locked.State == stateMoving:
			return nil
		}
		since := locked.CreatedAt
		if locked.StartedAt != nil {
			since = *locked.StartedAt
		}
		if err := s.cfg.Projects.Unfill(ctx, tx, q, hosting.Filling{Project: a, By: c.p.UserID, IP: c.ip}, since); err != nil {
			return err
		}
		order, err := s.sealOrder(locked.ID, order{}, &agentv1.StartMoveRequest{Account: a.Name, Nothing: true})
		if err != nil {
			return err
		}
		if err := q.BeginGivingUp(ctx, db.BeginGivingUpParams{ID: locked.ID, OrderSealed: order}); err != nil {
			return err
		}
		return s.happened(ctx, q, locked, audit.ActionMoveGivenUp, a.Name, c.p.UserID, c.ip, c.now)
	})
	if err == nil {
		s.Wake()
	}
	return err
}

// ReadBringSettings implements movesv1connect.BringServiceHandler.
func (s bringing) ReadBringSettings(ctx context.Context, _ *movesv1.ReadBringSettingsRequest) (*movesv1.ReadBringSettingsResponse, error) {
	may, err := letIn(ctx, s.store.Queries())
	if err != nil {
		return nil, s.fail(ctx, "read whether customers bring their sites", err)
	}
	return &movesv1.ReadBringSettingsResponse{Customers: may}, nil
}

// SetBringSettings implements movesv1connect.BringServiceHandler.
func (s bringing) SetBringSettings(ctx context.Context, req *movesv1.SetBringSettingsRequest) (*movesv1.SetBringSettingsResponse, error) {
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	ip, now := auth.PeerAddr(ctx), s.cfg.Now()
	err := s.store.Tx(ctx, func(q *db.Queries) error {
		had, err := letIn(ctx, q)
		if err != nil || had == req.GetCustomers() {
			return err
		}
		if err := q.SaveBringSettings(ctx, db.SaveBringSettingsParams{LetIn: req.GetCustomers(), UpdatedBy: &p.UserID, Now: now}); err != nil {
			return err
		}
		_, err = audit.Append(ctx, q, now, audit.Event{
			Action: audit.ActionBringSettingsChanged, ActorUserID: &p.UserID, ActorIP: &ip, TargetType: "installation", TargetID: "bringing", Details: map[string]string{"customers": fmt.Sprint(req.GetCustomers())},
		})
		return err
	})
	if err != nil {
		return nil, s.fail(ctx, "say whether customers bring their sites", err)
	}
	return &movesv1.SetBringSettingsResponse{}, nil
}

// stepBrought deletes archives whose time has come, and what nobody needs any more.
func (s *Service) stepBrought(ctx context.Context) error {
	q, now := s.store.Queries(), s.cfg.Now()
	due, err := q.BroughtToDelete(ctx, now)
	if err != nil {
		return err
	}
	var errs []error
	for _, b := range due {
		resp, bad := s.ask(ctx, b.NodeID, &agentv1.AgentRequest{Body: &agentv1.AgentRequest_DeleteArrival{DeleteArrival: &agentv1.DeleteArrivalRequest{Uploaded: b.ID.String()}}})
		if bad != nil {
			s.log.WarnContext(ctx, "an archive that was brought could not be deleted", "archive", b.ID, "error", bad.GetMessage())
		}
		if resp == nil || bad != nil {
			continue // the next time
		}
		errs = append(errs, s.store.Tx(ctx, func(q *db.Queries) error {
			if _, err := q.DropBroughtLook(ctx, &b.ID); err != nil {
				return err
			}
			return q.BroughtGone(ctx, db.BroughtGoneParams{ID: b.ID, Now: now})
		}))
	}
	return errors.Join(append(errs, q.ForgetBrought(ctx, now.Add(-broughtRemembered)))...)
}

// emptied ends a move that a customer gave up, once the project's home is empty.
func (s *Service) emptied(ctx context.Context, tx pgx.Tx, q *db.Queries, a db.HostingAccount, m db.Move) error {
	now := s.cfg.Now()
	return errors.Join(s.cfg.Projects.Renew(ctx, tx, q, a, m.HadDomain), q.GiveUpMove(ctx, db.GiveUpMoveParams{ID: m.ID, Now: &now}))
}

// giveUpBrought gives up what a customer brought, for somebody of the staff. It reports whether the move
// was such a one.
func (s *Service) giveUpBrought(ctx context.Context, raw string) (bool, error) {
	r, err := s.row(ctx, raw)
	if err != nil || r.Move.BroughtID == nil {
		return false, nil //nolint:nilerr // whoever is asked next says so
	}
	if r.Move.State == stateLive || r.Move.State == stateGivenUp {
		return true, connect.NewError(connect.CodeFailedPrecondition, "a move that is live is not given up: remove the project instead")
	}
	b := bringing{Service: s}
	c, err := b.caller(ctx, r.Move.IntoID.String())
	if err == nil {
		err = b.giveUp(ctx, c)
	}
	if err != nil {
		return true, s.fail(ctx, "give up what a customer brought", err)
	}
	return true, nil
}

// mayBegin reports whether it is the turn of an archive that a customer brought. Those of the staff go
// first, and one of a server's two places for moves stays free for them.
func (s *Service) mayBegin(ctx context.Context, m db.Move) (bool, error) {
	if m.BroughtID == nil {
		return true, nil
	}
	n, err := s.store.Queries().BroughtGoing(ctx, m.NodeID)
	if m.State == stateLooking {
		return n.Looks == 0, err
	}
	return m.GivingUp || n.Staff < 2 && n.Brought == 0, err
}

// toldBrought writes to whoever brings a site that it is here, or that it broke off.
func (s *Service) toldBrought(ctx context.Context, tx pgx.Tx, q *db.Queries, a db.HostingAccount, m db.Move, problem string) error {
	if m.BroughtID == nil || m.GivingUp || s.cfg.Tell == nil || a.CustomerID == nil {
		return nil
	}
	if s.cfg.Emails != nil {
		if may, err := s.cfg.Emails(ctx, q); err != nil || !may {
			return err
		}
	}
	w := broughtLetters["en"]
	if s.cfg.Host != nil {
		h, err := s.cfg.Host(ctx, q, *a.CustomerID)
		if err != nil {
			return err
		}
		if in, is := broughtLetters[h.Language]; is {
			w = in
		}
	}
	of, link := cmp.Or(m.Domain, m.AccountName, a.Name), strings.TrimSuffix(s.cfg.PublicURL, "/")+"/panel/projects/"+a.ID.String()+"/bring"
	subject, text := fmt.Sprintf(w.here, of), fmt.Sprintf(w.hereText, of, a.Name, link)
	if problem != "" {
		subject, text = fmt.Sprintf(w.broke, of), fmt.Sprintf(w.brokeText, of, a.Name, problem, link)
	}
	_, err := s.cfg.Tell(ctx, tx, q, *a.CustomerID, subject, text)
	return err
}

type broughtWords struct{ here, hereText, broke, brokeText string }

var broughtLetters = map[string]broughtWords{
	"en": {
		here: "Your site is here: %s",
		hereText: "Hello,\n\nall that comes along of %s is in your project %s now. Nobody else sees it yet. Look at your sites, and open them when they are as they should be:\n\n%s\n\n" +
			"Your old host goes on until you change your domain. The page says how.\n",
		broke:     "Bringing your site broke off: %s",
		brokeText: "Hello,\n\nbringing %s into your project %s broke off:\n\n%s\n\nYour old host still has it, and nothing there has changed. You can try again, or give it up:\n\n%s\n",
	},
	"de": {
		here: "Ihre Website ist da: %s",
		hereText: "Guten Tag,\n\nalles, was von %s mitkommt, ist jetzt in Ihrem Projekt %s. Noch sieht es niemand sonst. Sehen Sie sich Ihre Websites an, und öffnen Sie sie, wenn alles stimmt:\n\n%s\n\n" +
			"Ihr bisheriger Anbieter läuft weiter, bis Sie Ihre Domain ändern. Wie das geht, steht auf der Seite.\n",
		broke:     "Der Umzug Ihrer Website ist abgebrochen: %s",
		brokeText: "Guten Tag,\n\nder Umzug von %s in Ihr Projekt %s ist abgebrochen:\n\n%s\n\nBei Ihrem bisherigen Anbieter ist alles noch da, und nichts wurde dort geändert. Sie können es noch einmal versuchen oder aufgeben:\n\n%s\n",
	},
}
