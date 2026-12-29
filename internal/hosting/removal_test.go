// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	"github.com/yacineoualid/innkeeper/internal/hosting/container"
	"github.com/yacineoualid/innkeeper/internal/hosting/database"
	"github.com/yacineoualid/innkeeper/internal/hosting/post"
	"github.com/yacineoualid/innkeeper/internal/hosting/process"
	"github.com/yacineoualid/innkeeper/internal/hosting/site"
	"github.com/yacineoualid/innkeeper/internal/hosting/zone"
	"github.com/yacineoualid/innkeeper/internal/nodes"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// confirmAll has the servers confirm every removal that they were told of.
func (h *harness) confirmAll() {
	h.t.Helper()
	deleted := map[string]nodes.DeletedFunc{
		nodes.KindAccount: h.svc.accountDeleted, database.Kind: h.svc.databaseDeleted, database.UserKind: h.svc.databaseUserDeleted,
		process.Kind: h.svc.processDeleted, container.Kind: h.svc.containerAppDeleted, zone.Kind: h.svc.zoneDeleted, post.DomainKind: h.svc.mailDomainDeleted,
		post.ServerKind: func(context.Context, *db.Queries, uuid.UUID, time.Time) error { return nil },
		site.Kind:       func(context.Context, *db.Queries, uuid.UUID, time.Time) error { return nil },
	}
	rows, err := h.st.Pool().Query(bg, "DELETE FROM node_objects WHERE deleted RETURNING kind, object_id")
	if err != nil {
		h.t.Fatal(err)
	}
	type gone struct {
		Kind     string
		ObjectID uuid.UUID
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[gone])
	if err != nil {
		h.t.Fatal(err)
	}
	for _, o := range list {
		if deleted[o.Kind] == nil {
			h.t.Fatalf("a removed %s", o.Kind)
		}
		if err := h.st.Tx(bg, func(q *db.Queries) error { return deleted[o.Kind](bg, q, o.ObjectID, h.now) }); err != nil {
			h.t.Fatal(err)
		}
	}
}

// configuration is a project's rows as its backups have them, by table and ID,
// without the columns that change whenever something does.
func (h *harness) configuration(project string) map[string]map[string]any {
	h.t.Helper()
	rows, err := h.st.Queries().ProjectConfiguration(bg, uuid.MustParse(project))
	if err != nil {
		h.t.Fatal(err)
	}
	out := map[string]map[string]any{}
	for _, r := range rows {
		row := map[string]any{}
		if err := json.Unmarshal(r.Content, &row); err != nil {
			h.t.Fatal(err)
		}
		delete(row, "generation")
		delete(row, "updated_at")
		key := r.TableName
		for _, c := range []string{"id", "name", "site_id", "app_id", "user_id", "database_id", "plan_id", "kind", "service", "server", "prefix"} {
			if v, ok := row[c].(string); ok {
				key += " " + v
			}
		}
		if out[key] != nil {
			h.t.Fatalf("%s twice", key)
		}
		out[key] = row
	}
	return out
}

// backedUp gives a project a backup that can be used.
func (h *harness) backedUp(project string) {
	h.t.Helper()
	if _, err := h.st.Pool().Exec(bg, `WITH p AS (INSERT INTO backup_places (kind, directory, created_at, updated_at) VALUES ('directory', '/srv/' || $1, now(), now()) RETURNING id),
r AS (INSERT INTO backup_repositories (id, account_id, place_id, password_sealed, created_at) SELECT gen_random_uuid(), $1::uuid, id, 'x', now() FROM p RETURNING id)
INSERT INTO backups (account_id, repository_id, kind, state, snapshot, created_at, started_at, ended_at) SELECT $1::uuid, id, 'nightly', 'succeeded', 's', now(), now(), now() FROM r`, project); err != nil {
		h.t.Fatal(err)
	}
}

func (h *harness) remove(req *hostingv1.RemoveAccountRequest) bool {
	h.t.Helper()
	res, err := h.h.RemoveAccount(h.owner, req)
	if err != nil {
		h.t.Fatal(err)
	}
	return res.GetWaits()
}

