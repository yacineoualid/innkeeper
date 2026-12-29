// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	planv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/plan/v1"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/hosting/suspend"
	"github.com/yacineoualid/innkeeper/internal/plans"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// agency is a reseller with one customer, a bakery. What may be asked at all is checked before the
// handlers are called (TestResellers in internal/corecmd); here it is what they do with it.
type agency struct {
	*harness
	id, bakery, large string
	// rosa works for the reseller, and anna has the bakery.
	rosa, anna context.Context
}

func (h *harness) one(sql string, args ...any) uuid.UUID {
	h.t.Helper()
	var id uuid.UUID
	if err := h.st.Pool().QueryRow(bg, sql, args...).Scan(&id); err != nil {
		h.t.Fatal(err)
	}
	return id
}

func (h *harness) person(name, customer string) context.Context {
	h.t.Helper()
	id := h.one(`INSERT INTO users (email, name, webauthn_handle, created_at) VALUES ($1, $2, $3, now()) RETURNING id`, name+"@example.com", name, []byte(name))
	h.one(`INSERT INTO memberships (organization_id, user_id, role, created_at) VALUES ($1, $2, 'owner', now()) RETURNING user_id`, customer, id)
	return auth.WithPrincipal(bg, &auth.Principal{UserID: id, Name: name})
}

// newAgency has a plan of so many projects and bytes (0 for no limit), in which no project gets more
// than the host's plan Large.
func newAgency(t *testing.T, projects, disk int64, more bool) *agency {
	t.Helper()
	h := newHarness(t)
	h.addNode("main", time.Second, "web")
	a := &agency{harness: h, id: h.customer("Rosas Agency")}
	a.large = h.plan("Large", most(kindDisk, 50<<30), most(kindSites, 3)).GetId()
	plan := h.one(`INSERT INTO reseller_plans (name, most_projects, disk_bytes, promise_more, largest_id, created_at, updated_at)
VALUES ('Agency', nullif($1::int, 0), nullif($2::bigint, 0), $3, $4, now(), now()) RETURNING id`, projects, disk, more, a.large)
	h.one(`INSERT INTO resellers (organization_id, plan_id, since) VALUES ($1, $2, now()) RETURNING organization_id`, a.id, plan)
	a.bakery = h.one(`INSERT INTO organizations (kind, name, reseller_id, created_at) VALUES ('customer', 'Annas Bakery', $1, now()) RETURNING id`, a.id).String()
	a.rosa, a.anna = h.person("rosa", a.id), h.person("anna", a.bakery)
	return a
}

// own is a plan of the reseller's.
func (a *agency) own(name string, limits ...*planv1.Limit) (string, error) {
	res, err := a.svc.plans.CreatePlan(a.rosa, &planv1.CreatePlanRequest{Name: name, ResellerId: a.id, Limits: basic(limits...)})
	return res.GetPlan().GetId(), err
}

func (a *agency) mustOwn(name string, limits ...*planv1.Limit) string {
	a.t.Helper()
	id, err := a.own(name, limits...)
	if err != nil {
		a.t.Fatal(err)
	}
	return id
}

func (a *agency) make(ctx context.Context, name, customer, plan string) (string, error) {
	res, err := a.h.CreateAccount(ctx, &hostingv1.CreateAccountRequest{Name: name, CustomerId: customer, PlanId: plan})
	return res.GetAccount().GetId(), err
}

func (a *agency) mustMake(name, plan string) string {
	a.t.Helper()
	id, err := a.make(a.rosa, name, a.bakery, plan)
	if err != nil {
		a.t.Fatal(err)
	}
	return id
}

// says checks that something was refused, with a code and a part of the text.
func says(t *testing.T, what string, err error, code connect.Code, text string) {
	t.Helper()
	if connect.CodeOf(err) != code || !strings.Contains(err.Error(), text) {
		t.Errorf("%s: %v, want %v with %q", what, err, code, text)
	}
}

