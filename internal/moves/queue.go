// SPDX-License-Identifier: AGPL-3.0-only

package moves

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/encoding/protojson"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	movesv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/moves/v1"
	"github.com/yacineoualid/innkeeper/internal/migrate/oldserver"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// Accounts of running servers wait in a queue for each server (ADR-0063, decisions 9 to
// 12). When its turn comes, an account is packed and looked into, becomes a project, and
// gets its data, all by itself. If somebody has to decide something, it waits for that
// with its list, and the next one goes on.

const (
	// tryAwayAfter is for how long nothing begins from a server that did not answer.
	tryAwayAfter = 5 * time.Minute
	// The nights in which changes are fetched begin and end at these hours.
	nightBegins, nightEnds = 1, 5
	oldServerForgotten     = "the server that it comes from was forgotten"
)

// noWay are the troubles for which the account can do nothing.
var noWay = map[agentv1.OldServerTrouble]string{
	agentv1.OldServerTrouble_OLD_SERVER_TROUBLE_AWAY: "away", agentv1.OldServerTrouble_OLD_SERVER_TROUBLE_OTHER: "other", agentv1.OldServerTrouble_OLD_SERVER_TROUBLE_NOT_LET_IN: "not_let_in",
}

// troubles are all of them, as the database has them.
var troubles = map[agentv1.OldServerTrouble]string{
	agentv1.OldServerTrouble_OLD_SERVER_TROUBLE_UNSPECIFIED: "",
	agentv1.OldServerTrouble_OLD_SERVER_TROUBLE_AWAY:        "away", agentv1.OldServerTrouble_OLD_SERVER_TROUBLE_OTHER: "other", agentv1.OldServerTrouble_OLD_SERVER_TROUBLE_NOT_LET_IN: "not_let_in",
	agentv1.OldServerTrouble_OLD_SERVER_TROUBLE_NO_PANEL: "no_panel", agentv1.OldServerTrouble_OLD_SERVER_TROUBLE_ELSE: "else",
}

const troubleNoRoom = "no_room"

// oldServerOf is an old server as the agent is told of it.
func oldServerOf(o db.OldServer) *agentv1.OldServer {
	return &agentv1.OldServer{
		Id: o.ID.String(), Host: o.Host, Port: uint32(o.Port), HostKey: o.HostKey, BytesPerSecond: uint64(o.MegabytesPerSecond) * 1_000_000, //nolint:gosec // checked by the table
	}
}

// oldAccount is the account that a move is for, as the agent is told of it; nil if the
// server was forgotten.
func (s *Service) oldAccount(ctx context.Context, m db.Move) (*agentv1.OldAccount, error) {
	if m.OldServerID == nil {
		return nil, nil
	}
	rows, err := s.store.Queries().ListOldServers(ctx, *m.OldServerID)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	return &agentv1.OldAccount{Server: oldServerOf(rows[0].OldServer), User: m.OldUser}, nil
}

// stepQueue looks at the servers from which something is to come, and begins what may
// begin. It reports whether something waits for its turn.
func (s *Service) stepQueue(ctx context.Context) (bool, error) {
	errs := []error{s.night(ctx)}
	rows, err := s.store.Queries().OldServersWithWork(ctx)
	if err != nil {
		return false, errors.Join(append(errs, err)...)
	}
	waits := false
	for _, r := range rows {
		o := r.OldServer
		if o.Look != nil {
			waits = true
			errs = append(errs, s.stepOldLook(ctx, o))
		}
		if r.Waiting == 0 || o.Paused || o.WaitUntil != nil && o.WaitUntil.After(s.cfg.Now()) {
			continue
		}
		waits = true
		for going := r.Going; going < o.AtOnce; going++ {
			began, err := s.beginNext(ctx, o)
			errs = append(errs, err)
			if err != nil || !began {
				break
			}
		}
	}
	return waits, errors.Join(errs...)
}

// night queues what has changed, for the servers for which somebody wants that.
func (s *Service) night(ctx context.Context) error {
	now := s.cfg.Now().In(s.cfg.Location)
	if now.Hour() < nightBegins || now.Hour() >= nightEnds {
		return nil
	}
	since := time.Date(now.Year(), now.Month(), now.Day(), nightBegins, 0, 0, 0, s.cfg.Location)
	return s.store.Tx(ctx, func(q *db.Queries) error {
		ids, err := q.OldServersOfNight(ctx, db.OldServersOfNightParams{Now: &now, Since: &since})
		if err != nil {
			return err
		}
		for _, id := range ids {
			if _, err := q.QueueChanges(ctx, db.QueueChangesParams{OldServerID: &id, Everyone: true, Before: since}); err != nil {
				return err
			}
		}
		return nil
	})
}

