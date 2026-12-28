// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/agent/dbtools"
	"github.com/yacineoualid/innkeeper/internal/agent/dump"
	"github.com/yacineoualid/innkeeper/internal/hosting/database"
)

// fakeEngine records what the reconciler asks of an engine.
type fakeEngine struct {
	installed bool
	calls     []string
	user      database.User
	fail      error
	ensureErr error
	dump      func(context.Context, dump.Request) error
	// data is what is in each database, as far as restores go.
	data map[string]string
	load func(db string) error
	// foreign is what another server wrote, by database.
	foreign map[string]string
	// watcher looks at its connections; nil for a server that does not answer.
	watcher database.Watcher
	watches int
}

func (f *fakeEngine) Unit() string { return "db.service" }

func (f *fakeEngine) Watch(context.Context) (database.Watcher, error) {
	f.watches++
	if f.watcher == nil {
		return nil, errors.New("it does not answer")
	}
	return f.watcher, nil
}

func (f *fakeEngine) EndSessions(_ context.Context, name string) error {
	f.calls = append(f.calls, "end sessions "+name)
	return f.fail
}

func (f *fakeEngine) Reset(_ context.Context, name string) error {
	f.calls = append(f.calls, "reset "+name)
	delete(f.data, name)
	return f.fail
}

func (f *fakeEngine) LoadForeign(_ context.Context, name string, from io.Reader, _ *syscall.Credential) (dump.Foreign, error) {
	b, err := io.ReadAll(from)
	if f.foreign == nil {
		f.foreign = map[string]string{}
	}
	f.foreign[name] = string(b)
	return dump.Foreign{Expected: 1, Tables: 1}, err
}

func (f *fakeEngine) Load(_ context.Context, r dump.LoadRequest) error {
	f.calls = append(f.calls, "load "+r.Database)
	in, err := r.Open(".sql")
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	b, _ := io.ReadAll(in)
	if f.load != nil {
		if err := f.load(r.Database); err != nil {
			var partial *dump.PartialError
			if !errors.As(err, &partial) {
				f.data[r.Database] = "half"
				return err
			}
			f.data[r.Database] = string(b)
			return err
		}
	}
	f.data[r.Database] = string(b)
	return nil
}

func (f *fakeEngine) Script(ctx context.Context, r dump.ScriptRequest, w io.Writer) error {
	if _, err := io.WriteString(w, "-- as SQL: "); err != nil {
		return err
	}
	return r.Copy(ctx, ".sql", w)
}

func (f *fakeEngine) Installed() bool { return f.installed }
func (f *fakeEngine) Ensure(context.Context) error {
	f.calls = append(f.calls, "ensure")
	if f.ensureErr == nil {
		f.installed = true
	}
	return f.ensureErr
}

func (f *fakeEngine) ApplyDatabase(_ context.Context, name string) error {
	f.calls = append(f.calls, "apply "+name)
	return f.fail
}

func (f *fakeEngine) DropDatabase(_ context.Context, name string) error {
	f.calls = append(f.calls, "drop "+name)
	return f.fail
}

func (f *fakeEngine) ApplyUser(_ context.Context, u database.User) error {
	f.calls = append(f.calls, "apply user "+u.Name)
	f.user = u
	return f.fail
}

func (f *fakeEngine) DropUser(_ context.Context, name string) error {
	f.calls = append(f.calls, "drop user "+name)
	return f.fail
}

func (f *fakeEngine) Sizes(_ context.Context, names []string) (map[string]uint64, error) {
	f.calls = append(f.calls, "sizes "+strings.Join(names, ","))
	out := map[string]uint64{}
	for i, n := range names {
		out[n] = uint64(1000 * (i + 1))
	}
	return out, f.fail
}

func (f *fakeEngine) DropTemporaryUser(_ context.Context, name string) error {
	f.calls = append(f.calls, "drop temporary "+name)
	return f.fail
}

func (f *fakeEngine) Dump(ctx context.Context, r dump.Request) error {
	f.calls = append(f.calls, "dump "+r.Database+" as "+r.User)
	body := cmp.Or(f.data[r.Database], "-- "+r.Database)
	if err := r.Write(".sql", func(w io.Writer) error { _, err := io.WriteString(w, body); return err }); err != nil {
		return err
	}
	if f.dump != nil {
		return f.dump(ctx, r)
	}
	return nil
}