func (h *harness) revive(project string) ([]string, error) {
	h.t.Helper()
	var out []string
	err := h.st.TxPgx(bg, func(tx pgx.Tx, q *db.Queries) error {
		a, err := q.LockHostingAccount(bg, uuid.MustParse(project))
		if err != nil {
			return err
		}
		_, out, err = h.svc.ReviveProject(bg, tx, q, a)
		return err
	})
	return out, err
}

// must is for calls whose result does not matter.
func must[T any](h *harness) func(T, error) T {
	return func(v T, err error) T {
		h.t.Helper()
		if err != nil {
			h.t.Fatal(err)
		}
		return v
	}
}

// wholeProject is a project, alice, with some of everything.
func (h *harness) wholeProject() (project, blog, shop string) {
	h.t.Helper()
	sites, procs, apps, dbs := siteHandler{h.svc}, processHandler{h.svc}, containerHandler{h.svc}, databaseHandler{h.svc}
	project = h.mustCreate("alice", "").GetId()
	h.sync()
	newSite := must[*hostingv1.CreateSiteResponse](h)
	blog = newSite(sites.CreateSite(h.owner, &hostingv1.CreateSiteRequest{
		ProjectId: project, Name: "blog", Domain: "example.com", AddWww: true, Kind: hostingv1.SiteKind_SITE_KIND_PHP,
	})).GetSite().GetId()
	must[*hostingv1.AddDomainResponse](h)(sites.AddDomain(h.owner, &hostingv1.AddDomainRequest{SiteId: blog, Domain: "example.org"}))
	must[*hostingv1.SetSiteLockResponse](h)(sites.SetSiteLock(h.owner, &hostingv1.SetSiteLockRequest{SiteId: blog, Locked: true}))
	must[*hostingv1.CreateDatabaseResponse](h)(dbs.CreateDatabase(h.owner, &hostingv1.CreateDatabaseRequest{ProjectId: project, Engine: mariadb, Name: "blog", UserName: "blog"}))
	must[*hostingv1.CreateDatabaseResponse](h)(dbs.CreateDatabase(h.owner, &hostingv1.CreateDatabaseRequest{ProjectId: project, Engine: postgres, Name: "shop", UserName: "app"}))
	api := must[*hostingv1.CreateProcessResponse](h)(procs.CreateProcess(h.owner, &hostingv1.CreateProcessRequest{
		ProjectId: project, Name: "api", Kind: hostingv1.ProcessKind_PROCESS_KIND_WEB, Settings: &hostingv1.ProcessSettings{Command: "node a.js", Runtime: node22()},
	})).GetProcess()
	must[*hostingv1.CreateProcessResponse](h)(procs.CreateProcess(h.owner, &hostingv1.CreateProcessRequest{
		ProjectId: project, Name: "web", Kind: hostingv1.ProcessKind_PROCESS_KIND_WEB, Settings: &hostingv1.ProcessSettings{Command: "node b.js", Runtime: node22()},
	}))
	for process, name := range map[string]string{"": "ALL", api.GetId(): "ONE"} {
		must[*hostingv1.SetEnvironmentVariableResponse](h)(procs.SetEnvironmentVariable(h.owner, &hostingv1.SetEnvironmentVariableRequest{
			ProjectId: project, ProcessId: process, Name: name, Value: "v", Secret: true,
		}))
	}
	shop = must[*hostingv1.CreateContainerAppResponse](h)(apps.CreateContainerApp(h.owner, &hostingv1.CreateContainerAppRequest{
		ProjectId: project, Name: "shop", File: shopFile, SetVariables: []*hostingv1.VariableInput{secret("DB_PASSWORD", "x"), setting("SITE", "y")},
	})).GetApp().GetId()
	must[*hostingv1.SetRegistryLoginResponse](h)(apps.SetRegistryLogin(h.owner, &hostingv1.SetRegistryLoginRequest{ProjectId: project, Server: "ghcr.io", Username: "me", Password: "x"}))
	front := newSite(sites.CreateSite(h.owner, &hostingv1.CreateSiteRequest{
		ProjectId: project, Name: "front", Domain: "shop.example", Kind: hostingv1.SiteKind_SITE_KIND_APP,
		AppContainer: &hostingv1.ContainerBackend{AppId: shop, Service: "web", ContainerPort: 80},
	})).GetSite().GetId()
	must[*hostingv1.AddPathRouteResponse](h)(sites.AddPathRoute(h.owner, &hostingv1.AddPathRouteRequest{SiteId: front, Prefix: "/api", ProcessId: api.GetId()}))
	must[*hostingv1.AddSshKeyResponse](h)(sshKeyHandler{h.svc}.AddSshKey(h.owner, &hostingv1.AddSshKeyRequest{ProjectId: project, Name: "laptop", PublicKey: newSSHKey(h.t)}))
	must[*hostingv1.CreateFtpAccountResponse](h)(ftpHandler{h.svc}.CreateFtpAccount(h.owner, &hostingv1.CreateFtpAccountRequest{ProjectId: project, Name: "camera", Folder: "uploads"}))
	// What was removed before the project does not come back with it.
	old := newSite(sites.CreateSite(h.owner, &hostingv1.CreateSiteRequest{ProjectId: project, Name: "old", Domain: "old.example"})).GetSite().GetId()
	must[*hostingv1.RemoveSiteResponse](h)(sites.RemoveSite(h.owner, &hostingv1.RemoveSiteRequest{Id: old}))
	h.sync()
	h.now = h.now.Add(time.Minute)
	return project, blog, shop
}

