// SPDX-License-Identifier: AGPL-3.0-only

package updates

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/timestamppb"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/gen/go/innkeeper/identity/v1/identityv1connect"
	updatev1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/update/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/nodes"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
	"github.com/yacineoualid/innkeeper/internal/version"
)

// A run brings all servers to a version (ADR-0033, decisions 5 to
// 13): first Innkeeper itself is backed up, then the main server gets it, and
// then the others, one by one. ik-update does the work on each, and the control
// plane follows. It is replaced itself on the way: all that it must remember is
// in the database, also in the copy with which one goes back.

const (
	// connectWait is how long a server may take to connect before it is its
	// turn, and backWait how long one that was told to update may be away.
	connectWait = 2 * time.Minute
	backWait    = time.Hour
)

// The results, as the tables have them.
const (
	installed = "installed"
	refused   = "refused"
	wentBack  = "went-back"
	broken    = "broken"
)

// steps and results are what an agent says of its update.
var (
	steps = map[agentv1.UpdateStep]string{
		agentv1.UpdateStep_UPDATE_STEP_LOOK: "look", agentv1.UpdateStep_UPDATE_STEP_LOAD: "load",
		agentv1.UpdateStep_UPDATE_STEP_INSTALL: "install", agentv1.UpdateStep_UPDATE_STEP_CHECK: "check", agentv1.UpdateStep_UPDATE_STEP_BACK: "back",
	}
	results = map[agentv1.UpdateResult]string{
		agentv1.UpdateResult_UPDATE_RESULT_INSTALLED: installed, agentv1.UpdateResult_UPDATE_RESULT_REFUSED: refused,
		agentv1.UpdateResult_UPDATE_RESULT_WENT_BACK: wentBack, agentv1.UpdateResult_UPDATE_RESULT_BROKEN: broken,
	}
	stepMessages = map[string]updatev1.UpdateStep{
		"look": updatev1.UpdateStep_UPDATE_STEP_LOOK, "load": updatev1.UpdateStep_UPDATE_STEP_LOAD, "install": updatev1.UpdateStep_UPDATE_STEP_INSTALL,
		"check": updatev1.UpdateStep_UPDATE_STEP_CHECK, "back": updatev1.UpdateStep_UPDATE_STEP_BACK,
	}
	resultMessages = map[string]updatev1.UpdateResult{
		installed: updatev1.UpdateResult_UPDATE_RESULT_INSTALLED, refused: updatev1.UpdateResult_UPDATE_RESULT_REFUSED,
		wentBack: updatev1.UpdateResult_UPDATE_RESULT_WENT_BACK, broken: updatev1.UpdateResult_UPDATE_RESULT_BROKEN,
	}
)

// RunUpdates carries out what InstallUpdate notes, until ctx ends.
func (s *Service) RunUpdates(ctx context.Context) {
	for ctx.Err() == nil {
		goesOn, err := s.Step(ctx)
		if err != nil && ctx.Err() == nil {
			s.log.ErrorContext(ctx, "carry out an update", "error", err)
		}
		wait := time.Minute
		if goesOn {
			wait = time.Second
		}
		select {
		case <-ctx.Done():
		case <-s.wake:
		case <-time.After(wait):
		}
	}
}

// Step goes on with a run, if there is one, and reports whether there
// is more to do.
func (s *Service) Step(ctx context.Context) (goesOn bool, err error) {
	q := s.store.Queries()
	in, err := q.LastUpdateRun(ctx)
	if store.IsNotFound(err) || err == nil && in.EndedAt != nil {
		return false, nil
	}
	if err != nil {
		return true, err
	}
	if !in.BackedUp {
		if in.BackupID != nil {
			ended, problem, err := s.cfg.BackupEnded(ctx, *in.BackupID)
			if err != nil || !ended {
				return true, err
			}
			if problem != "" {
				return false, s.end(ctx, in, refused, "Innkeeper could not be backed up first: "+problem)
			}
		}
		if err := q.SetUpdateRunBackedUp(ctx, in.ID); err != nil {
			return true, err
		}
	}
	servers, err := q.UpdateRunNodes(ctx, in.ID)
	if err != nil {
		return true, err
	}
	var left []string
	for _, n := range servers {
		if n.Result == "" {
			if n.Result, n.Problem, err = s.server(ctx, in, &n); err != nil {
				return true, err
			}
			if n.Result == "" {
				return true, nil
			}
			if err := q.SetUpdateRunStep(ctx, db.SetUpdateRunStepParams{
				RunID: in.ID, NodeID: n.NodeID, Step: n.Step, Result: n.Result, Problem: n.Problem,
			}); err != nil {
				return true, err
			}
			s.log.InfoContext(ctx, "a server's update ended", "server", n.Name, "version", in.Version, "result", n.Result, "problem", n.Problem)
		}
		switch {
		case n.Result == installed:
		case n.Position == 0 || n.Result != refused:
			// The rest stay as they are: a version that goes wrong on one server
			// may do so on others.
			return false, s.end(ctx, in, n.Result, n.Problem)
		default:
			left = append(left, n.Name)
		}
	}
	problem := ""
	if len(left) > 0 {
		problem = "Not on " + strings.Join(left, ", ") + ": see below."
	}
	return false, s.end(ctx, in, installed, problem)
}