func (f *fakeEngine) CreateTemporaryUser(_ context.Context, dbs []string, expires time.Time) (string, string, error) {
	f.calls = append(f.calls, "temporary "+strings.Join(dbs, ",")+" until "+expires.UTC().Format(time.RFC3339))
	return "ik_tmp_1800000000_0123456789abcdef", "Abcdefghijklmnopqrstuv12", f.fail
}

func (f *fakeEngine) DropExpiredTemporaryUsers(_ context.Context, now time.Time) (int, error) {
	f.calls = append(f.calls, "sweep at "+now.UTC().Format(time.RFC3339))
	return 1, f.fail
}

func dbObject(account, engine, name string) *agentv1.DesiredObject {
	return &agentv1.DesiredObject{Kind: database.Kind, Spec: &agentv1.DesiredObject_Database{Database: &agentv1.DatabaseSpec{
		Account: account, Engine: engine, Name: name,
	}}}
}

func userObject(t *testing.T, mod func(*agentv1.DatabaseUserSpec)) *agentv1.DesiredObject {
	t.Helper()
	verifier, err := database.Verifier(database.MariaDB, "x")
	if err != nil {
		t.Fatal(err)
	}
	u := &agentv1.DatabaseUserSpec{
		Account: "alice", Engine: database.MariaDB, Name: "alice_app", Verifier: verifier, ConnectionLimit: 20,
		Grants: []*agentv1.DatabaseGrantSpec{{Database: "alice_shop", Preset: database.PresetAll}},
	}
	mod(u)
	return &agentv1.DesiredObject{Kind: database.UserKind, Spec: &agentv1.DesiredObject_DatabaseUser{DatabaseUser: u}}
}

// TestUserBeforeItsDatabase: a user that comes before its database is
// applied again once the database is there.
func TestUserBeforeItsDatabase(t *testing.T) {
	m := &fakeEngine{fail: errors.New("the database does not exist")}
	r := &databases{engines: map[string]Engine{database.MariaDB: m}}
	var asked []string
	r.useRequeue(func(kind, id string) { asked = append(asked, kind+"/"+id) })
	user := userObject(t, func(*agentv1.DatabaseUserSpec) {})
	user.Id = "u1"
	db := dbObject("alice", database.MariaDB, "alice_shop")
	if got := r.Apply(bg, user); got.State != agentv1.ObjectState_OBJECT_STATE_FAILED {
		t.Fatalf("user: %+v", got)
	}
	// A database that fails wakes nobody.
	if got := r.Apply(bg, db); got.State != agentv1.ObjectState_OBJECT_STATE_FAILED || len(asked) != 0 {
		t.Fatalf("database: %+v, asked %q", got, asked)
	}
	m.fail = nil
	if got := r.Apply(bg, db); got.State != agentv1.ObjectState_OBJECT_STATE_READY || !slices.Equal(asked, []string{"database_user/u1"}) {
		t.Fatalf("database: %+v, asked %q", got, asked)
	}
	// Applied, it waits no more.
	asked = nil
	if got := r.Apply(bg, user); got.State != agentv1.ObjectState_OBJECT_STATE_READY {
		t.Fatalf("user: %+v", got)
	}
	r.Apply(bg, db)
	if len(asked) != 0 {
		t.Errorf("asked %q", asked)
	}
}

