// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"context"
	"encoding/json"
	"errors"
	"net/netip"
	"slices"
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
	"github.com/yacineoualid/innkeeper/internal/jobs"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

const (
	mariadb  = hostingv1.DatabaseEngine_DATABASE_ENGINE_MARIADB
	postgres = hostingv1.DatabaseEngine_DATABASE_ENGINE_POSTGRESQL
	all      = hostingv1.DatabasePreset_DATABASE_PRESET_ALL
	readOnly = hostingv1.DatabasePreset_DATABASE_PRESET_READ_ONLY
)

// verifierOf returns the verifier stored for a user.
func (h *harness) verifierOf(id string) string {
	h.t.Helper()
	u, err := h.st.Queries().GetDatabaseUser(bg, uuid.MustParse(id))
	if err != nil {
		h.t.Fatal(err)
	}
	return u.Verifier
}

// auditDetails returns the details of the newest audit event of an action.
func (h *harness) auditDetails(action, targetType string) map[string]string {
	h.t.Helper()
	rows, err := h.st.Queries().ListAuditEventsNewestFirst(bg, db.ListAuditEventsNewestFirstParams{MaxCount: 50})
	if err != nil {
		h.t.Fatal(err)
	}
	for _, r := range rows {
		if r.Action == action {
			details := map[string]string{}
			if err := json.Unmarshal(r.Details, &details); err != nil {
				h.t.Fatal(err)
			}
			if r.ActorUserID == nil || *r.ActorUserID != h.ownerID || r.TargetType != targetType {
				h.t.Errorf("%s: event %+v", action, r)
			}
			return details
		}
	}
	h.t.Fatalf("no %s audit event", action)
	return nil
}

// matches reports whether a password matches a stored verifier: MariaDB's
// is the same for one password; PostgreSQL's is salted, so its form is
// checked.
func matches(engine, password, verifier string) bool {
	if engine == database.PostgreSQL {
		return database.CheckVerifier(engine, verifier) == nil && !strings.Contains(verifier, password)
	}
	v, _ := database.Verifier(engine, password)
	return v == verifier
}