// beginNext begins with the next account of a server, if there is room for it.
func (s *Service) beginNext(ctx context.Context, o db.OldServer) (bool, error) {
	// Our server says how much room there is, which takes a moment. Until the row is
	// locked, somebody may take the account out of the queue.
	next, err := s.store.Queries().NextOldMove(ctx, &o.ID)
	if store.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if next.AccountID == nil {
		if short, err := s.noRoomFor(ctx, o, next); err != nil || short != "" {
			if err == nil {
				err = s.store.Queries().OldServerTrouble(ctx, db.OldServerTroubleParams{ID: o.ID, Problem: short, Trouble: troubleNoRoom, Paused: true})
			}
			return false, err
		}
	}
	return true, s.store.Queries().BeginOldLook(ctx, db.BeginOldLookParams{ID: next.ID, Now: s.cfg.Now()})
}

// room is how much of a disk projects may still take: its last part is the server's
// (internal/agent/quota has the same).
func room(d *agentv1.ReadDiskSpaceResponse) uint64 {
	reserve := min(max(d.GetSizeBytes()/20, 2<<30), 20<<30)
	return d.GetFreeBytes() - min(d.GetFreeBytes(), reserve)
}

// noRoomFor is why an account has no room here, as sentences. Those that are on their way
// may not have taken theirs yet.
func (s *Service) noRoomFor(ctx context.Context, o db.OldServer, next db.Move) (string, error) {
	l, err := readList(o)
	if err != nil {
		return "", err
	}
	resp, _ := s.ask(ctx, o.NodeID, &agentv1.AgentRequest{Body: &agentv1.AgentRequest_ReadDiskSpace{ReadDiskSpace: &agentv1.ReadDiskSpaceRequest{}}})
	if resp.GetReadDiskSpace() == nil {
		return "", nil // it does not say. The agent itself looks again before it copies
	}
	rows, err := s.store.Queries().OldServerMoves(ctx, &o.ID)
	if err != nil {
		return "", err
	}
	free, needs := room(resp.GetReadDiskSpace()), uint64(0)
	for _, a := range l.Accounts {
		i := slices.IndexFunc(rows, func(r db.OldServerMovesRow) bool { return r.OldUser == a.User })
		if a.User == next.OldUser || i >= 0 && !rows[i].Again && (rows[i].State == stateLooking || rows[i].State == stateLooked && rows[i].ByItself || rows[i].State == stateMoving) {
			needs += uint64(max(a.Bytes, 0)) //nolint:gosec // not negative
		}
	}
	if needs <= free {
		return "", nil
	}
	return fmt.Sprintf("There is no room for %s: with what is on its way, %s are needed, and %s are free for projects. Make room, or take accounts out of the queue. Then let it go on.", next.OldUser, size(needs), size(free)), nil
}

func size(n uint64) string {
	if n >= 10<<30 {
		return fmt.Sprintf("%d GB", (n+1<<30-1)>>30)
	}
	return fmt.Sprintf("%d MB", (n+1<<20-1)>>20)
}

// waitAgain puts an account back into the queue, as its server cannot be reached.
func (s *Service) waitAgain(ctx context.Context, m db.Move, trouble agentv1.OldServerTrouble, problem string) error {
	until := s.cfg.Now().Add(tryAwayAfter)
	return s.store.Tx(ctx, func(q *db.Queries) error {
		if err := q.WaitAgain(ctx, db.WaitAgainParams{ID: m.ID, Attempt: m.Attempt}); err != nil {
			return err
		}
		p := db.OldServerTroubleParams{ID: *m.OldServerID, Problem: sentence(problem), Trouble: noWay[trouble]}
		if p.Paused = trouble != agentv1.OldServerTrouble_OLD_SERVER_TROUBLE_AWAY; !p.Paused {
			p.WaitUntil = &until
		}
		return q.OldServerTrouble(ctx, p)
	})
}

// stepBegin goes on with an account whose archive is here: it becomes a project, or its
// project gets what has changed.
func (s *Service) stepBegin(ctx context.Context, m db.Move) error {
	if m.AccountID != nil {
		return s.keepUp(ctx, m)
	}
	wait := func(why string) error {
		return s.store.Queries().WaitForPerson(ctx, db.WaitForPersonParams{ID: m.ID, Problem: sentence(why)})
	}
	if m.CreatedBy == nil {
		return wait("whoever put it into the queue is not here any more")
	}
	chose := &movesv1.MoveChoices{}
	if err := protojson.Unmarshal(m.Choices, chose); err != nil {
		return err
	}
	undecided, name := false, ""
	err := s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		locked, err := lockMove(ctx, q, m.ID)
		if err != nil || locked.State != stateLooked || !locked.ByItself {
			return err
		}
		c, err := choices(chose)
		if err != nil {
			return err
		}
		a, err := s.archived(locked)
		if err != nil {
			return err
		}
		what, err := s.plan(ctx, q, locked.NodeID, a, c, nil)
		if err != nil {
			return err
		}
		if undecided = what.Undecided(); undecided {
			return nil
		}
		landed, err := s.begin(ctx, tx, q, locked, c, what, *locked.CreatedBy, netip.Addr{}, s.cfg.Now())
		name = landed.Project.Name
		return err
	})
	var known *connect.Error
	switch {
	case undecided:
		return wait("")
	case errors.As(err, &known) && known.Code() != connect.CodeInternal:
		return wait(known.Message())
	case errors.Is(err, errNoMove):
		return nil
	case err != nil:
		// Not again every two seconds.
		return errors.Join(err, wait("something went wrong: the control plane's log says what"))
	}
	s.log.InfoContext(ctx, "an account of an old server is moved here", "move", m.ID, "project", name)
	return nil
}

