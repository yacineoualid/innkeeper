// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"

	catalogfiles "github.com/yacineoualid/innkeeper/catalog"
	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/hosting/catalog"
	"github.com/yacineoualid/innkeeper/internal/nodes"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

func TestCatalogServiceAccessRules(t *testing.T) {
	methods := hostingv1.File_innkeeper_hosting_v1_catalog_proto.Services().ByName("CatalogService").Methods()
	tests := map[string]auth.Rule{
		"ListCatalogApps":   {Permission: auth.PermHostingRead},
		"InstallCatalogApp": {Permission: auth.PermHostingManage},
		"UpgradeCatalogApp": {Permission: auth.PermHostingManage},
		"RetryInstallation": {Permission: auth.PermHostingManage},
	}
	if methods.Len() != len(tests) {
		t.Errorf("%d methods, %d rules", methods.Len(), len(tests))
	}
	for i := range methods.Len() {
		m := methods.Get(i)
		want, ok := tests[string(m.Name())]
		if got := auth.RuleOf(m); !ok || got != want {
			t.Errorf("%s: %+v, want %+v", m.Name(), got, want)
		}
	}
}

// withCatalog gives the service the catalogue that comes with Innkeeper, and
// a server that says how much room it has.
func (h *harness) withCatalog() catalogHandler {
	h.t.Helper()
	c, err := catalog.Load(bg, catalogfiles.Files)
	if err != nil {
		h.t.Fatal(err)
	}
	h.svc.cfg.Catalog = c
	h.svc.ask = func(_ context.Context, _ uuid.UUID, req *agentv1.AgentRequest, timeout time.Duration) (*agentv1.AgentResponse, error) {
		if req.GetReadDiskSpace() == nil || timeout != diskTimeout {
			h.t.Errorf("asked %v within %s", req, timeout)
		}
		return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_ReadDiskSpace{
			ReadDiskSpace: &agentv1.ReadDiskSpaceResponse{FreeBytes: 5 << 30, SizeBytes: 9 << 30},
		}}, nil
	}
	return catalogHandler{h.svc}
}

func variable(app *hostingv1.ContainerApp, name string) string {
	for _, v := range app.GetVariables() {
		if v.GetName() == name {
			if v.GetSecret() {
				return "(secret)"
			}
			return v.GetValue()
		}
	}
	return ""
}

