// SPDX-License-Identifier: AGPL-3.0-only

package plans_test

import (
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/yacineoualid/innkeeper/internal/plans"
	"github.com/yacineoualid/innkeeper/internal/store/storetest"
)

// TestTooMuch: what a project has more of than another plan would let it have, with the extras
// that stay.
func TestTooMuch(t *testing.T) {
	st, ctx := storetest.New(t), t.Context()
	one := func(sql string, args ...any) (id uuid.UUID) {
		t.Helper()
		if err := st.Pool().QueryRow(ctx, sql, args...).Scan(&id); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
		return id
	}
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := st.Pool().Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	plan := func(name string, sites, apps int, disk int64) uuid.UUID {
		id := one(`INSERT INTO plans (name, created_at, updated_at) VALUES ($1, now(), now()) RETURNING id`, name)
		exec(`INSERT INTO plan_limits (plan_id, kind, most) VALUES ($1, 'cpu', 100), ($1, 'memory', 1073741824), ($1, 'processes', 100), ($1, 'sites', $2), ($1, 'container_apps', $3), ($1, 'disk_space', $4)`, id, sites, apps, disk)
		return id
	}
	const gib = 1 << 30
	large, small := plan("Large", 5, 2, 50*gib), plan("Small", 1, 0, 2*gib)
	node := one(`INSERT INTO nodes (id, name, roles, enrolled_at, cert_serial, cert_expires_at, facts) VALUES (gen_random_uuid(), 'n', '{web}', now(), 's', now(), '{}') RETURNING id`)
	customer := one(`INSERT INTO organizations (name, kind) VALUES ('Annas Bakery', 'customer') RETURNING id`)
	project := one(`INSERT INTO hosting_accounts (name, node_id, cpu_percent, memory_bytes, processes, created_at, updated_at, customer_id, plan_id)
		VALUES ('bakery', $1, 100, 1073741824, 100, now(), now(), $2, $3) RETURNING id`, node, customer, large)
	want := func(what, words string) {
		t.Helper()
		got, err := plans.TooMuch(ctx, st.Queries(), project, small)
		if err != nil || strings.Join(got, "; ") != words {
			t.Errorf("%s: %q, %v; want %q", what, got, err, words)
		}
	}
	want("with nothing", "")
	exec(`INSERT INTO sites (account_id, name, kind, created_at, updated_at) VALUES ($1, 'one', 'static', now(), now()), ($1, 'two', 'static', now(), now()), ($1, 'three', 'static', now(), now())`, project)
	exec(`INSERT INTO container_apps (id, account_id, node_id, name, file, services, findings, network, created_at, updated_at) VALUES (gen_random_uuid(), $1, $2, 'shop', 'services: {}', '', '', 1, now(), now())`, project, node)
	want("with sites and an app", "3 sites, and the plan has 1; 1 container app, and the plan has none")

	// An extra for more sites stays with the project.
	extra := one(`INSERT INTO products (seller_id, kind, name, shelf, created_at, updated_at) VALUES ((SELECT seller_id FROM brands WHERE host IS NULL), 'extra', 'More sites', 'on_sale', now(), now()) RETURNING id`)
	price := one(`INSERT INTO product_prices (product_id, currency, period, amount, setup, tax_included, created_at) VALUES ($1, 'EUR', 'month', 100, 0, true, now()) RETURNING id`, extra)
	exec(`INSERT INTO product_extras (product_id, kind, more) VALUES ($1, 'sites', 2)`, extra)
	exec(`INSERT INTO subscriptions (customer_id, product_id, price_id, account_id, started_at) VALUES ($1, $2, $3, $4, now())`, customer, extra, price, project)
	want("with an extra", "1 container app, and the plan has none")

	exec(`UPDATE container_apps SET removed_at = now()`)
	exec(`UPDATE sites SET removed_at = now() WHERE name <> 'one'`)
	want("with room", "")
}
