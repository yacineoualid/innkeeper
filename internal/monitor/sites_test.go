// SPDX-License-Identifier: AGPL-3.0-only

package monitor

import (
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	monitorv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/monitor/v1"
)

func (h *harness) site(name string, account uuid.UUID) uuid.UUID {
	h.Helper()
	id := uuid.New()
	if _, err := h.st.Pool().Exec(bg, "INSERT INTO sites (id, account_id, name, kind, created_at, updated_at) VALUES ($1, $2, $3, 'static', $4, $4)", id, account, name, h.now); err != nil {
		h.Fatal(err)
	}
	return id
}

func (h *harness) points(id uuid.UUID, r monitorv1.TimeRange) []*monitorv1.SitePoint {
	h.Helper()
	out, err := h.svc.GetSiteTraffic(bg, &monitorv1.GetSiteTrafficRequest{SiteId: id.String(), Range: r})
	if err != nil {
		h.Fatal(err)
	}
	return out.GetPoints()
}

func visits(id uuid.UUID, answered, failed uint64) *agentv1.SiteSample {
	return &agentv1.SiteSample{SiteId: id.String(), Answered: answered, Redirected: 1, Refused: 2, Failed: failed, SentBytes: 6000, Kept: answered / 2, Times: []uint64{answered, 0, 0, 0, 0, 0, 0, failed + 3}}
}

func TestSiteTraffic(t *testing.T) {
	h := newHarness(t)
	n, other := h.node("one"), h.node("two")
	a, b := h.project("shop", n), h.project("theirs", other)
	blog, quiet, theirs := h.site("blog", a), h.site("quiet", a), h.site("site", b)

	at := h.now.Truncate(time.Minute).Add(-10 * time.Minute)
	first, second := sample(at, 0.1), sample(at.Add(time.Minute), 0.1)
	odd := visits(blog, 1, 1)
	odd.Times = odd.Times[:3]
	first.Sites = []*agentv1.SiteSample{visits(blog, 97, 0), visits(theirs, 5, 5), {SiteId: "x"}, {SiteId: uuid.NewString(), Times: make([]uint64, 8)}}
	second.Sites = []*agentv1.SiteSample{odd}
	first.Sites[0].Led, first.Sites[1].Led = 3, 3
	h.record(n, first, second)

	// Three came by way of an old server (ADR-0064). Only a site's own server says so.
	for id, want := range map[uuid.UUID]bool{blog: true, quiet: false, theirs: false} {
		var led *time.Time
		if err := h.st.Pool().QueryRow(bg, "SELECT led_at FROM sites WHERE id = $1", id).Scan(&led); err != nil || (led != nil) != want || want && !led.Equal(at) {
			t.Errorf("the last visitor who was led to %s: %v, %v", id, led, err)
		}
	}

	p := h.points(blog, hour)
	if len(p) != 2 {
		t.Fatalf("points %v", p)
	}
	if p[0].GetAnswered() != 97 || p[0].GetRedirected() != 1 || p[0].GetRefused() != 2 || p[0].GetFailed() != 0 || p[0].GetSent() != 100 || p[0].GetFromCache() != 48 ||
		p[0].GetTypicalTime().AsDuration() != 26*time.Millisecond || p[0].GetSlowTime().AsDuration() != 49*time.Millisecond {
		t.Errorf("a minute with visitors: %v", p[0])
	}
	// The server was measured in this minute, so it had none.
	if p[1].GetAnswered() != 0 || p[1].GetTypicalTime() != nil {
		t.Errorf("a minute without: %v", p[1])
	}
	if p := h.points(quiet, day); len(p) != 1 || p[0].GetAnswered() != 0 {
		t.Errorf("a site without visitors: %v", p)
	}
	// Its own server says what a site had, and no other one.
	if p := h.points(theirs, hour); len(p) != 0 {
		t.Errorf("another server's site: %v", p)
	}

	list, err := h.svc.ListSiteTraffic(bg, &monitorv1.ListSiteTrafficRequest{AccountId: a.String(), Range: day})
	if err != nil || len(list.GetSites()) != 2 {
		t.Fatalf("list %v, %v", list, err)
	}
	if s := list.GetSites()[0]; s.GetName() != "blog" || s.GetSiteId() != blog.String() || s.GetRequests() != 100 || s.GetFailed() != 0 || s.GetFromCache() != 48 || s.GetTypicalTime() == nil {
		t.Errorf("blog: %v", s)
	}
	if s := list.GetSites()[1]; s.GetName() != "quiet" || s.GetRequests() != 0 || s.GetTypicalTime() != nil {
		t.Errorf("quiet: %v", s)
	}
	third := sample(at.Add(2*time.Minute), 0.1)
	third.Sites = []*agentv1.SiteSample{visits(quiet, 0, 3), visits(blog, 0, 1)}
	h.record(n, third)
	if sp := h.server(n, hour).GetPoints(); sp[0].GetRequests() != 100 || sp[1].GetRequests() != 0 || sp[2].GetRequests() != 10 || sp[2].GetFailedRequests() != 4 {
		t.Errorf("the server's requests: %v", sp)
	}

	// The hours have the same.
	if err := h.svc.condense(bg); err != nil {
		t.Fatal(err)
	}
	p = h.points(blog, week)
	if len(p) != 1 || p[0].GetAnswered()*3 != 97 || p[0].GetRefused()*3 != 4 || p[0].GetSent() != 66 || p[0].GetFromCache() != 16 {
		t.Errorf("hours: %v", p)
	}
	if list, err = h.svc.ListSiteTraffic(bg, &monitorv1.ListSiteTrafficRequest{AccountId: a.String(), Range: quarter}); err != nil ||
		list.GetSites()[0].GetRequests() != 104 || list.GetSites()[1].GetFailed() != 3 {
		t.Errorf("list over 90 days: %v, %v", list, err)
	}
	h.now = h.now.Add(91 * 24 * time.Hour)
	if err := h.svc.condense(bg); err != nil {
		t.Fatal(err)
	}
	var left int
	if err := h.st.Pool().QueryRow(bg, "SELECT count(*) FROM site_samples").Scan(&left); err != nil || left != 0 {
		t.Errorf("%d rows after 91 days, %v", left, err)
	}
}

