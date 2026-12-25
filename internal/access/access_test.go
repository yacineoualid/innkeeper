// SPDX-License-Identifier: AGPL-3.0-only

package access

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	optionsv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/options/v1"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/store/storetest"
)

// How the check uses this, for every method: TestStrangers in package corecmd.

func TestAccess(t *testing.T) {
	st := storetest.New(t)
	ctx := t.Context()
	one := func(sql string, args ...any) uuid.UUID {
		t.Helper()
		var id uuid.UUID
		if err := st.Pool().QueryRow(ctx, sql, args...).Scan(&id); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
		return id
	}
	person := func(name string) *auth.Principal {
		id := one(`INSERT INTO users (email, name, webauthn_handle) VALUES ($1, $1, $2) RETURNING id`, name, []byte(name))
		return &auth.Principal{UserID: id, SessionID: one(`INSERT INTO sessions (token_hash, user_id, created_at, last_seen_at, verified_at, expires_at)
			VALUES ($1, $2, now(), now(), now(), now() + interval '1 day') RETURNING id`, []byte(name), id)}
	}
	node := one(`INSERT INTO nodes (id, name, roles, enrolled_at, cert_serial, cert_expires_at, facts) VALUES (gen_random_uuid(), 'n', '{web}', now(), 's', now(), '{}') RETURNING id`)
	project := func(name string, customer *uuid.UUID) uuid.UUID {
		return one(`INSERT INTO hosting_accounts (name, node_id, cpu_percent, memory_bytes, processes, created_at, updated_at, customer_id)
			VALUES ($1, $2, 1, 1, 1, now(), now(), $3) RETURNING id`, name, node, customer)
	}
	member := func(org uuid.UUID, p *auth.Principal, role string) {
		one(`INSERT INTO memberships (organization_id, user_id, role) VALUES ($1, $2, $3) RETURNING user_id`, org, p.UserID, role)
	}
	host, customer := one(`INSERT INTO organizations (name, kind) VALUES ('h', 'host') RETURNING id`), one(`INSERT INTO organizations (name, kind) VALUES ('c', 'customer') RETURNING id`)
	theirs, hosts := project("theirs", &customer), project("hosts", nil)
	support, owner, reader, guest := person("support"), person("owner"), person("reader"), person("guest")
	member(host, support, auth.RoleSupport)
	support.Role = auth.RoleSupport
	member(customer, owner, auth.CustomerOwner)
	member(customer, reader, auth.CustomerReadOnly)
	one(`INSERT INTO project_members (account_id, user_id, role, created_at) VALUES ($1, $2, 'member', now()) RETURNING user_id`, hosts, guest.UserID)

	s := New(st, nil)
	for name, tc := range map[string]struct {
		who          *auth.Principal
		project      uuid.UUID
		read, manage bool
	}{
		"support, a customer's":        {support, theirs, true, false},
		"support, the host's":          {support, hosts, true, false},
		"the owner":                    {owner, theirs, true, true},
		"the owner, the host's":        {owner, hosts, false, false},
		"read-only":                    {reader, theirs, true, false},
		"a guest":                      {guest, hosts, true, true},
		"a guest, another project":     {guest, theirs, false, false},
		"the owner, one that is not":   {owner, uuid.New(), false, false},
		"somebody of nowhere, theirs":  {person("nobody"), theirs, false, false},
		"somebody of nowhere, host's ": {person("noone"), hosts, false, false},
	} {
		for perm, want := range map[string]bool{auth.PermHostingRead: tc.read, auth.PermHostingManage: tc.manage, auth.PermProjectsManage: false} {
			if got, err := s.May(ctx, tc.who, auth.InProject(tc.project), perm); err != nil || got != want {
				t.Errorf("%s: %s = %t, %v; want %t", name, perm, got, err, want)
			}
			if got, err := s.Still(ctx, tc.who, auth.InProject(tc.project), perm); err != nil || got != want {
				t.Errorf("%s, still: %s = %t, %v; want %t", name, perm, got, err, want)
			}
		}
	}

	// What somebody has open ends with their role, their session and their
	// account, whatever the principal said when it began.
	still := func(what string, p *auth.Principal, project uuid.UUID, want bool) {
		t.Helper()
		if got, err := s.Still(ctx, p, auth.InProject(project), auth.PermHostingRead); err != nil || got != want {
			t.Errorf("%s: still = %t, %v; want %t", what, got, err, want)
		}
	}
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := st.Pool().Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`DELETE FROM memberships WHERE user_id = $1`, support.UserID)
	still("a removed member of staff", support, hosts, false)
	exec(`UPDATE sessions SET revoked_at = now() WHERE id = $1`, owner.SessionID)
	still("signed out", owner, theirs, false)
	exec(`UPDATE users SET disabled_at = now() WHERE id = $1`, reader.UserID)
	still("a disabled account", reader, theirs, false)
	s.now = func() time.Time { return time.Now().Add(25 * time.Hour) }
	still("a session that ran out", guest, hosts, false)

	// Things that are in no project, or are not there.
	for _, kind := range []optionsv1.Names{optionsv1.Names_NAMES_STAFF, optionsv1.Names_NAMES_UNSPECIFIED, optionsv1.Names_NAMES_SITE} {
		if _, ok, err := s.ScopeOf(ctx, kind, theirs); ok || err != nil {
			t.Errorf("ScopeOf(%v) = %t, %v", kind, ok, err)
		}
	}
	if p, ok, err := s.ScopeOf(ctx, optionsv1.Names_NAMES_PROJECT, theirs); p != auth.InProject(theirs) || !ok || err != nil {
		t.Errorf("ScopeOf(project) = %v, %t, %v", p, ok, err)
	}
	gone, cancel := context.WithCancel(ctx)
	cancel()
	if ok, err := s.May(gone, owner, auth.InProject(theirs), auth.PermHostingRead); ok || err == nil {
		t.Errorf("without a database: %t, %v", ok, err)
	}
	if ok, err := s.Still(gone, owner, auth.InProject(theirs), auth.PermHostingRead); ok || err == nil {
		t.Errorf("without a database, still: %t, %v", ok, err)
	}
}
