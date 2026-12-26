// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"
	"google.golang.org/protobuf/proto"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/hosting/site"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

func TestSiteRules(t *testing.T) {
	h := newHarness(t)
	sites := siteHandler{h.svc}
	node := h.addNode("main", time.Second, "web")
	alice := h.mustCreate("alice", "")
	blog := must[*hostingv1.CreateSiteResponse](h)(sites.CreateSite(h.owner, &hostingv1.CreateSiteRequest{
		ProjectId: alice.GetId(), Name: "blog", Domain: "blog.example.com", Kind: hostingv1.SiteKind_SITE_KIND_STATIC,
	})).GetSite().GetId()
	spec := func() *agentv1.SiteRulesSpec {
		t.Helper()
		h.sync()
		row, err := h.st.Queries().GetNodeObject(bg, db.GetNodeObjectParams{NodeID: node, Kind: site.Kind, ObjectID: uuid.MustParse(blog)})
		if err != nil {
			t.Fatal(err)
		}
		o := &agentv1.DesiredObject{}
		if err := proto.Unmarshal(row.Spec, o); err != nil {
			t.Fatal(err)
		}
		return o.GetSite().GetRules()
	}
	get := func() *hostingv1.GetSiteRulesResponse {
		return must[*hostingv1.GetSiteRulesResponse](h)(sites.GetSiteRules(h.owner, &hostingv1.GetSiteRulesRequest{SiteId: blog}))
	}
	set := func(version uint64, r *hostingv1.SiteRules) (*hostingv1.SetSiteRulesResponse, error) {
		return sites.SetSiteRules(h.owner, &hostingv1.SetSiteRulesRequest{SiteId: blog, Rules: r, Version: version})
	}
	if got := get(); got.GetVersion() != 0 || len(got.GetRules().GetRedirects()) != 0 || spec() != nil {
		t.Errorf("a new site has %v", got)
	}

	password := func(name, pw string) *hostingv1.SiteAccessUser {
		return &hostingv1.SiteAccessUser{Name: name, Password: pw}
	}
	rules := &hostingv1.SiteRules{
		Redirects: []*hostingv1.SiteRedirect{{From: "/old/", To: "/new"}},
		Access: []*hostingv1.SiteAccess{
			{Path: "/private", Kind: hostingv1.SiteAccessKind_SITE_ACCESS_KIND_PASSWORD, Users: []*hostingv1.SiteAccessUser{password("anna", "correct horse"), password("bert", "battery staple")}},
			{Path: "/", Kind: hostingv1.SiteAccessKind_SITE_ACCESS_KIND_NEVER_FROM, Networks: []string{"203.0.113.7/32"}},
		},
		Headers: []*hostingv1.SiteHeader{{Name: "x-frame-options", Value: "DENY"}}, ErrorPages: &hostingv1.SiteErrorPages{NotFound: "/404.html"},
	}
	got, err := set(0, rules)
	if err != nil || got.GetVersion() != 1 || got.GetRules().GetRedirects()[0].GetFrom() != "/old" || got.GetRules().GetAccess()[1].GetNetworks()[0] != "203.0.113.7" || got.GetRules().GetHeaders()[0].GetName() != "X-Frame-Options" {
		t.Fatalf("set: %v, %v", got, err)
	}
	if g := get(); g.GetVersion() != 1 || !proto.Equal(g.GetRules(), got.GetRules()) || strings.Contains(g.String(), "correct") || strings.Contains(g.String(), "$2a") {
		t.Errorf("read again: %v", g)
	}
	s := spec()
	hash := s.GetAccess()[0].GetUsers()[0].GetPasswordHash()
	if s.GetRedirects()[0].GetTo() != "/new" || s.GetNotFoundPage() != "/404.html" || s.GetAccess()[0].GetKind() != "password" || bcrypt.CompareHashAndPassword([]byte(hash), []byte("correct horse")) != nil {
		t.Errorf("the server gets %v", s)
	}
	if d := h.auditDetails(audit.ActionSiteRulesChanged, "site"); d["name"] != "blog" || d["redirects"] != "1" || d["access"] != "2" || d["headers"] != "1" {
		t.Errorf("audited %v", d)
	}

	// Who keeps their name keeps their password, unless there is a new one.
	next := got.GetRules()
	next.Access[0].Users[1].Password = "another one"
	if got, err = set(1, next); err != nil || got.GetVersion() != 2 {
		t.Fatalf("a new password: %v, %v", got, err)
	}
	if u := spec().GetAccess()[0].GetUsers(); u[0].GetPasswordHash() != hash || bcrypt.CompareHashAndPassword([]byte(u[1].GetPasswordHash()), []byte("another one")) != nil {
		t.Errorf("the passwords are %v", u)
	}
	if got, err = set(2, got.GetRules()); err != nil || got.GetVersion() != 2 {
		t.Errorf("the same again: %v, %v", got, err)
	}
	for name, tc := range map[string]struct {
		version uint64
		rules   *hostingv1.SiteRules
		code    connect.Code
		says    string
	}{
		"what somebody else changed": {1, rules, connect.CodeAborted, "somebody else"},
		"a short password":           {2, &hostingv1.SiteRules{Access: []*hostingv1.SiteAccess{{Path: "/", Kind: hostingv1.SiteAccessKind_SITE_ACCESS_KIND_PASSWORD, Users: []*hostingv1.SiteAccessUser{password("anna", "short")}}}}, connect.CodeInvalidArgument, "8 to 72"},
		"no password":                {2, &hostingv1.SiteRules{Access: []*hostingv1.SiteAccess{{Path: "/other", Kind: hostingv1.SiteAccessKind_SITE_ACCESS_KIND_PASSWORD, Users: []*hostingv1.SiteAccessUser{password("anna", "")}}}}, connect.CodeInvalidArgument, "needs a password"},
		"no kind":                    {2, &hostingv1.SiteRules{Access: []*hostingv1.SiteAccess{{Path: "/"}}}, connect.CodeInvalidArgument, "nobody knows"},
		"a circle":                   {2, &hostingv1.SiteRules{Redirects: []*hostingv1.SiteRedirect{{From: "/a", To: "/a"}}}, connect.CodeInvalidArgument, "back to itself"},
	} {
		if _, err := set(tc.version, tc.rules); connect.CodeOf(err) != tc.code || !strings.Contains(err.Error(), tc.says) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if got, err = set(2, nil); err != nil || got.GetVersion() != 3 || spec() != nil {
		t.Errorf("without rules: %v, %v", got, err)
	}
	for id, code := range map[string]connect.Code{"x": connect.CodeInvalidArgument, uuid.NewString(): connect.CodeNotFound} {
		if _, err := sites.GetSiteRules(h.owner, &hostingv1.GetSiteRulesRequest{SiteId: id}); connect.CodeOf(err) != code {
			t.Errorf("rules of %s: %v", id, err)
		}
		if _, err := sites.SetSiteRules(h.owner, &hostingv1.SetSiteRulesRequest{SiteId: id}); connect.CodeOf(err) != code {
			t.Errorf("setting those of %s: %v", id, err)
		}
	}
}
