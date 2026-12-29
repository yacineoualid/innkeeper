// SPDX-License-Identifier: AGPL-3.0-only

package resellers

import (
	"strings"
	"testing"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"

	resellerv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/reseller/v1"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/plans"
)

func of[T any](v T) *T { return &v }

// project makes one of a customer's, with a plan or without.
func (h *harness) project(customer, name, plan string) uuid.UUID {
	h.t.Helper()
	node := h.one(`WITH there AS (SELECT id FROM nodes LIMIT 1), made AS (INSERT INTO nodes (id, name, roles, enrolled_at, cert_serial, cert_expires_at, facts)
		SELECT gen_random_uuid(), 'n', '{web}', now(), 's', now(), '{}' WHERE NOT EXISTS (SELECT 1 FROM there) RETURNING id) SELECT id FROM there UNION ALL SELECT id FROM made`)
	return h.one(`INSERT INTO hosting_accounts (name, node_id, cpu_percent, memory_bytes, processes, disk_bytes, created_at, updated_at, customer_id, plan_id)
		VALUES ($1, $2, 100, 1073741824, 100, coalesce((SELECT most FROM plan_limits WHERE plan_id = nullif($4, '')::uuid AND kind = 'disk_space'), 0), now(), now(), $3, nullif($4, '')::uuid) RETURNING id`, name, node, customer, plan)
}

func (h *harness) read(as, id string) *resellerv1.ReadResellerResponse {
	h.t.Helper()
	ctx := h.ctx
	if as != "" {
		user := h.one(`INSERT INTO users (email, name, webauthn_handle) VALUES ($1 || '@example.com', $1, $1::bytea) ON CONFLICT DO NOTHING RETURNING id`, as)
		ctx = auth.WithPrincipal(h.t.Context(), &auth.Principal{UserID: user})
	}
	res, err := h.s.ReadReseller(ctx, &resellerv1.ReadResellerRequest{Id: id})
	if err != nil {
		h.t.Fatal(err)
	}
	return res
}

