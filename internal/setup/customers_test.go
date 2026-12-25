// SPDX-License-Identifier: AGPL-3.0-only

package setup

import (
	"slices"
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