// nextOrder is what a server does the next time, after it did all of an order: passwords
// that it found are known, and answers to mail are the project's own by now.
func (s *Service) nextOrder(m db.Move, got *agentv1.MoveResult) ([]byte, error) {
	o, req, err := s.readOrder(m)
	if err != nil {
		return nil, err
	}
	found := map[string]string{}
	for _, p := range got.GetPasswords() {
		found[p.GetUser()] = p.GetVerifier()
	}
	req.Passwords = slices.DeleteFunc(req.GetPasswords(), func(p *agentv1.MovePassword) bool { return found[p.GetUser()] != "" })
	for _, n := range req.GetNames() {
		if n.GetUser() {
			n.Verifier = cmp.Or(n.GetVerifier(), found[n.GetFrom()])
		}
	}
	for _, b := range req.GetMailboxes() {
		b.Rules = ""
	}
	return s.sealOrder(m.ID, o, req)
}

// deletePacked has a server delete what it fetched of an account that nobody wants any
// more. If it does not hear of that, it does so when the old server is forgotten.
func (s *Service) deletePacked(ctx context.Context, m db.Move) {
	if m.OldUser == "" {
		return
	}
	from, err := s.oldAccount(ctx, m)
	if err != nil || from == nil {
		return
	}
	if _, bad := s.ask(ctx, m.NodeID, &agentv1.AgentRequest{Body: &agentv1.AgentRequest_DeleteArrival{DeleteArrival: &agentv1.DeleteArrivalRequest{From: from}}}); bad != nil {
		s.log.WarnContext(ctx, "what was fetched of an account could not be deleted", "move", m.ID, "error", bad.GetMessage())
	}
}

// stepOldLook asks our server for what an old one has.
func (s *Service) stepOldLook(ctx context.Context, o db.OldServer) error {
	q := s.store.Queries()
	end := func(p db.FinishOldServerLookParams) error {
		p.ID, p.Look, p.Now = o.ID, o.Look, s.cfg.Now()
		return q.FinishOldServerLook(ctx, p)
	}
	fail := func(trouble agentv1.OldServerTrouble, why string) error {
		return end(db.FinishOldServerLookParams{Problem: sentence(why), Trouble: troubles[trouble]})
	}
	if o.LookAskedAt == nil {
		resp, bad := s.ask(ctx, o.NodeID, &agentv1.AgentRequest{Body: &agentv1.AgentRequest_StartOldServerList{StartOldServerList: &agentv1.StartOldServerListRequest{Id: o.Look.String(), Server: oldServerOf(o)}}})
		switch {
		case bad.GetCode() == agentv1.AgentError_CODE_UNSUPPORTED:
			return fail(agentv1.OldServerTrouble_OLD_SERVER_TROUBLE_ELSE, oldAgent)
		case bad != nil && bad.GetCode() != agentv1.AgentError_CODE_BUSY:
			return fail(agentv1.OldServerTrouble_OLD_SERVER_TROUBLE_ELSE, bad.GetMessage())
		case resp.GetStartOldServerList() == nil:
			return nil
		}
		now := s.cfg.Now()
		return q.AskedOldServerLook(ctx, db.AskedOldServerLookParams{ID: o.ID, Look: o.Look, Now: &now})
	}
	resp, bad := s.ask(ctx, o.NodeID, &agentv1.AgentRequest{Body: &agentv1.AgentRequest_ReadOldServerList{ReadOldServerList: &agentv1.ReadOldServerListRequest{Id: o.Look.String()}}})
	got := resp.GetReadOldServerList()
	switch {
	case bad.GetCode() == agentv1.AgentError_CODE_NOT_FOUND:
		return q.AskedOldServerLook(ctx, db.AskedOldServerLookParams{ID: o.ID, Look: o.Look}) // the agent began anew
	case got == nil || !got.GetDone():
		return nil
	case got.GetProblem() != "":
		return fail(got.GetTrouble(), got.GetProblem())
	}
	if err := unpack(got.GetList(), &oldserver.List{}); err != nil {
		return errors.Join(err, fail(agentv1.OldServerTrouble_OLD_SERVER_TROUBLE_ELSE, "what the server said of it cannot be read"))
	}
	return end(db.FinishOldServerLookParams{List: got.GetList()})
}

// readList is what the last look found; empty before the first.
func readList(o db.OldServer) (*oldserver.List, error) {
	l := &oldserver.List{}
	if len(o.List) == 0 {
		return l, nil
	}
	return l, unpack(o.List, l)
}
