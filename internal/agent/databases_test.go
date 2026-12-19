// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"testing"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/hosting/database"
)

func TestDatabasesReconciler(t *testing.T) {
	verifier, err := database.Verifier(database.PostgreSQL, "x")
	if err != nil {
		t.Fatal(err)
	}
	dbObj := func(account, engine, name string) *agentv1.DesiredObject {
		return &agentv1.DesiredObject{Kind: database.Kind, Spec: &agentv1.DesiredObject_Database{Database: &agentv1.DatabaseSpec{
			Account: account, Engine: engine, Name: name,
		}}}
	}
	userObj := func(mod func(*agentv1.DatabaseUserSpec)) *agentv1.DesiredObject {
		u := &agentv1.DatabaseUserSpec{
			Account: "alice", Engine: database.PostgreSQL, Name: "alice_app", Verifier: verifier, ConnectionLimit: 20,
			Grants: []*agentv1.DatabaseGrantSpec{{Database: "alice_shop", Preset: database.PresetAll}},
		}
		mod(u)
		return &agentv1.DesiredObject{Kind: database.UserKind, Spec: &agentv1.DesiredObject_DatabaseUser{DatabaseUser: u}}
	}
	r := newDatabases()
	for _, tc := range []struct {
		name   string
		obj    *agentv1.DesiredObject
		reason string
	}{
		{"a database", dbObj("alice", database.MariaDB, "alice_shop"), "EngineNotAvailable"},
		{"a user", userObj(func(*agentv1.DatabaseUserSpec) {}), "EngineNotAvailable"},
		{"another account's name", dbObj("alice", database.MariaDB, "alicexa_shop"), "InvalidSpec"},
		{"an unknown engine", dbObj("alice", "mysql", "alice_shop"), "InvalidSpec"},
		{"a name with a quote", dbObj("alice", database.MariaDB, "alice_x'"), "InvalidSpec"},
		{"a MariaDB hash for PostgreSQL", userObj(func(u *agentv1.DatabaseUserSpec) {
			u.Verifier = "*2470C0C06DEE42FD1618BB99005ADCA2EC9D1E19"
		}), "InvalidSpec"},
		{"a grant on another account's database", userObj(func(u *agentv1.DatabaseUserSpec) {
			u.Grants[0].Database = "bob_shop"
		}), "InvalidSpec"},
		{"an unknown preset", userObj(func(u *agentv1.DatabaseUserSpec) { u.Grants[0].Preset = "superuser" }), "InvalidSpec"},
		{"no connections", userObj(func(u *agentv1.DatabaseUserSpec) { u.ConnectionLimit = 0 }), "InvalidSpec"},
		{"no spec", &agentv1.DesiredObject{Kind: database.Kind}, "InvalidSpec"},
	} {
		if got := r.Apply(bg, tc.obj); got.Reason != tc.reason {
			t.Errorf("%s: %v %s %s, want %s", tc.name, got.State, got.Reason, got.Message, tc.reason)
		}
	}
	if got := r.Delete(bg, dbObj("alice", database.MariaDB, "alice_shop")); got.State != agentv1.ObjectState_OBJECT_STATE_DELETED {
		t.Errorf("Delete: %v", got)
	}
}
