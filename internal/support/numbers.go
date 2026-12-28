// SPDX-License-Identifier: AGPL-3.0-only

package support

import (
	"context"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	supportv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/support/v1"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// monthsCounted is for how many months there are numbers, with this one. Closed tickets are kept
// for a year at least, so all of them are still there.
const monthsCounted = 12

// ReadSupportNumbers implements the SupportNumbersService.
func (s *Service) ReadSupportNumbers(ctx context.Context, _ *supportv1.ReadSupportNumbersRequest) (*supportv1.ReadSupportNumbersResponse, error) {
	q, now := s.store.Queries(), s.cfg.Now().UTC()
	since := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC).AddDate(0, 1-monthsCounted, 0)
	months, err := q.SupportByMonth(ctx, db.SupportByMonthParams{Since: since})
	if err != nil {
		return nil, s.fail(ctx, "count the tickets", err)
	}
	year, err := q.SupportByMonth(ctx, db.SupportByMonthParams{Whole: true, Since: since})
	if err != nil {
		return nil, s.fail(ctx, "count the tickets of a year", err)
	}
	drafts, err := q.DraftsByMonth(ctx)
	if err != nil {
		return nil, s.fail(ctx, "count the drafts", err)
	}
	out := &supportv1.ReadSupportNumbersResponse{Year: &supportv1.SupportMonth{}}
	for _, r := range year { // none if there is no ticket
		out.Year = supportMonth(r)
	}
	out.Year.Month = timestamppb.New(since)
	of := map[time.Time]*supportv1.SupportMonth{}
	for _, r := range months {
		of[r.Month] = supportMonth(r)
	}
	for i := range monthsCounted {
		on := since.AddDate(0, i, 0)
		if of[on] == nil {
			of[on] = &supportv1.SupportMonth{Month: timestamppb.New(on)}
		}
		out.Months = append(out.Months, of[on])
	}
	for _, d := range drafts {
		if m := of[d.Month]; m != nil {
			addDrafts(m, d)
			addDrafts(out.Year, d)
		}
	}
	return out, nil
}

func supportMonth(r db.SupportByMonthRow) *supportv1.SupportMonth {
	n := func(v int64) uint32 { return uint32(v) } //nolint:gosec // tickets of a year, and seconds of one
	return &supportv1.SupportMonth{
		Month: timestamppb.New(r.Month), Asked: n(r.Asked), ByEmail: n(r.ByEmail), Trouble: n(r.Trouble), Billing: n(r.Billing), Other: n(r.Other), Written: n(r.Written),
		Answered: n(r.Answered), Waiting: n(r.Waiting), HalfAnswered: n(r.HalfAnswered), MostAnswered: n(r.MostAnswered), HalfDone: n(r.HalfDone), Helped: n(r.Helped), NotHelped: n(r.NotHelped),
	}
}

func addDrafts(m *supportv1.SupportMonth, d db.AiDraftOutcome) {
	n := uint32(d.Drafts) //nolint:gosec // it counts
	switch d.Outcome {
	case "as_it_was":
		m.DraftsAsTheyWere += n
	case "little":
		m.DraftsChangedALittle += n
	case "lot":
		m.DraftsChangedALot += n
	case "not_used":
		m.DraftsNotUsed += n
	}
}
