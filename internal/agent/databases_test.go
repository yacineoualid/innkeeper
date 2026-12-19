// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/hosting/database"
)

// fakeEngine records what the reconciler asks of an engine.
type fakeEngine struct {
	installed bool
	calls     []string
	user      database.User
	fail      error
	ensureErr error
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
