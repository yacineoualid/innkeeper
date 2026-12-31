// SPDX-License-Identifier: AGPL-3.0-only

package moves

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/encoding/protojson"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	movesv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/moves/v1"
	"github.com/yacineoualid/innkeeper/internal/migrate/cpmove"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

const (
	// lookOften is the time between looks while something goes on.
	lookOften = 2 * time.Second
	lookEvery = time.Minute
	// lostAfter is for how long a server may say nothing.
	lostAfter = 7 * 24 * time.Hour
	// lookLostAfter is how long a look may take. Reading a very large archive
	// takes some hours.
	lookLostAfter = 24 * time.Hour
)

// Run follows the moves until ctx ends.
func (s *Service) Run(ctx context.Context) {
	for {
		running, err := s.step(ctx)
		if err != nil && ctx.Err() == nil {
			s.log.ErrorContext(ctx, "look at the moves", "error", err)
		}
		wait := lookEvery
		if running {
			wait = lookOften
		}
		select {
		case <-ctx.Done():
			return
		case <-s.wake:
		case <-time.After(wait):
		}
	}
}

// step asks each server for what is new of its looks and moves, and begins those
// that wait. It reports whether something goes on.
func (s *Service) step(ctx context.Context) (bool, error) {
	waiting, queued := s.stepQueue(ctx)
	queued = errors.Join(queued, s.stepBrought(ctx))
	open, err := s.store.Queries().OpenMoves(ctx)
	if err != nil {
		return false, errors.Join(queued, err)
	}
	errs := []error{queued}
	for _, r := range open {
		switch r.Move.State {
		case stateLooking:
			errs = append(errs, s.stepLook(ctx, r.Move))
		case stateLooked:
			errs = append(errs, s.stepBegin(ctx, r.Move))
		default:
			errs = append(errs, s.stepMove(ctx, r.Move, r.ProjectName))
		}
	}
	compares, err := s.stepComparisons(ctx)
	switches, err2 := s.stepSwitches(ctx)
	return waiting || compares || switches || len(open) > 0, errors.Join(append(errs, err, err2)...)
}

// ask asks for something, and reports an answer that says no. A server that is
// off, or has no time, is asked again later.
func (s *Service) ask(ctx context.Context, node uuid.UUID, req *agentv1.AgentRequest) (*agentv1.AgentResponse, *agentv1.AgentError) {
	resp, err := s.cfg.Ask(ctx, node, req, 0)
	if err != nil {
		return nil, nil
	}
	return resp, resp.GetError()
}