// server goes on with one server, and returns how it ended once it has. It
// changes n's step.
func (s *Service) server(ctx context.Context, in db.LastUpdateRunRow, n *db.UpdateRunNodesRow) (result, problem string, err error) {
	if n.RemovedAt != nil {
		return refused, "The server was removed.", nil
	}
	u, err := s.read(ctx, n.NodeID)
	offline := errors.Is(err, nodes.ErrOffline)
	if err != nil && !offline {
		return "", "", err
	}
	if n.StartedAt == nil {
		return s.start(ctx, in, n, u, offline)
	}
	switch {
	case offline:
		if s.now().Sub(*n.StartedAt) < backWait {
			return "", "", nil // it starts anew, or its agent does
		}
		return broken, "The server has not connected since.", nil
	case u == nil || u.GetVersion() != in.Version:
		return refused, "The server knows nothing of this update.", nil
	}
	if step := steps[u.GetStep()]; step != n.Step {
		n.Step = step
		if err := s.store.Queries().SetUpdateRunStep(ctx, db.SetUpdateRunStepParams{RunID: in.ID, NodeID: n.NodeID, Step: step}); err != nil {
			return "", "", err
		}
	}
	return results[u.GetResult()], u.GetProblem(), nil
}

// start has a server begin. u is its last update, if any.
func (s *Service) start(ctx context.Context, in db.LastUpdateRunRow, n *db.UpdateRunNodesRow, u *agentv1.Update, offline bool) (result, problem string, err error) {
	if offline {
		if s.awaited != n.NodeID {
			s.awaited, s.awaitedSince = n.NodeID, s.now()
		}
		if s.now().Sub(s.awaitedSince) < connectWait {
			return "", "", nil
		}
		return refused, "The server is not connected.", nil
	}
	if older, err := version.Compare(n.AgentVersion, in.Version); err == nil && older >= 0 {
		return installed, "", nil // somebody has done it by command line
	}
	// The control plane may have ended between having it begin and noting so.
	if goesOn := u.GetVersion() == in.Version && u.GetResult() == agentv1.UpdateResult_UPDATE_RESULT_UNSPECIFIED; !goesOn {
		resp, err := s.cfg.Ask(ctx, n.NodeID, &agentv1.AgentRequest{Body: &agentv1.AgentRequest_StartUpdate{
			StartUpdate: &agentv1.StartUpdateRequest{Version: in.Version},
		}}, 0)
		if errors.Is(err, nodes.ErrOffline) || errors.Is(err, nodes.ErrBusy) || errors.Is(err, context.DeadlineExceeded) {
			return "", "", nil
		}
		if err != nil {
			return "", "", err
		}
		switch e := resp.GetError(); {
		case e.GetCode() == agentv1.AgentError_CODE_UNSUPPORTED:
			return refused, "Its agent is too old to update itself: update it once by command line.", nil
		case e != nil:
			return refused, sentence(e.GetMessage()), nil
		}
	}
	_, err = s.store.Queries().SetUpdateRunStarted(ctx, db.SetUpdateRunStartedParams{RunID: in.ID, NodeID: n.NodeID, Now: s.now()})
	return "", "", err
}

// read asks a server how far its last update is; nil if it has had none, or
// cannot say.
func (s *Service) read(ctx context.Context, node uuid.UUID) (*agentv1.Update, error) {
	resp, err := s.cfg.Ask(ctx, node, &agentv1.AgentRequest{Body: &agentv1.AgentRequest_ReadUpdate{ReadUpdate: &agentv1.ReadUpdateRequest{}}}, 0)
	if errors.Is(err, nodes.ErrBusy) || errors.Is(err, context.DeadlineExceeded) {
		return nil, nodes.ErrOffline // as good as
	}
	if err != nil {
		return nil, err
	}
	if e := resp.GetError(); e != nil && e.GetCode() != agentv1.AgentError_CODE_UNSUPPORTED {
		return nil, fmt.Errorf("ask a server for its update: %s", e.GetMessage())
	}
	return resp.GetReadUpdate().GetUpdate(), nil
}

