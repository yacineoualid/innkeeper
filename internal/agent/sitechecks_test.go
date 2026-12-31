// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"sync"
	"testing"
	"time"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/edge/edgeapi"
	"github.com/yacineoualid/innkeeper/internal/edge/visit"
	"github.com/yacineoualid/innkeeper/internal/hosting/account"
	"github.com/yacineoualid/innkeeper/internal/hosting/site"
)

func TestSiteChecks(t *testing.T) {
	siteObject := func(id string, change func(*agentv1.SiteSpec)) *agentv1.DesiredObject {
		s := &agentv1.SiteSpec{Account: "alice", Domains: []*agentv1.SiteDomain{
			{Name: id + ".test"}, {Name: "www." + id + ".test", RedirectTo: id + ".test"}, {Name: id + ".preview.test"},
		}}
		if change != nil {
			change(s)
		}
		return &agentv1.DesiredObject{Id: id, Spec: &agentv1.DesiredObject_Site{Site: s}}
	}
	gone := siteObject("gone", nil)
	gone.Deleted = true
	sites := []*agentv1.DesiredObject{
		siteObject("shop", nil), siteObject("new", nil), siteObject("none", func(s *agentv1.SiteSpec) { s.Domains = s.Domains[:2] }), gone,
		siteObject("closed", func(s *agentv1.SiteSpec) { s.LockSha256 = []byte{1} }),
		siteObject("unwatched", func(s *agentv1.SiteSpec) { s.Unwatched = true }),
		siteObject("held", func(s *agentv1.SiteSpec) { s.Account = "bob" }),
	}
	c := newSiteChecks(func(kind string) []*agentv1.DesiredObject {
		if kind == account.Kind {
			return []*agentv1.DesiredObject{{Id: "b", Spec: &agentv1.DesiredObject_Account{Account: &agentv1.AccountSpec{Name: "bob", Held: true}}}}
		}
		if kind != site.Kind {
			t.Errorf("asked for %s", kind)
		}
		return sites
	})
	var certs []edgeapi.Certificate
	for _, id := range []string{"shop", "gone", "closed", "unwatched", "held"} {
		certs = append(certs, edgeapi.Certificate{Host: id + ".test"}, edgeapi.Certificate{Host: "www." + id + ".test"}, edgeapi.Certificate{Host: id + ".preview.test"})
	}
	// Its domain does not point here yet, and its first address has a certificate together with
	// others.
	certs = append(certs, edgeapi.Certificate{Host: "*.preview.test"}, edgeapi.Certificate{Host: "*.none.test"})
	c.certificates = func(context.Context) ([]edgeapi.Certificate, error) { return certs, nil }
	var mu sync.Mutex
	asked, problems, noEdge := map[string]int{}, map[string]string{}, false
	c.ask = func(_ context.Context, host string) (string, error) {
		mu.Lock()
		defer mu.Unlock()
		asked[host]++
		if noEdge {
			return "", visit.ErrNoEdge
		}
		return problems[host], nil
	}
	now := time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)
	minutes := func(n int, failing map[string]bool) []*agentv1.SiteCheck {
		var out []*agentv1.SiteCheck
		clear(asked)
		for range n {
			now = now.Add(time.Minute)
			out = append(out, c.check(t.Context(), now, failing)...)
		}
		return out
	}

	// It starts, and knows nothing of any site: all are asked twice at once.
	minutes(2, nil)
	if want := map[string]int{"shop.test": 2, "new.preview.test": 2}; !maps.Equal(asked, want) {
		t.Errorf("at the start asked %v, want %v", asked, want)
	}
	minutes(5, nil)
	got := minutes(10, nil)
	if want := map[string]int{"shop.test": 2, "new.preview.test": 2}; !maps.Equal(asked, want) || len(got) != 4 {
		t.Errorf("in ten minutes asked %v, want %v; %v", asked, want, got)
	}
	if got[0].GetProblem() != "" || got[0].GetAt() == nil || got[0].GetTook() == nil || !slices.Contains([]string{"shop", "new"}, got[0].GetSiteId()) {
		t.Errorf("check %v", got[0])
	}
	// While it does not answer, it is asked each minute.
	problems["shop.test"] = "it answered 500"
	minutes(5, nil)
	got = minutes(5, nil)
	if asked["shop.test"] != 5 || asked["new.preview.test"] != 1 {
		t.Errorf("while one is down: %v", asked)
	}
	if !slices.ContainsFunc(got, func(c *agentv1.SiteCheck) bool { return c.GetProblem() == "it answered 500" && c.GetSiteId() == "shop" }) {
		t.Errorf("checks %v", got)
	}
	// The edge being away says nothing about a site.
	noEdge = true
	if got = minutes(5, nil); len(got) != 0 || asked["shop.test"] != 5 {
		t.Errorf("without the edge: %v, %v", got, asked)
	}
	noEdge = false
	delete(problems, "shop.test")
	// It works again: the second answer, which ends an alert, comes a minute
	// after the first.
	if minutes(2, nil); asked["shop.test"] != 2 {
		t.Errorf("when it works again: %v", asked)
	}
	minutes(5, nil)
	if asked["shop.test"] != 1 {
		t.Errorf("once that is sure: %v", asked)
	}
	minutes(5, map[string]bool{"shop": true})
	if asked["shop.test"] != 5 {
		t.Errorf("while visitors get errors: %v", asked)
	}
	c.certificates = func(context.Context) ([]edgeapi.Certificate, error) { return nil, edgeapi.ErrNotRunning }
	if got = minutes(5, nil); len(got) != 0 {
		t.Errorf("without the edge's list: %v", got)
	}
}