// TestPlansOfResellers: a reseller's plans are theirs, and never above the largest project that the
// host lets them make (ADR-0068, decisions 9, 11 and 12).
func TestPlansOfResellers(t *testing.T) {
	a := newAgency(t, 0, 0, false)
	p := a.svc.plans
	_, err := a.own("Small", most(kindDisk, 5<<30), most(kindSites, 4))
	says(t, "more sites than the largest", err, connect.CodeInvalidArgument, "the number of sites can be at most 3")
	_, err = a.own("Small", most(kindDisk, 5<<30))
	says(t, "as many sites as they like", err, connect.CodeInvalidArgument, "sites can be at most 3")
	_, err = a.own("Small", most(kindSites, 3))
	says(t, "no limit on the disk", err, connect.CodeInvalidArgument, "50")

	// The host may have a plan of the same name, and neither sees the other's.
	hosts := a.plan("Small").GetId()
	small := a.mustOwn("Small", most(kindDisk, 5<<30), most(kindSites, 3))
	_, err = a.own("SMALL", most(kindDisk, 5<<30), most(kindSites, 3))
	says(t, "two of one name", err, connect.CodeAlreadyExists, "")
	names := func(of string) []string {
		t.Helper()
		res, err := p.ListPlans(a.owner, &planv1.ListPlansRequest{ResellerId: of})
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, pl := range res.GetPlans() {
			if pl.GetResellerId() != of {
				t.Errorf("%s is of %q", pl.GetName(), pl.GetResellerId())
			}
			out = append(out, pl.GetId())
		}
		slices.Sort(out)
		return out
	}
	if got := names(a.id); !slices.Equal(got, []string{small}) {
		t.Errorf("the reseller's: %v", got)
	}
	want := []string{a.large, hosts}
	slices.Sort(want)
	if got := names(""); !slices.Equal(got, want) {
		t.Errorf("the host's: %v, want %v", got, want)
	}

	// Each customer has plans of whoever looks after them, whoever makes the project.
	bikes := a.customer("Berts Bikes")
	_, err = a.make(a.rosa, "shop", a.bakery, hosts)
	says(t, "the host's plan for a reseller's customer", err, connect.CodeFailedPrecondition, "one of their plans")
	_, err = a.make(a.owner, "shop", bikes, small)
	says(t, "a reseller's plan for a customer of the host's", err, connect.CodeNotFound, "")
	_, err = a.make(a.owner, "shop", "", small)
	says(t, "a reseller's plan for nobody", err, connect.CodeNotFound, "")
	_, err = a.make(a.rosa, "shop", a.bakery, "")
	says(t, "no plan", err, connect.CodeInvalidArgument, "one of your plans")
	_, err = a.make(a.rosa, "shop", "", small)
	says(t, "no customer", err, connect.CodeInvalidArgument, "choose the customer")
	shop := a.mustMake("shop", small)
	if l, has := a.limits(shop); l.GetPlanId() != small || has[kindSites] != "0 of 3" || a.account(shop).GetLimits().GetDiskBytes() != 5<<30 {
		t.Errorf("the project has %v, %v", l, has)
	}

	// No exception goes above the largest either.
	set := func(ctx context.Context, plan string, limits ...*planv1.Limit) error {
		_, err := p.SetProjectLimits(ctx, &planv1.SetProjectLimitsRequest{ProjectId: shop, PlanId: plan, Limits: limits})
		return err
	}
	says(t, "an exception above", set(a.rosa, small, most(kindSites, 9)), connect.CodeInvalidArgument, "sites can be at most 3")
	says(t, "one without a limit", set(a.rosa, small, &planv1.Limit{Kind: kindSites}), connect.CodeInvalidArgument, "sites can be at most 3")
	says(t, "limits of its own that leave some out", set(a.rosa, "", basic(most(kindSites, 1))...), connect.CodeInvalidArgument, "disk space")
	says(t, "the host's plan", set(a.rosa, hosts), connect.CodeFailedPrecondition, "one of their plans")
	if err := set(a.rosa, small, most(kindSites, 2)); err != nil {
		t.Error(err)
	}
	if err := set(a.rosa, "", basic(most(kindSites, 3), most(kindDisk, 6<<30), most(kindMail, 0))...); err != nil {
		t.Error(err)
	}
	if err := set(a.rosa, small, most(kindSites, 3)); err != nil {
		t.Error(err)
	}

	// The host makes the largest one smaller: that counts for all at once, and what is above can be
	// kept, but not saved anew.
	update := func(ctx context.Context, id, name string, limits ...*planv1.Limit) error {
		_, err := p.UpdatePlan(ctx, &planv1.UpdatePlanRequest{Id: id, Name: name, Limits: basic(limits...)})
		return err
	}
	if err := update(a.owner, a.large, "Large", most(kindDisk, 2<<30), most(kindSites, 1)); err != nil {
		t.Fatal(err)
	}
	if _, has := a.limits(shop); has[kindSites] != "0 of 1" && has[kindSites] != "0 of 1 own" || a.account(shop).GetLimits().GetDiskBytes() != 2<<30 {
		t.Errorf("with a smaller largest one: %v, %v", has, a.account(shop).GetLimits())
	}
	says(t, "a plan above the new largest", update(a.rosa, small, "Small", most(kindDisk, 5<<30), most(kindSites, 1)), connect.CodeInvalidArgument, "disk space can be at most 2 GiB")
	if err := update(a.rosa, small, "Smaller", most(kindDisk, 1<<30), most(kindSites, 1)); err != nil {
		t.Error(err)
	}
	if err := update(a.owner, a.large, "Large", most(kindDisk, 50<<30), most(kindSites, 9)); err != nil {
		t.Fatal(err)
	}
	if _, has := a.limits(shop); has[kindSites] != "0 of 3 own" || a.account(shop).GetLimits().GetDiskBytes() != 1<<30 {
		t.Errorf("with a larger one again: %v, %v", has, a.account(shop).GetLimits())
	}

	// It is not removed while resellers have it as the largest.
	_, err = p.RemovePlan(a.owner, &planv1.RemovePlanRequest{Id: a.large})
	says(t, "the largest one removed", err, connect.CodeFailedPrecondition, "Agency")

	// And the database does not let anybody have somebody else's plan, whatever the code does.
	if _, err := a.st.Pool().Exec(bg, `UPDATE hosting_accounts SET plan_id = $1 WHERE id = $2`, hosts, shop); err == nil {
		t.Error("the database let a project have the plan of somebody else")
	}
	if _, err := a.st.Pool().Exec(bg, `UPDATE organizations SET reseller_id = NULL WHERE id = $1`, a.bakery); err == nil {
		t.Error("the database let a customer take plans along")
	}
}

