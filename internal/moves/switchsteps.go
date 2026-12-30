// SPDX-License-Identifier: AGPL-3.0-only

package moves

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/hosting"
	"github.com/yacineoualid/innkeeper/internal/migrate/cpmove"
	"github.com/yacineoualid/innkeeper/internal/migrate/oldserver"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// A switch goes in steps (ADR-0064, decision 10). Each is written down before the next one
// begins, so it goes on after a restart of Innkeeper or of an agent. What an agent does over
// there can be asked for again.
//
// Until the project here is open, whatever goes wrong ends the pause, and the old site goes on.
// From then on, there is one truth: the old site never takes an order again, unless somebody
// goes back.

// What can be wanted for an account, as the database has it.
const (
	jobRead   = "read"
	jobReady  = "ready"
	jobSwitch = "switch"
	jobLead   = "lead"
	jobBack   = "back"
)

const (
	switchWaiting = "waiting"
	switchRunning = "running"
	switchDone    = "done"
	switchFailed  = "failed"
)

const (
	stepRead        = "read"
	stepShorten     = "shorten"
	stepChanges     = "changes"
	stepPause       = "pause"
	stepCopy        = "copy"
	stepCheck       = "check"
	stepOpen        = "open"
	stepSettle      = "settle"
	stepLead        = "lead"
	stepRecords     = "records"
	stepMail        = "mail"
	stepFree        = "free"
	stepClose       = "close"
	stepCloseSettle = "close_settle"
	stepFreeBack    = "free_back"
	stepRecordsBack = "records_back"
)

const (
	// pauseFor is how long the old sites show that they are moving if nobody makes it longer,
	// and renewAfter when that is done. lastPause is for the time in which the project opens.
	pauseFor, renewAfter, lastPause = 10 * time.Minute, 3 * time.Minute, time.Hour
	// justFetched is for how long what was fetched counts as new enough to begin the pause.
	justFetched = 10 * time.Minute
	// stepLost is how long a step before the project is open may take, but for the copies, and
	// copyLost how long the last copy may.
	stepLost, copyLost = 20 * time.Minute, 2 * time.Hour
	// settleFor is how long our server may take to hear of the project's changes.
	settleFor = 5 * time.Minute
	// againAfter is the time between tries of what has to be done over there, and stopTrying
	// after how long somebody has to do it by hand.
	againAfter, stopTrying = time.Minute, 24 * time.Hour
	// longestNotice is the longest time that somebody may remember a record.
	longestNotice = 48 * time.Hour
	// maxReading is how many accounts of one old server have their records read or shortened
	// at a time.
	maxReading = 4
	// maxSteps bounds what one look does.
	maxSteps = 20
)

// switching is a switch under way.
type switching struct {
	s   *Service
	sw  db.Switch
	m   db.Move
	a   db.HostingAccount // empty if the project is gone
	now time.Time
}

// stepSwitches goes on with all switches, and begins those whose turn it is. It reports
// whether any goes on.
func (s *Service) stepSwitches(ctx context.Context) (bool, error) {
	now := s.cfg.Now()
	rows, err := s.store.Queries().OpenSwitches(ctx, now)
	if err != nil || len(rows) == 0 {
		return false, err
	}
	var errs []error
	going := false
	// As many accounts of an old server are switched over at once as are fetched from it.
	changing, reading := map[uuid.UUID]int32{}, map[uuid.UUID]int{}
	for _, r := range rows {
		reads := r.Job == jobRead || r.Job == jobReady
		if r.State == switchWaiting {
			switch {
			case r.NotBefore != nil && r.NotBefore.After(now), r.ServerWaits, r.Job == jobSwitch && r.SwitchesHeld:
				continue
			case reads && reading[r.OldServerID] >= maxReading, !reads && changing[r.OldServerID] >= r.AtOnce:
				going = true
				continue
			}
			// All begin with the records: whoever cannot be reached there is not disturbed.
			if n, err := s.store.Queries().BeginSwitch(ctx, db.BeginSwitchParams{MoveID: r.MoveID, Step: stepRead, Now: &now}); err != nil || n == 0 {
				errs = append(errs, err)
				continue
			}
		}
		if going = true; reads {
			reading[r.OldServerID]++
		} else {
			changing[r.OldServerID]++
		}
		errs = append(errs, s.stepSwitch(ctx, r.MoveID))
	}
	return going, errors.Join(errs...)
}

// stepSwitch does with one switch what can be done now.
func (s *Service) stepSwitch(ctx context.Context, id uuid.UUID) error {
	for range maxSteps {
		q := s.store.Queries()
		w := &switching{s: s, now: s.cfg.Now()}
		var err error
		if w.sw, err = q.GetSwitch(ctx, id); err != nil || w.sw.State != switchRunning {
			return err
		}
		r, err := q.GetMove(ctx, id)
		if err != nil {
			return err
		}
		if w.m = r.Move; w.m.AccountID != nil {
			if w.a, err = q.GetHostingAccount(ctx, *w.m.AccountID); err != nil {
				return err
			}
		}
		goes, err := w.step(ctx)
		if err != nil || !goes {
			return err
		}
	}
	return nil
}