func TestListCatalogApps(t *testing.T) {
	h := newHarness(t)
	c := h.withCatalog()
	h.addNode("main", time.Second, "web")
	alice := h.mustCreate("alice", "")
	list := func() *hostingv1.ListCatalogAppsResponse {
		t.Helper()
		res, err := c.ListCatalogApps(h.owner, &hostingv1.ListCatalogAppsRequest{ProjectId: alice.GetId()})
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	res := list()
	if len(res.GetApps()) != 5 || res.GetFreeDiskBytes() != 5<<30 {
		t.Errorf("%v", res)
	}
	if g := res.GetApps()[0]; g.GetId() != "ghost" || g.GetName() != "Ghost" || g.GetMemoryBytes() == 0 || g.GetDiskBytes() == 0 ||
		g.GetSetup().GetPath() != "/ghost" || g.GetLicence() != "MIT" {
		t.Errorf("%v", g)
	}
	if l := res.GetApps()[1]; l.GetId() != "laravel" || l.GetLaravel().GetQueueWorkerCommand() != "php artisan queue:work --tries=3 --max-time=3600" ||
		l.GetLaravel().GetSchedulerCommand() != "php artisan schedule:run" || l.GetWordpress() != nil {
		t.Errorf("%v", l)
	}
	// The list is there when the server is not.
	h.svc.ask = func(context.Context, uuid.UUID, *agentv1.AgentRequest, time.Duration) (*agentv1.AgentResponse, error) {
		return nil, nodes.ErrOffline
	}
	if res := list(); len(res.GetApps()) != 5 || res.GetFreeDiskBytes() != 0 {
		t.Errorf("without the server: %v", res)
	}
	if _, err := c.ListCatalogApps(h.owner, &hostingv1.ListCatalogAppsRequest{ProjectId: uuid.NewString()}); codeOf(err) != connect.CodeNotFound {
		t.Errorf("another project: %v", err)
	}
}

func TestInstallCatalogApp(t *testing.T) {
	h := newHarness(t)
	c := h.withCatalog()
	node := h.addNode("main", time.Second, "web")
	alice := h.mustCreate("alice", "")
	h.sync()
	install := func(app, name, domain string) (*hostingv1.InstallCatalogAppResponse, error) {
		return c.InstallCatalogApp(h.owner, &hostingv1.InstallCatalogAppRequest{
			ProjectId: alice.GetId(), CatalogAppId: app, Name: name, Domain: domain, AddWww: domain != "",
		})
	}

	// Nothing is left of one that cannot be installed.
	for name, tc := range map[string]struct {
		app, name, domain string
		code              connect.Code
	}{
		"an unknown app": {"n8n", "flows", "", connect.CodeNotFound},
		"a bad name":     {"ghost", "My Blog", "blog.example", connect.CodeInvalidArgument},
		"a short name":   {"ghost", "ab", "blog.example", connect.CodeInvalidArgument},
		"a bad end":      {"ghost", "blog-", "blog.example", connect.CodeInvalidArgument},
		"a bad domain":   {"ghost", "blog", "not a domain", connect.CodeInvalidArgument},
		// Ghost must know its address, and the server's is not known yet.
		"no address": {"ghost", "blog", "", connect.CodeInvalidArgument},
	} {
		if _, err := install(tc.app, tc.name, tc.domain); codeOf(err) != tc.code {
			t.Errorf("%s: %v", name, err)
		}
	}
	res, err := install("ghost", "blog", "blog.example")
	if err != nil {
		t.Fatal(err)
	}
	app, st := res.GetApp(), res.GetSite()
	if variable(app, "URL") != "https://blog.example" || variable(app, "DB_PASSWORD") != "(secret)" || variable(app, "DB_ROOT_PASSWORD") != "(secret)" {
		t.Errorf("variables %v", app.GetVariables())
	}
	if o := app.GetCatalog(); o.GetAppId() != "ghost" || o.GetName() != "Ghost" || o.GetRevision() != 1 || o.GetChanged() || o.GetUpgrade() != nil || o.GetSetupPath() != "/ghost" {
		t.Errorf("origin %v", o)
	}
	if st.GetName() != "blog" || st.GetKind() != hostingv1.SiteKind_SITE_KIND_APP || len(st.GetDomains()) != 2 ||
		st.GetAppContainer().GetAppId() != app.GetId() || st.GetAppContainer().GetService() != "ghost" || st.GetAppContainer().GetContainerPort() != 2368 {
		t.Errorf("site %v", st)
	}
	if d := h.auditDetails(audit.ActionContainerAppCreated, "container_app"); d["catalog"] != "ghost, revision 1" || d["name"] != "blog" {
		t.Errorf("audit %v", d)
	}
	h.sync()
	if _, spec := h.appObject(node, app.GetId()); spec.GetName() != "blog" || len(spec.GetServices()) != 2 {
		t.Errorf("object %v", spec)
	}

	// A name that a site has already: the container app is not made either.
	if _, err := (siteHandler{h.svc}).CreateSite(h.owner, &hostingv1.CreateSiteRequest{ProjectId: alice.GetId(), Name: "status"}); err != nil {
		t.Fatal(err)
	}
	if _, err := install("uptime-kuma", "status", ""); codeOf(err) != connect.CodeAlreadyExists {
		t.Errorf("a site's name: %v", err)
	}
	apps, err := (containerHandler{h.svc}).ListContainerApps(h.owner, &hostingv1.ListContainerAppsRequest{ProjectId: alice.GetId()})
	if err != nil || len(apps.GetApps()) != 1 {
		t.Errorf("apps %v, %v", apps.GetApps(), err)
	}
	// An app that need not know its address does without one.
	if res, err := install("uptime-kuma", "uptime", ""); err != nil || len(res.GetApp().GetVariables()) != 0 || len(res.GetSite().GetDomains()) != 0 {
		t.Errorf("%v, %v", res, err)
	}
}

// TestRemoveCatalogApp removes an app with its site, and what a kept volume
// means for the next one.
func TestRemoveCatalogApp(t *testing.T) {
	h := newHarness(t)
	c := h.withCatalog()
	h.addNode("main", time.Second, "web")
	alice := h.mustCreate("alice", "")
	h.sync()
	install := func() (*hostingv1.InstallCatalogAppResponse, error) {
		return c.InstallCatalogApp(h.owner, &hostingv1.InstallCatalogAppRequest{ProjectId: alice.GetId(), CatalogAppId: "umami", Name: "stats", Domain: "stats.example"})
	}
	remove := func(app *hostingv1.ContainerApp, sites, volumes bool) error {
		_, err := (containerHandler{h.svc}).RemoveContainerApp(h.owner, &hostingv1.RemoveContainerAppRequest{Id: app.GetId(), RemoveSites: sites, DeleteVolumes: volumes})
		return err
	}
	first, err := install()
	if err != nil {
		t.Fatal(err)
	}
	if err := remove(first.GetApp(), false, true); codeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("with its site there: %v", err)
	}
	if err := remove(first.GetApp(), true, true); err != nil {
		t.Fatal(err)
	}
	if d := h.auditDetails(audit.ActionSiteRemoved, "site"); d["name"] != "stats" {
		t.Errorf("audit %v", d)
	}
	h.confirm(first.GetApp().GetId())

	// Its data went, so the name and the domain are free again.
	second, err := install()
	if err != nil {
		t.Fatal(err)
	}
	// A path of another site keeps the app.
	other, err := (siteHandler{h.svc}).CreateSite(h.owner, &hostingv1.CreateSiteRequest{ProjectId: alice.GetId(), Name: "main"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := (siteHandler{h.svc}).AddPathRoute(h.owner, &hostingv1.AddPathRouteRequest{
		SiteId: other.GetSite().GetId(), Prefix: "/stats", Container: second.GetSite().GetAppContainer(),
	}); err != nil {
		t.Fatal(err)
	}
	if err := remove(second.GetApp(), true, false); codeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "main") {
		t.Errorf("with a path route there: %v", err)
	}
	if sites, _ := (siteHandler{h.svc}).ListSites(h.owner, &hostingv1.ListSitesRequest{ProjectId: alice.GetId()}); len(sites.GetSites()) != 2 {
		t.Errorf("a refused removal took a site: %v", sites.GetSites())
	}
	if _, err := (siteHandler{h.svc}).RemovePathRoute(h.owner, &hostingv1.RemovePathRouteRequest{SiteId: other.GetSite().GetId(), Prefix: "/stats"}); err != nil {
		t.Fatal(err)
	}
	h.now = h.now.Add(time.Second) // after the first one's removal
	if err := remove(second.GetApp(), true, false); err != nil {
		t.Fatal(err)
	}
	h.confirm(second.GetApp().GetId())
	// Its database is there with the old password.
	if _, err := install(); codeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "choose another name") {
		t.Errorf("over kept data: %v", err)
	}
}