// TestRoomOfResellers: how many projects, and how much disk space together (decisions 9 and 10).
func TestRoomOfResellers(t *testing.T) {
	a := newAgency(t, 3, 20<<30, false)
	p := a.svc.plans
	ten, five := a.mustOwn("Ten", most(kindDisk, 10<<30), most(kindSites, 1)), a.mustOwn("Five", most(kindDisk, 5<<30), most(kindSites, 1))
	a.mustMake("one", ten)
	two := a.mustMake("two", five)
	_, err := a.make(a.rosa, "three", a.bakery, ten)
	says(t, "more disk space than there is", err, connect.CodeResourceExhausted, "25 GiB of disk space together, and you have 20 GiB")
	three := a.mustMake("three", five)
	_, err = a.make(a.rosa, "four", a.bakery, five)
	says(t, "more projects than there are", err, connect.CodeResourceExhausted, "at most 3 projects")

	// Nothing gets larger past it either: neither one project, nor a plan that several have.
	set := func(ctx context.Context, project, plan string, limits ...*planv1.Limit) error {
		_, err := p.SetProjectLimits(ctx, &planv1.SetProjectLimitsRequest{ProjectId: project, PlanId: plan, Limits: limits})
		return err
	}
	says(t, "another plan", set(a.rosa, two, ten), connect.CodeResourceExhausted, "25 GiB")
	says(t, "an exception", set(a.rosa, two, five, most(kindDisk, 6<<30)), connect.CodeResourceExhausted, "21 GiB")
	update := func(ctx context.Context, disk uint64) error {
		_, err := p.UpdatePlan(ctx, &planv1.UpdatePlanRequest{Id: five, Name: "Five", Limits: basic(most(kindDisk, disk), most(kindSites, 1))})
		return err
	}
	says(t, "a larger plan", update(a.rosa, 6<<30), connect.CodeResourceExhausted, "22 GiB")
	if got := a.account(two).GetLimits().GetDiskBytes(); got != 5<<30 {
		t.Errorf("what was refused stayed: %d", got)
	}
	// The staff say how much there is, so they are not held to it. From then on, what makes nothing
	// worse is fine, and nothing else.
	if err := update(a.owner, 6<<30); err != nil {
		t.Fatal(err)
	}
	if err := set(a.rosa, two, five, most(kindDisk, 6<<30), most(kindSites, 0)); err != nil {
		t.Errorf("as large as before: %v", err)
	}
	says(t, "larger still", set(a.rosa, two, ten), connect.CodeResourceExhausted, "26 GiB")
	if err := update(a.rosa, 5<<30); err != nil {
		t.Errorf("smaller: %v", err)
	}

	// A removed project makes room, and needs it to come back.
	if _, err := a.h.RemoveAccount(a.rosa, &hostingv1.RemoveAccountRequest{Id: three}); err != nil {
		t.Fatal(err)
	}
	if err := set(a.rosa, two, five); err != nil {
		t.Fatal(err)
	}
	four := a.mustMake("four", five)
	revive := func(ctx context.Context) error {
		return a.st.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
			of := uuid.MustParse(a.id)
			return plans.WithRoom(ctx, q, &of, func() error {
				gone, err := q.LockHostingAccount(ctx, uuid.MustParse(three))
				if err != nil {
					return err
				}
				_, _, err = a.svc.ReviveProject(ctx, tx, q, gone)
				return err
			})
		})
	}
	a.exec(`UPDATE hosting_accounts SET kept_until = now() + interval '30 days' WHERE id = $1`, three)
	says(t, "back without room", revive(a.rosa), connect.CodeResourceExhausted, "at most 3 projects")

	// Whoever has no plan yet adds nothing.
	a.exec(`UPDATE resellers SET plan_id = NULL`)
	if _, err := a.h.RemoveAccount(a.rosa, &hostingv1.RemoveAccountRequest{Id: four}); err != nil {
		t.Fatal(err)
	}
	_, err = a.make(a.rosa, "five", a.bakery, five)
	says(t, "without a plan", err, connect.CodeResourceExhausted, "has not said yet")
}

