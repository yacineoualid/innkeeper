// SPDX-License-Identifier: AGPL-3.0-only

package resellers

import (
	"context"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	brandv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/brand/v1"
	resellerv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/reseller/v1"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/brands"
	"github.com/yacineoualid/innkeeper/internal/customers"
	"github.com/yacineoualid/innkeeper/internal/plans"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
	"github.com/yacineoualid/innkeeper/internal/store/storetest"
)

type harness struct {
	t   *testing.T
	st  *store.Store
	s   *Service
	ctx context.Context
	// moved are the customers who got another brand.
	mu    sync.Mutex
	moved []string
	// plan is a plan for resellers, and applied are the projects that learnt what they may have.
	plan    string
	applied []uuid.UUID
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	h := &harness{t: t, st: storetest.New(t)}
	h.s = New(h.st, Config{Brand: func(ctx context.Context, _ pgx.Tx, q *db.Queries, org db.Organization, to uuid.UUID) (*brandv1.NewPasskeys, error) {
		if org.BrandID == to {
			return nil, nil
		}
		h.mu.Lock()
		defer h.mu.Unlock()
		h.moved = append(h.moved, org.Name)
		return &brandv1.NewPasskeys{Emailed: 1}, q.SetBrandOfCustomer(ctx, db.SetBrandOfCustomerParams{ID: org.ID, BrandID: to})
	}, Apply: func(ctx context.Context, _ pgx.Tx, q *db.Queries, projects []uuid.UUID, now time.Time) error {
		for _, id := range projects {
			h.applied = append(h.applied, id)
			if err := plans.Apply(ctx, q, id, now); err != nil {
				return err
			}
		}
		return nil
	}, Move: customers.New(h.st, customers.Config{}, slog.New(slog.DiscardHandler)).Move}, slog.New(slog.DiscardHandler))
	olive := h.one(`INSERT INTO users (email, name, webauthn_handle) VALUES ('olive@example.com', 'Olive', 'o') RETURNING id`)
	h.ctx = auth.WithPrincipal(t.Context(), &auth.Principal{UserID: olive, Role: auth.RoleOwner})
	h.plan = h.resellerPlan("Much", h.hostPlan("Large", 100<<30), nil, nil, nil, false)
	return h
}

func (h *harness) one(sql string, args ...any) uuid.UUID {
	h.t.Helper()
	var id uuid.UUID
	if err := h.st.Pool().QueryRow(context.Background(), sql, args...).Scan(&id); err != nil {
		h.t.Fatalf("%s: %v", sql, err)
	}
	return id
}

func (h *harness) text(sql string, args ...any) string {
	h.t.Helper()
	var s string
	if err := h.st.Pool().QueryRow(context.Background(), sql, args...).Scan(&s); err != nil {
		h.t.Fatalf("%s: %v", sql, err)
	}
	return s
}

// hostPlan is one of the host's, with a disk of so many bytes.
func (h *harness) hostPlan(name string, disk int64) string {
	h.t.Helper()
	id := h.one(`INSERT INTO plans (name, created_at, updated_at) VALUES ($1, now(), now()) RETURNING id`, name)
	for kind, most := range map[string]int64{"cpu": 200, "memory": 4 << 30, "processes": 500, "disk_space": disk, "sites": 5} {
		h.one(`INSERT INTO plan_limits (plan_id, kind, most) VALUES ($1, $2, $3) RETURNING plan_id`, id, kind, most)
	}
	return id.String()
}

func (h *harness) resellerPlan(name, largest string, customers, projects *uint32, disk *uint64, more bool) string {
	h.t.Helper()
	res, err := h.s.SaveResellerPlan(h.ctx, &resellerv1.SaveResellerPlanRequest{Plan: &resellerv1.ResellerPlan{Name: name, LargestPlanId: largest, Customers: customers, Projects: projects, DiskBytes: disk, PromiseMore: more}})
	if err != nil {
		h.t.Fatal(err)
	}
	return res.GetPlan().GetId()
}

func (h *harness) customer(name string) string {
	h.t.Helper()
	return h.one(`INSERT INTO organizations (name, kind) VALUES ($1, 'customer') RETURNING id`, name).String()
}

func (h *harness) reseller(name string) string {
	h.t.Helper()
	id := h.customer(name)
	if _, err := h.s.MakeReseller(h.ctx, &resellerv1.MakeResellerRequest{CustomerId: id, PlanId: h.plan}); err != nil {
		h.t.Fatal(err)
	}
	return id
}

// give gives customers to somebody, and returns what came of each.
func (h *harness) give(to string, customers ...string) []string {
	h.t.Helper()
	res, err := h.s.GiveCustomers(h.ctx, &resellerv1.GiveCustomersRequest{CustomerIds: customers, ResellerId: to})
	if err != nil {
		h.t.Fatal(err)
	}
	var out []string
	for _, c := range res.GetCustomers() {
		out = append(out, c.GetName()+": "+c.GetProblem())
	}
	return out
}

func (h *harness) whose(customer string) string {
	h.t.Helper()
	return h.text(`SELECT coalesce(r.name, 'the host') FROM organizations o LEFT JOIN organizations r ON r.id = o.reseller_id WHERE o.id = $1`, customer)
}

