// SPDX-License-Identifier: AGPL-3.0-only

package plans

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	planv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/plan/v1"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

const (
	// reachedFor is how far back a project's page looks (ADR-0035, decision 16).
	reachedFor = 7 * 24 * time.Hour
	// lately is how far back the staff's list of projects looks.
	lately = 24 * time.Hour
	// lastMinute is how old the last sample may be to say what a project uses.
	lastMinute = 5 * time.Minute
	// Being slowed down for a moment, or having all connections in use, is what a
	// limit is for. It is worth a word in the list from this on.
	slowedLong, fullLong = 10 * time.Minute, 10 * time.Minute
)

// MonthSums returns from when on to add up the hours, and from when on the minutes, for what was
// sent since the month began.
func MonthSums(now time.Time) (hours, minutes time.Time) { return sumsFrom(monthOf(now), now) }

func monthOf(now time.Time) time.Time {
	return time.Date(now.UTC().Year(), now.UTC().Month(), 1, 0, 0, 0, 0, time.UTC)
}

// sumsFrom returns from when on to add up the hours, and from when on the minutes:
// the hours are made from the minutes a moment after they are over.
func sumsFrom(since, now time.Time) (hours, minutes time.Time) {
	return since.Truncate(time.Hour), now.Truncate(time.Hour).Add(-time.Hour)
}

// reached returns what projects reached of their limits since some time.
func reachedSince(ctx context.Context, q *db.Queries, projects []uuid.UUID, since, now time.Time) (map[uuid.UUID]db.LimitsReachedRow, error) {
	hours, minutes := sumsFrom(since, now)
	rows, err := q.LimitsReached(ctx, db.LimitsReachedParams{AccountIds: projects, Since: hours, MinutesFrom: minutes})
	if err != nil {
		return nil, fmt.Errorf("read what projects reached of their limits: %w", err)
	}
	out := make(map[uuid.UUID]db.LimitsReachedRow, len(rows))
	for _, r := range rows {
		out[r.AccountID] = r
	}
	return out, nil
}

// ReachedLately returns the limits that projects reached in the last day, for the
// staff (ADR-0035, decision 18).
func ReachedLately(ctx context.Context, q *db.Queries, projects []uuid.UUID, now time.Time) (map[uuid.UUID][]planv1.LimitKind, error) {
	rows, err := reachedSince(ctx, q, projects, now.Add(-lately), now)
	if err != nil {
		return nil, err
	}
	out := map[uuid.UUID][]planv1.LimitKind{}
	for id, r := range rows {
		for _, k := range []struct {
			kind    planv1.LimitKind
			reached bool
		}{
			{planv1.LimitKind_LIMIT_KIND_CPU, r.Slowed >= slowedLong.Milliseconds()},
			{planv1.LimitKind_LIMIT_KIND_MEMORY, r.ProgramsEnded > 0},
			{planv1.LimitKind_LIMIT_KIND_PROCESSES, r.ProgramsRefused > 0},
			{planv1.LimitKind_LIMIT_KIND_PHP_REQUESTS, r.VisitorsRefused > 0},
			{planv1.LimitKind_LIMIT_KIND_MAIL_RECIPIENTS, r.RecipientsRefused > 0},
			{planv1.LimitKind_LIMIT_KIND_DATABASE_CONNECTIONS, r.ConnectionsRefused > 0 || r.ConnectionsFull >= fullLong.Milliseconds()},
		} {
			if k.reached {
				out[id] = append(out[id], k.kind)
			}
		}
	}
	return out, nil
}

// addUse says what a project uses now, what it reached lately, and what it sent
// this month.
func (s *Service) addUse(ctx context.Context, q *db.Queries, id uuid.UUID, uses map[Kind]uint64, out *planv1.ProjectLimits) error {
	now := s.cfg.Now()
	last, err := q.LatestProjectSample(ctx, db.LatestProjectSampleParams{AccountID: id, Since: now.Add(-lastMinute)})
	switch {
	case store.IsNotFound(err):
	case err != nil:
		return err
	default:
		// Milliseconds of a processor in so many seconds, as percent of one.
		uses[CPU] = natural(last.Cpu / 10 / int64(max(last.Seconds, 1)))
		uses[Memory], uses[Processes] = natural(last.Memory), natural(int64(last.Processes))
	}
	rows, err := reachedSince(ctx, q, []uuid.UUID{id}, now.Add(-reachedFor), now)
	if err != nil {
		return err
	}
	r := rows[id]
	out.Reached = &planv1.LimitsReached{
		Slowed: milliseconds(r.Slowed), ProgramsEnded: natural(r.ProgramsEnded), ProgramsRefused: natural(r.ProgramsRefused),
		VisitorsRefused: natural(r.VisitorsRefused), ConnectionsFull: milliseconds(r.ConnectionsFull), ConnectionsRefused: natural(r.ConnectionsRefused),
		RecipientsRefused: natural(r.RecipientsRefused),
	}
	month := monthOf(now)
	if rows, err = reachedSince(ctx, q, []uuid.UUID{id}, month, now); err != nil {
		return err
	}
	hours, minutes := sumsFrom(month, now)
	sites, err := q.SitesSent(ctx, db.SitesSentParams{AccountID: id, Since: hours, MinutesFrom: minutes})
	if err != nil {
		return fmt.Errorf("read what a project's sites sent: %w", err)
	}
	out.Month = &planv1.SentTraffic{Since: timestamppb.New(month), SitesBytes: natural(sites), ProgramsBytes: natural(rows[id].NetworkSent)}
	return nil
}

func natural(n int64) uint64 { return uint64(max(n, 0)) } //nolint:gosec // never negative

func milliseconds(n int64) *durationpb.Duration {
	return durationpb.New(time.Duration(n) * time.Millisecond)
}