func TestDatabases(t *testing.T) {
	h := newHarness(t)
	dbs := databaseHandler{h.svc}
	h.addNode("main", time.Second, "web")
	alice := h.mustCreate("alice", "")
	bob := h.mustCreate("bobby", "")
	h.events.take()

	// A MariaDB database with a user that has all privileges on it.
	res, err := dbs.CreateDatabase(h.owner, &hostingv1.CreateDatabaseRequest{
		ProjectId: alice.GetId(), Engine: mariadb, Name: "shop", UserName: "shop",
	})
	if err != nil {
		t.Fatal(err)
	}
	shop, user, password := res.GetDatabase(), res.GetUser(), res.GetPassword()
	if shop.GetName() != "alice_shop" || shop.GetHost() != "localhost" || shop.GetPort() != 3306 ||
		shop.GetState() != hostingv1.DatabaseState_DATABASE_STATE_WAITING || shop.GetEngine() != mariadb {
		t.Errorf("database = %v", shop)
	}
	if user.GetName() != "alice_shop" || len(user.GetGrants()) != 1 || user.GetGrants()[0].GetDatabaseName() != "alice_shop" ||
		user.GetGrants()[0].GetPreset() != all || user.GetConnectionLimit() != 20 {
		t.Errorf("user = %v", user)
	}
	if len(password) != database.PasswordLength || !matches(database.MariaDB, password, h.verifierOf(user.GetId())) {
		t.Errorf("password %q, verifier %s", password, h.verifierOf(user.GetId()))
	}
	if d := h.auditDetails(audit.ActionDatabaseCreated, "database"); d["name"] != "alice_shop" || d["user"] != "alice_shop" || d["engine"] != "mariadb" {
		t.Errorf("audit: %v", d)
	}
	if got := h.events.take(); len(got) != 2 || got[0].Type != EventDatabaseChanged || got[1].Type != EventDatabaseUserChanged {
		t.Errorf("events = %v", got)
	}

	// PostgreSQL: its own host and port, and a user cannot take a
	// database's name.
	res, err = dbs.CreateDatabase(h.owner, &hostingv1.CreateDatabaseRequest{ProjectId: alice.GetId(), Engine: postgres, Name: "app"})
	if err != nil {
		t.Fatal(err)
	}
	app := res.GetDatabase()
	if app.GetHost() != "127.0.0.1" || app.GetPort() != 5433 || res.GetUser() != nil || res.GetPassword() != "" {
		t.Errorf("PostgreSQL database = %v", res)
	}
	h.events.take()

	for _, tc := range []struct {
		name string
		req  *hostingv1.CreateDatabaseRequest
		code connect.Code
	}{
		{"a taken name", &hostingv1.CreateDatabaseRequest{ProjectId: alice.GetId(), Engine: mariadb, Name: "shop"}, connect.CodeAlreadyExists},
		{"a bad name", &hostingv1.CreateDatabaseRequest{ProjectId: alice.GetId(), Engine: mariadb, Name: "Shop!"}, connect.CodeInvalidArgument},
		{"a bad user name", &hostingv1.CreateDatabaseRequest{ProjectId: alice.GetId(), Engine: mariadb, Name: "s2", UserName: "x-y"}, connect.CodeInvalidArgument},
		{"no engine", &hostingv1.CreateDatabaseRequest{ProjectId: alice.GetId(), Name: "s3"}, connect.CodeInvalidArgument},
		{"a PostgreSQL user named as its database", &hostingv1.CreateDatabaseRequest{ProjectId: alice.GetId(), Engine: postgres, Name: "s4", UserName: "s4"}, connect.CodeInvalidArgument},
		{"a PostgreSQL user named as another database", &hostingv1.CreateDatabaseRequest{ProjectId: alice.GetId(), Engine: postgres, Name: "s5", UserName: "app"}, connect.CodeAlreadyExists},
		{"an unknown project", &hostingv1.CreateDatabaseRequest{ProjectId: uuid.NewString(), Engine: mariadb, Name: "s6"}, connect.CodeNotFound},
	} {
		if _, err := dbs.CreateDatabase(h.owner, tc.req); code(err) != tc.code {
			t.Errorf("%s: %v, want %v", tc.name, err, tc.code)
		}
	}
	// The refused PostgreSQL user rolled its database back.
	if _, err := dbs.CreateDatabase(h.owner, &hostingv1.CreateDatabaseRequest{ProjectId: alice.GetId(), Engine: postgres, Name: "s5"}); err != nil {
		t.Errorf("the name of a refused request stayed taken: %v", err)
	}
	// MariaDB names may be the same as PostgreSQL's, and another project's
	// databases have its own prefix.
	if _, err := dbs.CreateDatabase(h.owner, &hostingv1.CreateDatabaseRequest{ProjectId: alice.GetId(), Engine: mariadb, Name: "app"}); err != nil {
		t.Errorf("a MariaDB database named as a PostgreSQL one: %v", err)
	}
	res, err = dbs.CreateDatabase(h.owner, &hostingv1.CreateDatabaseRequest{ProjectId: bob.GetId(), Engine: mariadb, Name: "shop"})
	if err != nil || res.GetDatabase().GetName() != "bobby_shop" {
		t.Fatalf("bob's database: %v, %v", res, err)
	}
	bobShop := res.GetDatabase()
	h.events.take()

	// A read-only user; grants are checked against the project's databases
	// of the same engine.
	grant := func(d *hostingv1.Database, p hostingv1.DatabasePreset) *hostingv1.DatabaseGrant {
		return &hostingv1.DatabaseGrant{DatabaseId: d.GetId(), Preset: p}
	}
	for _, tc := range []struct {
		name   string
		grants []*hostingv1.DatabaseGrant
	}{
		{"another project's database", []*hostingv1.DatabaseGrant{grant(bobShop, all)}},
		{"another engine's database", []*hostingv1.DatabaseGrant{grant(app, all)}},
		{"no preset", []*hostingv1.DatabaseGrant{grant(shop, hostingv1.DatabasePreset_DATABASE_PRESET_UNSPECIFIED)}},
		{"a database twice", []*hostingv1.DatabaseGrant{grant(shop, all), grant(shop, readOnly)}},
		{"a bad ID", []*hostingv1.DatabaseGrant{{DatabaseId: "x", Preset: all}}},
	} {
		_, err := dbs.CreateDatabaseUser(h.owner, &hostingv1.CreateDatabaseUserRequest{
			ProjectId: alice.GetId(), Engine: mariadb, Name: "report", Grants: tc.grants,
		})
		if code(err) != connect.CodeInvalidArgument {
			t.Errorf("%s: %v", tc.name, err)
		}
	}
	ures, err := dbs.CreateDatabaseUser(h.owner, &hostingv1.CreateDatabaseUserRequest{
		ProjectId: alice.GetId(), Engine: mariadb, Name: "report", Grants: []*hostingv1.DatabaseGrant{grant(shop, readOnly)},
	})
	if err != nil {
		t.Fatal(err)
	}
	report := ures.GetUser()
	if report.GetName() != "alice_report" || report.GetGrants()[0].GetPreset() != readOnly || ures.GetPassword() == password {
		t.Errorf("report = %v", ures)
	}
	if _, err := dbs.CreateDatabaseUser(h.owner, &hostingv1.CreateDatabaseUserRequest{
		ProjectId: alice.GetId(), Engine: mariadb, Name: "report",
	}); code(err) != connect.CodeAlreadyExists {
		t.Errorf("a taken user name: %v", err)
	}
	if d := h.auditDetails(audit.ActionDatabaseUserCreated, "database_user"); d["grants"] != "alice_shop:read_only" {
		t.Errorf("audit: %v", d)
	}
	h.events.take()

	// The list.
	list, err := dbs.ListDatabases(h.owner, &hostingv1.ListDatabasesRequest{ProjectId: alice.GetId()})
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, d := range list.GetDatabases() {
		names = append(names, d.GetName())
	}
	if !slices.Equal(names, []string{"alice_app", "alice_shop", "alice_app", "alice_s5"}) || len(list.GetUsers()) != 2 {
		t.Errorf("list: %v, %d users", names, len(list.GetUsers()))
	}

	// Grants and passwords change; each change is the user's next
	// generation.
	if _, err := dbs.SetDatabaseGrants(h.owner, &hostingv1.SetDatabaseGrantsRequest{
		UserId: report.GetId(), Grants: []*hostingv1.DatabaseGrant{grant(bobShop, all)},
	}); code(err) != connect.CodeInvalidArgument {
		t.Errorf("a grant on another project's database: %v", err)
	}
	g, err := dbs.SetDatabaseGrants(h.owner, &hostingv1.SetDatabaseGrantsRequest{
		UserId: report.GetId(), Grants: []*hostingv1.DatabaseGrant{grant(shop, all)},
	})
	if err != nil || g.GetUser().GetGrants()[0].GetPreset() != all {
		t.Errorf("SetDatabaseGrants = %v, %v", g, err)
	}
	old := h.verifierOf(report.GetId())
	r, err := dbs.ResetDatabasePassword(h.owner, &hostingv1.ResetDatabasePasswordRequest{UserId: report.GetId()})
	if err != nil || r.GetPassword() == ures.GetPassword() || h.verifierOf(report.GetId()) == old ||
		!matches(database.MariaDB, r.GetPassword(), h.verifierOf(report.GetId())) {
		t.Errorf("ResetDatabasePassword = %v, %v", r, err)
	}
	if d := h.auditDetails(audit.ActionDatabasePasswordReset, "database_user"); d["name"] != "alice_report" {
		t.Errorf("audit: %v", d)
	}
	// No event holds a password or a verifier.
	events, err := h.st.Queries().ListAuditEventsNewestFirst(bg, db.ListAuditEventsNewestFirstParams{MaxCount: 100})
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range events {
		for _, secret := range []string{password, ures.GetPassword(), r.GetPassword(), h.verifierOf(report.GetId()), h.verifierOf(user.GetId())} {
			if secret != "" && strings.Contains(string(e.Details), secret) {
				t.Errorf("%s holds a secret: %s", e.Action, e.Details)
			}
		}
	}
	for _, id := range []string{uuid.NewString(), "x"} {
		if _, err := dbs.ResetDatabasePassword(h.owner, &hostingv1.ResetDatabasePasswordRequest{UserId: id}); err == nil {
			t.Errorf("reset for %q", id)
		}
	}
	// No password is stored anywhere.
	var found bool
	if err := h.st.Pool().QueryRow(bg, `SELECT EXISTS (
		SELECT 1 FROM database_users WHERE verifier LIKE '%' || $1 || '%'
		UNION ALL SELECT 1 FROM audit_events WHERE details::text LIKE '%' || $1 || '%')`, r.GetPassword()).Scan(&found); err != nil || found {
		t.Errorf("the password is in the database: %v, %v", found, err)
	}
}