func (h *harness) wants(what string, err error, code connect.Code, says string) {
	h.t.Helper()
	if connect.CodeOf(err) != code || !strings.Contains(err.Error(), says) {
		h.t.Errorf("%s: %v, want %v with %q", what, err, code, says)
	}
}

// TestReseller: a customer of the host's becomes a reseller, gets customers, and is none any more once
// they have gone.
func TestReseller(t *testing.T) {
	h := newHarness(t)
	agency, bakery, cafe := h.customer("Agency"), h.customer("Bakery"), h.customer("Cafe")
	made, err := h.s.MakeReseller(h.ctx, &resellerv1.MakeResellerRequest{CustomerId: agency, PlanId: h.plan})
	if err != nil || made.GetReseller().GetName() != "Agency" || made.GetReseller().GetId() != agency {
		t.Fatalf("%v, %v", made, err)
	}
	_, err = h.s.MakeReseller(h.ctx, &resellerv1.MakeResellerRequest{CustomerId: agency, PlanId: h.plan})
	h.wants("again", err, connect.CodeAlreadyExists, "already")
	for _, id := range []string{"x", uuid.NewString()} {
		_, err = h.s.MakeReseller(h.ctx, &resellerv1.MakeResellerRequest{CustomerId: id, PlanId: h.plan})
		h.wants("one that is none", err, connect.CodeNotFound, "no customer")
	}

	// What they wait for goes along (TestCustomerGoes in the package support has the rest).
	ticket := h.one(`INSERT INTO tickets (number, thread, customer_id, topic, subject, state, since, language, created_at, changed_at) VALUES ('T-1', 'x', $1, 'other', 'S', 'open', now(), 'en', now(), now()) RETURNING id`, bakery)
	answers := func(want string) {
		t.Helper()
		if got := h.text(`SELECT coalesce(o.name, 'the host') FROM tickets t LEFT JOIN organizations o ON o.id = t.reseller_id WHERE t.id = $1`, ticket); got != want {
			t.Errorf("%s answers their ticket, want %s", got, want)
		}
	}
	answers("the host")
	if got := h.give(agency, bakery, cafe, uuid.NewString()); strings.Join(got, "; ") != "Bakery: ; Cafe: ; : no customer has this ID" {
		t.Errorf("%q", got)
	}
	if h.whose(bakery) != "Agency" || h.whose(cafe) != "Agency" || len(h.moved) != 0 {
		t.Errorf("%s, %s, %q", h.whose(bakery), h.whose(cafe), h.moved)
	}
	answers("Agency")
	if got := h.text(`SELECT action || ' ' || (details->>'name') || ' to ' || (details->>'to') FROM audit_events ORDER BY id DESC LIMIT 1`); got != "resellers.customer_given Cafe to Agency" {
		t.Error(got)
	}
	list, err := h.s.ListResellers(h.ctx, &resellerv1.ListResellersRequest{})
	if err != nil || len(list.GetResellers()) != 1 || list.GetResellers()[0].GetCustomers() != 2 || list.GetResellers()[0].GetProjects() != 0 {
		t.Errorf("%v, %v", list, err)
	}

	// There is one level, from both sides.
	_, err = h.s.MakeReseller(h.ctx, &resellerv1.MakeResellerRequest{CustomerId: bakery, PlanId: h.plan})
	h.wants("a customer of a reseller", err, connect.CodeFailedPrecondition, "only your own customers")
	other := h.reseller("Other agency")
	if got := h.give(agency, other); !strings.Contains(got[0], "cannot have a reseller") || h.whose(other) != "the host" {
		t.Errorf("%q", got)
	}
	// And the database holds to it, whoever forgets to ask.
	for _, sql := range []string{`UPDATE organizations SET reseller_id = '` + agency + `' WHERE id = '` + other + `'`, `INSERT INTO resellers (organization_id, since) VALUES ('` + bakery + `', now())`, `UPDATE organizations SET reseller_id = '` + bakery + `' WHERE id = '` + cafe + `'`} {
		if _, err := h.st.Pool().Exec(t.Context(), sql); err == nil {
			t.Errorf("the database lets %s", sql)
		}
	}

	_, err = h.s.EndReseller(h.ctx, &resellerv1.EndResellerRequest{Id: agency})
	h.wants("one with customers", err, connect.CodeFailedPrecondition, "still has customers")
	// To another one, and to the host.
	if got := h.give(other, bakery); h.whose(bakery) != "Other agency" {
		t.Errorf("%q", got)
	}
	answers("Other agency")
	if got := h.give("", cafe, bakery); h.whose(cafe) != "the host" || h.whose(bakery) != "the host" {
		t.Errorf("%q", got)
	}
	answers("the host")
	for _, id := range []string{agency, other} {
		if _, err := h.s.EndReseller(h.ctx, &resellerv1.EndResellerRequest{Id: id}); err != nil {
			t.Error(err)
		}
	}
	_, err = h.s.EndReseller(h.ctx, &resellerv1.EndResellerRequest{Id: agency})
	h.wants("twice", err, connect.CodeNotFound, "no reseller")
	_, err = h.s.GiveCustomers(h.ctx, &resellerv1.GiveCustomersRequest{CustomerIds: []string{cafe}, ResellerId: agency})
	h.wants("to one who is none any more", err, connect.CodeNotFound, "no reseller")
	for _, ids := range [][]string{nil, make([]string, mostGiven+1)} {
		_, err = h.s.GiveCustomers(h.ctx, &resellerv1.GiveCustomersRequest{CustomerIds: ids, ResellerId: agency})
		h.wants("how many", err, connect.CodeInvalidArgument, "between 1 and 200")
	}
}

