// SPDX-License-Identifier: AGPL-3.0-only

package moves

import (
	"cmp"
	"context"
	"errors"
	"slices"

	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	movesv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/moves/v1"
	"github.com/yacineoualid/innkeeper/internal/migrate/comparison"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// standOf says where an account stands, of all that is known of its move (ADR-0085). What somebody has to look at comes
// before how far it is.
func standOf(m *movesv1.Move) movesv1.MoveStand {
	const (
		needs     = movesv1.MoveStand_MOVE_STAND_NEEDS_SOMEBODY
		coming    = movesv1.MoveStand_MOVE_STAND_COMING
		here      = movesv1.MoveStand_MOVE_STAND_HERE
		ready     = movesv1.MoveStand_MOVE_STAND_READY
		switching = movesv1.MoveStand_MOVE_STAND_SWITCHING
		live      = movesv1.MoveStand_MOVE_STAND_LIVE
	)
	switch m.GetState() {
	case movesv1.MoveState_MOVE_STATE_LOOKED, movesv1.MoveState_MOVE_STATE_UNUSABLE, movesv1.MoveState_MOVE_STATE_FAILED:
		return needs
	case movesv1.MoveState_MOVE_STATE_WAITING, movesv1.MoveState_MOVE_STATE_LOOKING, movesv1.MoveState_MOVE_STATE_MOVING:
		// One that only gets what has changed over there is here already.
		if !m.GetAgain() {
			return coming
		}
	case movesv1.MoveState_MOVE_STATE_MOVED, movesv1.MoveState_MOVE_STATE_LIVE:
	default:
		return movesv1.MoveStand_MOVE_STAND_UNSPECIFIED
	}
	// Reading the records, and getting them ready, is noticed by nobody.
	if w := m.GetSwitch(); w != nil && w.GetJob() != movesv1.SwitchJob_SWITCH_JOB_READ && w.GetJob() != movesv1.SwitchJob_SWITCH_JOB_READY {
		switch w.GetState() {
		case movesv1.SwitchState_SWITCH_STATE_FAILED:
			return needs
		case movesv1.SwitchState_SWITCH_STATE_WAITING, movesv1.SwitchState_SWITCH_STATE_RUNNING:
			return switching
		}
	}
	if m.GetState() == movesv1.MoveState_MOVE_STATE_LIVE {
		return live
	}
	c := m.GetComparison()
	switch {
	case c == nil || c.GetState() == movesv1.ComparisonState_COMPARISON_STATE_WAITING || c.GetState() == movesv1.ComparisonState_COMPARISON_STATE_COMPARING:
		return here
	case c.GetAcceptedAt() != nil:
		return ready
	case c.GetWord() == movesv1.ComparisonWord_COMPARISON_WORD_WORSE:
		return needs
	case c.GetWord() == movesv1.ComparisonWord_COMPARISON_WORD_SAME || c.GetWord() == movesv1.ComparisonWord_COMPARISON_WORD_DIFFERENT:
		return ready
	}
	return here
}

// rest puts into moves what other tables have of them, and where they stand.
func (s *Service) rest(ctx context.Context, moves ...*movesv1.Move) error {
	if err := errors.Join(s.comparisons(ctx, moves...), s.switchesOf(ctx, moves...)); err != nil {
		return err
	}
	for _, m := range moves {
		m.Stand = standOf(m)
	}
	return nil
}

// stands counts the accounts of each old server by where they stand.
func stands(rows []db.CountOldServerStandsRow) map[uuid.UUID][]*movesv1.OldServerStand {
	out := map[uuid.UUID][]*movesv1.OldServerStand{}
	for _, r := range rows {
		m := &movesv1.Move{State: stateOf(r.State, r.ByItself), Again: r.Again}
		if r.Comparison != "" {
			m.Comparison = &movesv1.Comparison{State: comparisonStates[r.Comparison], Word: comparisonWords[comparison.Word(r.Word)]}
			if r.Accepted {
				m.Comparison.AcceptedAt = timestamppb.Now()
			}
		}
		if r.Job != "" {
			m.Switch = &movesv1.Switch{Job: switchJobs[r.Job], State: switchStates[r.Switch]}
		}
		of, stand := out[*r.OldServerID], standOf(m)
		i := slices.IndexFunc(of, func(c *movesv1.OldServerStand) bool { return c.GetStand() == stand })
		if i < 0 {
			i, of = len(of), append(of, &movesv1.OldServerStand{Stand: stand})
		}
		of[i].Accounts += uint32(r.N) //nolint:gosec // a count
		out[*r.OldServerID] = of
	}
	for _, of := range out {
		slices.SortFunc(of, func(a, b *movesv1.OldServerStand) int { return cmp.Compare(a.GetStand(), b.GetStand()) })
	}
	return out
}