// step does the next thing, and reports whether there may be more to do at once.
func (w *switching) step(ctx context.Context) (goes bool, err error) {
	if w.sw.NotBefore != nil && w.sw.NotBefore.After(w.now) {
		return false, nil
	}
	if w.beforeOpen() {
		switch {
		case w.a.ID == uuid.Nil || w.a.RemovedAt != nil:
			return true, w.fail(ctx, "Its project was removed.")
		case w.sw.Cancelled:
			return true, w.fail(ctx, cancelledText)
		case w.sw.StepAt != nil && w.now.Sub(*w.sw.StepAt) > w.mostFor():
			return true, w.fail(ctx, "It took too long: the servers did not say what became of it.")
		}
	}
	if w.sw.Step == stepRead && !w.beforeOpen() && w.sw.StepAt != nil && w.now.Sub(*w.sw.StepAt) > stepLost {
		if w.sw.Job == jobLead {
			return true, w.next(ctx, stepLead) // with the records that were read before
		}
		return true, w.end(ctx, switchFailed, "The old server cannot be reached, so nothing was changed.")
	}
	switch w.sw.Step {
	case stepRead:
		return w.read(ctx)
	case stepShorten:
		return w.shorten(ctx)
	case stepChanges:
		return w.changes(ctx)
	case stepPause:
		return w.pause(ctx)
	case stepCopy:
		return w.lastCopy(ctx)
	case stepCheck:
		return w.check(ctx)
	case stepOpen:
		return w.open(ctx)
	case stepSettle, stepCloseSettle:
		return w.settle(ctx)
	case stepLead:
		return w.lead(ctx)
	case stepRecords:
		return w.records(ctx)
	case stepMail:
		return w.lastMail(ctx)
	case stepFree:
		return w.free(ctx)
	case stepClose:
		return w.closeAgain(ctx)
	case stepFreeBack:
		return w.freeBack(ctx)
	case stepRecordsBack:
		return w.recordsBack(ctx)
	}
	return false, fmt.Errorf("a switch is at %q, which is nothing", w.sw.Step)
}

const cancelledText = "Somebody cancelled it."

// beforeOpen reports whether it can still be given up without a trace.
func (w *switching) beforeOpen() bool {
	return w.sw.Job != jobBack && w.sw.Job != jobLead && slices.Contains([]string{stepRead, stepShorten, stepChanges, stepPause, stepCopy, stepCheck, stepOpen}, w.sw.Step)
}

func (w *switching) mostFor() time.Duration {
	switch w.sw.Step {
	case stepChanges:
		return stopTrying // its sites go on meanwhile
	case stepCopy:
		return copyLost
	}
	return stepLost
}

func (w *switching) next(ctx context.Context, step string) error {
	return w.s.store.Queries().SwitchStep(ctx, db.SwitchStepParams{MoveID: w.m.ID, Step: step, Now: &w.now})
}

// fail ends it before the project is open. If the old sites are paused, or may be, they go on
// first.
func (w *switching) fail(ctx context.Context, why string) error {
	if slices.Contains([]string{stepPause, stepCopy, stepCheck, stepOpen}, w.sw.Step) {
		return w.s.store.Queries().FailSwitch(ctx, db.FailSwitchParams{MoveID: w.m.ID, Step: stepFree, Problem: why, Now: &w.now})
	}
	return w.end(ctx, switchFailed, why)
}

// end ends it.
func (w *switching) end(ctx context.Context, state, problem string) error {
	held := false
	err := w.s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		if err := q.EndSwitch(ctx, db.EndSwitchParams{MoveID: w.m.ID, State: state, Problem: problem}); err != nil {
			return err
		}
		if w.sw.Job == jobRead {
			return nil
		}
		action := audit.ActionSwitchFailed
		if state == switchDone {
			action = map[string]string{jobReady: audit.ActionSwitchReady, jobSwitch: audit.ActionSwitchedOver, jobLead: audit.ActionSwitchLedAgain, jobBack: audit.ActionSwitchedBack}[w.sw.Job]
		}
		details := map[string]string{"account": w.m.AccountName, "project": w.a.Name}
		if problem != "" {
			details["problem"] = problem
		}
		if _, err := audit.Append(ctx, q, w.now, audit.Event{Action: action, ActorUserID: w.sw.WantedBy, TargetType: "move", TargetID: w.m.ID.String(), Details: details}); err != nil {
			return err
		}
		if w.sw.Job != jobSwitch || w.sw.Cancelled {
			return nil
		}
		var err error
		if state == switchDone {
			err = q.SwitchWorked(ctx, w.sw.OldServerID)
		} else {
			held, err = q.SwitchDidNotWork(ctx, w.sw.OldServerID)
		}
		if err != nil {
			return err
		}
		return w.s.tellOfBatch(ctx, tx, q, w.sw, held)
	})
	if err != nil {
		return err
	}
	w.s.wakeLooks()
	w.s.log.InfoContext(ctx, "a switch ended", "move", w.m.ID, "job", w.sw.Job, "state", state, "problem", problem, "others_wait_for_a_person", held)
	return nil
}