func TestUpgradeCatalogApp(t *testing.T) {
	h := newHarness(t)
	c := h.withCatalog()
	h.addNode("main", time.Second, "web")
	alice := h.mustCreate("alice", "")
	h.sync()
	containers := containerHandler{h.svc}
	install := func(name string) *hostingv1.ContainerApp {
		t.Helper()
		res, err := c.InstallCatalogApp(h.owner, &hostingv1.InstallCatalogAppRequest{ProjectId: alice.GetId(), CatalogAppId: "umami", Name: name, Domain: name + ".example"})
		if err != nil {
			t.Fatal(err)
		}
		return res.GetApp()
	}
	now := func(id string) *hostingv1.ContainerApp {
		t.Helper()
		app, err := containers.one(h.owner, uuid.MustParse(alice.GetId()), uuid.MustParse(id))
		if err != nil {
			t.Fatal(err)
		}
		return app
	}
	upgrade := func(id string, revision uint32) error {
		_, err := c.UpgradeCatalogApp(h.owner, &hostingv1.UpgradeCatalogAppRequest{Id: id, Revision: revision})
		return err
	}
	stats, byHand := install("stats"), install("numbers")
	if err := upgrade(stats.GetId(), 1); codeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("without a newer file: %v", err)
	}
	if _, err := containers.UpdateContainerApp(h.owner, &hostingv1.UpdateContainerAppRequest{Id: byHand.GetId(), File: byHand.GetFile() + "# mine\n"}); err != nil {
		t.Fatal(err)
	}

	// The next release of Innkeeper has a newer file, with a variable more.
	next := h.svc.cfg.Catalog
	i := slices.IndexFunc(next, func(a catalog.App) bool { return a.ID == "umami" })
	next[i].Revision, next[i].Notes = 3, "Umami keeps its sessions."
	next[i].Variables = append(next[i].Variables, catalog.Variable{Name: "SESSION_KEY", From: catalog.HexKey}, catalog.Variable{Name: "SITE", From: catalog.URL})
	next[i].File = strings.Replace(next[i].File, "      APP_SECRET:", "      SESSION_KEY: ${SESSION_KEY}\n      SITE: ${SITE}\n      APP_SECRET:", 1)

	up := now(stats.GetId()).GetCatalog().GetUpgrade()
	if up.GetRevision() != 3 || up.GetNotes() != "Umami keeps its sessions." || !strings.Contains(up.GetFile(), "SESSION_KEY") {
		t.Errorf("upgrade %v", up)
	}
	if err := upgrade(stats.GetId(), 2); codeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("another revision: %v", err)
	}
	if o := now(byHand.GetId()).GetCatalog(); !o.GetChanged() || o.GetUpgrade() == nil {
		t.Errorf("changed by hand: %v", o)
	}
	if err := upgrade(byHand.GetId(), 3); codeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "by hand") {
		t.Errorf("one changed by hand: %v", err)
	}
	before, err := h.st.Queries().ListContainerAppVariables(bg, uuid.MustParse(stats.GetId()))
	if err != nil {
		t.Fatal(err)
	}
	if err := upgrade(stats.GetId(), 3); err != nil {
		t.Fatal(err)
	}
	app := now(stats.GetId())
	if o := app.GetCatalog(); o.GetRevision() != 3 || o.GetChanged() || o.GetUpgrade() != nil {
		t.Errorf("afterwards %v", o)
	}
	if variable(app, "SESSION_KEY") != "(secret)" || variable(app, "SITE") != "https://stats.example" || !strings.Contains(app.GetFile(), "SESSION_KEY") {
		t.Errorf("variables %v", app.GetVariables())
	}
	// The database's password is what it was.
	after, err := h.st.Queries().ListContainerAppVariables(bg, uuid.MustParse(stats.GetId()))
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range before {
		for _, a := range after {
			if a.Name == b.Name && string(a.Sealed) != string(b.Sealed) {
				t.Errorf("%s changed", a.Name)
			}
		}
	}
	if d := h.auditDetails(audit.ActionContainerAppUpdated, "container_app"); d["catalog"] != "umami, revision 3" || d["secrets_set"] != "SESSION_KEY" {
		t.Errorf("audit %v", d)
	}
	// An app of the user's own is not from the catalogue.
	own, err := containers.CreateContainerApp(h.owner, &hostingv1.CreateContainerAppRequest{ProjectId: alice.GetId(), Name: "own", File: "services: {a: {image: nginx}}"})
	if err != nil || own.GetApp().GetCatalog() != nil {
		t.Fatalf("%v, %v", own, err)
	}
	if err := upgrade(own.GetApp().GetId(), 3); codeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("an app of one's own: %v", err)
	}
}