// sentence makes a program's message one for people. The name of a program or
// a site at its start stays as it is.
func sentence(m string) string {
	if m == "" {
		return m
	}
	if first, _, _ := strings.Cut(m, " "); !strings.ContainsAny(strings.TrimRight(first, ".,:"), "-./") {
		m = strings.ToUpper(m[:1]) + m[1:]
	}
	if !strings.HasSuffix(m, ".") {
		m += "."
	}
	return m
}

// end notes how a run ended, and writes to people if it went wrong:
// who started it may not watch any more.
func (s *Service) end(ctx context.Context, in db.LastUpdateRunRow, result, problem string) error {
	problem = sentence(problem)
	return s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		n, err := q.EndUpdateRun(ctx, db.EndUpdateRunParams{ID: in.ID, Now: s.now(), Result: result, Problem: problem})
		if err != nil || n == 0 {
			return err
		}
		if _, err := audit.Append(ctx, q, s.now(), audit.Event{
			Action: audit.ActionUpdateEnded, TargetType: "update", TargetID: in.ID.String(),
			Details: map[string]string{"version": in.Version, "result": result},
		}); err != nil {
			return err
		}
		if s.cfg.Notify == nil || result != wentBack && result != broken {
			return nil
		}
		subject := fmt.Sprintf("The update to Innkeeper %s failed: the version before runs again", in.Version)
		next := "Nothing is lost but the charts, which begin anew."
		if result == broken {
			subject = fmt.Sprintf("The update to Innkeeper %s failed, and somebody has to look", in.Version)
			next = "The guide says what to do: https://github.com/yacineoualid/innkeeper/blob/main/docs/admin/updates.md#when-an-update-fails"
		}
		_, err = s.cfg.Notify(ctx, tx, q, subject, fmt.Sprintf("%s\n\n%s\n\nMore: %s/console/updates\n", problem, next, s.cfg.PublicURL))
		return err
	})
}

// InstallUpdate notes that all servers are to get a version.
func (s *Service) InstallUpdate(ctx context.Context, req *updatev1.InstallUpdateRequest) (*updatev1.InstallUpdateResponse, error) {
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	ip, v := auth.PeerAddr(ctx), req.GetVersion()
	err := s.store.Tx(ctx, func(q *db.Queries) error {
		u, err := q.LockUpdates(ctx)
		if err != nil {
			return err
		}
		servers, why, err := s.servers(ctx, q)
		if err != nil {
			return err
		}
		if why != "" {
			return connect.NewError(connect.CodeFailedPrecondition, why)
		}
		// Only what is known to be there: GitHub was asked, and people have seen
		// what it changes.
		newest, err := s.newer(u)
		if err != nil {
			return err
		}
		onlyOthers := v == s.cfg.Version
		if !onlyOthers && (newest == nil || v != newest.Version && v != newest.From || !newerThan(v, s.cfg.Version)) {
			return connect.NewError(connect.CodeFailedPrecondition, "this is not the newest version: look for updates again")
		}
		if newest != nil && v == newest.Version && newest.From != "" && newerThan(newest.From, s.cfg.Version) {
			return connect.NewError(connect.CodeFailedPrecondition, fmt.Sprintf("the version that runs is too old for it: install %s first", newest.From))
		}
		servers = slices.DeleteFunc(servers, func(n db.Node) bool { return n.AgentVersion == "" || !newerThan(v, n.AgentVersion) })
		if len(servers) == 0 {
			return connect.NewError(connect.CodeFailedPrecondition, fmt.Sprintf("all servers run %s already", v))
		}
		var backup *uuid.UUID
		if !onlyOthers && !req.GetWithoutBackup() {
			if backup, err = s.cfg.BackUp(ctx, q, p.UserID); err != nil {
				return err
			}
		}
		in, err := q.InsertUpdateRun(ctx, db.InsertUpdateRunParams{Version: v, CreatedBy: &p.UserID, Now: s.now(), BackupID: backup})
		if store.IsUniqueViolation(err) {
			return connect.NewError(connect.CodeFailedPrecondition, "an update goes on already")
		}
		if err != nil {
			return err
		}
		first := int32(0)
		if onlyOthers {
			first = 1 // one that fails does not end it
		}
		for i, n := range servers {
			if err := q.InsertUpdateRunNode(ctx, db.InsertUpdateRunNodeParams{RunID: in.ID, NodeID: n.ID, Position: first + int32(i)}); err != nil { //nolint:gosec // servers
				return err
			}
		}
		_, err = audit.Append(ctx, q, s.now(), audit.Event{
			Action: audit.ActionUpdateStarted, ActorUserID: &p.UserID, ActorIP: &ip, TargetType: "update", TargetID: in.ID.String(),
			Details: map[string]string{"version": v, "from": s.cfg.Version},
		})
		return err
	})
	if err != nil {
		return nil, s.fail(ctx, "start an update", err)
	}
	s.cfg.WakeBackups()
	select {
	case s.wake <- struct{}{}:
	default:
	}
	u, err := s.updates(ctx)
	if err != nil {
		return nil, s.fail(ctx, "read the updates", err)
	}
	return &updatev1.InstallUpdateResponse{Updates: u}, nil
}

