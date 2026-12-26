// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/hosting/account"
	"github.com/yacineoualid/innkeeper/internal/hosting/site"
	"github.com/yacineoualid/innkeeper/internal/hosting/siterules"
)

// TestSiteRules: the edge gets a site's rules for each name that serves it, Apache the
// pages for errors, and a site whose rules cannot be read is not served.
func TestSiteRules(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "home", "alice"), 0o710); err != nil {
		t.Fatal(err)
	}
	users := newFakeUsers(root)
	users.groups[account.WebGroup] = Group{Name: account.WebGroup, GID: 990}
	edge, web := &fakeSiteEdge{}, &fakeWeb{}
	s := &sites{edge: edge, web: web, users: users, root: root, fchown: func(int, int, int) error { return nil }}
	blog := siteObject("alice", "blog", 100000, false, &agentv1.SiteDomain{Name: "blog.example"}, &agentv1.SiteDomain{Name: "www.blog.example", RedirectTo: "blog.example"})
	blog.GetSite().Kind, blog.GetSite().Php = site.KindPHP, &agentv1.PhpSpec{Version: "8.4", MemoryLimitMib: 128, UploadMaxMib: 8, MaxExecutionSeconds: 30}
	blog.GetSite().Rules = &agentv1.SiteRulesSpec{
		Redirects: []*agentv1.SiteRedirectSpec{{From: "/old", To: "/new", ForNow: true}},
		Access:    []*agentv1.SiteAccessSpec{{Path: "/private", Kind: "password", Users: []*agentv1.SiteAccessUserSpec{{Name: "anna", PasswordHash: "h"}}}, {Path: "/", Kind: "never_from", Networks: []string{"203.0.113.7"}}},
		Headers:   []*agentv1.SiteHeaderSpec{{Name: "X-A", Value: "b"}}, NotFoundPage: "/404.html", ForbiddenPage: "/no.html", BrokenPage: "/away.html",
	}
	s.useDesired(func(string) []*agentv1.DesiredObject { return []*agentv1.DesiredObject{blog} })
	if r := s.Apply(t.Context(), blog); r.State != agentv1.ObjectState_OBJECT_STATE_READY {
		t.Fatalf("Apply = %+v", r)
	}
	want := siterules.Rules{
		Redirects: []siterules.Redirect{{From: "/old", To: "/new", ForNow: true}},
		Access:    []siterules.Access{{Path: "/private", Kind: siterules.Password, Users: []siterules.User{{Name: "anna", Hash: "h"}}}, {Path: "/", Kind: siterules.NeverFrom, Networks: []string{"203.0.113.7"}}},
		Headers:   []siterules.Header{{Name: "X-A", Value: "b"}}, Pages: siterules.Pages{NotFound: "/404.html", Forbidden: "/no.html", Broken: "/away.html"},
	}
	for _, r := range edge.routes {
		switch {
		case r.Host == "www.blog.example":
			if r.Rules != nil {
				t.Errorf("a name that redirects has rules: %+v", r.Rules)
			}
		case r.Rules == nil || !r.Rules.Equal(&want) || r.Rules.Home != "/home/alice" || r.Rules.Root != "sites/blog/public":
			t.Errorf("the rules are %+v", r.Rules)
		}
	}
	if st := web.synced[len(web.synced)-1]; len(st) != 1 || st[0].NotFoundPage != "/404.html" || st[0].ForbiddenPage != "/no.html" {
		t.Errorf("Apache has %+v", st)
	}

	// Without its rules it would let in whoever they keep out.
	blog.GetSite().Rules.Access[0].Kind = "friends"
	if r := s.Apply(t.Context(), blog); r.State != agentv1.ObjectState_OBJECT_STATE_FAILED || !strings.Contains(r.Message, "friends") || len(s.routes()) != 0 {
		t.Errorf("rules that nobody knows: %+v, %+v", r, s.routes())
	}
}