func (s *Service) stepLook(ctx context.Context, m db.Move) error {
	q, now := s.store.Queries(), s.cfg.Now()
	end := func(p db.FinishLookParams) error {
		p.ID, p.Attempt = m.ID, m.Attempt
		_, err := q.FinishLook(ctx, p)
		return err
	}
	unusable := func(why string) error {
		if m.AccountID != nil {
			return s.finish(ctx, m, &agentv1.MoveResult{Problem: sentence(why)})
		}
		return end(db.FinishLookParams{State: stateUnusable, Problem: sentence(why)})
	}
	if now.Sub(*cmp.Or(m.TurnAt, &m.CreatedAt)) > lookLostAfter {
		return unusable("the server did not say what is in it for a day")
	}
	if m.AskedAt == nil {
		if may, err := s.mayBegin(ctx, m); err != nil || !may {
			return err
		}
		look := &agentv1.StartLookRequest{Id: m.Attempt.String(), Name: m.Arrival}
		if m.BroughtID != nil {
			look.Name, look.Uploaded = "", m.BroughtID.String()
		}
		if m.OldUser != "" {
			from, err := s.oldAccount(ctx, m)
			if err != nil {
				return err
			}
			if from == nil {
				return unusable(oldServerForgotten)
			}
			look.Name, look.From = "", from
		}
		resp, bad := s.ask(ctx, m.NodeID, &agentv1.AgentRequest{Body: &agentv1.AgentRequest_StartLook{StartLook: look}})
		switch {
		case bad.GetCode() == agentv1.AgentError_CODE_UNSUPPORTED:
			return unusable(oldAgent)
		case bad != nil && bad.GetCode() != agentv1.AgentError_CODE_BUSY:
			return unusable(bad.GetMessage())
		case resp.GetStartLook() == nil:
			return nil
		}
		return q.AskedMove(ctx, db.AskedMoveParams{ID: m.ID, Now: &now})
	}
	read := func(contents bool) (*agentv1.ReadLookResponse, *agentv1.AgentError) {
		resp, bad := s.ask(ctx, m.NodeID, &agentv1.AgentRequest{Body: &agentv1.AgentRequest_ReadLook{ReadLook: &agentv1.ReadLookRequest{Id: m.Attempt.String(), Contents: contents}}})
		return resp.GetReadLook(), bad
	}
	got, bad := read(false)
	switch {
	case bad.GetCode() == agentv1.AgentError_CODE_NOT_FOUND:
		// The agent began anew, and forgot it.
		return q.AskedMove(ctx, db.AskedMoveParams{ID: m.ID})
	case got == nil:
		return nil
	case !got.GetDone():
		return q.SetMoveProgress(ctx, db.SetMoveProgressParams{ID: m.ID, Attempt: m.Attempt, At: got.GetAt(), BytesRead: int64(got.GetBytesRead()), Bytes: int64(got.GetBytes())}) //nolint:gosec // sizes of files
	case got.GetProblem() != "" && m.OldServerID != nil && noWay[got.GetTrouble()] != "":
		return s.waitAgain(ctx, m, got.GetTrouble(), got.GetProblem())
	case got.GetProblem() != "":
		return unusable(got.GetProblem())
	}
	more, _ := read(true)
	if more == nil {
		return nil
	}
	var manifest cpmove.Manifest
	var contents cpmove.Contents
	if err := errors.Join(unpack(got.GetManifest(), &manifest), unpack(more.GetContents(), &contents)); err != nil {
		return errors.Join(err, unusable("what the server said of it cannot be read"))
	}
	if s.cfg.Keyring == nil {
		return errors.New("no key-encryption key to seal secrets with")
	}
	sealed, err := s.cfg.Keyring.Seal(more.GetContents(), contentsAAD(m.ID))
	if err != nil {
		return err
	}
	domain := ""
	if i := slices.IndexFunc(manifest.Domains, func(d cpmove.Domain) bool { return d.Kind == cpmove.DomainMain }); i >= 0 {
		domain = manifest.Domains[i].Name
	}
	return end(db.FinishLookParams{
		State: stateLooked, Manifest: got.GetManifest(), ContentsSealed: sealed, AccountName: manifest.Account.User, Domain: domain, Bytes: int64(got.GetBytes()), //nolint:gosec // the size of a file
	})
}