func TestDatabasesReconciler(t *testing.T) {
	pgVerifier, err := database.Verifier(database.PostgreSQL, "x")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name   string
		obj    *agentv1.DesiredObject
		reason string
	}{
		{"a database of an engine the agent does not run", dbObject("alice", database.PostgreSQL, "alice_shop"), "EngineNotAvailable"},
		{"a user of an engine the agent does not run", userObject(t, func(u *agentv1.DatabaseUserSpec) {
			u.Engine, u.Verifier = database.PostgreSQL, pgVerifier
		}), "EngineNotAvailable"},
		{"another account's name", dbObject("alice", database.MariaDB, "alicexa_shop"), "InvalidSpec"},
		{"the engine's own database", dbObject("performance", database.MariaDB, "performance_schema"), "InvalidSpec"},
		{"an unknown engine", dbObject("alice", "mysql", "alice_shop"), "InvalidSpec"},
		{"a name with a quote", dbObject("alice", database.MariaDB, "alice_x'"), "InvalidSpec"},
		{"a PostgreSQL verifier for MariaDB", userObject(t, func(u *agentv1.DatabaseUserSpec) { u.Verifier = pgVerifier }), "InvalidSpec"},
		{"a grant on another account's database", userObject(t, func(u *agentv1.DatabaseUserSpec) {
			u.Grants[0].Database = "bob_shop"
		}), "InvalidSpec"},
		{"an unknown preset", userObject(t, func(u *agentv1.DatabaseUserSpec) { u.Grants[0].Preset = "superuser" }), "InvalidSpec"},
		{"no connections", userObject(t, func(u *agentv1.DatabaseUserSpec) { u.ConnectionLimit = 0 }), "InvalidSpec"},
		{"no spec", &agentv1.DesiredObject{Kind: database.Kind}, "InvalidSpec"},
	} {
		// This reconciler runs MariaDB only.
		m := &fakeEngine{}
		r := &databases{engines: map[string]Engine{database.MariaDB: m}}
		if got := r.Apply(bg, tc.obj); got.Reason != tc.reason {
			t.Errorf("%s: %v %s %s, want %s", tc.name, got.State, got.Reason, got.Message, tc.reason)
		}
		if len(m.calls) != 0 {
			t.Errorf("%s: MariaDB was asked %q", tc.name, m.calls)
		}
	}
}

func TestDatabasesMariaDB(t *testing.T) {
	m := &fakeEngine{}
	r := &databases{engines: map[string]Engine{database.MariaDB: m}}
	if got := r.Apply(bg, dbObject("alice", database.MariaDB, "alice_shop")); got.State != agentv1.ObjectState_OBJECT_STATE_READY {
		t.Errorf("database: %v", got)
	}
	user := userObject(t, func(u *agentv1.DatabaseUserSpec) {
		u.Grants = append(u.Grants, &agentv1.DatabaseGrantSpec{Database: "alice_logs", Preset: database.PresetReadOnly})
	})
	if got := r.Apply(bg, user); got.State != agentv1.ObjectState_OBJECT_STATE_READY {
		t.Errorf("user: %v", got)
	}
	if want := []string{"ensure", "apply alice_shop", "ensure", "apply user alice_app"}; !slices.Equal(m.calls, want) {
		t.Errorf("calls %q, want %q", m.calls, want)
	}
	if m.user.ConnectionLimit != 20 || !maps.Equal(m.user.Grants, map[string]string{"alice_shop": "all", "alice_logs": "read_only"}) {
		t.Errorf("user: %+v", m.user)
	}

	// Failures are reported and tried again.
	m.fail = errors.New("ERROR 1044: access denied")
	if got := r.Apply(bg, dbObject("alice", database.MariaDB, "alice_shop")); got.Reason != "MariaDB" || got.Message != "ERROR 1044: access denied" {
		t.Errorf("a failed statement: %v", got)
	}
	m.fail = nil
	m.ensureErr = errors.New("install MariaDB: no repository")
	if got := r.Apply(bg, dbObject("alice", database.MariaDB, "alice_shop")); got.State != agentv1.ObjectState_OBJECT_STATE_FAILED {
		t.Errorf("a failed install: %v", got)
	}
	m.ensureErr = nil

	// Deleting drops; with MariaDB not installed there is nothing to drop.
	m.calls = nil
	if got := r.Delete(bg, dbObject("alice", database.MariaDB, "alice_shop")); got.State != agentv1.ObjectState_OBJECT_STATE_DELETED {
		t.Errorf("delete: %v", got)
	}
	if got := r.Delete(bg, user); got.State != agentv1.ObjectState_OBJECT_STATE_DELETED {
		t.Errorf("delete user: %v", got)
	}
	if want := []string{"ensure", "drop alice_shop", "ensure", "drop user alice_app"}; !slices.Equal(m.calls, want) {
		t.Errorf("calls %q, want %q", m.calls, want)
	}
	fresh := &fakeEngine{}
	if got := (&databases{engines: map[string]Engine{database.MariaDB: fresh}}).Delete(bg, dbObject("alice", database.MariaDB, "alice_shop")); got.State != agentv1.ObjectState_OBJECT_STATE_DELETED || len(fresh.calls) != 0 {
		t.Errorf("not installed: %v, %q", got, fresh.calls)
	}
	m.fail = errors.New("ERROR 1010")
	if got := r.Delete(bg, dbObject("alice", database.MariaDB, "alice_shop")); got.State != agentv1.ObjectState_OBJECT_STATE_FAILED {
		t.Errorf("a failed drop: %v", got)
	}
}

