// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/hosting/database"
	"github.com/yacineoualid/innkeeper/internal/hosting/installation"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// installations are the installations in the database, by when they began.
func (h *harness) installationIDs() []uuid.UUID {
	h.t.Helper()
	rows, err := h.st.Pool().Query(bg, `SELECT id FROM app_installations ORDER BY created_at, id`)
	if err != nil {
		h.t.Fatal(err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		h.t.Fatal(err)
	}
	return ids
}

// installationObject is an installation in its server's desired state.
func (h *harness) installationObject(node, id uuid.UUID) (db.NodeObject, *agentv1.AppInstallationSpec) {
	h.t.Helper()
	o, err := h.st.Queries().GetNodeObject(bg, db.GetNodeObjectParams{NodeID: node, Kind: installation.Kind, ObjectID: id})
	if err != nil {
		h.t.Fatalf("the installation's object: %v", err)
	}
	spec := &agentv1.DesiredObject{}
	if err := proto.Unmarshal(o.Spec, spec); err != nil {
		h.t.Fatal(err)
	}
	return o, spec.GetAppInstallation()
}

func wordPress() *hostingv1.WordPressSettings {
	return &hostingv1.WordPressSettings{Title: `Ada's "Café"`, Language: "fr_FR", AdminUser: "ada", AdminEmail: "ada@example.com"}
}

// TestInstallWordPress installs WordPress into a new site, until its server
// says that it is there.
func TestInstallWordPress(t *testing.T) {
	h := newHarness(t)
	c := h.withCatalog()
	sites := siteHandler{h.svc}
	node := h.addNode("main", time.Second, "web")
	alice := h.mustCreate("alice", "")
	h.sync()
	install := func(name, domain string, w *hostingv1.WordPressSettings) (*hostingv1.Site, error) {
		res, err := c.InstallCatalogApp(h.owner, &hostingv1.InstallCatalogAppRequest{
			ProjectId: alice.GetId(), CatalogAppId: "wordpress", Name: name, Domain: domain, AddWww: domain != "", Wordpress: w,
		})
		if res.GetApp() != nil {
			t.Error("WordPress is a container app")
		}
		return res.GetSite(), err
	}

	// Nothing is left of one that cannot begin.
	with := func(change func(w *hostingv1.WordPressSettings)) *hostingv1.WordPressSettings {
		w := wordPress()
		change(w)
		return w
	}
	for name, tc := range map[string]struct {
		site, domain string
		w            *hostingv1.WordPressSettings
	}{
		"a bad name":     {"My Blog", "blog.example", wordPress()},
		"no address":     {"blog", "", wordPress()},
		"no settings":    {"blog", "blog.example", nil},
		"no title":       {"blog", "blog.example", with(func(w *hostingv1.WordPressSettings) { w.Title = " " })},
		"no language":    {"blog", "blog.example", with(func(w *hostingv1.WordPressSettings) { w.Language = "tlh_KX" })},
		"a bad user":     {"blog", "blog.example", with(func(w *hostingv1.WordPressSettings) { w.AdminUser = "--url=x" })},
		"a bad address":  {"blog", "blog.example", with(func(w *hostingv1.WordPressSettings) { w.AdminEmail = "ada" })},
		"a taken domain": {"blog", "alice.example", wordPress()},
	} {
		if name == "a taken domain" {
			if _, err := sites.CreateSite(h.owner, &hostingv1.CreateSiteRequest{ProjectId: alice.GetId(), Name: "first", Domain: "alice.example"}); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := install(tc.site, tc.domain, tc.w); err == nil {
			t.Errorf("%s: installed", name)
		}
	}
	if _, err := c.InstallCatalogApp(h.owner, &hostingv1.InstallCatalogAppRequest{
		ProjectId: alice.GetId(), CatalogAppId: "umami", Name: "stats", Domain: "stats.example", Wordpress: wordPress(),
	}); codeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("WordPress's settings for Umami: %v", err)
	}
	var left int
	if err := h.st.Pool().QueryRow(bg, `SELECT (SELECT count(*) FROM databases) + (SELECT count(*) FROM app_installations) + (SELECT count(*) FROM sites WHERE name <> 'first')`).Scan(&left); err != nil || left != 0 {
		t.Errorf("%d rows are left, %v", left, err)
	}

	st, err := install("my-blog", "blog.example", wordPress())
	if err != nil {
		t.Fatal(err)
	}
	if st.GetKind() != hostingv1.SiteKind_SITE_KIND_PHP || st.GetPhpVersion() == "" || !st.GetLocked() || len(st.GetDomains()) != 2 ||
		st.GetInstallation().GetAppName() != "WordPress" || st.GetInstallation().GetState() != hostingv1.InstallationState_INSTALLATION_STATE_WAITING {
		t.Errorf("the site %v", st)
	}
	if d := h.auditDetails(audit.ActionSiteCreated, "site"); d["catalog"] != "wordpress, revision 1" || d["locked"] != "yes" {
		t.Errorf("audit %v", d)
	}
	dbs, err := (databaseHandler{h.svc}).ListDatabases(h.owner, &hostingv1.ListDatabasesRequest{ProjectId: alice.GetId()})
	if err != nil || len(dbs.GetDatabases()) != 1 || len(dbs.GetUsers()) != 1 || dbs.GetDatabases()[0].GetName() != "alice_my_blog" ||
		dbs.GetUsers()[0].GetName() != "alice_my_blog" || dbs.GetUsers()[0].GetGrants()[0].GetPreset() != all {
		t.Fatalf("databases %v, %v", dbs, err)
	}

	// What the server gets: the password sealed, which fits the user's.
	h.sync()
	id := h.installationIDs()[0]
	o, spec := h.installationObject(node, id)
	if o.Generation != 1 || spec.GetAccount() != "alice" || spec.GetSite() != "my-blog" || spec.GetPhpVersion() != st.GetPhpVersion() ||
		spec.GetUrl() != "https://blog.example" || spec.GetDatabase() != "alice_my_blog" || spec.GetDatabaseUser() != "alice_my_blog" {
		t.Errorf("generation %d, %v", o.Generation, spec)
	}
	if w := spec.GetWordpress(); w.GetTitle() != `Ada's "Café"` || w.GetLanguage() != "fr_FR" || w.GetAdminUser() != "ada" || w.GetAdminEmail() != "ada@example.com" {
		t.Errorf("%v", w)
	}
	sealed := spec.GetDatabasePassword()
	password, err := h.keyring.Open(sealed.GetSealed(), sealed.GetAad())
	if err != nil || sealed.GetValue() != "" || !matches(database.MariaDB, string(password), h.verifierOf(dbs.GetUsers()[0].GetId())) {
		t.Errorf("the password: %v", err)
	}
	if bytes.Contains(o.Spec, password) {
		t.Error("the stored desired state has the password")
	}

	// Its server says how far it is.
	status := func(generation int64, state, message string) *hostingv1.SiteInstallation {
		t.Helper()
		if _, err := h.st.Queries().SetNodeObjectStatus(bg, db.SetNodeObjectStatusParams{
			ObservedGeneration: generation, State: state, Message: message, Now: h.now, NodeID: node, Kind: installation.Kind, ObjectID: id,
		}); err != nil {
			t.Fatal(err)
		}
		m, err := sites.one(h.owner, uuid.MustParse(alice.GetId()), uuid.MustParse(st.GetId()))
		if err != nil {
			t.Fatal(err)
		}
		return m.GetInstallation()
	}
	if i := status(1, "progressing", "Downloading WordPress."); i.GetState() != hostingv1.InstallationState_INSTALLATION_STATE_RUNNING || i.GetMessage() != "Downloading WordPress." {
		t.Errorf("%v", i)
	}
	if i := status(1, "failed", "it stopped\nError: no network"); i.GetState() != hostingv1.InstallationState_INSTALLATION_STATE_FAILED || !strings.Contains(i.GetMessage(), "no network") {
		t.Errorf("%v", i)
	}
	// Tried again, with the site's address as it is by then.
	if _, err := sites.RemoveDomain(h.owner, &hostingv1.RemoveDomainRequest{SiteId: st.GetId(), Domain: "blog.example"}); err != nil {
		t.Fatal(err)
	}
	if _, err := sites.AddDomain(h.owner, &hostingv1.AddDomainRequest{SiteId: st.GetId(), Domain: "news.example"}); err != nil {
		t.Fatal(err)
	}
	again, err := c.RetryInstallation(h.owner, &hostingv1.RetryInstallationRequest{SiteId: st.GetId()})
	if err != nil || again.GetSite().GetInstallation().GetState() != hostingv1.InstallationState_INSTALLATION_STATE_WAITING {
		t.Fatalf("%v, %v", again, err)
	}
	h.sync()
	if o, spec := h.installationObject(node, id); o.Generation != 2 || spec.GetUrl() != "https://news.example" {
		t.Errorf("tried again: generation %d, %s", o.Generation, spec.GetUrl())
	}

	// Done: the site opens, and the password is forgotten everywhere.
	finish := func() {
		t.Helper()
		if err := h.st.TxPgx(bg, func(tx pgx.Tx, q *db.Queries) error { return h.svc.installationFinished(bg, tx, q, id, h.now) }); err != nil {
			t.Fatal(err)
		}
		h.sync()
	}
	finish()
	m, err := sites.one(h.owner, uuid.MustParse(alice.GetId()), uuid.MustParse(st.GetId()))
	if err != nil || m.GetLocked() || m.GetInstallation() != nil {
		t.Errorf("the site after it: %v, %v", m, err)
	}
	row, err := h.st.Queries().GetAppInstallation(bg, id)
	if err != nil || row.PasswordSealed != nil || row.FinishedAt == nil {
		t.Errorf("%+v, %v", row, err)
	}
	if o, spec := h.installationObject(node, id); !o.Deleted || spec.GetDatabasePassword() != nil || bytes.Contains(o.Spec, sealed.GetSealed()) {
		t.Errorf("the tombstone: %v, %v", o.Deleted, spec)
	}
	if n := h.auditCount(audit.ActionAppInstalled); n != 1 {
		t.Errorf("%d audit events", n)
	}
	// The server may say it again, and the site was closed by its owner.
	if _, err := sites.SetSiteLock(h.owner, &hostingv1.SetSiteLockRequest{SiteId: st.GetId(), Locked: true}); err != nil {
		t.Fatal(err)
	}
	finish()
	if m, err := sites.one(h.owner, uuid.MustParse(alice.GetId()), uuid.MustParse(st.GetId())); err != nil || !m.GetLocked() || h.auditCount(audit.ActionAppInstalled) != 1 {
		t.Errorf("said twice: %v, %v", m, err)
	}
	if _, err := c.RetryInstallation(h.owner, &hostingv1.RetryInstallationRequest{SiteId: st.GetId()}); codeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("trying again what is done: %v", err)
	}
	// Removing the site leaves its database: what is in it is the owner's.
	if _, err := sites.RemoveSite(h.owner, &hostingv1.RemoveSiteRequest{Id: st.GetId()}); err != nil {
		t.Fatal(err)
	}
	if dbs, err := (databaseHandler{h.svc}).ListDatabases(h.owner, &hostingv1.ListDatabasesRequest{ProjectId: alice.GetId()}); err != nil || len(dbs.GetDatabases()) != 1 {
		t.Errorf("databases %v, %v", dbs, err)
	}
}