func (s *Service) stepMove(ctx context.Context, m db.Move, project string) error {
	q, now := s.store.Queries(), s.cfg.Now()
	fail := func(why string) error { return s.finish(ctx, m, &agentv1.MoveResult{Problem: why}) }
	if since := cmp.Or(m.TurnAt, m.StartedAt); since != nil && now.Sub(*since) > lostAfter {
		return fail("The server has not said for a week what became of it.")
	}
	if m.AskedAt == nil {
		may, err := s.mayBegin(ctx, m)
		if err == nil && may && m.AccountID != nil {
			// With what it knew before, it would refuse, or fill the databases of an earlier try,
			// which go once it hears that nobody wants them any more.
			var behind bool
			behind, err = q.ServerIsBehind(ctx, db.ServerIsBehindParams{NodeID: m.NodeID, AccountID: *m.AccountID})
			may = !behind
		}
		if err != nil || !may {
			return errors.Join(err, q.SetMoveProgress(ctx, db.SetMoveProgressParams{ID: m.ID, Attempt: m.Attempt, At: "waiting"}))
		}
		_, req, err := s.readOrder(m)
		if err != nil {
			return errors.Join(err, fail("What the server was to do cannot be read any longer: give the move up, and look into the archive again."))
		}
		req.Id = m.Attempt.String()
		if m.OldUser != "" {
			if req.From, err = s.oldAccount(ctx, m); err != nil {
				return err
			}
			if req.GetFrom() == nil {
				return fail(sentence(oldServerForgotten))
			}
			req.Again = m.Again
		}
		resp, bad := s.ask(ctx, m.NodeID, &agentv1.AgentRequest{Body: &agentv1.AgentRequest_StartMove{StartMove: req}})
		switch {
		case bad.GetCode() == agentv1.AgentError_CODE_UNSUPPORTED:
			return fail(oldAgent)
		case bad != nil && bad.GetCode() != agentv1.AgentError_CODE_BUSY:
			return fail(sentence(bad.GetMessage()))
		case resp.GetStartMove() == nil:
			return q.SetMoveProgress(ctx, db.SetMoveProgressParams{ID: m.ID, Attempt: m.Attempt, At: "waiting"})
		}
		s.log.InfoContext(ctx, "a server fills a project", "move", m.ID, "project", project)
		return q.AskedMove(ctx, db.AskedMoveParams{ID: m.ID, Now: &now})
	}
	resp, bad := s.ask(ctx, m.NodeID, &agentv1.AgentRequest{Body: &agentv1.AgentRequest_ReadMove{ReadMove: &agentv1.ReadMoveRequest{Id: m.Attempt.String(), Account: project}}})
	got := resp.GetReadMove()
	switch {
	case bad.GetCode() == agentv1.AgentError_CODE_NOT_FOUND:
		return q.AskedMove(ctx, db.AskedMoveParams{ID: m.ID}) // it knows nothing of it: ask again
	case got == nil:
		return nil
	case got.GetResult() == nil:
		return q.SetMoveProgress(ctx, db.SetMoveProgressParams{ID: m.ID, Attempt: m.Attempt, At: got.GetAt(), BytesRead: int64(got.GetBytesRead()), Bytes: int64(got.GetBytes())}) //nolint:gosec // sizes of files
	}
	if m.GivingUp && got.GetResult().GetProblem() == "" {
		// Whoever begins anew at once needs the names of the databases.
		if n, err := q.LeavesProject(ctx, *m.AccountID); err != nil || n > 0 {
			return err
		}
	}
	return s.finish(ctx, m, got.GetResult())
}

// finish writes down what came of a move. If all is there, the project is let go:
// its sites are still closed to visitors, and its jobs stopped.
func (s *Service) finish(ctx context.Context, m db.Move, got *agentv1.MoveResult) error {
	o, _, err := s.readOrder(m)
	if err != nil && got.GetProblem() == "" {
		return err
	}
	result, err := protojson.Marshal(report(got, o))
	if err != nil {
		return err
	}
	now, state := s.cfg.Now(), stateMoved
	if got.GetProblem() != "" {
		state = stateFailed
	}
	var next []byte
	switch {
	case state == stateFailed:
		next = m.OrderSealed
	case m.OldUser != "":
		if next, err = s.nextOrder(m, got); err != nil {
			return err
		}
	}
	filled := false
	err = s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		if m.AccountID == nil {
			return nil
		}
		a, err := q.LockHostingAccount(ctx, *m.AccountID)
		if err != nil && !store.IsNotFound(err) {
			return err
		}
		if store.IsNotFound(err) || a.RemovedAt != nil {
			return q.GiveUpMove(ctx, db.GiveUpMoveParams{ID: m.ID, Now: &now})
		}
		if m.GivingUp && state != stateFailed {
			if now, err := lockMove(ctx, q, m.ID); err != nil || now.Attempt != m.Attempt {
				return err
			}
			return s.emptied(ctx, tx, q, a, m)
		}
		if m.BroughtID != nil {
			until := now.Add(keptUnused)
			if err := errors.Join(q.KeepBrought(ctx, db.KeepBroughtParams{ID: *m.BroughtID, DeleteOn: &until}), s.toldBrought(ctx, tx, q, a, m, got.GetProblem())); err != nil {
				return err
			}
		}
		var n int64
		if m.Again {
			n, err = q.FinishAgain(ctx, db.FinishAgainParams{ID: m.ID, Attempt: m.Attempt, Problem: got.GetProblem(), Result: result, OrderSealed: next, Now: now})
		} else {
			n, err = q.FinishMove(ctx, db.FinishMoveParams{ID: m.ID, Attempt: m.Attempt, State: state, Problem: got.GetProblem(), Result: result, OrderSealed: next, Now: now})
		}
		if err != nil || n == 0 || state == stateFailed {
			return err
		}
		for _, p := range got.GetPasswords() {
			if name := o.Users[p.GetUser()]; name != "" && p.GetVerifier() != "" {
				if err := s.cfg.Projects.KeepPassword(ctx, tx, q, a.ID, name, p.GetVerifier()); err != nil {
					return err
				}
			}
		}
		if filled, err = s.cfg.Projects.ReleaseProject(ctx, tx, q, a.ID); err != nil {
			return err
		}
		if m.Again {
			if got.GetProblem() != "" {
				return nil
			}
			return q.CompareWhatWasFetched(ctx, db.CompareWhatWasFetchedParams{MoveID: m.ID, Now: now})
		}
		// Now somebody wants to know whether it is as it was.
		_, err = q.QueueComparisons(ctx, db.QueueComparisonsParams{Ids: []uuid.UUID{m.ID}, Now: now})
		return err
	})
	if err != nil {
		return err
	}
	if filled && s.cfg.Filled != nil {
		s.cfg.Filled()
	}
	s.log.InfoContext(ctx, "a move ended", "move", m.ID, "state", state, "problem", got.GetProblem())
	return nil
}

