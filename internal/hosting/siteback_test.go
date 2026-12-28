// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yacineoualid/innkeeper/internal/store/storetest"

	"connectrpc.com/connect/v2"

	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
)

// TestPutSiteBack: a site that somebody removed by mistake comes back as it was.
func TestPutSiteBack(t *testing.T) {
	h := newHarness(t)
	sites, procs := siteHandler{h.svc}, processHandler{h.svc}
	h.addNode("main", time.Second, "web")
	alice, bob := h.mustCreate("alice", "").GetId(), h.mustCreate("bobby", "").GetId()
	h.sync()
	list := func(project string) *hostingv1.ListSitesResponse {
		t.Helper()
		return must[*hostingv1.ListSitesResponse](h)(sites.ListSites(h.owner, &hostingv1.ListSitesRequest{ProjectId: project}))
	}
	create := func(req *hostingv1.CreateSiteRequest) *hostingv1.Site {
		t.Helper()
		return must[*hostingv1.CreateSiteResponse](h)(sites.CreateSite(h.owner, req)).GetSite()
	}
	remove := func(id string) {
		t.Helper()
		must[*hostingv1.RemoveSiteResponse](h)(sites.RemoveSite(h.owner, &hostingv1.RemoveSiteRequest{Id: id}))
		h.now = h.now.Add(time.Minute)
	}
	back := func(id string) (*hostingv1.PutSiteBackResponse, error) {
		return sites.PutSiteBack(h.owner, &hostingv1.PutSiteBackRequest{SiteId: id})
	}
	api := must[*hostingv1.CreateProcessResponse](h)(procs.CreateProcess(h.owner, &hostingv1.CreateProcessRequest{
		ProjectId: alice, Name: "api", Kind: hostingv1.ProcessKind_PROCESS_KIND_WEB, Settings: &hostingv1.ProcessSettings{Command: "node server.js", Runtime: node22()},
	})).GetProcess()

	// With settings, domains, a path route, and closed to visitors.
	blog := create(&hostingv1.CreateSiteRequest{ProjectId: alice, Name: "blog", Domain: "example.com", AddWww: true, Kind: hostingv1.SiteKind_SITE_KIND_PHP})
	id := blog.GetId()
	must[*hostingv1.AddDomainResponse](h)(sites.AddDomain(h.owner, &hostingv1.AddDomainRequest{SiteId: id, Domain: "example.org"}))
	must[*hostingv1.AddPathRouteResponse](h)(sites.AddPathRoute(h.owner, &hostingv1.AddPathRouteRequest{SiteId: id, Prefix: "/api", ProcessId: api.GetId()}))
	must[*hostingv1.SetSiteCacheResponse](h)(sites.SetSiteCache(h.owner, &hostingv1.SetSiteCacheRequest{SiteId: id, Seconds: 60}))
	must[*hostingv1.SetSiteLockResponse](h)(sites.SetSiteLock(h.owner, &hostingv1.SetSiteLockRequest{SiteId: id, Locked: true}))
	before := list(alice).GetSites()[0]
	if len(list(alice).GetRemoved()) != 0 {
		t.Error("a site that is there is on the list")
	}
	if _, err := back(id); code(err) != connect.CodeNotFound {
		t.Errorf("a site that is there: %v", err)
	}
	remove(id)
	gone := list(alice).GetRemoved()
	if len(gone) != 1 || gone[0].GetName() != "blog" || !slices.Equal(gone[0].GetDomains(), []string{"example.com", "example.org", "www.example.com"}) || len(list(bob).GetRemoved()) != 0 {
		t.Fatalf("removed: %v", gone)
	}
	res, err := back(id)
	if err != nil || len(res.GetLeftOut()) != 0 {
		t.Fatalf("%v, %v", res, err)
	}
	after := list(alice).GetSites()[0]
	if !slices.Equal(domainsOf(after), domainsOf(before)) || after.GetId() != id || after.GetPhpVersion() != before.GetPhpVersion() || after.GetCacheSeconds() != 60 ||
		!after.GetLocked() || len(after.GetPathRoutes()) != 1 || after.GetPathRoutes()[0].GetProcessName() != "api" || len(list(alice).GetRemoved()) != 0 {
		t.Errorf("it came back as\n%v\nand was\n%v", after, before)
	}
	if d := h.auditDetails(audit.ActionSitePutBack, "site"); d["name"] != "blog" || d["domains"] != "example.com,example.org,www.example.com" {
		t.Errorf("audit %v", d)
	}

	// Without what is gone or somebody else's by now.
	remove(id)
	create(&hostingv1.CreateSiteRequest{ProjectId: bob, Name: "taken", Domain: "example.com"})
	must[*hostingv1.RemoveProcessResponse](h)(procs.RemoveProcess(h.owner, &hostingv1.RemoveProcessRequest{Id: api.GetId()}))
	if res, err = back(id); err != nil {
		t.Fatal(err)
	}
	if got := domainsOf(res.GetSite()); !slices.Equal(got, []string{"example.org*"}) || len(res.GetSite().GetPathRoutes()) != 0 {
		t.Errorf("%v, %v", got, res.GetSite().GetPathRoutes())
	}
	if got := strings.Join(res.GetLeftOut(), " "); got != "example.com did not come back: another site has it now. www.example.com did not come back: it led to example.com. The path /api did not come back: the app api, to which it led, is gone." {
		t.Errorf("left out: %s", got)
	}

	// Another site has its name.
	remove(id)
	other := create(&hostingv1.CreateSiteRequest{ProjectId: alice, Name: "blog"})
	if _, err := back(id); code(err) != connect.CodeAlreadyExists || len(list(alice).GetRemoved()) != 0 {
		t.Errorf("its name is taken: %v", err)
	}
	// Of two with one name, the last is on the list.
	remove(other.GetId())
	if gone := list(alice).GetRemoved(); len(gone) != 1 || gone[0].GetId() != other.GetId() {
		t.Errorf("removed: %v", gone)
	}
	// Not for ever.
	h.now = h.now.Add(siteKeptFor)
	if _, err := back(other.GetId()); code(err) != connect.CodeNotFound || len(list(alice).GetRemoved()) != 0 {
		t.Errorf("after 30 days: %v", err)
	}
	storetest.Happened(t, h.st, "project.created project.created site.created site.removed site.restored site.removed site.created site.restored site.removed site.created site.removed")
}

