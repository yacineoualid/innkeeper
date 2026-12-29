// SPDX-License-Identifier: AGPL-3.0-only

package moves

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/types/known/timestamppb"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	movesv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/moves/v1"
	"github.com/yacineoualid/innkeeper/internal/hosting"
	"github.com/yacineoualid/innkeeper/internal/migrate/plan"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// Weeks can pass between the first copy of an account and the day of the switch. What was
// made on the old server meanwhile comes along with each fetch (ADR-0063, decision 18).

// maxChanges is how many changes of an account are kept for people to read.
const maxChanges = 500

func hadAAD(id uuid.UUID) []byte { return []byte("innkeeper/move/" + id.String() + "/had") }

// sealHad seals what a project has got of an account: it has hashes of passwords.
func (s *Service) sealHad(move uuid.UUID, h *plan.Had) ([]byte, error) {
	if s.cfg.Keyring == nil {
		return nil, errors.New("no key-encryption key to seal secrets with")
	}
	var b bytes.Buffer
	z := gzip.NewWriter(&b)
	if err := errors.Join(json.NewEncoder(z).Encode(h), z.Close()); err != nil {
		return nil, err
	}
	return s.cfg.Keyring.Seal(b.Bytes(), hadAAD(move))
}

func (s *Service) readHad(m db.Move) (*plan.Had, error) {
	if s.cfg.Keyring == nil {
		return nil, errors.New("no key-encryption key to open secrets with")
	}
	b, err := s.cfg.Keyring.Open(m.HadSealed, hadAAD(m.ID))
	if err != nil {
		return nil, fmt.Errorf("open what a project has of its account: %w", err)
	}
	h := &plan.Had{}
	return h, unpack(b, h)
}

// keepUp makes in a project what is new in its account, and has its server fetch the data
// again.
func (s *Service) keepUp(ctx context.Context, m db.Move) error {
	var name string
	var changes int
	gone := false
	err := s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		// The project first, as everywhere.
		a, err := q.LockHostingAccount(ctx, *m.AccountID)
		if err != nil {
			return err
		}
		m, err := lockMove(ctx, q, m.ID)
		if err != nil || m.State != stateLooked || m.AccountID == nil {
			return err
		}
		if name, gone = a.Name, a.RemovedAt != nil; gone {
			return nil
		}
		had, err := s.readHad(m)
		if err != nil {
			return err
		}
		c := chosen{message: &movesv1.MoveChoices{}, customer: a.CustomerID, plan: a.PlanID}
		if err := protojson.Unmarshal(m.Choices, c.message); err != nil {
			return err
		}
		read, err := s.archived(m)
		if err != nil {
			return err
		}
		now, err := s.plan(ctx, q, m.NodeID, read, c, had)
		if err != nil {
			return err
		}
		got, err := s.cfg.Projects.KeepUp(ctx, tx, q, hosting.Arrival{Project: a, Had: had, Now: now, By: m.CreatedBy, IP: netip.Addr{}})
		if err != nil {
			return err
		}
		changes = len(got.Changes)
		p := db.FillAgainParams{ID: m.ID, Sites: append(m.Sites, got.Sites...), Jobs: append(m.Jobs, got.Jobs...)}
		if p.OrderSealed, err = s.orderAgain(m, now, got); err != nil {
			return err
		}
		if p.HadSealed, err = s.sealHad(m.ID, got.Had); err != nil {
			return err
		}
		if p.Changes, err = addChanges(m.Changes, got.Changes, s.cfg.Now()); err != nil {
			return err
		}
		return q.FillAgain(ctx, p)
	})
	if err != nil {
		var known *connect.Error
		why := "Something went wrong when what is new on the old server was made here: the control plane's log says what."
		if errors.As(err, &known) && known.Code() != connect.CodeInternal {
			why = sentence(known.Message())
		}
		// Not again every two seconds.
		return errors.Join(err, s.finish(ctx, m, &agentv1.MoveResult{Problem: why}))
	}
	if gone {
		return s.finish(ctx, m, &agentv1.MoveResult{Problem: "Its project was removed."})
	}
	if changes > 0 {
		s.log.InfoContext(ctx, "a project keeps up with its account on an old server", "move", m.ID, "project", name, "changes", changes)
	}
	return nil
}

// orderAgain is what the server is to do for what the account is now.
func (s *Service) orderAgain(m db.Move, now *plan.Plan, got hosting.Arrived) ([]byte, error) {
	before, asked, err := s.readOrder(m)
	if err != nil {
		return nil, err
	}
	what := *now
	what.Databases, what.Users = got.Databases, got.Users
	for _, u := range now.Users {
		// Those that were looked for the last time and not found are looked for again.
		still := u.Hash != nil && slices.ContainsFunc(asked.GetPasswords(), func(p *agentv1.MovePassword) bool { return p.GetUser() == u.From })
		if still && !slices.ContainsFunc(what.Users, func(o plan.User) bool { return o.From == u.From }) {
			what.Users = append(what.Users, u)
		}
	}
	for i := range got.Boxes {
		b := &got.Boxes[i]
		if j := slices.IndexFunc(asked.GetMailboxes(), func(o *agentv1.MoveMailbox) bool { return o.GetTo() == b.ID.String() }); j >= 0 {
			b.Rules = asked.GetMailboxes()[j].GetRules() // unless they are there already
		}
	}
	o, req := s.order(m, &what, got.Boxes)
	// All of them, as files that come again have the old names.
	known := map[string]string{}
	for _, n := range asked.GetNames() {
		if n.GetUser() && !slices.ContainsFunc(what.Users, func(u plan.User) bool { return u.From == n.GetFrom() }) {
			known[n.GetFrom()] = n.GetVerifier()
		}
	}
	o.naming(req, now, known)
	if !m.Again { // the first time did not end well, so nobody has read of them
		o.New = append(before.New, o.New...)
	}
	return s.sealOrder(m.ID, o, req)
}

var newsMessages = map[plan.News]movesv1.MoveNews{
	plan.New: movesv1.MoveNews_MOVE_NEWS_NEW, plan.Changed: movesv1.MoveNews_MOVE_NEWS_CHANGED, plan.Gone: movesv1.MoveNews_MOVE_NEWS_GONE, plan.Refused: movesv1.MoveNews_MOVE_NEWS_REFUSED,
}

// addChanges puts changes before those that are written down, and takes out what was said
// of the same things before.
func addChanges(before []byte, news []plan.Change, now time.Time) ([]byte, error) {
	old, all := &movesv1.GetMoveResponse{}, &movesv1.GetMoveResponse{}
	if len(before) > 0 {
		if err := protojson.Unmarshal(before, old); err != nil {
			return nil, err
		}
	}
	for _, c := range news {
		all.Changes = append(all.Changes, &movesv1.MoveChange{Part: partMessages[c.Part], Name: c.Name, News: newsMessages[c.News], Text: c.Why, NoticedAt: timestamppb.New(now)})
	}
	type thing struct {
		part movesv1.MovePart
		name string
	}
	said := map[thing]bool{}
	for _, c := range all.GetChanges() {
		said[thing{c.GetPart(), c.GetName()}] = true
	}
	for _, c := range old.GetChanges() {
		if !said[thing{c.GetPart(), c.GetName()}] {
			all.Changes = append(all.Changes, c)
		}
	}
	all.Changes = all.GetChanges()[:min(len(all.GetChanges()), maxChanges)]
	return protojson.Marshal(all)
}
