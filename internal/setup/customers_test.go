// SPDX-License-Identifier: AGPL-3.0-only

package setup

import (
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"

	setupv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/setup/v1"
)

// TestLetCustomersIn: a personal server becomes a shared one and goes back
// (ADR-0035, decision 20), and what its projects may have stays.
func TestLetCustomersIn(t *testing.T) {
	h := newHarness(t)
	node := h.addNode("host1", 10*time.Second, "control", "web")
	let := func(in bool) error {
		_, err := h.svc.LetCustomersIn(h.owner, &setupv1.LetCustomersInRequest{LetIn: in})
		return err
	}
	h.mustSave(complete(), 0, nil)
	wantCode(t, "before setup is finished", let(true), connect.CodeFailedPrecondition)
	if _, err := h.svc.FinishSetup(h.owner, &setupv1.FinishSetupRequest{}); err != nil {
		t.Fatal(err)
	}
	if err := let(false); err != nil || len(h.events("setup.profile")) != 0 {
		t.Errorf("a personal server that stays one: %v, %v", err, h.events("setup.profile"))
	}
	if err := let(true); err != nil {
		t.Fatal(err)
	}
	inst, st := h.installation(), h.get()
	if inst.GetProfile() != setupv1.Profile_PROFILE_PERSONAL_SHARED || !slices.Contains(inst.GetFeatures(), FeatureCustomers) ||
		st.GetAnswers().GetHostingModel() != setupv1.HostingModel_HOSTING_MODEL_SHARED || st.GetFinishedAt() == nil {
		t.Errorf("after customers were let in: %v, %v", inst, st)
	}
	// The other answers can be saved as before.
	h.mustSave(st.GetAnswers(), 0, nil)

	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := h.st.Pool().Exec(bg, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO plans (name, description, created_at, updated_at) VALUES ('Small', '', now(), now())`)
	exec(`INSERT INTO plan_limits (plan_id, kind, most) SELECT id, k.kind, k.most FROM plans, (VALUES ('memory', 100), ('sites', 3), ('databases', NULL)) AS k (kind, most)`)
	exec(`INSERT INTO hosting_accounts (name, node_id, cpu_percent, memory_bytes, processes, created_at, updated_at, plan_id)
		SELECT 'shop', $1, 100, 200, 10, now(), now(), id FROM plans`, node)
	exec(`INSERT INTO project_limits (account_id, kind, most) SELECT id, 'memory', 200 FROM hosting_accounts`)
	exec(`INSERT INTO organizations (kind, name, created_at) VALUES ('customer', 'Annas Bakery', now())`)
	wantCode(t, "the way back with a customer", let(false), connect.CodeFailedPrecondition)
	exec(`DELETE FROM organizations WHERE kind = 'customer'`)
	if err := let(false); err != nil {
		t.Fatal(err)
	}
	if p := h.installation().GetProfile(); p != setupv1.Profile_PROFILE_PERSONAL_SERVER {
		t.Errorf("after the way back: %v", p)
	}
	var limits string
	if err := h.st.Pool().QueryRow(bg, `SELECT string_agg(kind || ' ' || COALESCE(most::text, 'any'), ', ' ORDER BY kind)
		FROM project_limits JOIN hosting_accounts a ON a.id = account_id WHERE a.plan_id IS NULL`).Scan(&limits); err != nil || limits != "databases any, memory 200, sites 3" {
		t.Errorf("the project has %s, %v", limits, err)
	}
	ev := h.events("setup.profile")
	if len(ev) != 2 || ev[0].details["to"] != "personal_shared" || ev[1].details["left_plans"] != "1" {
		t.Errorf("events = %+v", ev)
	}
}

func TestCommercialAlwaysLetsCustomersIn(t *testing.T) {
	h := newHarness(t)
	a := complete()
	a.Purpose = setupv1.Purpose_PURPOSE_COMMERCIAL
	a.Business = &setupv1.Business{LegalName: "Host SAS", Address: "1 Road", Country: "FR", Currency: "EUR", TaxRegime: setupv1.TaxRegime_TAX_REGIME_EU_VAT}
	h.mustSave(a, 0, nil)
	if _, err := h.svc.FinishSetup(h.owner, &setupv1.FinishSetupRequest{}); err != nil {
		t.Fatal(err)
	}
	for _, in := range []bool{true, false} {
		_, err := h.svc.LetCustomersIn(h.owner, &setupv1.LetCustomersInRequest{LetIn: in})
		wantCode(t, "a commercial installation", err, connect.CodeFailedPrecondition)
	}
}

// TestSellFromHere: whoever has customers can begin to sell, and stop (ADR-0045, decision 21).
func TestSellFromHere(t *testing.T) {
	h := newHarness(t)
	exec := func(sql string) {
		t.Helper()
		if _, err := h.st.Pool().Exec(bg, sql); err != nil {
			t.Fatal(err)
		}
	}
	sell := func(yes bool) (string, error) {
		_, err := h.svc.SellFromHere(h.owner, &setupv1.SellFromHereRequest{Sell: yes})
		i, rerr := h.st.Queries().GetInstallation(bg)
		if rerr != nil {
			t.Fatal(rerr)
		}
		return i.Profile, err
	}
	if _, err := sell(true); connect.CodeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "finish setup first") {
		t.Errorf("before setup is finished: %v", err)
	}
	exec(`UPDATE installation SET setup_finished_at = now(), profile = 'personal_server', answers = '{"purpose":"PURPOSE_OWN","hosting_model":"HOSTING_MODEL_SINGLE"}'`)
	if _, err := sell(true); connect.CodeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "let customers in first") {
		t.Errorf("on a personal server: %v", err)
	}
	exec(`UPDATE installation SET profile = 'personal_shared', answers = '{"purpose":"PURPOSE_OWN","hosting_model":"HOSTING_MODEL_SHARED"}'`)
	if p, err := sell(true); err != nil || p != "commercial_shared" || !Has(p, FeatureCommerce) {
		t.Errorf("sells as %s, %v", p, err)
	}
	if p, err := sell(true); err != nil || p != "commercial_shared" {
		t.Errorf("once more: %s, %v", p, err)
	}
	// The other answers can be saved as before, although nobody gave those of a business.
	h.mustSave(h.get().GetAnswers(), 0, nil)
	exec(`INSERT INTO organizations (name, kind) VALUES ('Annas Bakery', 'customer')`)
	exec(`INSERT INTO products (seller_id, kind, name, shelf, created_at, updated_at) VALUES ((SELECT seller_id FROM brands WHERE host IS NULL), 'other', 'Work', 'on_sale', now(), now())`)
	exec(`INSERT INTO product_prices (product_id, currency, period, amount, tax_included, created_at) SELECT id, 'EUR', 'once', 1, true, now() FROM products`)
	exec(`INSERT INTO subscriptions (customer_id, product_id, price_id, started_at) SELECT o.id, c.product_id, c.id, now() FROM organizations o, product_prices c WHERE o.kind = 'customer'`)
	if p, err := sell(false); connect.CodeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "customers have products (1)") || p != "commercial_shared" {
		t.Errorf("back while somebody has something: %s, %v", p, err)
	}
	exec(`UPDATE subscriptions SET ended_at = now()`)
	if p, err := sell(false); err != nil || p != "personal_shared" {
		t.Errorf("back: %s, %v", p, err)
	}
	// Bills have to be kept, and only the shop's pages show them.
	exec(`UPDATE installation SET profile = 'commercial_shared', answers = '{"purpose":"PURPOSE_COMMERCIAL","hosting_model":"HOSTING_MODEL_SHARED"}'`)
	exec(`UPDATE sellers SET (legal_name, address_lines, city, country, currency, created_at, updated_at) = ROW('Ada', '{Street 1}', 'Berlin', 'DE', 'EUR', now(), now())`)
	exec(`INSERT INTO invoices (seller_id, kind, currency, net, tax, gross, language, created_at, updated_at) SELECT id, 'invoice', 'EUR', 1, 0, 1, 'en', now(), now() FROM sellers`)
	if p, err := sell(false); err != nil || p != "personal_shared" {
		t.Errorf("back with a draft: %s, %v", p, err)
	}
	exec(`UPDATE installation SET profile = 'commercial_shared', answers = '{"purpose":"PURPOSE_COMMERCIAL","hosting_model":"HOSTING_MODEL_SHARED"}'`)
	exec(`UPDATE invoices SET number = '1', issued_at = now(), issued_on = current_date`)
	if p, err := sell(false); connect.CodeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "there are bills") || p != "commercial_shared" {
		t.Errorf("back with a bill: %s, %v", p, err)
	}
	exec(`ALTER TABLE invoices DISABLE TRIGGER USER`)
	exec(`DELETE FROM invoices`)
	// A commercial host with one server has customers, too, and keeps them.
	exec(`UPDATE installation SET profile = 'commercial_single', answers = '{"purpose":"PURPOSE_COMMERCIAL","hosting_model":"HOSTING_MODEL_SINGLE"}'`)
	if p, err := sell(false); err != nil || p != "personal_shared" {
		t.Errorf("back from one server: %s, %v", p, err)
	}
}