// TestPromisingMore: the host can let a reseller promise more than there is, until it is used, and
// then every project needs no limit either.
func TestPromisingMore(t *testing.T) {
	a := newAgency(t, 0, 20<<30, true)
	ten := a.mustOwn("Ten", most(kindDisk, 10<<30), most(kindSites, 1))
	for _, name := range []string{"one", "two", "three"} {
		a.mustMake(name, ten)
	}
	a.exec(`INSERT INTO project_samples (account_id, minutes, at, seconds, cpu, memory, processes, disk_read, disk_written, disk_used) SELECT id, 1, now(), 60, 0, 0, 0, 0, 0, 7::bigint << 30 FROM hosting_accounts`)
	_, err := a.make(a.rosa, "four", a.bakery, ten)
	says(t, "all of it used", err, connect.CodeResourceExhausted, "use all of your 20 GiB")
}

// TestPlacesOfResellers: a customer of a reseller makes projects in the places that they gave them,
// as long as the reseller has room. The customer does not hear how much that is.
func TestPlacesOfResellers(t *testing.T) {
	a := newAgency(t, 1, 0, false)
	a.svc.cfg.BackedUp = func(context.Context, *db.Queries) (bool, error) { return true, nil }
	places := placeHandler{a.svc}
	hosts, small := a.plan("Small").GetId(), a.mustOwn("Small", most(kindDisk, 5<<30), most(kindSites, 1))
	set := func(plan string) error {
		_, err := places.SetPlaces(a.rosa, &hostingv1.SetPlacesRequest{CustomerId: a.bakery, Places: []*hostingv1.PlaceCount{{PlanId: plan, Places: 5}}})
		return err
	}
	says(t, "places of the host's plan", set(hosts), connect.CodeFailedPrecondition, "one of their plans")
	if err := set(small); err != nil {
		t.Fatal(err)
	}
	make := func(name string) error {
		_, err := places.CreateProject(a.anna, &hostingv1.CreateProjectRequest{CustomerId: a.bakery, PlanId: small, Name: name})
		return err
	}
	if err := make("shop"); err != nil {
		t.Fatal(err)
	}
	err := make("blog")
	says(t, "no room", err, connect.CodeResourceExhausted, "your host has no room")
	if strings.Contains(err.Error(), "1") {
		t.Errorf("the customer hears how much their reseller has: %v", err)
	}
}