// object returns a database or user object on a node, with its spec.
func (h *harness) dbObject(node uuid.UUID, kind, id string) (db.NodeObject, *agentv1.DesiredObject) {
	h.t.Helper()
	row, err := h.st.Queries().GetNodeObject(bg, db.GetNodeObjectParams{NodeID: node, Kind: kind, ObjectID: uuid.MustParse(id)})
	if store.IsNotFound(err) {
		return row, nil
	}
	if err != nil {
		h.t.Fatal(err)
	}
	o := &agentv1.DesiredObject{}
	if err := proto.Unmarshal(row.Spec, o); err != nil {
		h.t.Fatal(err)
	}
	return row, o
}

func TestDatabasePlacement(t *testing.T) {
	h := newHarness(t)
	dbs := databaseHandler{h.svc}
	q := h.st.Queries()
	node := h.addNode("main", time.Second, "web")
	alice := h.mustCreate("alice", "")
	h.sync()
	res, err := dbs.CreateDatabase(h.owner, &hostingv1.CreateDatabaseRequest{
		ProjectId: alice.GetId(), Engine: postgres, Name: "shop", UserName: "app",
	})
	if err != nil {
		t.Fatal(err)
	}
	shop, user := res.GetDatabase(), res.GetUser()
	h.sync()

	row, o := h.dbObject(node, database.Kind, shop.GetId())
	if d := o.GetDatabase(); row.Generation != 1 || d.GetAccount() != "alice" || d.GetEngine() != "postgresql" || d.GetName() != "alice_shop" {
		t.Errorf("database object: %v %v", row, o)
	}
	row, o = h.dbObject(node, database.UserKind, user.GetId())
	u := o.GetDatabaseUser()
	if row.Generation != 1 || u.GetName() != "alice_app" || u.GetConnectionLimit() != 20 ||
		database.CheckVerifier(database.PostgreSQL, u.GetVerifier()) != nil || len(u.GetGrants()) != 1 ||
		u.GetGrants()[0].GetDatabase() != "alice_shop" || u.GetGrants()[0].GetPreset() != "all" {
		t.Errorf("user object: %v", u)
	}

	// What the server reports shows in the list.
	if _, err := q.SetNodeObjectStatus(bg, db.SetNodeObjectStatusParams{
		ObservedGeneration: 1, State: "degraded", Reason: "EngineNotAvailable", Message: "not yet", Now: h.now,
		NodeID: node, Kind: database.Kind, ObjectID: uuid.MustParse(shop.GetId()),
	}); err != nil {
		t.Fatal(err)
	}
	list, err := dbs.ListDatabases(h.owner, &hostingv1.ListDatabasesRequest{ProjectId: alice.GetId()})
	if err != nil {
		t.Fatal(err)
	}
	if d := list.GetDatabases()[0]; d.GetState() != hostingv1.DatabaseState_DATABASE_STATE_DEGRADED || d.GetReason() != "EngineNotAvailable" {
		t.Errorf("reported: %v", d)
	}
	if u := list.GetUsers()[0]; u.GetState() != hostingv1.DatabaseState_DATABASE_STATE_APPLYING {
		t.Errorf("user not yet applied: %v", u.GetState())
	}

	// Removing the database: a tombstone with its last spec, and its user
	// loses the grant at its next generation.
	if _, err := dbs.RemoveDatabase(h.owner, &hostingv1.RemoveDatabaseRequest{Id: shop.GetId()}); err != nil {
		t.Fatal(err)
	}
	if d := h.auditDetails(audit.ActionDatabaseRemoved, "database"); d["name"] != "alice_shop" {
		t.Errorf("audit: %v", d)
	}
	h.sync()
	if row, o := h.dbObject(node, database.Kind, shop.GetId()); !row.Deleted || row.Generation != 2 || o.GetDatabase().GetName() != "alice_shop" {
		t.Errorf("after removal: %v %v", row, o)
	}
	if row, o := h.dbObject(node, database.UserKind, user.GetId()); row.Generation != 2 || len(o.GetDatabaseUser().GetGrants()) != 0 {
		t.Errorf("the user after its database went: %v %v", row, o)
	}
	if _, err := dbs.RemoveDatabase(h.owner, &hostingv1.RemoveDatabaseRequest{Id: shop.GetId()}); code(err) != connect.CodeNotFound {
		t.Errorf("removed twice: %v", err)
	}
	// The name stays taken until the server confirms that it dropped the
	// database, so a new one cannot be dropped in its place.
	again := &hostingv1.CreateDatabaseRequest{ProjectId: alice.GetId(), Engine: postgres, Name: "shop"}
	if _, err := dbs.CreateDatabase(h.owner, again); code(err) != connect.CodeAlreadyExists {
		t.Errorf("a name still being dropped: %v", err)
	}
	err = h.st.Tx(bg, func(q *db.Queries) error { return h.svc.databaseDeleted(bg, q, uuid.MustParse(shop.GetId()), h.now) })
	if err != nil {
		t.Fatal(err)
	}
	res, err = dbs.CreateDatabase(h.owner, again)
	if err != nil {
		t.Fatalf("after the server dropped it: %v", err)
	}
	h.sync()

	// A database removed before it reached its server is gone at once.
	unplaced, err := dbs.CreateDatabase(h.owner, &hostingv1.CreateDatabaseRequest{ProjectId: alice.GetId(), Engine: postgres, Name: "tmp"})
	if err != nil {
		t.Fatal(err)
	}
	h.events.take()
	if _, err := dbs.RemoveDatabase(h.owner, &hostingv1.RemoveDatabaseRequest{Id: unplaced.GetDatabase().GetId()}); err != nil {
		t.Fatal(err)
	}
	h.sync()
	if d, err := q.GetDatabase(bg, uuid.MustParse(unplaced.GetDatabase().GetId())); err != nil || d.DeletedAt == nil {
		t.Errorf("never placed: %v, %v", d.DeletedAt, err)
	}

	// Removing the user; then the project, with its databases and users.
	if _, err := dbs.RemoveDatabaseUser(h.owner, &hostingv1.RemoveDatabaseUserRequest{Id: user.GetId()}); err != nil {
		t.Fatal(err)
	}
	if _, err := dbs.ResetDatabasePassword(h.owner, &hostingv1.ResetDatabasePasswordRequest{UserId: user.GetId()}); code(err) != connect.CodeNotFound {
		t.Errorf("a removed user's password: %v", err)
	}
	h.sync()
	if row, _ := h.dbObject(node, database.UserKind, user.GetId()); !row.Deleted {
		t.Errorf("removed user: %v", row)
	}
	second, err := dbs.CreateDatabaseUser(h.owner, &hostingv1.CreateDatabaseUserRequest{
		ProjectId: alice.GetId(), Engine: postgres, Name: "other",
		Grants: []*hostingv1.DatabaseGrant{{DatabaseId: res.GetDatabase().GetId(), Preset: readOnly}},
	})
	if err != nil {
		t.Fatal(err)
	}
	h.sync()
	if _, err := h.h.RemoveAccount(h.owner, &hostingv1.RemoveAccountRequest{Id: alice.GetId()}); err != nil {
		t.Fatal(err)
	}
	h.sync()
	if row, _ := h.dbObject(node, database.Kind, res.GetDatabase().GetId()); !row.Deleted {
		t.Errorf("the project's database after its removal: %v", row)
	}
	if row, _ := h.dbObject(node, database.UserKind, second.GetUser().GetId()); !row.Deleted {
		t.Errorf("the project's user after its removal: %v", row)
	}
	if _, err := dbs.CreateDatabase(h.owner, &hostingv1.CreateDatabaseRequest{ProjectId: alice.GetId(), Engine: mariadb, Name: "late"}); code(err) != connect.CodeNotFound {
		t.Errorf("a database in a project being removed: %v", err)
	}
}