// How a site can be shown small is read once a day, when its settings have changed, and an hour after it did not work.
func TestSiteFaces(t *testing.T) {
	shop := &agentv1.DesiredObject{Id: "shop", Generation: 1, Spec: &agentv1.DesiredObject_Site{Site: &agentv1.SiteSpec{Account: "alice", Php: &agentv1.PhpSpec{}, DocumentRoot: "/home/alice/sites/shop/public", Domains: []*agentv1.SiteDomain{
		{Name: "shop.test"}, {Name: "www.shop.test", RedirectTo: "shop.test"}, {Name: "shop.preview.test"}, {Name: "*.shop.test"},
	}}}}
	c := newSiteChecks(func(kind string) []*agentv1.DesiredObject {
		if kind == site.Kind {
			return []*agentv1.DesiredObject{shop}
		}
		return nil
	})
	c.certificates = func(context.Context) ([]edgeapi.Certificate, error) {
		return []edgeapi.Certificate{{Host: "shop.test"}}, nil
	}
	c.wordpress = func(root string) bool { return root == "/home/alice/sites/shop/public" }
	problem, looks, broken := "", 0, false
	c.ask = func(context.Context, string) (string, error) { return problem, nil }
	c.look = func(_ context.Context, host string, own func(string) bool) (*visit.Face, error) {
		looks++
		if host != "shop.test" || !own("shop.test") || !own("shop.preview.test") || own("www.shop.test") || own("*.shop.test") || own("evil.test") {
			t.Errorf("looked at %s", host)
		}
		if broken {
			return nil, context.DeadlineExceeded
		}
		return &visit.Face{Page: "https://shop.test/", Framed: true, Color: "#aabbcc"}, nil
	}
	now := time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)
	var last *agentv1.SiteFace
	pass := func(d time.Duration) int {
		looks = 0
		for end := now.Add(d); now.Before(end); {
			now = now.Add(time.Minute)
			for _, got := range c.check(t.Context(), now, nil) {
				if got.GetFace() != nil {
					last = got.GetFace()
				}
			}
		}
		return looks
	}
	problem = "it answered 500"
	if n := pass(10 * time.Minute); n != 0 {
		t.Errorf("looked %d times at one that does not work", n)
	}
	problem = ""
	if n := pass(6 * time.Hour); n != 1 || last.GetPage() != "https://shop.test/" || !last.GetFramed() || last.GetColor() != "#aabbcc" || !last.GetWordpress() {
		t.Errorf("looked %d times: %v", n, last)
	}
	if n := pass(48 * time.Hour); n != 2 {
		t.Errorf("looked %d times in two days", n)
	}
	shop.Generation = 2
	if n := pass(time.Hour); n != 1 {
		t.Errorf("looked %d times after its settings changed", n)
	}
	shop.Generation, broken = 3, true
	if n := pass(3 * time.Hour); n < 2 || n > 4 {
		t.Errorf("looked %d times in three hours in which it did not work", n)
	}
}

// The agent of a server with many sites starts: it does not ask all at once.
func TestSiteChecksAtStart(t *testing.T) {
	var sites []*agentv1.DesiredObject
	var certs []edgeapi.Certificate
	add := func(name string) {
		sites = append(sites, &agentv1.DesiredObject{Id: name, Spec: &agentv1.DesiredObject_Site{Site: &agentv1.SiteSpec{Account: "alice", Domains: []*agentv1.SiteDomain{{Name: name}}}}})
		certs = append(certs, edgeapi.Certificate{Host: name})
	}
	for i := range 200 {
		add(fmt.Sprintf("s%d.test", i))
	}
	c := newSiteChecks(func(kind string) []*agentv1.DesiredObject {
		if kind == site.Kind {
			return sites
		}
		return nil
	})
	c.certificates = func(context.Context) ([]edgeapi.Certificate, error) { return certs, nil }
	c.ask = func(context.Context, string) (string, error) { return "", nil }
	now, seen := time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC), map[string]int{}
	minute := func() int {
		now = now.Add(time.Minute)
		got := c.check(t.Context(), now, nil)
		for _, g := range got {
			seen[g.GetSiteId()]++
		}
		return len(got)
	}
	// A fifth has its turn, and 30 more.
	if n := minute(); n < 50 || n > 90 {
		t.Errorf("in the first minute it asked %d sites", n)
	}
	for range 5 {
		minute()
	}
	for _, s := range sites {
		if seen[s.GetId()] < 2 {
			t.Errorf("in six minutes it asked %s %d times", s.GetId(), seen[s.GetId()])
		}
	}
	for range 3 {
		minute()
	}
	// A new one waits for its turn: it may not be finished.
	add("late.test")
	first := 0
	for i := 1; first == 0 && i < 10; i++ {
		if minute(); seen["late.test"] > 0 {
			first = i
		}
	}
	if first == 0 || first > checkEvery {
		t.Errorf("a new one was asked in minute %d", first)
	}
}

func TestFailingSites(t *testing.T) {
	got := failing([]*agentv1.SiteSample{
		{SiteId: "few", Failed: 4}, {SiteId: "half", Failed: 5, Answered: 3, Refused: 2}, {SiteId: "some", Failed: 5, Answered: 6}, {SiteId: "all", Failed: 100},
	})
	if want := map[string]bool{"half": true, "all": true}; !maps.Equal(got, want) {
		t.Errorf("failing %v, want %v", got, want)
	}
}