// over has our server do something on the old one, and returns what came of it, or nil while
// it goes on. Each step has one task.
func (w *switching) over(ctx context.Context, req *agentv1.StartOldTaskRequest) (*agentv1.ReadOldTaskResponse, error) {
	q := w.s.store.Queries()
	return w.ask(ctx, req, w.sw.Task, w.sw.AskedAt, func(at *time.Time) error {
		return q.AskedSwitchTask(ctx, db.AskedSwitchTaskParams{MoveID: w.m.ID, AskedAt: at})
	})
}

func (w *switching) ask(ctx context.Context, req *agentv1.StartOldTaskRequest, id uuid.UUID, asked *time.Time, note func(*time.Time) error) (*agentv1.ReadOldTaskResponse, error) {
	if asked != nil {
		resp, bad := w.s.ask(ctx, w.m.NodeID, &agentv1.AgentRequest{Body: &agentv1.AgentRequest_ReadOldTask{ReadOldTask: &agentv1.ReadOldTaskRequest{Id: id.String()}}})
		switch {
		case bad.GetCode() == agentv1.AgentError_CODE_NOT_FOUND:
			return nil, note(nil) // the agent began anew: ask again
		case !resp.GetReadOldTask().GetDone():
			return nil, nil
		}
		return resp.GetReadOldTask(), nil
	}
	from, err := w.s.oldAccount(ctx, w.m)
	if err != nil {
		return nil, err
	}
	if from == nil {
		return &agentv1.ReadOldTaskResponse{Done: true, Problem: oldServerForgotten}, nil
	}
	f := &cpmove.Manifest{}
	if err := unpack(w.m.Manifest, f); err != nil {
		return nil, err
	}
	req.Id, req.From, req.OldAddress = id.String(), from, f.Account.IP
	resp, bad := w.s.ask(ctx, w.m.NodeID, &agentv1.AgentRequest{Body: &agentv1.AgentRequest_StartOldTask{StartOldTask: req}})
	switch {
	case bad.GetCode() == agentv1.AgentError_CODE_UNSUPPORTED:
		return &agentv1.ReadOldTaskResponse{Done: true, Problem: oldAgent}, nil
	case bad != nil && bad.GetCode() != agentv1.AgentError_CODE_BUSY:
		return &agentv1.ReadOldTaskResponse{Done: true, Problem: bad.GetMessage()}, nil
	case resp.GetStartOldTask() == nil:
		return nil, nil // later
	}
	return nil, note(&w.now)
}

// again tries the same a little later, as it has to be done.
func (w *switching) again(ctx context.Context) error {
	at := w.now.Add(againAfter)
	return w.s.store.Queries().SwitchTaskAgain(ctx, db.SwitchTaskAgainParams{MoveID: w.m.ID, NotBefore: &at})
}

func (w *switching) tooLong() bool { return w.sw.StepAt != nil && w.now.Sub(*w.sw.StepAt) > stopTrying }

func pauseTask(last time.Duration, still bool, answer ...string) *agentv1.StartOldTaskRequest {
	return &agentv1.StartOldTaskRequest{Task: &agentv1.StartOldTaskRequest_Pause{Pause: &agentv1.PauseOldAccount{Seconds: uint32(last.Seconds()), Still: still, Answer: answer}}} //nolint:gosec // at most an hour
}

// read reads the records, as they may have changed since the last time.
func (w *switching) read(ctx context.Context) (bool, error) {
	q := w.s.store.Queries()
	f, err := w.s.facts(ctx, q, w.m)
	if err != nil {
		return false, err
	}
	ask := &agentv1.ReadOldZones{}
	for _, d := range f.manifest.Domains {
		if d.Kind != cpmove.DomainSub {
			ask.Domains = append(ask.Domains, d.Name)
		}
	}
	got, err := w.over(ctx, &agentv1.StartOldTaskRequest{Task: &agentv1.StartOldTaskRequest_ReadZones{ReadZones: ask}})
	if err != nil || got == nil {
		return false, err
	}
	if got.GetProblem() != "" {
		if w.sw.Job == jobLead {
			return true, w.next(ctx, stepLead) // with those that were read before
		}
		return true, w.end(ctx, switchFailed, sentence(got.GetProblem()))
	}
	z, err := readZones(got.GetResult())
	if err != nil {
		return true, errors.Join(err, w.end(ctx, switchFailed, "What the server read of the records cannot be read."))
	}
	if err := q.SwitchZones(ctx, db.SwitchZonesParams{MoveID: w.m.ID, Zones: got.GetResult(), Now: &w.now}); err != nil {
		return false, err
	}
	switch w.sw.Job {
	case jobRead:
		return true, w.end(ctx, switchDone, "")
	case jobReady:
		if len(oldserver.Short(z.changes(f))) == 0 {
			return true, w.ready(ctx, 0)
		}
		return true, w.next(ctx, stepShorten)
	case jobLead:
		return true, w.next(ctx, stepLead)
	case jobBack:
		return true, w.next(ctx, stepClose)
	}
	return true, w.next(ctx, stepChanges)
}