func TestReadDatabaseSizes(t *testing.T) {
	h := newHarness(t)
	dbs := databaseHandler{h.svc}
	h.addNode("main", time.Second, "web")
	alice := h.mustCreate("alice", "")
	empty := h.mustCreate("bobby", "")
	h.sync()
	res, err := dbs.CreateDatabase(h.owner, &hostingv1.CreateDatabaseRequest{ProjectId: alice.GetId(), Engine: mariadb, Name: "shop"})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		project string
		code    connect.Code
	}{
		{"x", connect.CodeInvalidArgument},
		{uuid.NewString(), connect.CodeNotFound},
		// The test's server has no stream open.
		{alice.GetId(), connect.CodeFailedPrecondition},
	} {
		if _, err := dbs.ReadDatabaseSizes(h.owner, &hostingv1.ReadDatabaseSizesRequest{ProjectId: tc.project}); code(err) != tc.code {
			t.Errorf("ReadDatabaseSizes(%s) = %v, want %v", tc.project, err, tc.code)
		}
	}
	// A project without databases does not ask its server.
	if r, err := dbs.ReadDatabaseSizes(h.owner, &hostingv1.ReadDatabaseSizesRequest{ProjectId: empty.GetId()}); err != nil || len(r.GetSizes()) != 0 || r.GetReadAt() == nil {
		t.Errorf("no databases: %v, %v", r, err)
	}

	rows, err := h.st.Queries().ListDatabases(bg, uuid.MustParse(alice.GetId()))
	if err != nil {
		t.Fatal(err)
	}
	got := matchSizes(rows, []*agentv1.DatabaseSize{
		{Name: "alice_shop", Engine: "mariadb", Bytes: 4096},
		{Name: "alice_shop", Engine: "postgresql", Bytes: 1}, // not the project's
		{Name: "bobby_shop", Engine: "mariadb", Bytes: 2},    // another project's
	})
	if len(got) != 1 || got[0].GetDatabaseId() != res.GetDatabase().GetId() || got[0].GetBytes() != 4096 {
		t.Errorf("matchSizes = %v", got)
	}
}