// TestInstallShop: a shop is a WordPress with WooCommerce in it (ADR-0081).
func TestInstallShop(t *testing.T) {
	h := newHarness(t)
	c := h.withCatalog()
	node := h.addNode("main", time.Second, "web")
	alice := h.mustCreate("alice", "")
	h.sync()
	w := wordPress()
	w.Shop = true
	st := must[*hostingv1.InstallCatalogAppResponse](h)(c.InstallCatalogApp(h.owner, &hostingv1.InstallCatalogAppRequest{
		ProjectId: alice.GetId(), CatalogAppId: "wordpress", Name: "shop", Domain: "shop.example", Wordpress: w,
	})).GetSite()
	if got := st.GetInstallation().GetAppName(); got != "WordPress with WooCommerce" {
		t.Errorf("the panel calls it %q", got)
	}
	h.sync()
	if _, spec := h.installationObject(node, h.installationIDs()[0]); !spec.GetWordpress().GetShop() {
		t.Errorf("the agent learns %v", spec)
	}
}

// TestGiveUpWordPress removes a site while WordPress is being installed.
func TestGiveUpWordPress(t *testing.T) {
	h := newHarness(t)
	c := h.withCatalog()
	node := h.addNode("main", time.Second, "web")
	alice := h.mustCreate("alice", "")
	h.sync()
	install := func(name, domain string) (*hostingv1.Site, error) {
		res, err := c.InstallCatalogApp(h.owner, &hostingv1.InstallCatalogAppRequest{
			ProjectId: alice.GetId(), CatalogAppId: "wordpress", Name: name, Domain: domain, Wordpress: wordPress(),
		})
		return res.GetSite(), err
	}
	databases := func() []string {
		t.Helper()
		res, err := (databaseHandler{h.svc}).ListDatabases(h.owner, &hostingv1.ListDatabasesRequest{ProjectId: alice.GetId()})
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, d := range res.GetDatabases() {
			out = append(out, d.GetName())
		}
		for _, u := range res.GetUsers() {
			out = append(out, "user "+u.GetName())
		}
		return out
	}
	// A database of the project's own that is named like the site stays.
	if _, err := (databaseHandler{h.svc}).CreateDatabase(h.owner, &hostingv1.CreateDatabaseRequest{ProjectId: alice.GetId(), Engine: mariadb, Name: "blog"}); err != nil {
		t.Fatal(err)
	}
	st, err := install("blog", "blog.example")
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(databases(), " "); got != "alice_blog alice_blog_2 user alice_blog_2" {
		t.Errorf("databases %s", got)
	}
	h.sync()
	id := h.installationIDs()[0]
	if _, err := (siteHandler{h.svc}).RemoveSite(h.owner, &hostingv1.RemoveSiteRequest{Id: st.GetId()}); err != nil {
		t.Fatal(err)
	}
	h.sync()
	if got := strings.Join(databases(), " "); got != "alice_blog" {
		t.Errorf("databases %s", got)
	}
	if o, spec := h.installationObject(node, id); !o.Deleted || spec.GetDatabasePassword() != nil || spec.GetSite() != "blog" {
		t.Errorf("the tombstone: %v, %v", o.Deleted, spec)
	}
	// A late word from the server changes nothing.
	if err := h.st.TxPgx(bg, func(tx pgx.Tx, q *db.Queries) error { return h.svc.installationFinished(bg, tx, q, id, h.now) }); err != nil {
		t.Fatal(err)
	}
	if n := h.auditCount(audit.ActionAppInstalled); n != 0 {
		t.Errorf("%d audit events", n)
	}
	// The name is free once the server has cleaned up.
	if _, err := install("blog", "blog.example"); codeOf(err) != connect.CodeAlreadyExists || !strings.Contains(err.Error(), "still being removed") {
		t.Errorf("before the server cleaned up: %v", err)
	}
	if err := h.st.Tx(bg, func(q *db.Queries) error { return h.svc.installationDeleted(bg, q, id, h.now) }); err != nil {
		t.Fatal(err)
	}
	if _, err := install("blog", "blog.example"); err != nil {
		t.Errorf("after the server cleaned up: %v", err)
	}
	h.sync()

	// The project goes: so does an installation that goes on.
	second := h.installationIDs()[1]
	if err := h.st.TxPgx(bg, func(tx pgx.Tx, q *db.Queries) error {
		return h.svc.removeAccountInstallations(bg, tx, q, uuid.MustParse(alice.GetId()), h.now)
	}); err != nil {
		t.Fatal(err)
	}
	h.sync()
	if o, _ := h.installationObject(node, second); !o.Deleted {
		t.Error("the installation stays when its project goes")
	}
	if _, err := h.st.Queries().GetAppInstallation(bg, uuid.New()); !store.IsNotFound(err) {
		t.Errorf("no installation: %v", err)
	}
}

func TestDatabaseParts(t *testing.T) {
	for in, want := range map[string]string{"my-blog": "my_blog my_blog_2", "24h": "db_24h db_24h_2", strings.Repeat("a", 32): strings.Repeat("a", 32) + " " + strings.Repeat("a", 30) + "_2"} {
		got := databaseParts(in)
		if strings.Join(got[:2], " ") != want || len(got) != 10 {
			t.Errorf("%s: %v", in, got)
		}
		for _, p := range got {
			if err := database.CheckName(p); err != nil {
				t.Errorf("%s: %s: %v", in, p, err)
			}
		}
	}
}