// ready writes down that others remember the records for a short time only, and from when on
// everybody has noticed.
func (w *switching) ready(ctx context.Context, longest time.Duration) error {
	noticed := w.now.Add(min(longest, longestNotice))
	if w.sw.ReadyAt != nil && w.sw.NoticedAt != nil && longest == 0 {
		noticed = *w.sw.NoticedAt // they were short already
	}
	if err := w.s.store.Queries().SwitchReady(ctx, db.SwitchReadyParams{MoveID: w.m.ID, Now: w.now, NoticedAt: noticed}); err != nil {
		return err
	}
	return w.end(ctx, switchDone, "")
}

// change changes records on the old server, and writes down which, for the way back.
func (w *switching) change(ctx context.Context, changes []oldserver.Change) (done bool, problems []string, trouble string, err error) {
	if len(changes) == 0 {
		return true, nil, "", nil
	}
	b, err := pack(changes)
	if err != nil {
		return false, nil, "", err
	}
	if w.sw.AskedAt == nil {
		// Before they are made: it may break off in the middle. One that was not made is not
		// undone either.
		var before []oldserver.Change
		if len(w.sw.Changes) > 0 {
			if err := unpack(w.sw.Changes, &before); err != nil {
				return false, nil, "", err
			}
		}
		for _, c := range changes {
			if !slices.ContainsFunc(before, func(o oldserver.Change) bool { return sameChange(o, c) }) {
				before = append(before, c)
			}
		}
		all, err := pack(before)
		if err == nil {
			err = w.s.store.Queries().SwitchChanged(ctx, db.SwitchChangedParams{MoveID: w.m.ID, Changes: all})
		}
		if err != nil {
			return false, nil, "", err
		}
	}
	got, err := w.over(ctx, &agentv1.StartOldTaskRequest{Task: &agentv1.StartOldTaskRequest_ChangeZones{ChangeZones: &agentv1.ChangeOldZones{Changes: b}}})
	if err != nil || got == nil {
		return false, nil, "", err
	}
	if len(got.GetResult()) > 0 {
		if err := unpack(got.GetResult(), &problems); err != nil {
			return false, nil, "", err
		}
	}
	return true, problems, got.GetProblem(), nil
}

func sentencesOf(all []string) []string {
	out := make([]string, 0, len(all))
	for _, s := range all {
		out = append(out, sentence(s))
	}
	return out
}

func (w *switching) notes(ctx context.Context, notes []string) error {
	if len(notes) == 0 {
		return nil
	}
	return w.s.store.Queries().SwitchNotes(ctx, db.SwitchNotesParams{MoveID: w.m.ID, Notes: sentencesOf(notes)})
}

// planned are the changes that a switch makes in the records, by what was read last.
func (w *switching) planned(ctx context.Context) ([]oldserver.Change, error) {
	f, err := w.s.facts(ctx, w.s.store.Queries(), w.m)
	if err != nil {
		return nil, err
	}
	z, err := readZones(w.sw.Zones)
	return z.changes(f), err
}

func (w *switching) shorten(ctx context.Context) (bool, error) {
	all, err := w.planned(ctx)
	if err != nil {
		return false, err
	}
	short := oldserver.Short(all)
	done, problems, trouble, err := w.change(ctx, short)
	if err != nil || !done {
		return false, err
	}
	if trouble != "" {
		return true, w.end(ctx, switchFailed, sentence(trouble))
	}
	if err := w.notes(ctx, problems); err != nil {
		return false, err
	}
	longest := int64(0)
	for _, c := range short {
		longest = max(longest, c.Before.TTL)
	}
	return true, w.ready(ctx, time.Duration(longest)*time.Second)
}