// TestAttackFilter: systemd has the filter while a site wants it, the edge hears where
// WordPress is, and the list of attacks is read.
func TestAttackFilter(t *testing.T) {
	root := t.TempDir()
	public := filepath.Join(root, "home/alice/sites/blog/public")
	if err := os.MkdirAll(public, 0o750); err != nil {
		t.Fatal(err)
	}
	users := newFakeUsers(root)
	users.groups[account.WebGroup] = Group{Name: account.WebGroup, GID: 990}
	edge := &fakeSiteEdge{}
	var ran []string
	var problem error
	s := &sites{
		edge: edge, web: &fakeWeb{}, users: users, root: root, fchown: func(int, int, int) error { return nil },
		systemctl: func(_ context.Context, args ...string) error {
			ran = append(ran, strings.Join(args, " "))
			return problem
		},
	}
	blog := siteObject("alice", "blog", 100000, false, &agentv1.SiteDomain{Name: "blog.example"})
	blog.Id = "3c20756f-fe5e-465e-83f7-e7a49e061303"
	blog.GetSite().Kind, blog.GetSite().Php = site.KindPHP, &agentv1.PhpSpec{Version: "8.4", MemoryLimitMib: 128, UploadMaxMib: 8, MaxExecutionSeconds: 30}
	s.useDesired(func(string) []*agentv1.DesiredObject { return []*agentv1.DesiredObject{blog} })
	apply := func(want agentv1.ObjectState) {
		t.Helper()
		if r := s.Apply(t.Context(), blog); r.State != want {
			t.Fatalf("Apply = %+v", r)
		}
	}
	apply(agentv1.ObjectState_OBJECT_STATE_READY)
	blog.GetSite().Rules = &agentv1.SiteRulesSpec{Filter: "refuse", FilterExceptions: []*agentv1.SiteFilterExceptionSpec{{Rule: 942100, Path: "/search"}}}
	problem = errors.New("no such unit")
	apply(agentv1.ObjectState_OBJECT_STATE_DEGRADED)
	problem = nil
	apply(agentv1.ObjectState_OBJECT_STATE_READY)
	apply(agentv1.ObjectState_OBJECT_STATE_READY)
	const on, off = "enable --now innkeeper-filter.socket", "disable --now innkeeper-filter.socket innkeeper-filter.service"
	if got := strings.Join(ran, "\n"); got != off+"\n"+on+"\n"+on {
		t.Errorf("ran\n%s", got)
	}
	if r := edge.routes[0].Rules; r.Site != blog.GetId() || r.Project != "alice" || r.WordPress || r.Filter.Mode != siterules.Refuse || r.Filter.Exceptions[0].Rule != 942100 {
		t.Errorf("the edge has %+v", r)
	}
	for _, name := range []string{"wp-load.php", "wp-includes/version.php"} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(public, name)), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(public, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if s.lookForWordPress(t.Context()); !edge.routes[0].Rules.WordPress {
		t.Error("WordPress came, and the edge does not hear of it")
	}

	attacks := func(id string) *agentv1.AgentResponse {
		resp, ok := s.answer(t.Context(), &agentv1.AgentRequest{Body: &agentv1.AgentRequest_ReadSiteAttacks{ReadSiteAttacks: &agentv1.ReadSiteAttacksRequest{SiteId: id}}})
		if !ok {
			t.Fatal("it does not answer")
		}
		return resp
	}
	if got := attacks(blog.GetId()).GetReadSiteAttacks(); got == nil || len(got.GetAttacks()) != 0 {
		t.Errorf("before the first: %v", got)
	}
	list := filepath.Join(root, "var/lib/innkeeper-filter", blog.GetId()+".json")
	if err := os.MkdirAll(filepath.Dir(list), 0o700); err != nil {
		t.Fatal(err)
	}
	text := `[{"at":"` + time.Now().UTC().Format(time.RFC3339) + `","from":"198.51.100.7","method":"GET","path":"/","refused":true,"times":3,"found":[{"rule":942100,"where":"field id"}]}]`
	if err := os.WriteFile(list, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	if a := attacks(blog.GetId()).GetReadSiteAttacks().GetAttacks(); len(a) != 1 || a[0].GetTimes() != 3 || !a[0].GetRefused() || a[0].GetSigns()[0].GetWhere() != "field id" {
		t.Errorf("the list %v", a)
	}
	if e := attacks("another").GetError(); e.GetCode() != agentv1.AgentError_CODE_NOT_FOUND {
		t.Errorf("another site's: %v", e)
	}

	blog.Deleted, ran = true, nil
	if r := s.Delete(t.Context(), blog); r.State != agentv1.ObjectState_OBJECT_STATE_DELETED || len(ran) != 1 || ran[0] != off {
		t.Errorf("removed: %+v, ran %q", r, ran)
	}
	if _, err := os.Stat(list); err == nil {
		t.Error("the list of a site that is gone stays")
	}
}