// TestResellerPlans: the staff say how much a reseller may have.
func TestResellerPlans(t *testing.T) {
	h := newHarness(t)
	large, small := h.hostPlan("Large too", 50<<30), h.hostPlan("Small", 5<<30)
	save := func(change func(p *resellerv1.ResellerPlan)) (*resellerv1.ResellerPlan, error) {
		p := &resellerv1.ResellerPlan{Name: " Agency \n small ", Description: "For a start", Customers: of(uint32(10)), Projects: of(uint32(20)), DiskBytes: of(uint64(100 << 30)), LargestPlanId: large, OwnBrand: true}
		if change != nil {
			change(p)
		}
		res, err := h.s.SaveResellerPlan(h.ctx, &resellerv1.SaveResellerPlanRequest{Plan: p})
		return res.GetPlan(), err
	}
	plan, err := save(nil)
	if err != nil {
		t.Fatal(err)
	}
	if plan.GetName() != "Agency small" || plan.GetCustomers() != 10 || plan.GetProjects() != 20 || plan.GetDiskBytes() != 100<<30 || plan.GetPromiseMore() || !plan.GetOwnBrand() || plan.GetLargestPlanName() != "Large too" || plan.GetResellers() != 0 {
		t.Errorf("saved %v", plan)
	}
	theirs := h.reseller("Agency")
	resellers := h.one(`INSERT INTO plans (name, reseller_id, created_at, updated_at) VALUES ('Theirs', $1, now(), now()) RETURNING id`, theirs).String()
	for words, c := range map[string]struct {
		code   connect.Code
		change func(*resellerv1.ResellerPlan)
	}{
		"another plan for resellers": {connect.CodeAlreadyExists, func(p *resellerv1.ResellerPlan) { p.Name = "AGENCY small" }},
		"the name must have":         {connect.CodeInvalidArgument, func(p *resellerv1.ResellerPlan) { p.Name = " \n" }},
		"the description must have":  {connect.CodeInvalidArgument, func(p *resellerv1.ResellerPlan) { p.Description = strings.Repeat("x", 201) }},
		"how many customers":         {connect.CodeInvalidArgument, func(p *resellerv1.ResellerPlan) { p.Customers = of(uint32(0)) }},
		"how many projects":          {connect.CodeInvalidArgument, func(p *resellerv1.ResellerPlan) { p.Projects = of(uint32(1 << 31)) }},
		"from 256 MiB to 1 PiB":      {connect.CodeInvalidArgument, func(p *resellerv1.ResellerPlan) { p.DiskBytes = of(uint64(1 << 63)) }},
		"choose one of your plans":   {connect.CodeInvalidArgument, func(p *resellerv1.ResellerPlan) { p.LargestPlanId = "" }},
		"one of your plans for":      {connect.CodeInvalidArgument, func(p *resellerv1.ResellerPlan) { p.LargestPlanId = uuid.NewString() }},
		"of your plans for the":      {connect.CodeInvalidArgument, func(p *resellerv1.ResellerPlan) { p.LargestPlanId = resellers }},
		"no plan for resellers":      {connect.CodeNotFound, func(p *resellerv1.ResellerPlan) { p.Id = uuid.NewString() }},
		"needs a name of their own":  {connect.CodeInvalidArgument, func(p *resellerv1.ResellerPlan) { p.OwnBrand, p.Sells = false, true }},
	} {
		_, err := save(c.change)
		h.wants(words, err, c.code, words)
	}

	// Another plan for one who has customers counts for all their projects at once.
	bakery := h.customer("Bakery")
	h.project(bakery, "bread", "")
	h.give(theirs, bakery)
	h.applied = nil
	set := func(id, plan string) error {
		_, err := h.s.SetResellerPlan(h.ctx, &resellerv1.SetResellerPlanRequest{Id: id, PlanId: plan})
		return err
	}
	if err := set(theirs, plan.GetId()); err != nil || len(h.applied) != 1 {
		t.Errorf("another plan: %v, %d projects heard of it", err, len(h.applied))
	}
	if err := set(theirs, plan.GetId()); err != nil || len(h.applied) != 1 {
		t.Errorf("the same once more: %v, %d projects heard of it", err, len(h.applied))
	}
	if got := h.text(`SELECT action || ' ' || (details->>'was') || ' to ' || (details->>'plan') FROM audit_events WHERE action = 'resellers.plan_changed'`); got != "resellers.plan_changed Much to Agency small" {
		t.Error(got)
	}
	h.wants("a plan that is none", set(theirs, uuid.NewString()), connect.CodeNotFound, "no plan for resellers")
	h.wants("one who is none", set(bakery, plan.GetId()), connect.CodeNotFound, "no reseller")
	// So does a smaller project as the largest one, and no other change of the plan.
	change := func(change func(p *resellerv1.ResellerPlan)) *resellerv1.ResellerPlan {
		t.Helper()
		h.applied = nil
		p, err := save(func(p *resellerv1.ResellerPlan) { p.Id = plan.GetId(); change(p) })
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	if p := change(func(p *resellerv1.ResellerPlan) { p.Name, p.Customers, p.PromiseMore = "Agency", nil, true }); len(h.applied) != 0 || p.Customers != nil || !p.GetPromiseMore() || p.GetResellers() != 1 {
		t.Errorf("%v, %d projects heard of it", p, len(h.applied))
	}
	if p := change(func(p *resellerv1.ResellerPlan) { p.LargestPlanId = small }); len(h.applied) != 1 || p.GetLargestPlanName() != "Small" {
		t.Errorf("%v, %d projects heard of it", p, len(h.applied))
	}
	if got := h.text(`SELECT disk_bytes::text FROM hosting_accounts`); got != "5368709120" {
		t.Errorf("the project may use %s bytes", got)
	}

	list, err := h.s.ListResellerPlans(h.ctx, &resellerv1.ListResellerPlansRequest{})
	if err != nil || len(list.GetPlans()) != 2 || list.GetPlans()[0].GetResellers() != 1 {
		t.Errorf("%v, %v", list, err)
	}
	remove := func(id string) error {
		_, err := h.s.RemoveResellerPlan(h.ctx, &resellerv1.RemoveResellerPlanRequest{Id: id})
		return err
	}
	h.wants("one that somebody has", remove(plan.GetId()), connect.CodeFailedPrecondition, "resellers have this plan (1)")
	if err := remove(h.plan); err != nil {
		t.Error(err)
	}
	h.wants("twice", remove(h.plan), connect.CodeNotFound, "no plan for resellers")
	_, err = h.s.MakeReseller(h.ctx, &resellerv1.MakeResellerRequest{CustomerId: h.customer("Late")})
	h.wants("a reseller without a plan", err, connect.CodeNotFound, "no plan for resellers")
}

// TestShopNeedsAPlan: whoever has an open shop reads that another plan would close it.
func TestShopNeedsAPlan(t *testing.T) {
	h := newHarness(t)
	theirs := uuid.MustParse(h.reseller("Agency"))
	firm := h.one(`INSERT INTO sellers (legal_name, address_lines, city, country, currency, reseller_id, created_at, updated_at) VALUES ('Agency', '{x}', 'Dublin', 'IE', 'EUR', $1, now(), now()) RETURNING id`, theirs)
	for _, c := range []struct{ open, sells, want bool }{{false, false, false}, {true, false, true}, {true, true, false}} {
		h.one(`INSERT INTO shop_settings (seller_id, open, updated_at) VALUES ($1, $2, now()) ON CONFLICT (seller_id) DO UPDATE SET open = excluded.open RETURNING seller_id`, firm, c.open)
		h.one(`UPDATE reseller_plans SET own_brand = $1, sells = $1 RETURNING id`, c.sells)
		much, err := plans.TooMuchOfReseller(t.Context(), h.st.Queries(), theirs, uuid.MustParse(h.plan))
		if err != nil || strings.Contains(strings.Join(much, " "), "a shop of their own") != c.want {
			t.Errorf("with %v, too much is %q, %v", c, much, err)
		}
	}
}

// TestReadReseller: a reseller sees how much they have, and may have, and not which of the host's plans
// that is.
func TestReadReseller(t *testing.T) {
	h := newHarness(t)
	h.plan = h.resellerPlan("Agencies", h.hostPlan("The largest", 50<<30), of(uint32(3)), nil, of(uint64(80<<30)), false)
	agency, bakery := h.reseller("Agency"), h.customer("Bakery")
	h.give(agency, bakery)
	own := h.one(`INSERT INTO plans (name, reseller_id, created_at, updated_at) VALUES ('Small', $1, now(), now()) RETURNING id`, agency).String()
	h.one(`INSERT INTO plan_limits (plan_id, kind, most) VALUES ($1, 'disk_space', 10737418240) RETURNING plan_id`, own)
	bread, gone := h.project(bakery, "bread", own), h.project(bakery, "gone", own)
	h.project(bakery, "endless", "")
	h.project(agency, "website", "") // what is their own is not of their customers
	h.one(`UPDATE hosting_accounts SET removed_at = now() WHERE id = $1 RETURNING id`, gone)
	for at, used := range map[string]int64{"2 minutes": 1 << 30, "1 minute": 3 << 30} {
		h.one(`INSERT INTO project_samples (account_id, minutes, at, seconds, cpu, memory, processes, disk_read, disk_written, disk_used) VALUES ($1, 1, now() - $2::text::interval, 60, 0, 0, 0, 0, 0, $3) RETURNING account_id`, bread, at, used)
	}
	res := h.read("", agency)
	r := res.GetReseller()
	if r.GetName() != "Agency" || r.GetCustomers() != 1 || r.GetProjects() != 2 || r.GetProjectsWithoutLimit() != 1 || r.GetPromisedBytes() != 10<<30 || r.GetUsedBytes() != 3<<30 {
		t.Errorf("the numbers: %v", r)
	}
	if p := r.GetPlan(); p.GetLargestPlanName() != "The largest" || p.GetId() != h.plan || p.GetCustomers() != 3 || p.Projects != nil || p.GetDiskBytes() != 80<<30 || len(res.GetLargest()) != 19 {
		t.Errorf("for the staff: %v, %v", p, res.GetLargest())
	}
	res = h.read("rosa", agency)
	if p := res.GetReseller().GetPlan(); p.GetId() != "" || p.GetLargestPlanId() != "" || p.GetLargestPlanName() != "" || p.GetResellers() != 0 || p.GetCustomers() != 3 || p.GetName() != "Agencies" || len(res.GetLargest()) != 19 {
		t.Errorf("for the reseller: %v, %v", p, res.GetLargest())
	}
	if strings.Contains(res.String(), "The largest") {
		t.Errorf("the reseller reads the name of the host's plan: %v", res)
	}
	h.one(`UPDATE resellers SET plan_id = NULL RETURNING organization_id`)
	if res := h.read("max", agency); res.GetReseller().GetPlan() != nil || len(res.GetLargest()) != 0 {
		t.Errorf("without a plan: %v", res)
	}
	for _, id := range []string{"x", bakery} {
		_, err := h.s.ReadReseller(h.ctx, &resellerv1.ReadResellerRequest{Id: id})
		h.wants("one who is none", err, connect.CodeNotFound, "no reseller")
	}
}

// TestGoesToSomebodyElse: a customer who goes to somebody else keeps what they have as limits of
// their own, within what that one can give, and nobody's plan. What the reseller suspended stays so.
func TestGoesToSomebodyElse(t *testing.T) {
	h := newHarness(t)
	hosts := h.hostPlan("Hosts", 60<<30)
	h.plan = h.resellerPlan("Agencies", h.hostPlan("Medium", 20<<30), nil, nil, nil, false)
	agency, other, bakery := h.reseller("Agency"), h.reseller("Other"), h.customer("Bakery")
	bread, gone := h.project(bakery, "bread", hosts), h.project(bakery, "gone", hosts)
	h.one(`UPDATE hosting_accounts SET removed_at = now(), kept_until = now() + interval '1 day' WHERE id = $1 RETURNING id`, gone)
	has := func(id uuid.UUID) string {
		return h.text(`SELECT (plan_id IS NOT NULL)::text || ' ' || (disk_bytes >> 30) || ' own ' || coalesce((SELECT (most >> 30)::text FROM project_limits WHERE account_id = a.id AND kind = 'disk_space'), 'none') FROM hosting_accounts a WHERE id = $1`, id)
	}
	if got := h.give(agency, bakery); h.whose(bakery) != "Agency" {
		t.Fatalf("%q", got)
	}
	if got := has(bread); got != "false 20 own 60" {
		t.Errorf("with the reseller: %s", got)
	}
	if got := has(gone); !strings.HasPrefix(got, "false") || !strings.HasSuffix(got, "own 60") {
		t.Errorf("a removed one: %s", got)
	}

	stop := func(id uuid.UUID, kind string) {
		h.one(`INSERT INTO suspensions (account_id, kind, at, reason) VALUES ($1, $2, now(), $2) RETURNING account_id`, id, kind)
	}
	why := func(id uuid.UUID) string {
		return h.text(`SELECT coalesce(string_agg(kind || ': ' || reason, ', ' ORDER BY kind), 'none') FROM suspensions WHERE account_id = $1`, id)
	}
	stop(bread, "reseller")
	h.give(other, bakery)
	if got := why(bread); got != "reseller: reseller" {
		t.Errorf("with another reseller, it is suspended for %s", got)
	}
	h.give("", bakery)
	if got := why(bread); got != "staff: reseller" {
		t.Errorf("with the host, it is suspended for %s", got)
	}
	if got := has(bread); got != "false 60 own 60" {
		t.Errorf("with the host again: %s", got)
	}
	// What the staff wrote themselves stays as it is.
	h.give(agency, bakery)
	stop(bread, "reseller")
	h.give("", bakery)
	if got := why(bread); got != "staff: reseller" {
		t.Errorf("with a reason of both, it is suspended for %s", got)
	}
}