func TestRemovedProjectComesBack(t *testing.T) {
	h := newHarness(t)
	node := h.addNode("main", time.Second, "web")
	project, _, shop := h.wholeProject()
	h.backedUp(project)
	before := h.configuration(project)
	if len(before) < 20 {
		t.Fatalf("the project has %d rows only", len(before))
	}
	account := before["hosting_accounts "+project+" alice"]

	if h.remove(&hostingv1.RemoveAccountRequest{Id: project}) {
		t.Error("it waits for a backup without a place for one")
	}
	if d := h.auditEvent("hosting.account_removed"); d["name"] != "alice" || !strings.HasPrefix(d["backups"], "kept until ") {
		t.Errorf("audited %v", d)
	}
	h.sync()
	if _, err := h.revive(uuid.NewString()); err == nil {
		t.Error("a project that never was came back")
	}
	h.confirmAll()
	if a := h.account(project); a != nil {
		t.Errorf("listed still: %v", a)
	}

	// Nobody took anything: all is as it was, but it is held.
	h.now = h.now.Add(time.Hour)
	left, err := h.revive(project)
	if err != nil || len(left) != 0 {
		t.Fatalf("left out %v, %v", left, err)
	}
	h.sync()
	account["held"] = true
	compare(t, before, h.configuration(project))
	if o, spec := h.object(node.String(), project); o.Deleted || !spec.GetHeld() || spec.GetName() != "alice" || len(spec.GetSshKeys()) != 1 || len(spec.GetFtpAccounts()) != 1 {
		t.Errorf("on its server: %v, %v", o.Deleted, spec)
	}
	if _, spec := h.appObject(node, shop); spec.GetDeleteVolumes() || len(spec.GetServices()) != 2 || len(spec.GetRegistryLogins()) != 1 {
		t.Errorf("the container app: %v", spec)
	}
	if a := h.account(project); a.GetState() != hostingv1.AccountState_ACCOUNT_STATE_DATA_MISSING {
		t.Errorf("shown as %v", a.GetState())
	}
	h.exec("INSERT INTO restores (account_id, backup_at, in_place, items, folder, state, created_at) VALUES ($1, now(), true, '[]', '', 'waiting', now())", project)
	if a := h.account(project); a.GetState() != hostingv1.AccountState_ACCOUNT_STATE_RESTORING {
		t.Errorf("shown as %v", a.GetState())
	}
	h.report(h.account(project), 99, "failed", "NameTaken", "a user named alice exists")
	if a := h.account(project); a.GetState() != hostingv1.AccountState_ACCOUNT_STATE_FAILED {
		t.Errorf("shown as %v", a.GetState())
	}

	// It runs once it is released, and only once.
	for _, want := range []bool{true, false} {
		if err := h.st.TxPgx(bg, func(tx pgx.Tx, q *db.Queries) error {
			got, err := h.svc.ReleaseProject(bg, tx, q, uuid.MustParse(project))
			if got != want {
				t.Errorf("released %v", got)
			}
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	h.sync()
	if _, spec := h.object(node.String(), project); spec.GetHeld() {
		t.Error("it is held still")
	}
}

// TestPanelsDomain keeps the panel's domain, and those below it, from sites:
// new ones, and those that come back.
func TestPanelsDomain(t *testing.T) {
	h := newHarness(t)
	h.addNode("main", time.Second, "web")
	project, blog, _ := h.wholeProject()
	sites := siteHandler{h.svc}
	h.svc.cfg.PanelHost = "panel.example.net"
	for domain, want := range map[string]connect.Code{
		"panel.example.net": connect.CodeInvalidArgument, "Blog.Panel.example.net.": connect.CodeInvalidArgument,
		"example.net": 0, "mypanel.example.net": 0,
	} {
		_, err := sites.AddDomain(h.owner, &hostingv1.AddDomainRequest{SiteId: blog, Domain: domain})
		if want == 0 && err != nil || want != 0 && connect.CodeOf(err) != want {
			t.Errorf("%s: %v", domain, err)
		}
	}
	if _, err := sites.CreateSite(h.owner, &hostingv1.CreateSiteRequest{ProjectId: project, Name: "other", Domain: "panel.example.net"}); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("a new site took it: %v", err)
	}

	// The panel moved to a domain that a removed project had.
	h.backedUp(project)
	h.remove(&hostingv1.RemoveAccountRequest{Id: project})
	h.sync()
	h.confirmAll()
	h.svc.cfg.PanelHost = "example.com"
	left, err := h.revive(project)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(left, "|"); !strings.Contains(got, "came back without example.com, www.example.com") {
		t.Errorf("left out %s", got)
	}
}

// compare tells what differs between two configurations.
func compare(t *testing.T, before, after map[string]map[string]any) {
	t.Helper()
	for key, row := range before {
		for c, v := range row {
			got, _ := json.Marshal(after[key][c])
			if want, _ := json.Marshal(v); string(got) != string(want) {
				t.Errorf("%s: %s is %s, was %s", key, c, got, want)
			}
		}
	}
	for key := range after {
		if before[key] == nil {
			t.Errorf("%s is new", key)
		}
	}
}

// TestRemovedProjectWhosePlaceIsTaken has another project take the domains, the
// ports and the range of IDs of a removed one, which comes back with others.
func TestRemovedProjectWhosePlaceIsTaken(t *testing.T) {
	h := newHarness(t)
	node := h.addNode("main", time.Second, "web")
	project, blog, shop := h.wholeProject()
	h.backedUp(project)
	h.remove(&hostingv1.RemoveAccountRequest{Id: project})
	h.sync()
	h.confirmAll()
	bob := h.mustCreate("bob", "").GetId()
	h.sync()
	sites, procs, apps := siteHandler{h.svc}, processHandler{h.svc}, containerHandler{h.svc}
	must[*hostingv1.CreateSiteResponse](h)(sites.CreateSite(h.owner, &hostingv1.CreateSiteRequest{ProjectId: bob, Name: "mine", Domain: "example.com"}))
	api := must[*hostingv1.CreateProcessResponse](h)(procs.CreateProcess(h.owner, &hostingv1.CreateProcessRequest{
		ProjectId: bob, Name: "api", Kind: hostingv1.ProcessKind_PROCESS_KIND_WEB, Settings: &hostingv1.ProcessSettings{Command: "node a.js", Runtime: node22()},
	})).GetProcess()
	must[*hostingv1.CreateContainerAppResponse](h)(apps.CreateContainerApp(h.owner, &hostingv1.CreateContainerAppRequest{
		ProjectId: bob, Name: "shop", File: shopFile, SetVariables: []*hostingv1.VariableInput{setting("DB_PASSWORD", "x"), setting("SITE", "y")},
	}))
	h.sync()

	left, err := h.revive(project)
	if err != nil {
		t.Fatal(err)
	}
	// www.example.com led to example.com, so it does not come back either.
	if got := strings.Join(left, "|"); got != "The site blog came back without example.com, www.example.com: these domains are in use by now." {
		t.Errorf("left out %s", got)
	}
	h.sync()
	rows, err := h.st.Queries().ListSiteDomains(bg, []uuid.UUID{uuid.MustParse(blog)})
	if err != nil || len(rows) != 1 || rows[0].Name != "example.org" || !rows[0].IsPrimary {
		t.Errorf("its domains are %v, %v", rows, err)
	}
	var ports []int32
	if err := h.st.Pool().QueryRow(bg, `SELECT array_agg(port ORDER BY port) FROM (SELECT port FROM processes WHERE deleted_at IS NULL AND port IS NOT NULL UNION ALL SELECT port FROM container_app_ports) p`).Scan(&ports); err != nil {
		t.Fatal(err)
	}
	if all := slices.Compact(slices.Clone(ports)); len(all) != len(ports) || len(ports) != 7 {
		t.Errorf("the ports are %v", ports)
	}
	_, spec := h.appObject(node, shop)
	if spec.GetIdBase() != 1_000_065_536 {
		t.Errorf("its range of IDs starts at %d", spec.GetIdBase())
	}
	for _, s := range spec.GetServices() {
		for _, p := range s.GetPorts() {
			if uint32(ports[0]) > p.GetPort() || p.GetPort() == api.GetPort() { //nolint:gosec // a port
				t.Errorf("the service %s has the port %d", s.GetName(), p.GetPort())
			}
			if n, err := h.st.Queries().ListContainerAppPorts(bg, uuid.MustParse(shop)); err != nil || !slices.ContainsFunc(n, func(r db.ContainerAppPort) bool { return uint32(r.Port) == p.GetPort() && r.Service == s.GetName() }) { //nolint:gosec // a port
				t.Errorf("the server is told of the port %d, which is not the service's: %v, %v", p.GetPort(), n, err)
			}
		}
	}

	// Its name can be taken too, and its server can be gone.
	h.backedUp(bob)
	h.remove(&hostingv1.RemoveAccountRequest{Id: bob})
	h.sync()
	h.confirmAll()
	h.mustCreate("bob", "")
	if _, err := h.revive(bob); code(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "another project is named bob") {
		t.Errorf("with its name taken: %v", err)
	}
	h.removeNode(node)
	if _, err := h.revive(bob); code(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "server is not here any more") {
		t.Errorf("without its server: %v", err)
	}
}

// TestRemovalWithoutBackups: what nothing can bring back is not kept.
func TestRemovalWithoutBackups(t *testing.T) {
	for name, tc := range map[string]struct {
		req      *hostingv1.RemoveAccountRequest
		backedUp bool
		audited  string
		kept     bool
	}{
		"none":    {&hostingv1.RemoveAccountRequest{}, false, "none", false},
		"deleted": {&hostingv1.RemoveAccountRequest{DeleteBackups: true}, true, "deleted", true},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			h.addNode("main", time.Second, "web")
			project, _, shop := h.wholeProject()
			if tc.backedUp {
				h.backedUp(project)
			}
			tc.req.Id = project
			h.remove(tc.req)
			if d := h.auditEvent("hosting.account_removed"); d["backups"] != tc.audited {
				t.Errorf("audited %v", d)
			}
			h.sync()
			h.confirmAll()
			a, err := h.st.Queries().GetHostingAccount(bg, uuid.MustParse(project))
			if err != nil || (a.KeptUntil != nil) != tc.kept || tc.kept && a.KeptUntil.After(h.now) {
				t.Errorf("kept until %v, %v", a.KeptUntil, err)
			}
			var n int
			if err := h.st.Pool().QueryRow(bg, `SELECT (SELECT count(*) FROM removed_site_domains) + (SELECT count(*) FROM site_domains) + (SELECT count(*) FROM registry_logins)
+ (SELECT count(*) FROM sites WHERE lock_sha256 IS NOT NULL)`).Scan(&n); err != nil || n != 0 {
				t.Errorf("%d rows are left, %v", n, err)
			}
			if !tc.kept {
				if app, err := h.st.Queries().GetContainerApp(bg, uuid.MustParse(shop)); err != nil || app.File != "" || len(app.Services) != 0 {
					t.Errorf("the container app is left: %v, %v", app, err)
				}
			}
		})
	}
}

