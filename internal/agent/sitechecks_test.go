// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/edge/edgeapi"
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
		siteObject("shop", nil), siteObject("new", nil), siteObject("none", nil), gone,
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
	// Its domain does not point here yet.
	certs = append(certs, edgeapi.Certificate{Host: "new.preview.test"})
	c.certificates = func(context.Context) ([]edgeapi.Certificate, error) { return certs, nil }
	var mu sync.Mutex
	asked, problems, noEdge := map[string]int{}, map[string]string{}, false
	c.ask = func(_ context.Context, host string) (string, error) {
		mu.Lock()
		defer mu.Unlock()
		asked[host]++
		if noEdge {
			return "", errNoEdge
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

	// After a start nothing is known of a site, so it is asked twice in a row.
	got := minutes(10, nil)
	if want := map[string]int{"shop.test": 3, "new.preview.test": 3}; !maps.Equal(asked, want) || len(got) != 6 {
		t.Errorf("in the first ten minutes asked %v, want %v; %v", asked, want, got)
	}
	got = minutes(10, nil)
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
	// Two good answers in a row end the alert, so they come in two minutes.
	delete(problems, "shop.test")
	if minutes(2, nil); asked["shop.test"] != 2 {
		t.Errorf("once it answers again: %v", asked)
	}
	if minutes(5, nil); asked["shop.test"] != 1 {
		t.Errorf("once it is well: %v", asked)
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

func TestFailingSites(t *testing.T) {
	got := failing([]*agentv1.SiteSample{
		{SiteId: "few", Failed: 4}, {SiteId: "half", Failed: 5, Answered: 3, Refused: 2}, {SiteId: "some", Failed: 5, Answered: 6}, {SiteId: "all", Failed: 100},
	})
	if want := map[string]bool{"half": true, "all": true}; !maps.Equal(got, want) {
		t.Errorf("failing %v, want %v", got, want)
	}
}

func TestAskSite(t *testing.T) {
	status, much := http.StatusOK, 0
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != "example.com" || r.URL.Path != "/" || !strings.HasPrefix(r.UserAgent(), "Innkeeper-Check/") {
			t.Errorf("asked %s%s as %s", r.Host, r.URL, r.UserAgent())
		}
		w.Header().Set("Location", "https://elsewhere.test/")
		w.Header().Set("X-Much", strings.Repeat("x", much))
		w.WriteHeader(status)
	}))
	defer srv.Close()
	address := srv.Listener.Addr().String()
	for code, want := range map[int]string{200: "", 302: "", 401: "", 404: "", 500: "it answered 500 (Internal Server Error)", 502: "it answered 502 (Bad Gateway)", 599: "it answered 599"} {
		status = code
		if got, err := askSite(t.Context(), address, "example.com"); got != want || err != nil {
			t.Errorf("%d: %q, %v", code, got, err)
		}
	}
	much, status = 2*maxAnswerHeader, http.StatusOK
	if got, err := askSite(t.Context(), address, "example.com"); got != "the connection broke off" || err != nil {
		t.Errorf("an endless header: %q, %v", got, err)
	}
	if got, err := askSite(t.Context(), address, "other.test"); got != "its certificate is for another name" || err != nil {
		t.Errorf("another name: %q, %v", got, err)
	}

	// Something listens, and hangs up.
	var lc net.ListenConfig
	ln, err := lc.Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			_ = conn.Close()
		}
	}()
	if got, err := askSite(t.Context(), ln.Addr().String(), "example.com"); got != "the connection broke off" || err != nil {
		t.Errorf("hung up: %q, %v", got, err)
	}
	_ = ln.Close()
	if got, err := askSite(t.Context(), ln.Addr().String(), "example.com"); got != "" || !errors.Is(err, errNoEdge) {
		t.Errorf("nothing listens: %q, %v", got, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if got, err := askSite(ctx, address, "example.com"); got != "" || !errors.Is(err, context.Canceled) {
		t.Errorf("the agent stops: %q, %v", got, err)
	}
}

func TestCheckLeaf(t *testing.T) {
	end := time.Date(2026, 12, 24, 0, 0, 0, 0, time.UTC)
	cs := tls.ConnectionState{PeerCertificates: []*x509.Certificate{{DNSNames: []string{"a.test"}, NotAfter: end}}}
	if err := checkLeaf(cs, "a.test", end.Add(-time.Hour)); err != nil {
		t.Error(err)
	}
	if err := checkLeaf(cs, "a.test", end.Add(time.Hour)); err == nil || err.Error() != "its certificate ran out on 24 December 2026" {
		t.Errorf("ran out: %v", err)
	}
	if err := checkLeaf(tls.ConnectionState{}, "a.test", end); err == nil {
		t.Error("no certificate was fine")
	}
}
