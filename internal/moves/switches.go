// SPDX-License-Identifier: AGPL-3.0-only

package moves

import (
	"context"
	"fmt"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/durationpb"

	movesv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/moves/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/hosting"
	"github.com/yacineoualid/innkeeper/internal/migrate/comparison"
	"github.com/yacineoualid/innkeeper/internal/migrate/oldserver"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// switches implements movesv1connect.SwitchServiceHandler (ADR-0064). The steps are in
// switchsteps.go.
type switches struct{ *Service }

const (
	// longAgo is after how long somebody is told that an account was not fetched lately.
	longAgo = 3 * 24 * time.Hour
	// latestSwitch is how far ahead a time may be.
	latestSwitch = 60 * 24 * time.Hour
)

var switchJobs = map[string]movesv1.SwitchJob{
	jobRead: movesv1.SwitchJob_SWITCH_JOB_READ, jobReady: movesv1.SwitchJob_SWITCH_JOB_READY, jobSwitch: movesv1.SwitchJob_SWITCH_JOB_SWITCH,
	jobLead: movesv1.SwitchJob_SWITCH_JOB_LEAD, jobBack: movesv1.SwitchJob_SWITCH_JOB_BACK,
}

var switchStates = map[string]movesv1.SwitchState{
	switchWaiting: movesv1.SwitchState_SWITCH_STATE_WAITING, switchRunning: movesv1.SwitchState_SWITCH_STATE_RUNNING,
	switchDone: movesv1.SwitchState_SWITCH_STATE_DONE, switchFailed: movesv1.SwitchState_SWITCH_STATE_FAILED,
}

var switchSteps = map[string]movesv1.SwitchStep{
	stepRead: movesv1.SwitchStep_SWITCH_STEP_READ, stepShorten: movesv1.SwitchStep_SWITCH_STEP_SHORTEN, stepChanges: movesv1.SwitchStep_SWITCH_STEP_CHANGES,
	stepPause: movesv1.SwitchStep_SWITCH_STEP_PAUSE, stepCopy: movesv1.SwitchStep_SWITCH_STEP_LAST_COPY, stepCheck: movesv1.SwitchStep_SWITCH_STEP_CHECK,
	stepOpen: movesv1.SwitchStep_SWITCH_STEP_OPEN, stepSettle: movesv1.SwitchStep_SWITCH_STEP_OPEN, stepLead: movesv1.SwitchStep_SWITCH_STEP_LEAD,
	stepRecords: movesv1.SwitchStep_SWITCH_STEP_RECORDS, stepMail: movesv1.SwitchStep_SWITCH_STEP_LAST_MAIL, stepFree: movesv1.SwitchStep_SWITCH_STEP_FREE,
	stepClose: movesv1.SwitchStep_SWITCH_STEP_CLOSE, stepCloseSettle: movesv1.SwitchStep_SWITCH_STEP_CLOSE, stepFreeBack: movesv1.SwitchStep_SWITCH_STEP_FREE,
	stepRecordsBack: movesv1.SwitchStep_SWITCH_STEP_RECORDS_BACK,
}

func switchMessage(r db.ListSwitchesRow) *movesv1.Switch {
	m := &movesv1.Switch{
		Job: switchJobs[r.Job], State: switchStates[r.State], Step: switchSteps[r.Step], Problem: r.Problem, Notes: r.Notes, NotBefore: timeOf(r.NotBefore),
		Here: r.Here, Led: webLed(r.Led), SwitchedAt: timeOf(r.SwitchedAt), BackAt: timeOf(r.BackAt), ReadAt: timeOf(r.ZonesAt), ReadyAt: timeOf(r.ReadyAt), NoticedAt: timeOf(r.NoticedAt),
	}
	if r.PausedAt != nil && r.UnpausedAt != nil {
		m.Paused = durationpb.New(r.UnpausedAt.Sub(*r.PausedAt))
	}
	return m
}

// switchesOf puts how far their switches are into moves.
func (s *Service) switchesOf(ctx context.Context, moves ...*movesv1.Move) error {
	ids := make([]uuid.UUID, 0, len(moves))
	for _, m := range moves {
		if id, err := uuid.Parse(m.GetId()); err == nil {
			ids = append(ids, id)
		}
	}
	rows, err := s.store.Queries().ListSwitches(ctx, ids)
	if err != nil {
		return err
	}
	of := map[string]*movesv1.Switch{}
	for _, r := range rows {
		of[r.MoveID.String()] = switchMessage(r)
	}
	for _, m := range moves {
		m.Switch = of[m.GetId()]
	}
	return nil
}

func moveIDs(raw []string) ([]uuid.UUID, error) {
	if len(raw) == 0 || len(raw) > maxListed {
		return nil, connect.NewError(connect.CodeInvalidArgument, "choose the accounts, at most 1,000 at once")
	}
	ids := make([]uuid.UUID, 0, len(raw))
	for _, r := range raw {
		id, err := uuid.Parse(r)
		if err != nil {
			return nil, errNoMove
		}
		if !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	return ids, nil
}

func texts(ids []uuid.UUID) []string {
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		out = append(out, id.String())
	}
	return out
}

// GetSwitch implements movesv1connect.SwitchServiceHandler.
func (s switches) GetSwitch(ctx context.Context, req *movesv1.GetSwitchRequest) (*movesv1.GetSwitchResponse, error) {
	r, err := s.row(ctx, req.GetId())
	if err != nil {
		return nil, err
	}
	out, err := s.getSwitch(ctx, r)
	if err != nil {
		return nil, s.fail(ctx, "read a switch", err)
	}
	return out, nil
}

func (s switches) getSwitch(ctx context.Context, r db.GetMoveRow) (*movesv1.GetSwitchResponse, error) {
	q, m := s.store.Queries(), r.Move
	out := &movesv1.GetSwitchResponse{}
	rows, err := q.ListSwitches(ctx, []uuid.UUID{m.ID})
	if err != nil {
		return nil, err
	}
	if len(rows) > 0 {
		out.Switch = switchMessage(rows[0])
	}
	if m.AccountID == nil || m.OldServerID == nil || len(m.Manifest) == 0 {
		return out, nil
	}
	sites, err := q.LedSites(ctx, *m.AccountID)
	if err != nil {
		return nil, err
	}
	for _, one := range sites {
		out.Sites = append(out.Sites, &movesv1.SwitchSite{SiteId: one.ID.String(), Name: one.Name, LedAt: timeOf(one.LedAt)})
	}
	if out.GetSwitch() == nil || !out.GetSwitch().GetHere() {
		o, err := s.obstacles(ctx, q, m)
		if err != nil {
			return nil, err
		}
		for _, one := range o {
			out.Obstacles = append(out.Obstacles, &movesv1.SwitchObstacle{Kind: one.kind, Stops: one.stops, Text: one.text})
		}
	}
	a, err := q.GetHostingAccount(ctx, *m.AccountID)
	if err != nil {
		return nil, err
	}
	if a.CustomerID != nil {
		if out.CustomerName, err = q.OrganizationName(ctx, *a.CustomerID); err != nil {
			return nil, err
		}
	}
	if len(rows) == 0 {
		return out, nil
	}
	sw, err := q.GetSwitch(ctx, m.ID)
	if err != nil {
		return nil, err
	}
	z, err := readZones(sw.Zones)
	if err != nil {
		return nil, err
	}
	f, err := s.facts(ctx, q, m)
	if err != nil {
		return nil, err
	}
	changes := z.changes(f)
	if sw.Here && len(sw.Changes) > 0 {
		if err := unpack(sw.Changes, &changes); err != nil {
			return nil, err
		}
	}
	out.Records = recordMessages(changes)
	looks, err := readLooks(sw.Domains)
	if err != nil {
		return nil, err
	}
	out.Domains, out.LookedAt, out.LetterAt, out.LetterAgainAt = domainMessages(looks, f.mail), timeOf(sw.DomainsAt), timeOf(sw.LetterAt), timeOf(sw.LetterAgainAt)
	others, leaves := elsewhere(f, z, looks)
	out.LetterNeeded = sw.Here && len(others)+len(leaves) > 0
	if sw.ZonesAt != nil {
		for _, d := range f.manifest.Domains {
			if !slices.ContainsFunc(z.Zones, func(o oldserver.Zone) bool { return d.Name == o.Name || strings.HasSuffix(d.Name, "."+o.Name) }) {
				out.Elsewhere = append(out.Elsewhere, d.Name)
			}
		}
	}
	return out, nil
}

// recordMessages are changes for people: what a record was at first, and what it is in the end.
// That it is remembered for a shorter time says nothing to them.
func recordMessages(changes []oldserver.Change) []*movesv1.SwitchRecord {
	var out []*movesv1.SwitchRecord
	for _, c := range changes {
		m := &movesv1.SwitchRecord{}
		if c.Before != nil {
			m.Name, m.Type, m.Before = c.Before.Name, c.Before.Type, dataOf(c.Before)
		}
		if c.After != nil {
			m.Name, m.Type, m.After = c.After.Name, c.After.Type, dataOf(c.After)
		}
		if m.GetBefore() != m.GetAfter() {
			out = append(out, m)
		}
	}
	return out
}

// dataOf is what a record says. The pieces of a text belong together as they are.
func dataOf(r *oldserver.Record) string {
	if r.Type == "TXT" {
		return strings.Join(r.Data, "")
	}
	return strings.Join(r.Data, " ")
}

// obstacle is something that stands in the way of a switch, or that one wants to know before.
type obstacle struct {
	kind  movesv1.SwitchObstacleKind
	stops bool
	text  string
}

func (s *Service) obstacles(ctx context.Context, q *db.Queries, m db.Move) ([]obstacle, error) {
	var out []obstacle
	suspended := false
	add := func(kind movesv1.SwitchObstacleKind, stops bool, format string, args ...any) {
		out = append(out, obstacle{kind, stops, fmt.Sprintf(format, args...)})
	}
	if m.AccountID != nil {
		a, err := q.GetHostingAccount(ctx, *m.AccountID)
		if err != nil {
			return nil, err
		}
		if suspended = a.SuspendedAt != nil; suspended {
			add(movesv1.SwitchObstacleKind_SWITCH_OBSTACLE_KIND_SUSPENDED, false, "The project is suspended. After the switch, its sites say so here, and open once it goes on.")
		}
	}
	addresses, err := hosting.AddressesOf(ctx, q, m.NodeID)
	if err != nil {
		return nil, err
	}
	if len(addresses) == 0 {
		add(movesv1.SwitchObstacleKind_SWITCH_OBSTACLE_KIND_NO_ADDRESS, true, "Nobody knows at which address the internet reaches this server. Enter it in Settings, at “This server's addresses”.")
	}
	sw, err := q.GetSwitch(ctx, m.ID)
	if err != nil && !store.IsNotFound(err) {
		return nil, err
	}
	if sw.BackAt != nil && !sw.Here {
		add(movesv1.SwitchObstacleKind_SWITCH_OBSTACLE_KIND_WAS_LIVE, true, "The project was live here until %s. What was written here since would be overwritten.", s.when(*sw.BackAt))
	}
	rows, err := q.ListComparisons(ctx, []uuid.UUID{m.ID})
	if err != nil {
		return nil, err
	}
	switch {
	case suspended && (len(rows) == 0 || rows[0].EndedAt == nil):
		// Its sites are closed, so there is nothing to compare.
	case len(rows) == 0 || rows[0].EndedAt == nil:
		add(movesv1.SwitchObstacleKind_SWITCH_OBSTACLE_KIND_NOT_COMPARED, false, "Nobody has compared the sites here with those of the old server.")
	case comparison.Word(rows[0].Word) == comparison.Worse && rows[0].AcceptedAt == nil:
		add(movesv1.SwitchObstacleKind_SWITCH_OBSTACLE_KIND_WORSE, true, "A site is worse here than on the old server. Look at the comparison, and accept it if it is all right.")
	}
	if len(rows) > 0 && rows[0].EndedAt != nil {
		names, err := s.withoutCertificate(ctx, q, m.ID)
		if err != nil {
			return nil, err
		}
		if len(names) > 0 {
			add(movesv1.SwitchObstacleKind_SWITCH_OBSTACLE_KIND_NO_CERTIFICATE, false, "There is no certificate here yet for %s. It comes with the first visitor after the switch.", some(names))
		}
	}
	if missing := notFetched(m); len(missing) > 0 || m.Problem != "" {
		text := "Something did not come as it should when the account was fetched last: " + strings.Join(missing[:min(len(missing), 5)], ", ") + "."
		if len(missing) == 0 {
			text = "The account could not be fetched the last time. " + sentence(m.Problem)
		}
		add(movesv1.SwitchObstacleKind_SWITCH_OBSTACLE_KIND_NOT_FETCHED, false, "%s", text)
	}
	if m.FetchedAt != nil && s.cfg.Now().Sub(*m.FetchedAt) > longAgo {
		add(movesv1.SwitchObstacleKind_SWITCH_OBSTACLE_KIND_LONG_AGO, false, "What has changed on the old server was not fetched since %s. The switch does so, and takes longer then.", s.when(*m.FetchedAt))
	}
	return out, nil
}

func (s *Service) when(t time.Time) string {
	return t.In(s.cfg.Location).Format("2 January, 15:04")
}

func (s *Service) withoutCertificate(ctx context.Context, q *db.Queries, move uuid.UUID) ([]string, error) {
	b, err := q.ComparisonResult(ctx, move)
	if store.IsNotFound(err) || err == nil && b == nil {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var r comparison.Result
	if err := unpack(b, &r); err != nil {
		return nil, fmt.Errorf("read a comparison: %w", err)
	}
	var out []string
	for _, one := range r.Sites {
		if one.NoCertificate {
			out = append(out, one.Host)
		}
	}
	return out, nil
}

// want writes down what somebody wants for accounts, each in a transaction of its own. may says
// why one cannot have it, or nothing.
func (s switches) want(ctx context.Context, ids []uuid.UUID, job string, notBefore *time.Time, may func(ctx context.Context, q *db.Queries, m db.Move, sw db.Switch) (string, error)) (began []uuid.UUID, held []*movesv1.SwitchHeld, err error) {
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	ip, now := auth.PeerAddr(ctx), s.cfg.Now()
	for _, id := range ids {
		why := ""
		err := s.store.Tx(ctx, func(q *db.Queries) error {
			m, err := lockMove(ctx, q, id)
			if err != nil {
				return err
			}
			if m.OldServerID == nil || m.OldUser == "" {
				why = "It does not come from a running server, or that was forgotten."
				return nil
			}
			sw, err := q.GetSwitch(ctx, id)
			if err != nil && !store.IsNotFound(err) {
				return err
			}
			if sw.State == switchRunning {
				why = "It is being switched over just now."
				return nil
			}
			if why, err = may(ctx, q, m, sw); err != nil || why != "" {
				return err
			}
			n, err := q.WantSwitch(ctx, db.WantSwitchParams{MoveID: id, OldServerID: *m.OldServerID, Job: job, WantedBy: &p.UserID, Now: now, NotBefore: notBefore})
			if err != nil || n == 0 {
				why = "It waits for its switch already."
				return err
			}
			if job == jobRead {
				return nil
			}
			details := map[string]string{"account": m.AccountName, "what": job}
			if notBefore != nil {
				details["not_before"] = notBefore.UTC().Format(time.RFC3339)
			}
			_, err = audit.Append(ctx, q, now, audit.Event{Action: audit.ActionSwitchWanted, ActorUserID: &p.UserID, ActorIP: &ip, TargetType: "move", TargetID: id.String(), Details: details})
			return err
		})
		if err != nil {
			return nil, nil, s.fail(ctx, "note what is wanted for an account", err)
		}
		if why != "" {
			held = append(held, &movesv1.SwitchHeld{Id: id.String(), Why: why})
		} else {
			began = append(began, id)
		}
	}
	s.Wake()
	return began, held, nil
}

const notHere = "The account is not here whole yet, or its project is live already."

// arrived reports whether a project is here, and waits for its switch.
func arrived(m db.Move) bool {
	return m.State == stateMoved || m.Again && (m.State == stateWaiting || m.State == stateLooking || m.State == stateLooked || m.State == stateMoving)
}

// ReadRecords implements movesv1connect.SwitchServiceHandler.
func (s switches) ReadRecords(ctx context.Context, req *movesv1.ReadRecordsRequest) (*movesv1.ReadRecordsResponse, error) {
	ids, err := moveIDs(req.GetIds())
	if err != nil {
		return nil, err
	}
	began, _, err := s.want(ctx, ids, jobRead, nil, func(_ context.Context, _ *db.Queries, m db.Move, _ db.Switch) (string, error) {
		if !arrived(m) {
			return notHere, nil
		}
		return "", nil
	})
	if err != nil {
		return nil, err
	}
	return &movesv1.ReadRecordsResponse{Ids: texts(began)}, nil
}

// GetReady implements movesv1connect.SwitchServiceHandler.
func (s switches) GetReady(ctx context.Context, req *movesv1.GetReadyRequest) (*movesv1.GetReadyResponse, error) {
	ids, err := moveIDs(req.GetIds())
	if err != nil {
		return nil, err
	}
	began, held, err := s.want(ctx, ids, jobReady, nil, func(_ context.Context, _ *db.Queries, m db.Move, _ db.Switch) (string, error) {
		if !arrived(m) {
			return notHere, nil
		}
		return "", nil
	})
	if err != nil {
		return nil, err
	}
	if len(began) == 0 && len(held) > 0 {
		return nil, connect.NewError(connect.CodeFailedPrecondition, lowered(held[0].GetWhy()))
	}
	return &movesv1.GetReadyResponse{Ids: texts(began)}, nil
}

func lowered(s string) string {
	if s == "" {
		return s
	}
	return strings.TrimSuffix(strings.ToLower(s[:1])+s[1:], ".")
}

// SwitchOver implements movesv1connect.SwitchServiceHandler.
func (s switches) SwitchOver(ctx context.Context, req *movesv1.SwitchOverRequest) (*movesv1.SwitchOverResponse, error) {
	ids, err := moveIDs(req.GetIds())
	if err != nil {
		return nil, err
	}
	var at *time.Time
	if req.GetNotBefore() != nil {
		t, now := req.GetNotBefore().AsTime(), s.cfg.Now()
		if !req.GetNotBefore().IsValid() || t.Before(now.Add(-time.Minute)) || t.After(now.Add(latestSwitch)) {
			return nil, connect.NewError(connect.CodeInvalidArgument, "choose a time within the next 60 days")
		}
		at = &t
	}
	began, held, err := s.want(ctx, ids, jobSwitch, at, func(ctx context.Context, q *db.Queries, m db.Move, sw db.Switch) (string, error) {
		if !arrived(m) || sw.Here {
			return notHere, nil
		}
		o, err := s.obstacles(ctx, q, m)
		if err != nil {
			return "", err
		}
		var why []string
		for _, one := range o {
			if one.stops && (one.kind != movesv1.SwitchObstacleKind_SWITCH_OBSTACLE_KIND_WAS_LIVE || !req.GetOverwrite()) {
				why = append(why, one.text)
			}
		}
		return strings.Join(why, " "), nil
	})
	if err != nil {
		return nil, err
	}
	return &movesv1.SwitchOverResponse{Ids: texts(began), Held: held}, nil
}

// CancelSwitches implements movesv1connect.SwitchServiceHandler.
func (s switches) CancelSwitches(ctx context.Context, req *movesv1.CancelSwitchesRequest) (*movesv1.CancelSwitchesResponse, error) {
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	ids, err := moveIDs(req.GetIds())
	if err != nil {
		return nil, err
	}
	var gone []uuid.UUID
	ip, now := auth.PeerAddr(ctx), s.cfg.Now()
	err = s.store.Tx(ctx, func(q *db.Queries) error {
		var err error
		if gone, err = q.CancelSwitches(ctx, ids); err != nil || len(gone) == 0 {
			return err
		}
		target := ""
		if len(gone) == 1 {
			target = gone[0].String()
		}
		_, err = audit.Append(ctx, q, now, audit.Event{
			Action: audit.ActionSwitchCancelled, ActorUserID: &p.UserID, ActorIP: &ip, TargetType: "move", TargetID: target, Details: map[string]string{"accounts": strconv.Itoa(len(gone))},
		})
		return err
	})
	if err != nil {
		return nil, s.fail(ctx, "cancel switches", err)
	}
	s.Wake()
	return &movesv1.CancelSwitchesResponse{Ids: texts(gone)}, nil
}

// LeadAgain implements movesv1connect.SwitchServiceHandler.
func (s switches) LeadAgain(ctx context.Context, req *movesv1.LeadAgainRequest) (*movesv1.LeadAgainResponse, error) {
	return &movesv1.LeadAgainResponse{}, s.whileHere(ctx, req.GetId(), jobLead)
}

// GoBack implements movesv1connect.SwitchServiceHandler.
func (s switches) GoBack(ctx context.Context, req *movesv1.GoBackRequest) (*movesv1.GoBackResponse, error) {
	return &movesv1.GoBackResponse{}, s.whileHere(ctx, req.GetId(), jobBack)
}

// whileHere wants something for an account that was switched over.
func (s switches) whileHere(ctx context.Context, raw, job string) error {
	ids, err := moveIDs([]string{raw})
	if err != nil {
		return err
	}
	_, held, err := s.want(ctx, ids, job, nil, func(_ context.Context, _ *db.Queries, m db.Move, sw db.Switch) (string, error) {
		// If going back broke off in the middle, the rest is still to be done.
		if !sw.Here && (job != jobBack || sw.Job != jobBack || sw.State != switchFailed) {
			return "The account was not switched over.", nil
		}
		if m.State != stateLive && m.State != stateMoved {
			return "Its project is not there any more.", nil
		}
		return "", nil
	})
	if err == nil && len(held) > 0 {
		err = connect.NewError(connect.CodeFailedPrecondition, lowered(held[0].GetWhy()))
	}
	return err
}

// GoOnWithSwitches implements movesv1connect.SwitchServiceHandler.
func (s switches) GoOnWithSwitches(ctx context.Context, req *movesv1.GoOnWithSwitchesRequest) (*movesv1.GoOnWithSwitchesResponse, error) {
	_, err := oldServers(s).change(ctx, req.GetOldServerId(), "go on with switches", func(_ pgx.Tx, q *db.Queries, o db.OldServer, p *auth.Principal, ip netip.Addr, now time.Time) error {
		n, err := q.GoOnWithSwitches(ctx, o.ID)
		if err == nil && n == 0 {
			err = precondition("nothing waits for this")
		}
		if err != nil {
			return err
		}
		return oldServers(s).event(ctx, q, o, audit.ActionSwitchesGoOn, p, ip, now, nil)
	})
	if err != nil {
		return nil, err
	}
	s.Wake()
	return &movesv1.GoOnWithSwitchesResponse{}, nil
}

// notSwitching refuses what cannot be done while an account is switched over, and takes back a
// switch that waits.
func notSwitching(ctx context.Context, q *db.Queries, move uuid.UUID) error {
	runs, err := q.SwitchOfMoveRuns(ctx, move)
	if err != nil {
		return err
	}
	if runs {
		return connect.NewError(connect.CodeFailedPrecondition, "the account is being switched over just now")
	}
	return q.DropWaitingSwitch(ctx, move)
}