func TestLastBackup(t *testing.T) {
	h := newHarness(t)
	node := h.addNode("main", time.Second, "web")
	there, woken := true, 0
	h.svc.cfg.BackedUp = func(context.Context, *db.Queries) (bool, error) { return there, nil }
	h.svc.cfg.WakeBackups = func() { woken++ }
	project := h.mustCreate("alice", "").GetId()
	h.sync()
	if !h.list().GetBackedUp() {
		t.Error("nobody is told that projects are backed up")
	}
	for range 2 { // the second changes nothing
		if !h.remove(&hostingv1.RemoveAccountRequest{Id: project}) {
			t.Error("it does not wait for its last backup")
		}
	}
	if woken != 2 {
		t.Errorf("the backups were looked at %d times", woken)
	}
	if len(h.events.take()) != 0 || h.account(project).GetState() != hostingv1.AccountState_ACCOUNT_STATE_LAST_BACKUP {
		t.Errorf("shown as %v", h.account(project).GetState())
	}
	if d := h.auditEvent("hosting.account_removal_started"); d["name"] != "alice" {
		t.Errorf("audited %v", d)
	}
	// What is not in that backup would be lost.
	if _, err := (databaseHandler{h.svc}).CreateDatabase(h.owner, &hostingv1.CreateDatabaseRequest{ProjectId: project, Engine: mariadb, Name: "late"}); code(err) != connect.CodeFailedPrecondition {
		t.Errorf("a database in a project that leaves: %v", err)
	}
	keep := func() error {
		_, err := h.h.KeepAccount(h.owner, &hostingv1.KeepAccountRequest{Id: project})
		return err
	}
	if err := errors.Join(keep(), keep()); err != nil {
		t.Fatal(err)
	}
	if d := h.auditEvent("hosting.account_kept"); d["name"] != "alice" {
		t.Errorf("audited %v", d)
	}
	if h.account(project).GetState() == hostingv1.AccountState_ACCOUNT_STATE_LAST_BACKUP {
		t.Error("it leaves still")
	}

	// Those that cannot be backed up, or should not be, go at once.
	for name, tc := range map[string]struct {
		req    *hostingv1.RemoveAccountRequest
		before func(id string)
	}{
		"skip":     {&hostingv1.RemoveAccountRequest{SkipLastBackup: true}, func(string) {}},
		"delete":   {&hostingv1.RemoveAccountRequest{DeleteBackups: true}, func(string) {}},
		"changed":  {&hostingv1.RemoveAccountRequest{SkipLastBackup: true}, func(id string) { h.remove(&hostingv1.RemoveAccountRequest{Id: id}) }},
		"noplace":  {&hostingv1.RemoveAccountRequest{}, func(string) { there = false }},
		"held":     {&hostingv1.RemoveAccountRequest{}, func(id string) { h.exec("UPDATE hosting_accounts SET held = true WHERE id = $1", id) }},
		"noserver": {&hostingv1.RemoveAccountRequest{}, func(string) { h.removeNode(node) }},
	} {
		there = true
		tc.req.Id = h.mustCreate(name, "").GetId()
		tc.before(tc.req.GetId())
		if h.remove(tc.req) {
			t.Errorf("%s: it waits", name)
		}
		if a := h.account(tc.req.GetId()); a.GetState() != hostingv1.AccountState_ACCOUNT_STATE_REMOVING {
			t.Errorf("%s: shown as %v", name, a.GetState())
		}
		h.exec("UPDATE nodes SET removed_at = NULL")
	}
	for _, id := range []string{"x", uuid.NewString()} {
		if _, err := h.h.KeepAccount(h.owner, &hostingv1.KeepAccountRequest{Id: id}); err == nil {
			t.Errorf("%s was kept", id)
		}
	}
}

func (h *harness) exec(sql string, args ...any) {
	h.t.Helper()
	if _, err := h.st.Pool().Exec(bg, sql, args...); err != nil {
		h.t.Fatal(err)
	}
}