// fetch has what is new in the account fetched, and reports when that is done, or why it was
// not.
func (w *switching) fetch(ctx context.Context) (done bool, why string, err error) {
	if w.sw.AskedAt == nil {
		if w.m.State != stateMoved && (w.m.State != stateWaiting || !w.m.Again) {
			return false, "", nil // it is being fetched already: once that is over
		}
		return false, "", w.s.store.Tx(ctx, func(q *db.Queries) error {
			n, err := q.FetchNow(ctx, db.FetchNowParams{ID: w.m.ID, Now: w.now})
			if err != nil || n == 0 {
				return err
			}
			return q.AskedSwitchTask(ctx, db.AskedSwitchTaskParams{MoveID: w.m.ID, AskedAt: &w.now})
		})
	}
	switch {
	case w.m.State == stateWaiting:
		return true, "The old server could not be reached.", nil
	case w.m.State != stateMoved:
		return false, "", nil
	case w.m.Problem != "":
		return true, w.m.Problem, nil
	}
	return true, "", nil
}

// changes brings what is new, while the old sites go on, so that the pause is short.
func (w *switching) changes(ctx context.Context) (bool, error) {
	if w.sw.AskedAt == nil && w.m.State == stateMoved && w.m.Problem == "" && w.m.FetchedAt != nil && w.now.Sub(*w.m.FetchedAt) < justFetched {
		return true, w.changed(ctx)
	}
	done, why, err := w.fetch(ctx)
	switch {
	case err != nil || !done:
		return false, err
	case why != "":
		return true, w.fail(ctx, "What has changed on the old server could not be fetched. "+sentence(why))
	}
	return true, w.changed(ctx)
}

func (w *switching) changed(ctx context.Context) error {
	if err := w.s.store.Queries().SwitchKnownProblems(ctx, db.SwitchKnownProblemsParams{MoveID: w.m.ID, Problems: notFetched(w.m)}); err != nil {
		return err
	}
	return w.next(ctx, stepPause)
}

func (w *switching) pause(ctx context.Context) (bool, error) {
	f, err := w.s.facts(ctx, w.s.store.Queries(), w.m)
	if err != nil {
		return false, err
	}
	ask := pauseTask(pauseFor, false)
	ask.Hosts = f.hosts
	got, err := w.over(ctx, ask)
	if err != nil || got == nil {
		return false, err
	}
	if got.GetProblem() != "" {
		return true, w.fail(ctx, "The old site could not be paused. "+sentence(got.GetProblem()))
	}
	// Visitors have read it since our server began with it: it waits for what was under way.
	if err := w.s.store.Queries().SwitchPaused(ctx, db.SwitchPausedParams{MoveID: w.m.ID, Now: *w.sw.AskedAt, Until: w.sw.AskedAt.Add(pauseFor)}); err != nil {
		return false, err
	}
	return true, w.next(ctx, stepCopy)
}

func (w *switching) paused(ctx context.Context, until time.Time) error {
	return w.s.store.Queries().SwitchPaused(ctx, db.SwitchPausedParams{MoveID: w.m.ID, Now: w.now, Until: until})
}

const pauseOver = "The pause on the old server ended before the last copy was done, so somebody may have changed something there."

// hold makes the pause longer when it is time for that. It returns why the pause does not hold
// any more, or nothing.
func (w *switching) hold(ctx context.Context) (string, error) {
	if w.sw.PausedUntil == nil || !w.now.Before(*w.sw.PausedUntil) {
		return pauseOver, nil
	}
	if w.sw.RenewalAskedAt == nil && w.sw.PausedUntil.Sub(w.now) > pauseFor-renewAfter {
		return "", nil
	}
	q := w.s.store.Queries()
	f, err := w.s.facts(ctx, q, w.m)
	if err != nil {
		return "", err
	}
	req := pauseTask(pauseFor, true)
	req.Hosts = f.hosts
	got, err := w.ask(ctx, req, w.sw.Renewal, w.sw.RenewalAskedAt, func(at *time.Time) error {
		return q.AskedSwitchRenewal(ctx, db.AskedSwitchRenewalParams{MoveID: w.m.ID, AskedAt: at})
	})
	switch {
	case err != nil || got == nil:
		return "", err
	case got.GetProblem() == "":
		return "", w.paused(ctx, w.sw.RenewalAskedAt.Add(pauseFor))
	case got.GetTrouble() == agentv1.OldServerTrouble_OLD_SERVER_TROUBLE_AWAY:
		// Until the pause is over, it is tried again.
		return "", w.paused(ctx, *w.sw.PausedUntil)
	}
	return sentence(got.GetProblem()), nil
}

// lastCopy brings what is new since, while nobody writes over there.
func (w *switching) lastCopy(ctx context.Context) (bool, error) {
	if over, err := w.hold(ctx); err != nil || over != "" {
		if err == nil {
			err = w.fail(ctx, over)
		}
		return true, err
	}
	done, why, err := w.fetch(ctx)
	switch {
	case err != nil || !done:
		return false, err
	case why != "":
		return true, w.fail(ctx, "The last copy could not be made. "+sentence(why))
	}
	for _, p := range notFetched(w.m) {
		if !slices.Contains(w.sw.KnownProblems, p) {
			return true, w.fail(ctx, "The last copy is not whole: "+p+" did not come as it should. What was fetched says more.")
		}
	}
	return true, w.next(ctx, stepCheck)
}