// servers returns all servers, the main one first, or why none can be updated
// from here.
func (s *Service) servers(ctx context.Context, q *db.Queries) (list []db.Node, why string, err error) {
	if list, err = q.ListNodes(ctx, false); err != nil {
		return nil, "", err
	}
	control, err := q.ControlNodes(ctx)
	if err != nil {
		return nil, "", err
	}
	if len(control) > 0 {
		slices.SortStableFunc(list, func(a, b db.Node) int {
			return cmp.Or(cmp.Compare(rank(a, control[0]), rank(b, control[0])), cmp.Compare(a.Name, b.Name))
		})
	}
	switch {
	case s.cfg.Ask == nil:
		return list, "updates are not installed from here", nil
	case !version.Valid(s.cfg.Version):
		return list, "this Innkeeper was built from its source and is not a release, so there would be no way back: update it as you built it", nil
	case len(control) == 0:
		return list, "no server has the control plane's role", nil
	}
	return list, "", nil
}

func rank(n, main db.Node) int {
	if n.ID == main.ID {
		return 0
	}
	return 1
}

// addRun adds to what GetUpdates says what is known of installing.
func (s *Service) addRun(ctx context.Context, out *updatev1.Updates) error {
	q := s.store.Queries()
	servers, why, err := s.servers(ctx, q)
	if err != nil {
		return err
	}
	out.Impossible = sentence(why)
	control, err := q.ControlNodes(ctx)
	if err != nil {
		return err
	}
	for _, n := range servers {
		out.Servers = append(out.Servers, &updatev1.ServerVersion{
			NodeId: n.ID.String(), Name: n.Name, Version: n.AgentVersion, Main: len(control) > 0 && n.ID == control[0].ID,
			Behind: version.Valid(s.cfg.Version) && n.AgentVersion != "" && newerThan(s.cfg.Version, n.AgentVersion),
		})
	}
	if s.cfg.BackedUp != nil {
		if out.BacksUp, err = s.cfg.BackedUp(ctx, q); err != nil {
			return err
		}
	}
	in, err := q.LastUpdateRun(ctx)
	if store.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	out.Run = &updatev1.UpdateRun{
		Version: in.Version, StartedBy: in.CreatedByName, StartedAt: timestamppb.New(in.CreatedAt),
		BackingUp: !in.BackedUp && in.EndedAt == nil, Result: resultMessages[in.Result], Problem: in.Problem,
	}
	if in.EndedAt != nil {
		out.Run.EndedAt = timestamppb.New(*in.EndedAt)
	}
	list, err := q.UpdateRunNodes(ctx, in.ID)
	if err != nil {
		return err
	}
	for _, n := range list {
		out.Run.Servers = append(out.Run.Servers, &updatev1.UpdateRunServer{
			NodeId: n.NodeID.String(), Name: n.Name, Step: stepMessages[n.Step], Result: resultMessages[n.Result], Problem: n.Problem,
		})
	}
	return nil
}

// VersionHeader tells signed-in people's browsers which version answers: a page
// that was loaded from another one is to be loaded anew.
const VersionHeader = "Innkeeper-Version"

// always are the methods that work while the main server is being updated,
// besides those that only read: to sign in, and to watch.
var always = []string{
	identityv1connect.AuthServiceBeginSignInProcedure, identityv1connect.AuthServiceFinishSignInProcedure, identityv1connect.AuthServiceSignOutProcedure,
	identityv1connect.AuthServiceBeginVerificationProcedure, identityv1connect.AuthServiceFinishVerificationProcedure,
}

// Interceptor refuses changes while the main server is being updated: if the
// update goes back, so does the database (decision 9).
func (s *Service) Interceptor() connect.ServerInterceptor {
	return func(next connect.ServerFunc) connect.ServerFunc {
		return func(ctx context.Context, spec connect.Spec, stream connect.ServerStream) error {
			if spec.IdempotencyLevel != connect.IdempotencyNoSideEffects && !slices.Contains(always, spec.Procedure) && s.changing() {
				return connect.NewError(connect.CodeFailedPrecondition, "Innkeeper is being updated: try again in a minute")
			}
			if _, ok := auth.PrincipalFrom(ctx); ok {
				if info, ok := connect.CallInfoForServerContext(ctx); ok {
					info.ResponseHeader().Set(VersionHeader, s.cfg.Version)
				}
			}
			return next(ctx, spec, stream)
		}
	}
}

func (s *Service) changing() bool {
	if s.cfg.Changing == "" {
		return false
	}
	_, err := os.Stat(s.cfg.Changing)
	return err == nil
}