func TestFindDatabaseUses(t *testing.T) {
	h := newHarness(t)
	dbs := databaseHandler{h.svc}
	h.addNode("main", time.Second, "web")
	alice := h.mustCreate("alice", "")
	h.sync()
	uses := func(project string) (*hostingv1.FindDatabaseUsesResponse, error) {
		return dbs.FindDatabaseUses(h.owner, &hostingv1.FindDatabaseUsesRequest{ProjectId: project})
	}
	var asked *agentv1.FindDatabaseUsesRequest
	h.svc.ask = func(_ context.Context, _ uuid.UUID, req *agentv1.AgentRequest, _ time.Duration) (*agentv1.AgentResponse, error) {
		asked = req.GetFindDatabaseUses()
		return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_FindDatabaseUses{FindDatabaseUses: &agentv1.FindDatabaseUsesResponse{Uses: []*agentv1.DatabaseUse{
			{Site: "blog", Database: "alice_shop"}, {Site: "news", Database: "alice_shop"}, {Site: "gone", Database: "alice_shop"}, {Site: "blog", Database: "bob_shop"},
		}}}}, nil
	}
	if r, err := uses(alice.GetId()); err != nil || len(r.GetUses()) != 0 || asked != nil {
		t.Errorf("without databases: %v, %v, asked %v", r, err, asked)
	}
	var ids []string
	for _, name := range []string{"shop", "spare"} {
		res, err := dbs.CreateDatabase(h.owner, &hostingv1.CreateDatabaseRequest{ProjectId: alice.GetId(), Engine: mariadb, Name: name})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, res.GetDatabase().GetId())
	}
	var sites []string
	for _, name := range []string{"blog", "news"} {
		res, err := siteHandler{h.svc}.CreateSite(h.owner, &hostingv1.CreateSiteRequest{ProjectId: alice.GetId(), Name: name, Kind: hostingv1.SiteKind_SITE_KIND_STATIC})
		if err != nil {
			t.Fatal(err)
		}
		sites = append(sites, res.GetSite().GetId())
	}
	r, err := uses(alice.GetId())
	if err != nil {
		t.Fatal(err)
	}
	if u := r.GetUses(); len(u) != 1 || u[0].GetDatabaseId() != ids[0] || !slices.Equal(u[0].GetSiteIds(), sites) {
		t.Errorf("it says %v", u)
	}
	if asked.GetAccount() != "alice" || asked.GetUid() == 0 || !slices.Equal(asked.GetDatabases(), []string{"alice_shop", "alice_spare"}) {
		t.Errorf("the server was asked %v", asked)
	}
	for project, want := range map[string]connect.Code{"x": connect.CodeInvalidArgument, uuid.NewString(): connect.CodeNotFound} {
		if _, err := uses(project); code(err) != want {
			t.Errorf("%s: %v, want %v", project, err, want)
		}
	}
}