// check looks once more whether the old sites are still paused, and whether those here
// answer.
func (w *switching) check(ctx context.Context) (bool, error) {
	q := w.s.store.Queries()
	if w.sw.AskedAt == nil {
		// The project was held for the copy. Its sites answer once our server has opened them
		// for us again.
		n, err := q.ProjectToCome(ctx, w.a.ID)
		if err != nil {
			return false, err
		}
		if n > 0 && w.sw.StepAt != nil && w.now.Sub(*w.sw.StepAt) < settleFor {
			over, err := w.hold(ctx)
			if err == nil && over != "" {
				err = w.fail(ctx, over)
			}
			return over != "", err
		}
	}
	f, err := w.s.facts(ctx, q, w.m)
	if err != nil {
		return false, err
	}
	var answer []string
	if w.a.SuspendedAt == nil { // otherwise its sites say that they are not available
		if answer, err = w.s.answered(ctx, q, w.m.ID); err != nil {
			return false, err
		}
	}
	ask := pauseTask(lastPause, true, answer...)
	ask.Hosts = f.hosts
	got, err := w.over(ctx, ask)
	if err != nil || got == nil {
		return false, err
	}
	if got.GetProblem() != "" {
		return true, w.fail(ctx, sentence(got.GetProblem()))
	}
	if err := w.paused(ctx, w.sw.AskedAt.Add(lastPause)); err != nil {
		return false, err
	}
	return true, w.next(ctx, stepOpen)
}

// open opens the project to visitors. From here on, what people do here is worth more than
// what is over there.
func (w *switching) open(ctx context.Context) (bool, error) {
	z, err := readZones(w.sw.Zones)
	if err != nil {
		return false, err
	}
	f, err := w.s.facts(ctx, w.s.store.Queries(), w.m)
	if err != nil {
		return false, err
	}
	over := ""
	err = w.s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		a, err := q.LockHostingAccount(ctx, *w.m.AccountID)
		if err != nil {
			return err
		}
		m, err := lockMove(ctx, q, w.m.ID)
		if err != nil {
			return err
		}
		sw, err := q.LockSwitch(ctx, w.m.ID)
		if err != nil {
			return err
		}
		switch {
		case sw.State != switchRunning || sw.Step != stepOpen:
			return errNothing
		case sw.Cancelled:
			over = cancelledText
		case a.RemovedAt != nil || m.State != stateMoved || !a.Arriving:
			over = "Somebody did something else with the project meanwhile."
		case sw.PausedUntil == nil || sw.PausedUntil.Sub(w.now) < renewAfter:
			over = pauseOver
		}
		if over != "" {
			return errNothing
		}
		if err := w.s.cfg.Projects.EndArriving(ctx, tx, q, a.ID); err != nil {
			return err
		}
		if err := w.s.cfg.Projects.GoLive(ctx, tx, q, hosting.Landed{Project: a, Sites: m.Sites, Jobs: m.Jobs}, sw.WantedBy, nil); err != nil {
			return err
		}
		if err := w.s.cfg.Projects.LeadFrom(ctx, tx, q, a.ID, addressesOf(f.manifest.Account.IP, z.Names), z.mailThere(f)); err != nil {
			return err
		}
		if err := errors.Join(q.MoveSwitched(ctx, db.MoveSwitchedParams{ID: m.ID, Now: &w.now}), q.SwitchHere(ctx, db.SwitchHereParams{MoveID: m.ID, Now: &w.now})); err != nil {
			return err
		}
		return q.SwitchStep(ctx, db.SwitchStepParams{MoveID: m.ID, Step: stepSettle, Now: &w.now})
	})
	switch {
	case over != "":
		return true, w.fail(ctx, over)
	case errors.Is(err, errNothing):
		return false, nil
	}
	return err == nil, err
}

// errNothing ends a transaction in which nothing is to be done.
var errNothing = errors.New("nothing is to be done")

// settle waits until our server has heard of the project's changes.
func (w *switching) settle(ctx context.Context) (bool, error) {
	n, err := w.s.store.Queries().ProjectToCome(ctx, w.a.ID)
	if err != nil {
		return false, err
	}
	if n > 0 && w.sw.StepAt != nil && w.now.Sub(*w.sw.StepAt) < settleFor {
		return false, nil
	}
	if w.sw.Step == stepCloseSettle {
		return true, w.next(ctx, stepFreeBack)
	}
	return true, w.next(ctx, stepLead)
}