// TestWhoStays: what a customer has from whoever sells to them is a contract with that one.
func TestWhoStays(t *testing.T) {
	h := newHarness(t)
	agency := h.reseller("Agency")
	node := h.one(`INSERT INTO nodes (id, name, roles, enrolled_at, cert_serial, cert_expires_at, facts) VALUES (gen_random_uuid(), 'n', '{web}', now(), 's', now(), '{}') RETURNING id`)
	project := func(customer, name string) uuid.UUID {
		return h.one(`INSERT INTO hosting_accounts (name, node_id, cpu_percent, memory_bytes, processes, created_at, updated_at, customer_id) VALUES ($1, $2, 1, 1, 1, now(), now(), $3) RETURNING id`, name, node, customer)
	}
	sold := h.customer("Sold elsewhere")
	program := h.one(`INSERT INTO users (email, name, webauthn_handle, program) VALUES ('w@program.invalid', 'WHMCS', 'p', true) RETURNING id`)
	h.one(`INSERT INTO programs (id, may, created_at) VALUES ($1, '{}', now()) RETURNING id`, program)
	h.one(`INSERT INTO elsewhere_services (program_id, number, project_id, created_at) VALUES ($1, '1', $2, now()) RETURNING project_id`, program, project(sold, "shop"))
	if got := h.give(agency, sold); !strings.Contains(got[0], "shop is sold in another program") || h.whose(sold) != "the host" {
		t.Errorf("%q", got)
	}

	// Their projects come along, and the places that somebody else gave them do not.
	bakery := h.customer("Bakery")
	project(bakery, "bread")
	plan := h.one(`INSERT INTO plans (name, created_at, updated_at) VALUES ('Small', now(), now()) RETURNING id`)
	h.one(`INSERT INTO customer_places (customer_id, plan_id, places) VALUES ($1, $2, 3) RETURNING plan_id`, bakery, plan)
	if got := h.give(agency, bakery); h.whose(bakery) != "Agency" {
		t.Errorf("%q", got)
	}
	if n := h.text(`SELECT count(*)::text FROM customer_places`); n != "0" {
		t.Errorf("%s places are left", n)
	}
	if list, err := h.s.ListResellers(h.ctx, &resellerv1.ListResellersRequest{}); err != nil || list.GetResellers()[0].GetProjects() != 1 {
		t.Errorf("%v, %v", list, err)
	}

	// The same name is taken only among those whom one looks after.
	twin := h.customer("bakery")
	if got := h.give(agency, twin); !strings.Contains(got[0], "has this name there") || h.whose(twin) != "the host" {
		t.Errorf("%q", got)
	}

	// Whoever knows the host by another name than the reseller does gets that one, and new passkeys.
	blue := h.one(`INSERT INTO brands (seller_id, name, host, created_at, updated_at) VALUES ((SELECT seller_id FROM brands WHERE host IS NULL), 'Blue', 'panel.blue.example', now(), now()) RETURNING id`)
	cafe := h.customer("Cafe")
	h.one(`UPDATE organizations SET brand_id = $1 WHERE id = $2 RETURNING id`, blue, cafe)
	if got := h.give(agency, cafe); len(h.moved) != 1 || h.moved[0] != "Cafe" {
		t.Errorf("%q, %q", got, h.moved)
	}
	if got := h.one(`SELECT brand_id FROM organizations WHERE id = $1`, cafe); got != brands.First {
		t.Errorf("the brand %s", got)
	}
}

// TestEndWhileGiving: nobody ends up with a reseller who is none.
func TestEndWhileGiving(t *testing.T) {
	h := newHarness(t)
	for i := range 20 {
		agency, bakery := h.reseller("Agency "+time.Duration(i).String()), h.customer("Bakery "+time.Duration(i).String())
		var wg sync.WaitGroup
		wg.Go(func() { _, _ = h.s.EndReseller(h.ctx, &resellerv1.EndResellerRequest{Id: agency}) })
		wg.Go(func() {
			_, _ = h.s.GiveCustomers(h.ctx, &resellerv1.GiveCustomersRequest{CustomerIds: []string{bakery}, ResellerId: agency})
		})
		wg.Wait()
		if is := h.text(`SELECT EXISTS (SELECT 1 FROM resellers WHERE organization_id = $1)::text`, agency); (is == "true") != (h.whose(bakery) != "the host") {
			t.Fatalf("a reseller: %s, and the bakery is with %s", is, h.whose(bakery))
		}
	}
}
