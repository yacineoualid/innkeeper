// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/hosting/site"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

func TestSiteCacheAccessRules(t *testing.T) {
	methods := hostingv1.File_innkeeper_hosting_v1_sites_proto.Services().ByName("SiteService").Methods()
	for _, name := range []string{"SetSiteCache", "EmptySiteCache"} {
		if got := auth.RuleOf(methods.ByName(protoreflect.Name(name))); got != (auth.Rule{Permission: auth.PermHostingManage}) {
			t.Errorf("%s: %+v", name, got)
		}
	}
}

func TestSiteCache(t *testing.T) {
	h := newHarness(t)
	sites := siteHandler{h.svc}
	node := h.addNode("main", time.Second, "web")
	alice := h.mustCreate("alice", "")
	h.sync()
	create := func(name string, kind hostingv1.SiteKind) string {
		t.Helper()
		res, err := sites.CreateSite(h.owner, &hostingv1.CreateSiteRequest{ProjectId: alice.GetId(), Name: name, Domain: name + ".example.com", Kind: kind})
		if err != nil {
			t.Fatal(err)
		}
		if res.GetSite().GetCacheSeconds() != 0 {
			t.Error("a new site has a cache")
		}
		return res.GetSite().GetId()
	}
	blog, static := create("blog", hostingv1.SiteKind_SITE_KIND_PHP), create("plain", hostingv1.SiteKind_SITE_KIND_STATIC)
	object := func(id string) (generation int64, seconds uint32) {
		t.Helper()
		h.sync()
		row, err := h.st.Queries().GetNodeObject(bg, db.GetNodeObjectParams{NodeID: node, Kind: site.Kind, ObjectID: uuid.MustParse(id)})
		if err != nil {
			t.Fatal(err)
		}
		o := &agentv1.DesiredObject{}
		if err := proto.Unmarshal(row.Spec, o); err != nil {
			t.Fatal(err)
		}
		return row.Generation, o.GetSite().GetPageCacheSeconds()
	}
	set := func(id string, seconds uint32) (*hostingv1.Site, error) {
		res, err := sites.SetSiteCache(h.owner, &hostingv1.SetSiteCacheRequest{SiteId: id, Seconds: seconds})
		return res.GetSite(), err
	}
	empty := func(id string) connect.Code {
		_, err := sites.EmptySiteCache(h.owner, &hostingv1.EmptySiteCacheRequest{SiteId: id})
		return connect.CodeOf(err)
	}
	if g, seconds := object(blog); g != 1 || seconds != 0 {
		t.Errorf("a new site: generation %d, %d seconds", g, seconds)
	}
	if got := empty(blog); got != connect.CodeFailedPrecondition {
		t.Errorf("emptying what is not there: %v", got)
	}

	st, err := set(blog, 60)
	if err != nil || st.GetCacheSeconds() != 60 {
		t.Fatalf("on: %+v, %v", st, err)
	}
	if g, seconds := object(blog); g != 2 || seconds != 60 {
		t.Errorf("on: generation %d, %d seconds", g, seconds)
	}
	if d := h.auditDetails(audit.ActionSiteCacheChanged, "site"); d["name"] != "blog" || d["seconds"] != "60" || len(d) != 2 {
		t.Errorf("audit %v", d)
	}
	if _, err := set(blog, 60); err != nil {
		t.Error(err)
	}
	if g, _ := object(blog); g != 2 {
		t.Errorf("the same again made generation %d", g)
	}
	// The test's server has no stream.
	if got := empty(blog); got != connect.CodeFailedPrecondition {
		t.Errorf("emptying on a server that is offline: %v", got)
	}

	for name, tc := range map[string]struct {
		id      string
		seconds uint32
		code    connect.Code
	}{
		"for a moment":   {blog, 5, connect.CodeInvalidArgument},
		"for a day":      {blog, 86400, connect.CodeInvalidArgument},
		"a static site":  {static, 60, connect.CodeFailedPrecondition},
		"no such site":   {uuid.NewString(), 60, connect.CodeNotFound},
		"what is no ID":  {"blog", 60, connect.CodeInvalidArgument},
		"off, a static":  {static, 0, 0},
		"off once again": {blog, 0, 0},
	} {
		if _, err := set(tc.id, tc.seconds); tc.code == 0 && err != nil || tc.code != 0 && connect.CodeOf(err) != tc.code {
			t.Errorf("%s: %v", name, err)
		}
	}

	// A site that turns static keeps the setting for when it turns back, and its
	// server has none meanwhile.
	if _, err := set(blog, 600); err != nil {
		t.Fatal(err)
	}
	for kind, want := range map[hostingv1.SiteKind]uint32{hostingv1.SiteKind_SITE_KIND_STATIC: 0, hostingv1.SiteKind_SITE_KIND_PHP: 600} {
		res, err := sites.UpdateSite(h.owner, &hostingv1.UpdateSiteRequest{Id: blog, Kind: kind})
		if err != nil || res.GetSite().GetCacheSeconds() != 600 {
			t.Fatalf("as %v: %+v, %v", kind, res.GetSite(), err)
		}
		if _, seconds := object(blog); seconds != want {
			t.Errorf("as %v: %d seconds, want %d", kind, seconds, want)
		}
	}
}
