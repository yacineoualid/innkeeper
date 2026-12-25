// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/hosting/site"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// TestContainerSites: sites and path routes send requests to a container
// app's service, which stays while they do.
func TestContainerSites(t *testing.T) {
	h := newHarness(t)
	sites, apps := siteHandler{h.svc}, containerHandler{h.svc}
	node := h.addNode("main", time.Second, "web")
	alice := h.mustCreate("alice", "")
	bob := h.mustCreate("bobby", "")
	h.sync()
	newApp := func(project *hostingv1.Account, name string) *hostingv1.ContainerApp {
		t.Helper()
		res, err := apps.CreateContainerApp(h.owner, &hostingv1.CreateContainerAppRequest{
			ProjectId: project.GetId(), Name: name, File: shopFile,
			SetVariables: []*hostingv1.VariableInput{secret("DB_PASSWORD", "x"), setting("SITE", "x")},
		})
		if err != nil {
			t.Fatal(err)
		}
		return res.GetApp()
	}
	shop, bobs := newApp(alice, "shop"), newApp(bob, "shop")
	web := func(a *hostingv1.ContainerApp) *hostingv1.ContainerBackend {
		return &hostingv1.ContainerBackend{AppId: a.GetId(), Service: "web", ContainerPort: 80}
	}
	const kind = hostingv1.SiteKind_SITE_KIND_APP
	res, err := sites.CreateSite(h.owner, &hostingv1.CreateSiteRequest{ProjectId: alice.GetId(), Name: "store", Domain: "store.example", Kind: kind, AppContainer: web(shop)})
	if err != nil {
		t.Fatal(err)
	}
	store := res.GetSite()
	want := &hostingv1.ContainerBackend{AppId: shop.GetId(), AppName: "shop", Service: "web", ContainerPort: 80}
	if store.GetAppName() != "shop" || store.GetAppProcessId() != "" || !proto.Equal(store.GetAppContainer(), want) {
		t.Errorf("store = %v", store)
	}
	if d := h.auditDetails(audit.ActionSiteCreated, "site"); d["app"] != "shop: web, port 80" {
		t.Errorf("audit %v", d)
	}
	process, err := (processHandler{h.svc}).CreateProcess(h.owner, &hostingv1.CreateProcessRequest{
		ProjectId: alice.GetId(), Name: "api", Kind: hostingv1.ProcessKind_PROCESS_KIND_WEB,
		Settings: &hostingv1.ProcessSettings{Command: "node a.js", Runtime: node22()},
	})
	if err != nil {
		t.Fatal(err)
	}
	api := process.GetProcess()
	for name, tc := range map[string]struct {
		c       *hostingv1.ContainerBackend
		process string
		code    connect.Code
	}{
		"another project's":  {web(bobs), "", connect.CodeNotFound},
		"no such app":        {&hostingv1.ContainerBackend{AppId: uuid.NewString(), Service: "web", ContainerPort: 80}, "", connect.CodeNotFound},
		"not an ID":          {&hostingv1.ContainerBackend{AppId: "shop"}, "", connect.CodeInvalidArgument},
		"no such service":    {&hostingv1.ContainerBackend{AppId: shop.GetId(), Service: "mail", ContainerPort: 80}, "", connect.CodeInvalidArgument},
		"no such port":       {&hostingv1.ContainerBackend{AppId: shop.GetId(), Service: "web", ContainerPort: 8080}, "", connect.CodeInvalidArgument},
		"the server's port":  {&hostingv1.ContainerBackend{AppId: shop.GetId(), Service: "web", ContainerPort: 20001}, "", connect.CodeInvalidArgument},
		"a web app as well":  {web(shop), api.GetId(), connect.CodeInvalidArgument},
		"neither":            {nil, "", connect.CodeInvalidArgument},
		"a port out of size": {&hostingv1.ContainerBackend{AppId: shop.GetId(), Service: "web", ContainerPort: 1<<32 - 1}, "", connect.CodeInvalidArgument},
	} {
		if _, err := sites.CreateSite(h.owner, &hostingv1.CreateSiteRequest{ProjectId: alice.GetId(), Name: "other", Kind: kind, AppContainer: tc.c, AppProcessId: tc.process}); code(err) != tc.code {
			t.Errorf("a site for %s: %v, want %v", name, err, tc.code)
		}
		if _, err := sites.AddPathRoute(h.owner, &hostingv1.AddPathRouteRequest{SiteId: store.GetId(), Prefix: "/x", Container: tc.c, ProcessId: tc.process}); code(err) != tc.code {
			t.Errorf("a route for %s: %v, want %v", name, err, tc.code)
		}
	}

	// Path routes, to either kind of app.
	added, err := sites.AddPathRoute(h.owner, &hostingv1.AddPathRouteRequest{SiteId: store.GetId(), Prefix: "/db", Container: &hostingv1.ContainerBackend{AppId: shop.GetId(), Service: "db", ContainerPort: 5432}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sites.AddPathRoute(h.owner, &hostingv1.AddPathRouteRequest{SiteId: store.GetId(), Prefix: "/api", ProcessId: api.GetId()}); err != nil {
		t.Fatal(err)
	}
	if r := added.GetSite().GetPathRoutes(); len(r) != 1 || r[0].GetContainer().GetService() != "db" || r[0].GetContainer().GetAppName() != "shop" || r[0].GetProcessId() != "" {
		t.Errorf("path routes %v", r)
	}
	if d := h.auditDetails(audit.ActionPathRouteAdded, "site"); d["app"] != "api" && d["app"] != "shop: db, port 5432" {
		t.Errorf("audit %v", d)
	}

	// The server gets its own ports of theirs.
	spec := func() *agentv1.SiteSpec {
		t.Helper()
		h.sync()
		row, err := h.st.Queries().GetNodeObject(bg, db.GetNodeObjectParams{NodeID: node, Kind: site.Kind, ObjectID: uuid.MustParse(store.GetId())})
		if err != nil {
			t.Fatal(err)
		}
		o := &agentv1.DesiredObject{}
		if err := proto.Unmarshal(row.Spec, o); err != nil {
			t.Fatal(err)
		}
		return o.GetSite()
	}
	portOf := func(service int) uint32 { return shop.GetServices()[service].GetPorts()[0].GetPort() }
	sp := spec()
	if sp.GetKind() != "app" || sp.GetAppPort() != portOf(1) || len(sp.GetPathRoutes()) != 2 ||
		sp.GetPathRoutes()[0].GetPort() != api.GetPort() || sp.GetPathRoutes()[1].GetPort() != portOf(0) {
		t.Errorf("spec %v, services %v", sp, shop.GetServices())
	}

	// The app keeps the ports that the site uses, and stays.
	update := func(file string) error {
		_, err := apps.UpdateContainerApp(h.owner, &hostingv1.UpdateContainerAppRequest{Id: shop.GetId(), File: file})
		return err
	}
	if err := update(strings.Replace(shopFile, `"8080:80"`, `"8080:81"`, 1)); code(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "the site store sends requests to port 80 of the service web") {
		t.Errorf("taking the site's port away: %v", err)
	}
	if err := update(strings.Replace(shopFile, `    expose: ["5432"]`+"\n", "", 1)); code(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "port 5432 of the service db") {
		t.Errorf("taking the route's port away: %v", err)
	}
	if err := update(strings.Replace(shopFile, `"8080:80"`, `"9090:80", "81"`, 1)); err != nil {
		t.Errorf("a change that keeps them: %v", err)
	}
	if got := spec(); got.GetAppPort() != sp.GetAppPort() {
		t.Errorf("the server's port changed: %v", got)
	}
	_, err = apps.RemoveContainerApp(h.owner, &hostingv1.RemoveContainerAppRequest{Id: shop.GetId()})
	if code(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "shop serves store: change or remove that site first") {
		t.Errorf("removing a used app: %v", err)
	}

	// Saved without an app, the site keeps it; it can change to a web app
	// and back.
	for name, tc := range map[string]struct {
		req  *hostingv1.UpdateSiteRequest
		port func() uint32
	}{
		"the same":        {&hostingv1.UpdateSiteRequest{}, func() uint32 { return portOf(1) }},
		"a web app":       {&hostingv1.UpdateSiteRequest{AppProcessId: api.GetId()}, api.GetPort},
		"a container app": {&hostingv1.UpdateSiteRequest{AppContainer: web(shop)}, func() uint32 { return portOf(1) }},
	} {
		tc.req.Id, tc.req.Kind = store.GetId(), kind
		if _, err := sites.UpdateSite(h.owner, tc.req); err != nil {
			t.Errorf("%s: %v", name, err)
		} else if got := spec().GetAppPort(); name != "the same" && got != tc.port() {
			t.Errorf("%s: port %d", name, got)
		}
	}
	// Static again, only the route is left; without it, the app may go.
	if up, err := sites.UpdateSite(h.owner, &hostingv1.UpdateSiteRequest{Id: store.GetId(), Kind: hostingv1.SiteKind_SITE_KIND_STATIC}); err != nil || up.GetSite().GetAppContainer() != nil || up.GetSite().GetAppName() != "" {
		t.Errorf("static: %v, %v", up, err)
	}
	if _, err := sites.UpdateSite(h.owner, &hostingv1.UpdateSiteRequest{Id: store.GetId(), Kind: kind}); code(err) != connect.CodeInvalidArgument {
		t.Errorf("an App site without an app: %v", err)
	}
	if _, err := apps.RemoveContainerApp(h.owner, &hostingv1.RemoveContainerAppRequest{Id: shop.GetId()}); code(err) != connect.CodeFailedPrecondition {
		t.Errorf("removing an app that a route uses: %v", err)
	}
	if _, err := sites.RemovePathRoute(h.owner, &hostingv1.RemovePathRouteRequest{SiteId: store.GetId(), Prefix: "/db"}); err != nil {
		t.Fatal(err)
	}
	if _, err := apps.RemoveContainerApp(h.owner, &hostingv1.RemoveContainerAppRequest{Id: shop.GetId()}); err != nil {
		t.Errorf("removing it at last: %v", err)
	}
}

// TestSiteWhileAppGoes: a site that is given an app while the app is being
// removed waits for the removal, and does not get it.
func TestSiteWhileAppGoes(t *testing.T) {
	h := newHarness(t)
	sites, apps := siteHandler{h.svc}, containerHandler{h.svc}
	h.addNode("main", time.Second, "web")
	alice := h.mustCreate("alice", "")
	res, err := sites.CreateSite(h.owner, &hostingv1.CreateSiteRequest{ProjectId: alice.GetId(), Name: "store"})
	if err != nil {
		t.Fatal(err)
	}
	app, err := apps.CreateContainerApp(h.owner, &hostingv1.CreateContainerAppRequest{ProjectId: alice.GetId(), Name: "shop", File: "services: {web: {image: nginx, ports: ['80']}}"})
	if err != nil {
		t.Fatal(err)
	}
	web := &hostingv1.ContainerBackend{AppId: app.GetApp().GetId(), Service: "web", ContainerPort: 80}
	calls := map[string]func() error{
		"a path route": func() error {
			_, err := sites.AddPathRoute(h.owner, &hostingv1.AddPathRouteRequest{SiteId: res.GetSite().GetId(), Prefix: "/x", Container: web})
			return err
		},
		"a changed site": func() error {
			_, err := sites.UpdateSite(h.owner, &hostingv1.UpdateSiteRequest{Id: res.GetSite().GetId(), Kind: hostingv1.SiteKind_SITE_KIND_APP, AppContainer: web})
			return err
		},
		"a new site": func() error {
			_, err := sites.CreateSite(h.owner, &hostingv1.CreateSiteRequest{ProjectId: alice.GetId(), Name: "other", Kind: hostingv1.SiteKind_SITE_KIND_APP, AppContainer: web})
			return err
		},
	}
	type result struct {
		name string
		err  error
	}
	done := make(chan result, len(calls))
	err = h.st.Tx(bg, func(q *db.Queries) error {
		if _, _, err := lockContainerApp(bg, q, web.GetAppId()); err != nil {
			return err
		}
		if _, err := q.RemoveContainerApp(bg, db.RemoveContainerAppParams{ID: uuid.MustParse(web.GetAppId()), Now: h.now}); err != nil {
			return err
		}
		for name, call := range calls {
			go func() { done <- result{name, call()} }()
		}
		select {
		case r := <-done:
			t.Errorf("%s did not wait for the removal: %v", r.name, r.err)
			done <- r
		case <-time.After(300 * time.Millisecond):
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for range calls {
		if r := <-done; code(r.err) != connect.CodeNotFound {
			t.Errorf("%s: %v, want no such app", r.name, r.err)
		}
	}
}