// TestSuspendingFromTwoSides: what the reseller suspended they let go on, and what the host suspended
// only the host (decision 13).
func TestSuspendingFromTwoSides(t *testing.T) {
	a := newAgency(t, 0, 0, false)
	var told []string
	a.svc.cfg.Tell = func(_ context.Context, _ pgx.Tx, _ *db.Queries, _ uuid.UUID, subject, text string) (bool, error) {
		told = append(told, subject+"\n"+text)
		return true, nil
	}
	shop := a.mustMake("shop", a.mustOwn("Small", most(kindDisk, 5<<30), most(kindSites, 1)))
	stop := func(ctx context.Context, reason string) {
		t.Helper()
		if _, err := a.h.SuspendAccount(ctx, &hostingv1.SuspendAccountRequest{Id: shop, Reason: reason}); err != nil {
			t.Fatal(err)
		}
	}
	goOn := func(ctx context.Context) error {
		_, err := a.h.ResumeAccount(ctx, &hostingv1.ResumeAccountRequest{Id: shop})
		return err
	}
	is := func(what string, want ...hostingv1.SuspensionKind) {
		t.Helper()
		var got []hostingv1.SuspensionKind
		for _, r := range a.account(shop).GetSuspension().GetReasons() {
			got = append(got, r.GetKind())
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s: %v, want %v", what, got, want)
		}
	}
	hosts, resellers := hostingv1.SuspensionKind_SUSPENSION_KIND_STAFF, hostingv1.SuspensionKind_SUSPENSION_KIND_RESELLER

	stop(a.rosa, "The bill of November is open.")
	is("by the reseller", resellers)
	if len(told) != 1 || !strings.Contains(told[0], "The bill of November is open.") {
		t.Errorf("the customer reads %q", told)
	}
	says(t, "the staff let it go on", goOn(a.owner), connect.CodeFailedPrecondition, "the reseller who looks after this customer")
	is("still", resellers)

	stop(a.owner, "It sends spam.")
	is("by both", hosts, resellers)
	// A project that the host stopped is not removed by the reseller, who could hide something.
	_, err := a.h.RemoveAccount(a.rosa, &hostingv1.RemoveAccountRequest{Id: shop})
	says(t, "removed while the host looks at it", err, connect.CodeFailedPrecondition, "your host has suspended")
	told = nil
	if err := goOn(a.rosa); err != nil {
		t.Fatal(err)
	}
	is("the reseller let go", hosts)
	if len(told) != 0 {
		t.Errorf("the customer reads that it goes on, and it does not: %q", told)
	}
	says(t, "the reseller lets go what the host stopped", goOn(a.rosa), connect.CodeFailedPrecondition, "your host has")
	stop(a.rosa, "And a bill is open.")
	// What stands still because of the reseller, only the staff let go on.
	if err := a.svc.store.TxPgx(t.Context(), func(tx pgx.Tx, q *db.Queries) error {
		_, err := a.svc.Suspend(t.Context(), tx, q, uuid.MustParse(shop), suspend.Above, "Ask your provider.", nil, time.Now())
		return err
	}); err != nil {
		t.Fatal(err)
	}
	is("because of the reseller", hosts, hostingv1.SuspensionKind_SUSPENSION_KIND_ABOVE, resellers)
	if err := goOn(a.owner); err != nil {
		t.Fatal(err)
	}
	is("the host let go", resellers)
	if len(told) != 1 || strings.Contains(told[0], "goes on") {
		t.Errorf("the customer reads %q", told)
	}
	if err := goOn(a.rosa); err != nil {
		t.Fatal(err)
	}
	is("both let go")
	if a.account(shop).GetSuspension() != nil || len(told) != 2 {
		t.Errorf("it does not go on: %v, %q", a.account(shop).GetSuspension(), told)
	}

	// The last backup is for the customer, and not for the reseller to take away.
	for _, req := range []*hostingv1.RemoveAccountRequest{{Id: shop, DeleteBackups: true}, {Id: shop, SkipLastBackup: true}} {
		_, err := a.h.RemoveAccount(a.rosa, req)
		says(t, "removed without a backup", err, connect.CodePermissionDenied, "its backups stay")
	}

	// A reason that the reseller wrote stands beside a bill of the host's, and each goes by itself.
	a.exec(`INSERT INTO suspensions (account_id, kind, at, reason) VALUES ($1, 'ended', now(), 'It ended.')`, shop)
	if err := a.st.TxPgx(bg, func(tx pgx.Tx, q *db.Queries) error {
		_, err := a.svc.Suspend(bg, tx, q, uuid.MustParse(shop), suspend.Unpaid, "A bill is open.", nil, a.now)
		return err
	}); err != nil && !errors.Is(err, pgx.ErrNoRows) {
		t.Fatal(err)
	}
	says(t, "a bill lifted by the reseller", goOn(a.rosa), connect.CodeFailedPrecondition, "your host has")
}