func TestDatabaseSizes(t *testing.T) {
	m, pg := &fakeEngine{installed: true}, &fakeEngine{installed: true}
	r := &databases{engines: map[string]Engine{database.MariaDB: m, database.PostgreSQL: pg}}
	gone := dbObject("alice", database.MariaDB, "alice_old")
	gone.Deleted = true
	objects := []*agentv1.DesiredObject{
		dbObject("alice", database.MariaDB, "alice_shop"), dbObject("alice", database.MariaDB, "alice_logs"),
		dbObject("alice", database.PostgreSQL, "alice_app"), dbObject("bobby", database.MariaDB, "bobby_shop"), gone,
	}
	r.useDesired(func(kind string) []*agentv1.DesiredObject {
		if kind == database.Kind {
			return objects
		}
		return nil
	})
	ask := func(acct string) *agentv1.AgentResponse {
		t.Helper()
		resp, ok := r.answer(bg, &agentv1.AgentRequest{Id: "r", Body: &agentv1.AgentRequest_ReadDatabaseSizes{
			ReadDatabaseSizes: &agentv1.ReadDatabaseSizesRequest{Account: acct},
		}})
		if !ok {
			t.Fatal("not answered")
		}
		return resp
	}
	resp := ask("alice")
	var got []string
	for _, s := range resp.GetReadDatabaseSizes().GetSizes() {
		got = append(got, s.GetName())
	}
	// Only alice's databases that are not removed, from each engine.
	if !slices.Equal(got, []string{"alice_logs", "alice_shop", "alice_app"}) || m.calls[0] != "sizes alice_shop,alice_logs" ||
		pg.calls[0] != "sizes alice_app" {
		t.Errorf("sizes %v, calls %q %q", got, m.calls, pg.calls)
	}
	if e := ask("x").GetError(); e.GetCode() != agentv1.AgentError_CODE_INVALID {
		t.Errorf("a bad account: %v", e)
	}
	if s := ask("carol").GetReadDatabaseSizes(); s == nil || len(s.GetSizes()) != 0 {
		t.Errorf("an account without databases: %v", s)
	}
	m.fail = errors.New("ERROR 2002")
	if e := ask("alice").GetError(); e.GetCode() != agentv1.AgentError_CODE_FAILED {
		t.Errorf("a failed query: %v", e)
	}
	if _, ok := r.answer(bg, &agentv1.AgentRequest{}); ok {
		t.Error("answered a request of another kind")
	}
}

func TestDatabasesPostgreSQL(t *testing.T) {
	m, pg := &fakeEngine{}, &fakeEngine{}
	r := &databases{engines: map[string]Engine{database.MariaDB: m, database.PostgreSQL: pg}}
	verifier, err := database.Verifier(database.PostgreSQL, "x")
	if err != nil {
		t.Fatal(err)
	}
	user := userObject(t, func(u *agentv1.DatabaseUserSpec) { u.Engine, u.Verifier = database.PostgreSQL, verifier })
	for _, obj := range []*agentv1.DesiredObject{dbObject("alice", database.PostgreSQL, "alice_shop"), user} {
		if got := r.Apply(bg, obj); got.State != agentv1.ObjectState_OBJECT_STATE_READY {
			t.Errorf("apply: %v", got)
		}
	}
	if want := []string{"ensure", "apply alice_shop", "ensure", "apply user alice_app"}; !slices.Equal(pg.calls, want) || len(m.calls) != 0 {
		t.Errorf("calls %q and %q", pg.calls, m.calls)
	}
	pg.fail = errors.New("ERROR: permission denied")
	if got := r.Apply(bg, user); got.Reason != "PostgreSQL" {
		t.Errorf("a failure: %v", got)
	}
	pg.fail = nil
	if got := r.Delete(bg, user); got.State != agentv1.ObjectState_OBJECT_STATE_DELETED || pg.calls[len(pg.calls)-1] != "drop user alice_app" {
		t.Errorf("delete: %v, %q", got, pg.calls)
	}
}