func TestOpenDatabaseToolChecks(t *testing.T) {
	h := newHarness(t)
	dbs := databaseHandler{h.svc}
	h.addNode("main", time.Second, "web")
	alice := h.mustCreate("alice", "")
	h.sync()
	open := func(project string, engine hostingv1.DatabaseEngine) error {
		_, err := dbs.OpenDatabaseTool(h.owner, &hostingv1.OpenDatabaseToolRequest{ProjectId: project, Engine: engine})
		return err
	}
	if err := open(alice.GetId(), mariadb); code(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "no MariaDB database") {
		t.Errorf("no database: %v", err)
	}
	if _, err := dbs.CreateDatabase(h.owner, &hostingv1.CreateDatabaseRequest{ProjectId: alice.GetId(), Engine: mariadb, Name: "shop"}); err != nil {
		t.Fatal(err)
	}
	if err := open(alice.GetId(), mariadb); code(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "public IPv4") {
		t.Errorf("no public address: %v", err)
	}
	if err := h.st.Queries().SaveSetupAnswers(bg, db.SaveSetupAnswersParams{
		Answers: []byte(`{"identity": {"publicIpv4": "203.0.113.10"}}`), Now: h.now,
	}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		project string
		engine  hostingv1.DatabaseEngine
		code    connect.Code
	}{
		{"x", mariadb, connect.CodeInvalidArgument},
		{alice.GetId(), hostingv1.DatabaseEngine_DATABASE_ENGINE_UNSPECIFIED, connect.CodeInvalidArgument},
		{uuid.NewString(), mariadb, connect.CodeNotFound},
		{alice.GetId(), postgres, connect.CodeFailedPrecondition},
		// The test's server has no stream open.
		{alice.GetId(), mariadb, connect.CodeFailedPrecondition},
	} {
		if err := open(tc.project, tc.engine); code(err) != tc.code {
			t.Errorf("OpenDatabaseTool(%s, %v) = %v, want %v", tc.project, tc.engine, err, tc.code)
		}
	}
	// Nothing was opened, so nothing is in the audit log.
	rows, err := h.st.Queries().ListAuditEventsNewestFirst(bg, db.ListAuditEventsNewestFirstParams{MaxCount: 50})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		if r.Action == audit.ActionDatabaseToolOpened {
			t.Errorf("an audit event for a refused sign-on: %+v", r)
		}
	}
}