// report is what people read of a result. It has no hashes.
func report(got *agentv1.MoveResult, o order) *movesv1.MoveReport {
	out := &movesv1.MoveReport{Files: got.GetFiles(), Folders: got.GetFolders(), Links: got.GetLinks(), Bytes: got.GetBytes(), Rewritten: got.GetRewritten()}
	for _, l := range got.GetLeft() {
		out.LeftOut = append(out.LeftOut, &movesv1.MoveLeftOut{Reason: l.GetReason(), Count: l.GetCount(), Examples: l.GetExamples()})
	}
	for _, d := range got.GetDatabases() {
		out.Databases = append(out.Databases, &movesv1.MoveDatabaseReport{
			Engine: d.GetEngine(), Name: d.GetName(), Problem: d.GetProblem(), ExpectedTables: d.GetExpectedTables(), Tables: d.GetTables(), Failed: d.GetFailed(), Errors: d.GetErrors(), Cut: d.GetCut(), Same: d.GetSame(),
		})
	}
	for _, p := range got.GetPasswords() {
		if name := o.Users[p.GetUser()]; name != "" {
			out.Users = append(out.Users, &movesv1.MoveUserReport{Name: name, Found: p.GetVerifier() != "", Files: p.GetFiles()})
		}
	}
	for _, r := range o.Names {
		n := &movesv1.MoveNameReport{From: r.From, To: r.To}
		if i := slices.IndexFunc(got.GetNames(), func(x *agentv1.MovedName) bool { return x.GetFrom() == r.From }); i >= 0 {
			n.Count, n.Files = got.GetNames()[i].GetCount(), got.GetNames()[i].GetFiles()
		}
		out.Names = append(out.Names, n)
	}
	for _, m := range got.GetMailboxes() {
		out.Mailboxes = append(out.Mailboxes, &movesv1.MoveMailboxReport{Address: m.GetAddress(), Messages: m.GetMessages(), Bytes: m.GetBytes(), Problem: m.GetProblem(), NewMessages: m.GetNew()})
	}
	for _, name := range o.New {
		out.Users = append(out.Users, &movesv1.MoveUserReport{Name: name})
	}
	for _, c := range got.GetCertificates() {
		if c.GetProblem() != "" {
			out.Certificates = append(out.Certificates, &movesv1.MoveCertificateReport{Domain: c.GetDomain(), Problem: c.GetProblem()})
		}
	}
	return out
}