func TestOpenDatabaseTool(t *testing.T) {
	root := t.TempDir()
	now := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
	m, pg := &fakeEngine{installed: true}, &fakeEngine{}
	r := &databases{
		engines: map[string]Engine{database.MariaDB: m, database.PostgreSQL: pg},
		root:    root, now: func() time.Time { return now }, log: slog.New(slog.DiscardHandler),
		// The test's own user stands for the tools' user.
		toolsOwner: func() (int, int, bool) { return os.Getuid(), os.Getgid(), true },
	}
	r.useDesired(func(kind string) []*agentv1.DesiredObject {
		if kind != database.Kind {
			return nil
		}
		return []*agentv1.DesiredObject{
			dbObject("alice", database.MariaDB, "alice_shop"), dbObject("alice", database.MariaDB, "alice_logs"),
			dbObject("alice", database.PostgreSQL, "alice_app"), dbObject("bobby", database.MariaDB, "bobby_shop"),
		}
	})
	open := func(acct, engine string) *agentv1.AgentResponse {
		t.Helper()
		resp, ok := r.answer(bg, &agentv1.AgentRequest{Id: "r", Body: &agentv1.AgentRequest_OpenDatabaseTool{
			OpenDatabaseTool: &agentv1.OpenDatabaseToolRequest{Account: acct, Engine: engine},
		}})
		if !ok {
			t.Fatal("not answered")
		}
		return resp
	}

	got := open("alice", database.MariaDB).GetOpenDatabaseTool()
	// A temporary user on alice's MariaDB databases only, for an hour.
	if !slices.Contains(m.calls, "temporary alice_logs,alice_shop until 2026-12-19T11:00:00Z") ||
		!got.GetSessionExpiresAt().AsTime().Equal(now.Add(time.Hour)) || !got.GetTicketExpiresAt().AsTime().Equal(now.Add(time.Minute)) {
		t.Fatalf("answer %v, calls %q", got, m.calls)
	}
	// The ticket's file is named by its hash, and holds what the tool needs.
	sum := sha256.Sum256([]byte(got.GetTicket()))
	path := filepath.Join(root, dbtools.TicketDir, hex.EncodeToString(sum[:]))
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var tf ticketFile
	if err := json.Unmarshal(body, &tf); err != nil {
		t.Fatal(err)
	}
	if tf.User != "ik_tmp_1800000000_0123456789abcdef" || tf.Password != "Abcdefghijklmnopqrstuv12" || tf.Host != "localhost" ||
		tf.Port != 3306 || !slices.Equal(tf.Databases, []string{"alice_logs", "alice_shop"}) || tf.Expires != now.Add(time.Minute).Unix() {
		t.Errorf("ticket file: %+v", tf)
	}
	if strings.Contains(string(body), got.GetTicket()) || len(got.GetTicket()) < 43 {
		t.Errorf("ticket %q, file %s", got.GetTicket(), body)
	}
	for p, want := range map[string]os.FileMode{path: 0o600, filepath.Dir(path): 0o700} {
		if fi, err := os.Stat(p); err != nil || fi.Mode().Perm() != want {
			t.Errorf("%s: %v, %v", p, fi.Mode(), err)
		}
	}

	for _, tc := range []struct {
		acct, engine string
		code         agentv1.AgentError_Code
	}{
		{"x", database.MariaDB, agentv1.AgentError_CODE_INVALID},
		{"alice", "mysql", agentv1.AgentError_CODE_INVALID},
		{"carol", database.MariaDB, agentv1.AgentError_CODE_NOT_FOUND},
		// PostgreSQL is not installed on this server.
		{"alice", database.PostgreSQL, agentv1.AgentError_CODE_NOT_FOUND},
	} {
		if e := open(tc.acct, tc.engine).GetError(); e.GetCode() != tc.code {
			t.Errorf("%s %s: %v, want %v", tc.acct, tc.engine, e, tc.code)
		}
	}
	m.fail = errors.New("ERROR 1396")
	if e := open("alice", database.MariaDB).GetError(); e.GetCode() != agentv1.AgentError_CODE_FAILED {
		t.Errorf("a failure: %v", e)
	}
	m.fail = nil

	// The sweep drops expired users of installed engines, and tickets past
	// their minute.
	m.calls = nil
	r.sweep(bg, now.Add(30*time.Second))
	if _, err := os.Stat(path); err != nil {
		t.Errorf("a ticket within its minute went: %v", err)
	}
	if want := []string{"sweep at 2026-12-19T10:00:30Z"}; !slices.Equal(m.calls, want) || len(pg.calls) != 0 {
		t.Errorf("sweep calls %q and %q", m.calls, pg.calls)
	}
	if err := os.WriteFile(filepath.Join(root, dbtools.TicketDir, "garbage"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	// The folder is the tools' user's: a link to a ticket elsewhere is no
	// ticket, and a pipe does not hold the sweep.
	outside := filepath.Join(t.TempDir(), "ticket")
	if err := os.WriteFile(outside, []byte(`{"expires": 9999999999}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, dbtools.TicketDir, "link")); err != nil {
		t.Fatal(err)
	}
	if err := unix.Mkfifo(filepath.Join(root, dbtools.TicketDir, "pipe"), 0o600); err != nil {
		t.Fatal(err)
	}
	r.sweep(bg, now.Add(40*time.Second))
	for _, name := range []string{"garbage", "link", "pipe"} {
		if _, err := os.Lstat(filepath.Join(root, dbtools.TicketDir, name)); err == nil {
			t.Errorf("%s stayed", name)
		}
	}
	if _, err := os.Stat(outside); err != nil {
		t.Errorf("the link's target went: %v", err)
	}
	r.sweep(bg, now.Add(2*time.Minute))
	if entries, _ := os.ReadDir(filepath.Join(root, dbtools.TicketDir)); len(entries) != 0 {
		t.Errorf("left after their minute: %v", entries)
	}
}

// TestCloseDatabaseTool: a tool of somebody whose access ended is closed before
// its time, with its ticket if nobody took it (ADR-0034).
func TestCloseDatabaseTool(t *testing.T) {
	m := &fakeEngine{installed: true}
	r := &databases{
		engines: map[string]Engine{database.MariaDB: m, database.PostgreSQL: &fakeEngine{}}, root: t.TempDir(), now: time.Now, log: slog.New(slog.DiscardHandler),
		toolsOwner: func() (int, int, bool) { return os.Getuid(), os.Getgid(), true },
	}
	const user = "ik_tmp_1800000000_0123456789abcdef"
	for _, u := range []string{user, "ik_tmp_1800000000_ffffffffffffffff"} {
		if _, err := r.writeTicket(ticketFile{Engine: database.MariaDB, User: u, Expires: time.Now().Add(time.Minute).Unix()}); err != nil {
			t.Fatal(err)
		}
	}
	end := func(engine string) *agentv1.AgentResponse {
		resp, _ := r.answer(bg, &agentv1.AgentRequest{Id: "r", Body: &agentv1.AgentRequest_CloseDatabaseTool{
			CloseDatabaseTool: &agentv1.CloseDatabaseToolRequest{Account: "alice", Engine: engine, User: user},
		}})
		return resp
	}
	if resp := end(database.MariaDB); resp.GetCloseDatabaseTool() == nil || !slices.Equal(m.calls, []string{"drop temporary " + user}) {
		t.Errorf("answered %v, after %q", resp, m.calls)
	}
	if left, err := os.ReadDir(filepath.Join(r.root, dbtools.TicketDir)); err != nil || len(left) != 1 {
		t.Errorf("tickets left: %v, %v", left, err)
	}
	if resp := end(database.PostgreSQL); resp.GetCloseDatabaseTool() == nil {
		t.Errorf("an engine that is not there: %v", resp)
	}
	if resp := end("mysql"); resp.GetError().GetCode() != agentv1.AgentError_CODE_INVALID {
		t.Errorf("no engine: %v", resp)
	}
	m.fail = errors.New("ERROR 2002")
	if resp := end(database.MariaDB); resp.GetError().GetCode() != agentv1.AgentError_CODE_FAILED {
		t.Errorf("a failure: %v", resp)
	}
}