func TestDatabaseToolsPlacement(t *testing.T) {
	h := newHarness(t)
	dbs := databaseHandler{h.svc}
	q := h.st.Queries()
	node := h.addNode("main", time.Second, "web")
	alice := h.mustCreate("alice", "")
	h.sync()
	tools := func() (db.NodeObject, string, bool) {
		t.Helper()
		row, o := h.dbObject(node, database.ToolsKind, node.String())
		if o == nil {
			return row, "", false
		}
		return row, o.GetDatabaseTools().GetHost(), true
	}
	setIP := func(ip string) {
		t.Helper()
		if err := q.SaveSetupAnswers(bg, db.SaveSetupAnswersParams{Answers: []byte(`{"identity": {"publicIpv4": "` + ip + `"}}`), Now: h.now}); err != nil {
			t.Fatal(err)
		}
	}

	// Without a public address there is no host for the tools.
	res, err := dbs.CreateDatabase(h.owner, &hostingv1.CreateDatabaseRequest{ProjectId: alice.GetId(), Engine: mariadb, Name: "shop"})
	if err != nil {
		t.Fatal(err)
	}
	h.sync()
	if _, _, ok := tools(); ok {
		t.Error("tools without a host")
	}
	setIP("203.0.113.10")
	if err := h.svc.syncAllDatabaseTools(bg, jobs.Event{}); err != nil {
		t.Fatal(err)
	}
	row, host, ok := tools()
	if !ok || host != "db.203-0-113-10.sslip.io" || row.Generation != 1 || row.Deleted {
		t.Errorf("placed: %v %s %v", row, host, ok)
	}
	// Nothing changed: nothing written.
	if err := h.svc.syncDatabaseTools(bg, node); err != nil {
		t.Fatal(err)
	}
	if row, _, _ := tools(); row.Generation != 1 {
		t.Errorf("generation %d after a sync that changed nothing", row.Generation)
	}
	// A new address moves the tools.
	setIP("198.51.100.7")
	if err := h.svc.syncAllDatabaseTools(bg, jobs.Event{}); err != nil {
		t.Fatal(err)
	}
	if row, host, _ := tools(); host != "db.198-51-100-7.sslip.io" || row.Generation != 2 {
		t.Errorf("after the address changed: %v %s", row, host)
	}
	// The last database takes them; a new one brings them back.
	if _, err := dbs.RemoveDatabase(h.owner, &hostingv1.RemoveDatabaseRequest{Id: res.GetDatabase().GetId()}); err != nil {
		t.Fatal(err)
	}
	h.sync()
	if row, host, _ := tools(); !row.Deleted || row.Generation != 3 || host != "db.198-51-100-7.sslip.io" {
		t.Errorf("after the last database: %v %s", row, host)
	}
	if _, err := dbs.CreateDatabase(h.owner, &hostingv1.CreateDatabaseRequest{ProjectId: alice.GetId(), Engine: postgres, Name: "app"}); err != nil {
		t.Fatal(err)
	}
	h.sync()
	if row, _, _ := tools(); row.Deleted || row.Generation != 4 {
		t.Errorf("with a database again: %v", row)
	}
}

