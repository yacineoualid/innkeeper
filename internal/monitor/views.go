// SPDX-License-Identifier: AGPL-3.0-only

package monitor

import (
	"context"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"

	monitorv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/monitor/v1"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// viewDays is how many days the short lines of page views have.
const viewDays = 14

// dayOf returns the day of a time, as the database keeps days.
func dayOf(t time.Time) time.Time {
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

// ListPageViews returns how often somebody opened a page of each of a project's sites in the last 14 days.
func (s *Service) ListPageViews(ctx context.Context, req *monitorv1.ListPageViewsRequest) (*monitorv1.ListPageViewsResponse, error) {
	id, err := uuid.Parse(req.GetAccountId())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, "the project ID is not valid")
	}
	q := s.store.Queries()
	if err := project(ctx, q, id); err != nil {
		return nil, s.fail(ctx, "read the project", err)
	}
	// The hour that goes on is among them: hours are made anew every few minutes.
	until := s.cfg.Now().Truncate(time.Hour).Add(time.Hour)
	since := until.Add(-viewDays * 24 * time.Hour)
	rows, err := q.ProjectPageViews(ctx, db.ProjectPageViewsParams{AccountID: id, Since: since, Until: until})
	if err != nil {
		return nil, s.fail(ctx, "read the page views of a project's sites", err)
	}
	out, of := &monitorv1.ListPageViewsResponse{}, map[uuid.UUID]*monitorv1.SitePageViews{}
	for _, r := range rows {
		v := of[r.SiteID]
		if v == nil {
			v = &monitorv1.SitePageViews{SiteId: r.SiteID.String(), Days: make([]uint64, viewDays)}
			of[r.SiteID] = v
			out.Sites = append(out.Sites, v)
		}
		if i := int(r.StepAt.Sub(since) / (24 * time.Hour)); i >= 0 && i < viewDays {
			v.Days[i] = size(r.Views)
		}
	}
	return out, nil
}

// GetPageViews returns how often somebody opened a page of a site, by day, week or month.
func (s *Service) GetPageViews(ctx context.Context, req *monitorv1.GetPageViewsRequest) (*monitorv1.GetPageViewsResponse, error) {
	id, err := uuid.Parse(req.GetSiteId())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, "the site ID is not valid")
	}
	q := s.store.Queries()
	zone, err := s.cfg.Zone(ctx, q)
	if err != nil {
		return nil, s.fail(ctx, "read the host's time zone", err)
	}
	today := dayOf(s.cfg.Now().In(zone))
	steps, ok := viewSteps(req.GetSpan(), today)
	if !ok {
		return nil, connect.NewError(connect.CodeInvalidArgument, "this span is not known")
	}
	began, err := q.PageViewsBegan(ctx, id)
	if store.IsNotFound(err) {
		return nil, connect.NewError(connect.CodeNotFound, "no site has this ID")
	}
	if err != nil {
		return nil, s.fail(ctx, "read since when page views are counted", err)
	}
	first := steps[0]
	before := first.Add(-today.Sub(first))
	rows, err := q.PageViewDays(ctx, db.PageViewDaysParams{SiteID: id, Since: before})
	if err != nil {
		return nil, s.fail(ctx, "read the page views of a site", err)
	}
	out := &monitorv1.GetPageViewsResponse{}
	for _, d := range steps {
		out.Steps = append(out.Steps, &monitorv1.PageViewStep{From: d.Format(time.DateOnly)})
	}
	more, at := int64(0), 0
	for _, r := range rows {
		if r.Day.Before(first) {
			more -= r.Views
			continue
		}
		for at+1 < len(steps) && !r.Day.Before(steps[at+1]) {
			at++
		}
		out.Steps[at].Views += size(r.Views)
		out.Total += size(r.Views)
		if r.Day.Before(today) {
			more += r.Views
		}
	}
	if began.FirstDay.Year() > 1 {
		since := began.FirstDay
		if made := dayOf(began.CreatedAt.In(zone)); made.After(since) {
			since = made
		}
		out.CountedSince = since.Format(time.DateOnly)
		if !since.After(before) {
			out.More = &more
		}
	}
	return out, nil
}

// viewSteps returns the first days of the steps of a span. The last one has today in it.
func viewSteps(span monitorv1.PageViewSpan, today time.Time) ([]time.Time, bool) {
	var out []time.Time
	switch span {
	case monitorv1.PageViewSpan_PAGE_VIEW_SPAN_UNSPECIFIED, monitorv1.PageViewSpan_PAGE_VIEW_SPAN_DAYS:
		for i := range viewDays {
			out = append(out, today.AddDate(0, 0, i+1-viewDays))
		}
	case monitorv1.PageViewSpan_PAGE_VIEW_SPAN_WEEKS:
		monday := today.AddDate(0, 0, -(int(today.Weekday())+6)%7)
		for i := range 13 {
			out = append(out, monday.AddDate(0, 0, 7*(i-12)))
		}
	case monitorv1.PageViewSpan_PAGE_VIEW_SPAN_MONTHS:
		for i := range 12 {
			out = append(out, time.Date(today.Year(), today.Month()+time.Month(i-11), 1, 0, 0, 0, 0, time.UTC))
		}
	default:
		return nil, false
	}
	return out, true
}
