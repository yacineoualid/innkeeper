// SPDX-License-Identifier: AGPL-3.0-only

package monitor

import (
	"context"
	"slices"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	monitorv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/monitor/v1"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// opened has a server say that somebody opened so many pages of a site in a minute.
func (h *harness) opened(node, site uuid.UUID, at time.Time, views uint64) {
	h.Helper()
	m, v := sample(at.Truncate(time.Minute), 0.1), visits(site, views, 0)
	v.Views = views
	m.Sites = []*agentv1.SiteSample{v}
	h.record(node, m)
}

func (h *harness) views(site uuid.UUID, span monitorv1.PageViewSpan) *monitorv1.GetPageViewsResponse {
	h.Helper()
	out, err := h.svc.GetPageViews(bg, &monitorv1.GetPageViewsRequest{SiteId: site.String(), Span: span})
	if err != nil {
		h.Fatal(err)
	}
	return out
}

func TestPageViews(t *testing.T) {
	h := newHarness(t)
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	h.svc.cfg.Zone = func(context.Context, *db.Queries) (*time.Location, error) { return berlin, nil }
	n, other := h.node("one"), h.node("two")
	a := h.project("shop", n)
	shop, journal := h.site("shop", a), h.site("journal", a)
	const days, weeks, months = monitorv1.PageViewSpan_PAGE_VIEW_SPAN_DAYS, monitorv1.PageViewSpan_PAGE_VIEW_SPAN_WEEKS, monitorv1.PageViewSpan_PAGE_VIEW_SPAN_MONTHS

	if v := h.views(shop, days); len(v.GetSteps()) != 14 || v.GetTotal() != 0 || v.More != nil || v.GetCountedSince() != "" {
		t.Errorf("before anybody came: %v", v)
	}

	// 23:30 in Berlin is 22:30 in UTC: both are of the 23rd. An hour later, it is the 24th in Berlin alone.
	h.now = time.Date(2026, 12, 23, 23, 40, 0, 0, time.UTC)
	h.opened(n, shop, time.Date(2026, 12, 23, 22, 30, 0, 0, time.UTC), 5)
	h.opened(n, shop, time.Date(2026, 12, 23, 23, 30, 0, 0, time.UTC), 7)
	// The same minute again, as after a connection that broke, and another server's word for it.
	h.opened(n, shop, time.Date(2026, 12, 23, 23, 30, 0, 0, time.UTC), 7)
	h.opened(other, shop, time.Date(2026, 12, 23, 23, 31, 0, 0, time.UTC), 1000)
	v := h.views(shop, days)
	if v.GetTotal() != 12 || v.GetSteps()[13].GetFrom() != "2026-12-24" || v.GetSteps()[13].GetViews() != 7 || v.GetSteps()[12].GetViews() != 5 || v.GetSteps()[0].GetFrom() != "2026-12-11" {
		t.Errorf("two days: %v", v)
	}
	if v.More != nil || v.GetCountedSince() != "2026-12-24" { // the site was made at 11:30 in Berlin of that day
		t.Errorf("a site that is new: %v", v)
	}
	if err := h.svc.condense(bg); err != nil {
		t.Fatal(err)
	}
	list, err := h.svc.ListPageViews(bg, &monitorv1.ListPageViewsRequest{AccountId: a.String()})
	if err != nil || len(list.GetSites()) != 1 || list.GetSites()[0].GetSiteId() != shop.String() || len(list.GetSites()[0].GetDays()) != 14 || list.GetSites()[0].GetDays()[13] != 12 {
		t.Errorf("the project's sites: %v, %v", list, err)
	}

	// Two years of days, written as they would be by then: 10 a day until the end of November, and 12 from there on.
	if _, err := h.st.Pool().Exec(bg, "DELETE FROM page_views"); err != nil {
		t.Fatal(err)
	}
	if _, err := h.st.Pool().Exec(bg, "UPDATE sites SET created_at = '2024-01-01'"); err != nil {
		t.Fatal(err)
	}
	if _, err := h.st.Pool().Exec(bg, `INSERT INTO page_views (site_id, day, views)
SELECT $1, d::date, CASE WHEN d < '2026-12-01' THEN 10 ELSE 12 END FROM generate_series('2024-12-01'::date, '2026-12-30'::date, interval '1 day') d`, journal); err != nil {
		t.Fatal(err)
	}
	h.now = time.Date(2026, 12, 31, 7, 0, 0, 0, time.UTC) // a Thursday
	h.opened(n, journal, h.now.Add(-time.Minute), 3)

	// 13 days of 12 that are over, and today. The 13 before them had 12 each as well.
	v = h.views(journal, days)
	if v.GetSteps()[0].GetFrom() != "2026-12-18" || v.GetTotal() != 13*12+3 || v.More == nil || v.GetMore() != 0 || v.GetCountedSince() != "2024-12-01" {
		t.Errorf("14 days: %v", v)
	}
	v = h.views(journal, weeks)
	if len(v.GetSteps()) != 13 || v.GetSteps()[12].GetFrom() != "2026-12-28" || v.GetSteps()[12].GetViews() != 3*12+3 || v.GetSteps()[0].GetFrom() != "2026-10-05" || v.GetSteps()[0].GetViews() != 70 {
		t.Errorf("13 weeks: %v", v)
	}
	// 57 days of 10 and 30 of 12, against 87 of 10.
	if v.GetTotal() != 57*10+30*12+3 || v.GetMore() != 60 {
		t.Errorf("13 weeks have %d, %d more", v.GetTotal(), v.GetMore())
	}
	v = h.views(journal, months)
	if len(v.GetSteps()) != 12 || v.GetSteps()[0].GetFrom() != "2026-01-01" || v.GetSteps()[1].GetViews() != 280 || v.GetSteps()[11].GetViews() != 363 || v.GetMore() != 60 {
		t.Errorf("12 months: %v", v)
	}

	// After two years, days go. Hours go with the site's other numbers.
	if err := h.svc.condense(bg); err != nil {
		t.Fatal(err)
	}
	var first time.Time
	if err := h.st.Pool().QueryRow(bg, "SELECT min(day) FROM page_views").Scan(&first); err != nil || first.Format(time.DateOnly) != "2024-12-31" {
		t.Errorf("the first day that is left: %v, %v", first, err)
	}

	for _, c := range []struct {
		id   string
		span monitorv1.PageViewSpan
		want connect.Code
	}{{"x", days, connect.CodeInvalidArgument}, {uuid.NewString(), days, connect.CodeNotFound}, {shop.String(), 9, connect.CodeInvalidArgument}} {
		if _, err := h.svc.GetPageViews(bg, &monitorv1.GetPageViewsRequest{SiteId: c.id, Span: c.span}); connect.CodeOf(err) != c.want {
			t.Errorf("%q, %v: %v", c.id, c.span, err)
		}
	}
	if _, err := h.svc.ListPageViews(bg, &monitorv1.ListPageViewsRequest{AccountId: uuid.NewString()}); connect.CodeOf(err) != connect.CodeNotFound {
		t.Errorf("a project that is not there: %v", err)
	}
}

func TestViewSteps(t *testing.T) {
	for _, c := range []struct {
		today, first, last string
		span               monitorv1.PageViewSpan
	}{
		{"2026-03-31", "2025-04-01", "2026-03-01", monitorv1.PageViewSpan_PAGE_VIEW_SPAN_MONTHS},
		{"2026-01-01", "2025-02-01", "2026-01-01", monitorv1.PageViewSpan_PAGE_VIEW_SPAN_MONTHS},
		{"2026-12-27", "2026-09-28", "2026-12-21", monitorv1.PageViewSpan_PAGE_VIEW_SPAN_WEEKS}, // a Sunday
		{"2026-12-28", "2026-10-05", "2026-12-28", monitorv1.PageViewSpan_PAGE_VIEW_SPAN_WEEKS}, // a Monday
		{"2026-03-01", "2026-02-16", "2026-03-01", monitorv1.PageViewSpan_PAGE_VIEW_SPAN_UNSPECIFIED},
	} {
		today, err := time.Parse(time.DateOnly, c.today)
		if err != nil {
			t.Fatal(err)
		}
		s, ok := viewSteps(c.span, today)
		if !ok || s[0].Format(time.DateOnly) != c.first || s[len(s)-1].Format(time.DateOnly) != c.last || !slices.IsSortedFunc(s, time.Time.Compare) {
			t.Errorf("%s, %v: %v", c.today, c.span, s)
		}
	}
}