// TestAddDatabaseCopy: a restore's new database has a free name of its own.
func TestAddDatabaseCopy(t *testing.T) {
	h := newHarness(t)
	h.addNode("main", time.Second, "web")
	account := uuid.MustParse(h.mustCreate("alice", "").GetId())
	day := time.Date(2026, 12, 22, 1, 18, 0, 0, time.UTC)
	add := func(engine, name string) (string, error) {
		var to string
		err := h.st.TxPgx(bg, func(tx pgx.Tx, q *db.Queries) error {
			a, err := q.GetHostingAccount(bg, account)
			if err != nil {
				return err
			}
			ip := netip.MustParseAddr("192.0.2.1")
			to, err = h.svc.AddDatabaseCopy(bg, tx, q, a, engine, name, day, &h.ownerID, &ip)
			return err
		})
		return to, err
	}
	for _, tc := range []struct{ engine, name, want string }{
		{database.MariaDB, "alice_shop", "alice_shop_1222"},
		{database.MariaDB, "alice_shop", "alice_shop_1222b"},
		{database.PostgreSQL, "alice_shop", "alice_shop_1222"},
		// The longest name has 32 characters after the project's.
		{database.MariaDB, "alice_" + strings.Repeat("a", 32), "alice_" + strings.Repeat("a", 27) + "_1222"},
		{database.MariaDB, "alice_" + strings.Repeat("b", 26) + "_ccccc", "alice_" + strings.Repeat("b", 26) + "_1222"},
	} {
		if got, err := add(tc.engine, tc.name); err != nil || got != tc.want || database.CheckFullName("alice", got) != nil {
			t.Errorf("a copy of %s is %s, %v; want %s", tc.name, got, err, tc.want)
		}
	}
	if d := h.auditDetails(audit.ActionDatabaseCreated, "database"); d["copy_of"] == "" || d["project"] != "alice" {
		t.Errorf("audited %v", d)
	}
	for range maxCopies - 2 {
		if _, err := add(database.MariaDB, "alice_shop"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := add(database.MariaDB, "alice_shop"); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("one more than there are names: %v", err)
	}
}

// TestCloseTools: the database tools of somebody whose access ended are closed,
// and tried again if their server does not answer.
func TestCloseTools(t *testing.T) {
	h := newHarness(t)
	h.addNode("main", time.Second, "web")
	alice := h.mustCreate("alice", "")
	access := &changing{}
	access.still.Store(true)
	h.svc.cfg.Access = access
	var asked []*agentv1.CloseDatabaseToolRequest
	var answer error
	h.svc.ask = func(_ context.Context, _ uuid.UUID, req *agentv1.AgentRequest, _ time.Duration) (*agentv1.AgentResponse, error) {
		asked = append(asked, req.GetCloseDatabaseTool())
		return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_CloseDatabaseTool{CloseDatabaseTool: &agentv1.CloseDatabaseToolResponse{}}}, answer
	}
	open := func(user string, ends time.Time) {
		t.Helper()
		if err := h.st.Queries().InsertDatabaseToolSession(bg, db.InsertDatabaseToolSessionParams{
			AccountID: uuid.MustParse(alice.GetId()), UserID: h.ownerID, SessionID: uuid.New(), Engine: "mariadb", ToolUser: user, EndsAt: ends,
		}); err != nil {
			t.Fatal(err)
		}
	}
	look := func(left, questions int) {
		t.Helper()
		if err := h.svc.closeTools(bg); err != nil {
			t.Fatal(err)
		}
		if rows, err := h.st.Queries().ListDatabaseToolSessions(bg); err != nil || len(rows) != left || len(asked) != questions {
			t.Errorf("%d are open, after %d questions, %v; want %d and %d", len(rows), len(asked), err, left, questions)
		}
	}
	open("ik_tmp_one", h.now.Add(time.Hour))
	open("ik_tmp_over", h.now)
	look(1, 0) // one is over by itself, and the other goes on
	access.still.Store(false)
	answer = errors.New("the server is off")
	look(1, 1)
	answer = nil
	look(0, 2)
	if a := asked[1]; a.GetAccount() != "alice" || a.GetEngine() != "mariadb" || a.GetUser() != "ik_tmp_one" {
		t.Errorf("asked %v", a)
	}
}