// lead has the old server lead visitors and mail on. It does not give up until it could at
// least reach it: the old sites have to stay closed.
func (w *switching) lead(ctx context.Context) (bool, error) {
	f, err := w.s.facts(ctx, w.s.store.Queries(), w.m)
	if err != nil {
		return false, err
	}
	got, err := w.over(ctx, &agentv1.StartOldTaskRequest{Hosts: f.hosts, Task: &agentv1.StartOldTaskRequest_Lead{Lead: &agentv1.LeadOldAccount{To: f.to().String(), MailDomains: f.led}}})
	if err != nil || got == nil {
		return false, err
	}
	if got.GetProblem() != "" {
		if !w.tooLong() {
			return false, w.again(ctx)
		}
		return true, errors.Join(w.notes(ctx, []string{got.GetProblem()}), w.next(ctx, stepRecords))
	}
	var led oldserver.Led
	if err := unpack(got.GetResult(), &led); err != nil {
		return false, err
	}
	if err := w.notes(ctx, led.Problems); err != nil {
		return false, err
	}
	p := db.SwitchLedParams{MoveID: w.m.ID, Led: got.GetResult()}
	if led.Web != "" {
		p.UnpausedAt = &w.now
	}
	if err := w.s.store.Queries().SwitchLed(ctx, p); err != nil {
		return false, err
	}
	return true, w.next(ctx, stepRecords)
}

// records has the records on the old server lead here.
func (w *switching) records(ctx context.Context) (bool, error) {
	all, err := w.planned(ctx)
	if err != nil {
		return false, err
	}
	done, problems, trouble, err := w.change(ctx, all)
	if err != nil || !done {
		return false, err
	}
	if trouble != "" {
		if w.now.Sub(*cmp.Or(w.sw.StepAt, &w.now)) < stepLost {
			return false, w.again(ctx)
		}
		problems = append(problems, "The records on the old server were not changed: "+trouble)
	}
	if err := w.notes(ctx, problems); err != nil {
		return false, err
	}
	return true, w.next(ctx, stepMail)
}

// lastMail fetches what came to the old server between the last copy and now. The project is
// live: what comes is added.
func (w *switching) lastMail(ctx context.Context) (bool, error) {
	_, asked, err := w.s.readOrder(w.m)
	if err != nil || len(asked.GetMailboxes()) == 0 {
		return true, errors.Join(err, w.finish(ctx))
	}
	give := func(why string) (bool, error) {
		return true, errors.Join(w.notes(ctx, []string{"Mail that came to the old server in the last minutes may still be there: " + why}), w.finish(ctx))
	}
	if w.sw.AskedAt == nil {
		from, err := w.s.oldAccount(ctx, w.m)
		if err != nil {
			return false, err
		}
		if from == nil {
			return give(oldServerForgotten)
		}
		req := &agentv1.StartMoveRequest{Id: w.sw.Task.String(), Account: w.a.Name, From: from, Again: true, MailOnly: true}
		for _, b := range asked.GetMailboxes() {
			req.Mailboxes = append(req.Mailboxes, &agentv1.MoveMailbox{Name: b.GetName(), To: b.GetTo(), Address: b.GetAddress()})
		}
		resp, bad := w.s.ask(ctx, w.m.NodeID, &agentv1.AgentRequest{Body: &agentv1.AgentRequest_StartMove{StartMove: req}})
		switch {
		case bad != nil && bad.GetCode() != agentv1.AgentError_CODE_BUSY, w.now.Sub(*cmp.Or(w.sw.StepAt, &w.now)) > stepLost:
			return give(cmp.Or(bad.GetMessage(), "the server did not answer"))
		case resp.GetStartMove() == nil:
			return false, nil
		}
		return false, w.s.store.Queries().AskedSwitchTask(ctx, db.AskedSwitchTaskParams{MoveID: w.m.ID, AskedAt: &w.now})
	}
	resp, bad := w.s.ask(ctx, w.m.NodeID, &agentv1.AgentRequest{Body: &agentv1.AgentRequest_ReadMove{ReadMove: &agentv1.ReadMoveRequest{Id: w.sw.Task.String(), Account: w.a.Name}}})
	got := resp.GetReadMove().GetResult()
	switch {
	case bad.GetCode() == agentv1.AgentError_CODE_NOT_FOUND:
		return false, w.s.store.Queries().AskedSwitchTask(ctx, db.AskedSwitchTaskParams{MoveID: w.m.ID})
	case got == nil && w.now.Sub(*w.sw.AskedAt) > copyLost:
		return give("the server did not say what became of it")
	case got == nil:
		return false, nil
	case got.GetProblem() != "":
		return give(got.GetProblem())
	}
	var notes []string
	for _, b := range got.GetMailboxes() {
		if b.GetProblem() != "" {
			notes = append(notes, "Mail that came to "+b.GetAddress()+" on the old server in the last minutes may still be there. "+b.GetProblem())
		}
	}
	return true, errors.Join(w.notes(ctx, notes), w.finish(ctx))
}

const notLed = "The project is open here, and the old server does not lead visitors on: its sites still show that they are moving. Try again, or go back."