func TestWithin(t *testing.T) {
	for _, c := range []struct {
		times times
		share float64
		want  time.Duration
	}{
		{times{10}, 0.5, 25 * time.Millisecond},
		{times{0, 10}, 1, 100 * time.Millisecond},
		{times{5, 5}, 0.5, 50 * time.Millisecond},
		{times{90, 0, 0, 0, 10}, 0.95, 750 * time.Millisecond},
		{times{0, 0, 0, 0, 0, 0, 0, 4}, 0.5, 7500 * time.Millisecond},
	} {
		if got := within(c.times, c.share); got.AsDuration() != c.want {
			t.Errorf("%v of %v: %v, want %v", c.share, c.times, got.AsDuration(), c.want)
		}
	}
	if got := within(times{}, 0.5); got != nil {
		t.Errorf("without answers: %v", got)
	}
}

func TestSiteRequests(t *testing.T) {
	h := newHarness(t)
	id := h.site("blog", h.project("shop", h.node("one")))
	for name, c := range map[string]struct {
		site string
		r    monitorv1.TimeRange
		want connect.Code
	}{
		"not an ID": {"x", hour, connect.CodeInvalidArgument}, "no such site": {uuid.NewString(), hour, connect.CodeNotFound},
		"no such range": {id.String(), 9, connect.CodeInvalidArgument},
	} {
		if _, err := h.svc.GetSiteTraffic(bg, &monitorv1.GetSiteTrafficRequest{SiteId: c.site, Range: c.r}); connect.CodeOf(err) != c.want {
			t.Errorf("%s: %v", name, err)
		}
	}
	for name, id := range map[string]string{"not an ID": "x", "no such project": uuid.NewString()} {
		if _, err := h.svc.ListSiteTraffic(bg, &monitorv1.ListSiteTrafficRequest{AccountId: id}); err == nil {
			t.Errorf("a project with %s was listed", name)
		}
	}
}