// TestCatalogAppFollowsItsSite: an app that knows its address gets the new
// one when its site moves.
func TestCatalogAppFollowsItsSite(t *testing.T) {
	h := newHarness(t)
	c := h.withCatalog()
	node := h.addNode("main", time.Second, "web")
	alice := h.mustCreate("alice", "")
	if err := h.st.Queries().SaveSetupAnswers(bg, db.SaveSetupAnswersParams{Answers: []byte(`{"identity": {"publicIpv4": "203.0.113.10"}}`), Now: h.now}); err != nil {
		t.Fatal(err)
	}
	h.sync()
	res, err := c.InstallCatalogApp(h.owner, &hostingv1.InstallCatalogAppRequest{ProjectId: alice.GetId(), CatalogAppId: "ghost", Name: "blog"})
	if err != nil {
		t.Fatal(err)
	}
	sites, containers := siteHandler{h.svc}, containerHandler{h.svc}
	id := res.GetApp().GetId()
	address := func() string {
		t.Helper()
		app, err := containers.one(h.owner, uuid.MustParse(alice.GetId()), uuid.MustParse(id))
		if err != nil {
			t.Fatal(err)
		}
		return variable(app, "URL")
	}
	add := func(domain string) {
		t.Helper()
		if _, err := sites.AddDomain(h.owner, &hostingv1.AddDomainRequest{SiteId: res.GetSite().GetId(), Domain: domain}); err != nil {
			t.Fatal(err)
		}
	}
	remove := func(domain string) {
		t.Helper()
		if _, err := sites.RemoveDomain(h.owner, &hostingv1.RemoveDomainRequest{SiteId: res.GetSite().GetId(), Domain: domain}); err != nil {
			t.Fatal(err)
		}
	}
	const preview = "https://blog-alice.203-0-113-10.sslip.io"
	if got := address(); got != preview {
		t.Errorf("without a domain: %s", got)
	}
	add("blog.example")
	if got := address(); got != "https://blog.example" {
		t.Errorf("with its first domain: %s", got)
	}
	h.sync()
	if _, spec := h.appObject(node, id); !strings.Contains(spec.String(), "https://blog.example") {
		t.Errorf("the server does not know: %v", spec)
	}
	add("other.example")
	if got := address(); got != "https://blog.example" {
		t.Errorf("with a second domain: %s", got)
	}
	remove("other.example")
	remove("blog.example")
	if got := address(); got != preview {
		t.Errorf("without its domains: %s", got)
	}
	// An address that people gave it stays.
	if _, err := containers.UpdateContainerApp(h.owner, &hostingv1.UpdateContainerAppRequest{
		Id: id, File: res.GetApp().GetFile(), SetVariables: []*hostingv1.VariableInput{setting("URL", "https://mine.example")},
	}); err != nil {
		t.Fatal(err)
	}
	add("blog.example")
	if got := address(); got != "https://mine.example" {
		t.Errorf("an address of one's own: %s", got)
	}
}