// finish is the end of a switch whose project is open.
func (w *switching) finish(ctx context.Context) error {
	sw, err := w.s.store.Queries().GetSwitch(ctx, w.m.ID)
	if err != nil {
		return err
	}
	f, err := w.s.facts(ctx, w.s.store.Queries(), w.m)
	if err != nil {
		return err
	}
	if len(f.hosts) > 0 && !webLed(sw.Led) {
		return w.end(ctx, switchFailed, notLed)
	}
	return w.end(ctx, switchDone, "")
}

func webLed(b []byte) bool {
	var led oldserver.Led
	return len(b) > 0 && unpack(b, &led) == nil && led.Web != ""
}

// free has the old site go on after something went wrong. That has to be done: its jobs are
// stopped, too, and would stay so.
func (w *switching) free(ctx context.Context) (bool, error) {
	got, err := w.over(ctx, &agentv1.StartOldTaskRequest{Task: &agentv1.StartOldTaskRequest_Free{Free: &agentv1.FreeOldAccount{}}})
	switch {
	case err != nil || got == nil:
		return false, err
	case got.GetProblem() == "":
		return true, w.end(ctx, switchFailed, w.sw.Problem)
	case !w.tooLong():
		return false, w.again(ctx)
	}
	return true, w.end(ctx, switchFailed, w.sw.Problem+" The old server's sites are back by themselves. Its jobs are not: take the words #innkeeper# out of the account's crontab there.")
}

// closeAgain closes the project here, before the old site opens.
func (w *switching) closeAgain(ctx context.Context) (bool, error) {
	err := w.s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		if w.m.AccountID == nil {
			return errNothing
		}
		a, err := q.LockHostingAccount(ctx, *w.m.AccountID)
		if err != nil {
			return err
		}
		m, err := lockMove(ctx, q, w.m.ID)
		if err != nil {
			return err
		}
		if a.RemovedAt == nil {
			if err := w.s.cfg.Projects.CloseAgain(ctx, tx, q, hosting.Landed{Project: a, Sites: m.Sites, Jobs: m.Jobs}, w.sw.WantedBy, nil); err != nil {
				return err
			}
		}
		if err := errors.Join(q.MoveBack(ctx, m.ID), q.SwitchBack(ctx, db.SwitchBackParams{MoveID: m.ID, Now: &w.now})); err != nil {
			return err
		}
		return q.SwitchStep(ctx, db.SwitchStepParams{MoveID: m.ID, Step: stepCloseSettle, Now: &w.now})
	})
	if errors.Is(err, errNothing) {
		return true, w.next(ctx, stepFreeBack)
	}
	return err == nil, err
}

// freeBack has the old server serve the account itself again.
func (w *switching) freeBack(ctx context.Context) (bool, error) {
	got, err := w.over(ctx, &agentv1.StartOldTaskRequest{Task: &agentv1.StartOldTaskRequest_Free{Free: &agentv1.FreeOldAccount{Led: w.sw.Led}}})
	switch {
	case err != nil || got == nil:
		return false, err
	case got.GetProblem() != "" && !w.tooLong():
		return false, w.again(ctx)
	case got.GetProblem() != "":
		return true, w.end(ctx, switchFailed, "The project is closed here, and the old server could not be told to serve the account again. "+sentence(got.GetProblem()))
	}
	return true, errors.Join(w.s.store.Queries().SwitchFreed(ctx, w.m.ID), w.next(ctx, stepRecordsBack))
}

// recordsBack makes the records what they were.
func (w *switching) recordsBack(ctx context.Context) (bool, error) {
	var made []oldserver.Change
	if len(w.sw.Changes) > 0 {
		if err := unpack(w.sw.Changes, &made); err != nil {
			return false, err
		}
	}
	back := make([]oldserver.Change, 0, len(made))
	for _, c := range slices.Backward(made) {
		back = append(back, c.Back())
	}
	if len(back) == 0 {
		return true, w.end(ctx, switchDone, "")
	}
	b, err := pack(back)
	if err != nil {
		return false, err
	}
	got, err := w.over(ctx, &agentv1.StartOldTaskRequest{Task: &agentv1.StartOldTaskRequest_ChangeZones{ChangeZones: &agentv1.ChangeOldZones{Changes: b}}})
	switch {
	case err != nil || got == nil:
		return false, err
	case got.GetProblem() != "" && !w.tooLong():
		return false, w.again(ctx)
	case got.GetProblem() != "":
		return true, w.end(ctx, switchFailed, "The old server serves the account again, and the records there still lead here. "+sentence(got.GetProblem()))
	}
	var problems []string
	if len(got.GetResult()) > 0 {
		if err := unpack(got.GetResult(), &problems); err != nil {
			return false, err
		}
	}
	return true, errors.Join(w.notes(ctx, problems), w.s.store.Queries().SwitchRecordsBack(ctx, w.m.ID), w.end(ctx, switchDone, ""))
}
