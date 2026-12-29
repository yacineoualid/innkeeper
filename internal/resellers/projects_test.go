// SPDX-License-Identifier: AGPL-3.0-only

package resellers

import (
	"slices"
	"testing"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"

	resellerv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/reseller/v1"
)

// TestGiveToReseller: the projects of a reseller on another server become those of customers of theirs.
func TestGiveToReseller(t *testing.T) {
	h := newHarness(t)
	agency, bakery := h.reseller("Agency"), h.customer("Bakery")
	hosts := h.hostPlan("Hosts", 5<<30)
	project := func(name, domain string) string {
		id := h.one(`UPDATE hosting_accounts SET customer_id = NULL WHERE id = $1 RETURNING id`, h.project(bakery, name, hosts))
		if domain != "" {
			h.one(`WITH s AS (INSERT INTO sites (account_id, name, kind, created_at, updated_at) VALUES ($1, 'main', 'static', now(), now()) RETURNING id)
				INSERT INTO site_domains (name, site_id, is_primary, created_at) SELECT $2, id, true, now() FROM s RETURNING site_id`, id, domain)
		}
		return id.String()
	}
	tulips, second, bare, sold := project("tulips", "tulips.example"), project("tulips2", ""), project("bare", ""), project("sold", "")
	// Somebody has the name already.
	h.one(`INSERT INTO organizations (name, kind, reseller_id) VALUES ('Tulips2', 'customer', $1) RETURNING id`, agency)
	theirs := h.project(bakery, "bread", "").String()
	program := h.one(`INSERT INTO users (email, name, webauthn_handle, program) VALUES ('w@program.invalid', 'WHMCS', 'p', true) RETURNING id`)
	h.one(`INSERT INTO programs (id, may, created_at) VALUES ($1, '{}', now()) RETURNING id`, program)
	h.one(`INSERT INTO elsewhere_services (program_id, number, project_id, created_at) VALUES ($1, '1', $2, now()) RETURNING project_id`, program, sold)
	give := func(to string, ids ...string) ([]string, error) {
		res, err := h.s.GiveToReseller(h.ctx, &resellerv1.GiveToResellerRequest{ProjectIds: ids, ResellerId: to})
		var out []string
		for _, p := range res.GetProjects() {
			out = append(out, p.GetName()+" > "+p.GetCustomerName()+": "+p.GetProblem())
		}
		return out, err
	}
	got, err := give(agency, tulips, second, bare, sold, theirs, uuid.NewString(), "x")
	if want := []string{
		"tulips > tulips.example: ", "tulips2 > tulips2 (2): ", "bare > bare: ",
		"sold > : sold is sold in WHMCS: take it back from that first, under Programs",
		"bread > : it belongs to a customer: give this customer to the reseller, with all their projects",
		" > : no project has this ID, or it was removed", " > : no project has this ID, or it was removed",
	}; err != nil || !slices.Equal(got, want) {
		t.Errorf("%q, %v", got, err)
	}
	if n := h.text(`SELECT string_agg(o.name || ' ' || a.name || ' ' || (a.plan_id IS NULL), ', ' ORDER BY o.name) FROM organizations o JOIN hosting_accounts a ON a.customer_id = o.id WHERE o.reseller_id = $1`, agency); n != "bare bare true, tulips2 (2) tulips2 true, tulips.example tulips true" {
		t.Errorf("the reseller's customers: %s", n)
	}
	// Nobody is made for what stayed.
	if n := h.text(`SELECT count(*)::text FROM organizations WHERE reseller_id = $1`, agency); n != "4" {
		t.Errorf("%s customers", n)
	}
	if n := h.text(`SELECT string_agg(action, ' ' ORDER BY id) FROM audit_events WHERE details->>'project' = 'tulips' OR details->>'name' = 'tulips'`); n != "customers.created customers.project_moved" {
		t.Errorf("in the audit log: %s", n)
	}
	got, err = give(agency, tulips)
	if err != nil || got[0] != "tulips > : it belongs to a customer: give this customer to the reseller, with all their projects" {
		t.Errorf("twice: %q, %v", got, err)
	}
	for _, id := range []string{"", "x", bakery} {
		_, err = give(id, bare)
		h.wants("to one who is none", err, connect.CodeNotFound, "no reseller")
	}
	_, err = give(agency)
	h.wants("nothing", err, connect.CodeInvalidArgument, "between 1 and 200")
}