// TestPutSiteBackApp: an App site needs its app.
func TestPutSiteBackApp(t *testing.T) {
	h := newHarness(t)
	sites, procs := siteHandler{h.svc}, processHandler{h.svc}
	h.addNode("main", time.Second, "web")
	project := h.mustCreate("alice", "").GetId()
	h.sync()
	api := must[*hostingv1.CreateProcessResponse](h)(procs.CreateProcess(h.owner, &hostingv1.CreateProcessRequest{
		ProjectId: project, Name: "api", Kind: hostingv1.ProcessKind_PROCESS_KIND_WEB, Settings: &hostingv1.ProcessSettings{Command: "node server.js", Runtime: node22()},
	})).GetProcess()
	shop := must[*hostingv1.CreateSiteResponse](h)(sites.CreateSite(h.owner, &hostingv1.CreateSiteRequest{
		ProjectId: project, Name: "shop", Domain: "shop.example", Kind: hostingv1.SiteKind_SITE_KIND_APP, AppProcessId: api.GetId(),
	})).GetSite()
	must[*hostingv1.RemoveSiteResponse](h)(sites.RemoveSite(h.owner, &hostingv1.RemoveSiteRequest{Id: shop.GetId()}))
	res := must[*hostingv1.PutSiteBackResponse](h)(sites.PutSiteBack(h.owner, &hostingv1.PutSiteBackRequest{SiteId: shop.GetId()}))
	if res.GetSite().GetAppName() != "api" || !slices.Equal(domainsOf(res.GetSite()), []string{"shop.example*"}) {
		t.Errorf("%v", res.GetSite())
	}
	must[*hostingv1.RemoveSiteResponse](h)(sites.RemoveSite(h.owner, &hostingv1.RemoveSiteRequest{Id: shop.GetId()}))
	must[*hostingv1.RemoveProcessResponse](h)(procs.RemoveProcess(h.owner, &hostingv1.RemoveProcessRequest{Id: api.GetId()}))
	if list := must[*hostingv1.ListSitesResponse](h)(sites.ListSites(h.owner, &hostingv1.ListSitesRequest{ProjectId: project})); len(list.GetRemoved()) != 0 {
		t.Errorf("without its app: %v", list.GetRemoved())
	}
	if _, err := sites.PutSiteBack(h.owner, &hostingv1.PutSiteBackRequest{SiteId: shop.GetId()}); code(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "the app that shop showed is gone") {
		t.Errorf("without its app: %v", err)
	}
}