// TestListOfReseller: a reseller's list holds what their customers have, and says what they may do.
func TestListOfReseller(t *testing.T) {
	a := newAgency(t, 0, 0, false)
	shop := a.mustMake("shop", a.mustOwn("Small", most(kindDisk, 5<<30), most(kindSites, 1)))
	bikes := a.customer("Berts Bikes")
	if _, err := a.make(a.owner, "bikes", bikes, a.large); err != nil {
		t.Fatal(err)
	}
	mine, err := a.make(a.owner, "website", a.id, a.large)
	if err != nil {
		t.Fatal(err)
	}
	list := func(ctx context.Context, of string) map[string][]string {
		t.Helper()
		res, err := a.h.ListAccounts(ctx, &hostingv1.ListAccountsRequest{ResellerId: of})
		if err != nil {
			t.Fatal(err)
		}
		out := map[string][]string{}
		for _, x := range res.GetAccounts() {
			out[x.GetId()] = x.GetPermissions()
		}
		if ctx == a.rosa && len(res.GetServers()) != 0 {
			t.Errorf("the reseller reads of servers: %v", res.GetServers())
		}
		return out
	}
	if got := list(a.rosa, a.id); len(got) != 1 || !slices.Contains(got[shop], auth.PermProjectsManage) {
		t.Errorf("the reseller's list: %v", got)
	}
	// Their own is in the list of what they have themselves, as with any customer, and they make no
	// plan for it.
	if got := list(a.rosa, ""); len(got) != 1 || slices.Contains(got[mine], auth.PermProjectsManage) {
		t.Errorf("what is their own: %v", got)
	}
	if got := list(a.owner, a.id); len(got) != 1 || got[shop] == nil {
		t.Errorf("the staff's list of it: %v", got)
	}
	if got := list(a.owner, ""); len(got) != 3 {
		t.Errorf("all: %v", got)
	}
	if got := list(a.anna, ""); len(got) != 1 || got[shop] == nil {
		t.Errorf("the customer's: %v", got)
	}

	// What the host stopped, the reseller does not work in, and still looks after.
	if _, err := a.h.SuspendAccount(a.owner, &hostingv1.SuspendAccountRequest{Id: shop, Reason: "It sends spam."}); err != nil {
		t.Fatal(err)
	}
	if got := list(a.rosa, a.id)[shop]; slices.Contains(got, auth.PermHostingManage) || !slices.Contains(got, auth.PermProjectsManage) {
		t.Errorf("while the host has it suspended: %v", got)
	}
}
