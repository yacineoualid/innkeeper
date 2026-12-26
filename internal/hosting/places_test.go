// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"

	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	planv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/plan/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

func (h *harness) customer(name string) string {
	h.t.Helper()
	var id uuid.UUID
	if err := h.st.Pool().QueryRow(bg, `INSERT INTO organizations (kind, name, created_at) VALUES ('customer', $1, now()) RETURNING id`, name).Scan(&id); err != nil {
		h.t.Fatal(err)
	}
	return id.String()
}

// TestPlaces: customers make and remove projects in the places that they have,
// and no others (ADR-0035, decision 8).
func TestPlaces(t *testing.T) {
	h := newHarness(t)
	h.addNode("main", time.Second, "web")
	backedUp := true
	h.svc.cfg.BackedUp = func(context.Context, *db.Queries) (bool, error) { return backedUp, nil }
	places := placeHandler{h.svc}
	anna := auth.WithPrincipal(bg, &auth.Principal{UserID: h.ownerID, Name: "Anna"})
	bakery, bikes := h.customer("Annas Bakery"), h.customer("Berts Bikes")
	small, big := h.plan("Small", most(kindSites, 1)).GetId(), h.plan("Big").GetId()
	set := func(customer string, counts map[string]uint32) error {
		req := &hostingv1.SetPlacesRequest{CustomerId: customer}
		for plan, n := range counts {
			req.Places = append(req.Places, &hostingv1.PlaceCount{PlanId: plan, Places: n})
		}
		_, err := places.SetPlaces(h.owner, req)
		return err
	}
	list := func(customer string) string {
		t.Helper()
		res, err := places.ListPlaces(anna, &hostingv1.ListPlacesRequest{CustomerId: customer})
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, p := range res.GetPlaces() {
			if len(p.GetLimits()) != 19 {
				t.Errorf("%s has %d limits", p.GetPlanName(), len(p.GetLimits()))
			}
			out = append(out, fmt.Sprintf("%s %d of %d", p.GetPlanName(), p.GetTaken(), p.GetPlaces()))
		}
		if res.GetBackedUp() != backedUp {
			t.Errorf("backed up: %v", res.GetBackedUp())
		}
		return strings.Join(out, ", ")
	}
	create := func(customer, plan, name string) (string, error) {
		res, err := places.CreateProject(anna, &hostingv1.CreateProjectRequest{CustomerId: customer, PlanId: plan, Name: name})
		return res.GetProject().GetId(), err
	}
	code := func(what string, err error, want connect.Code) {
		t.Helper()
		if connect.CodeOf(err) != want {
			t.Errorf("%s: %v, want %v", what, err, want)
		}
	}

	if got := list(bakery); got != "" {
		t.Errorf("places before any were given: %s", got)
	}
	_, err := create(bakery, small, "early")
	code("without a place", err, connect.CodeNotFound)
	code("a plan that does not exist", set(bakery, map[string]uint32{uuid.NewString(): 1}), connect.CodeNotFound)
	code("too many", set(bakery, map[string]uint32{small: 10_001}), connect.CodeInvalidArgument)
	if err := set(bakery, map[string]uint32{small: 2, big: 0}); err != nil {
		t.Fatal(err)
	}
	var details string
	if err := h.st.Pool().QueryRow(bg, `SELECT details::text FROM audit_events WHERE action = $1 ORDER BY id DESC LIMIT 1`, audit.ActionCustomerPlaces).Scan(&details); err != nil ||
		!strings.Contains(details, `"Small": "2"`) || strings.Contains(details, "Big") {
		t.Errorf("the audit log says %s, %v", details, err)
	}

	first, err := create(bakery, small, "bakery")
	if err != nil {
		t.Fatal(err)
	}
	// One that the host makes with the plan takes a place too.
	if _, err := h.h.CreateAccount(h.owner, &hostingv1.CreateAccountRequest{Name: "second", PlanId: small, CustomerId: bakery}); err != nil {
		t.Fatal(err)
	}
	if got := list(bakery); got != "Small 2 of 2" {
		t.Errorf("places: %s", got)
	}
	_, err = create(bakery, small, "third")
	code("without a free place", err, connect.CodeResourceExhausted)
	_, err = create(bakery, big, "third")
	code("with a plan without places", err, connect.CodeNotFound)
	_, err = create(bikes, small, "third")
	code("for a customer without places", err, connect.CodeNotFound)
	_, err = create(bakery, small, "root")
	code("a bad name", err, connect.CodeInvalidArgument)
	a, err := h.h.get(h.owner, uuid.MustParse(first))
	if err != nil || a.GetPlanId() != small || a.GetCustomerId() != bakery {
		t.Errorf("the project %v, %v", a, err)
	}

	// It is removed after a last backup, and its place is free once it is gone.
	res, err := places.RemoveProject(anna, &hostingv1.RemoveProjectRequest{ProjectId: first})
	if err != nil || !res.GetWaits() {
		t.Fatalf("RemoveProject: %v, %v", res, err)
	}
	if got := list(bakery); got != "Small 2 of 2" {
		t.Errorf("while it waits for its last backup: %s", got)
	}
	if _, err := places.KeepProject(anna, &hostingv1.KeepProjectRequest{ProjectId: first}); err != nil {
		t.Error(err)
	}
	backedUp = false
	if res, err := places.RemoveProject(anna, &hostingv1.RemoveProjectRequest{ProjectId: first}); err != nil || res.GetWaits() {
		t.Fatalf("RemoveProject without a place for backups: %v, %v", res, err)
	}
	if got := list(bakery); got != "Small 1 of 2" {
		t.Errorf("after it is gone: %s", got)
	}

	// What the host gave besides is the host's to take away.
	own := h.mustCreate("own", "").GetId()
	given, err := h.h.CreateAccount(h.owner, &hostingv1.CreateAccountRequest{Name: "given", PlanId: big, CustomerId: bakery})
	if err != nil {
		t.Fatal(err)
	}
	for what, id := range map[string]string{"the host's own": own, "one with another plan": given.GetAccount().GetId()} {
		_, err := places.RemoveProject(anna, &hostingv1.RemoveProjectRequest{ProjectId: id})
		code(what, err, connect.CodeFailedPrecondition)
	}

	// Fewer places take nothing away, and a plan that has places stays.
	if err := set(bakery, map[string]uint32{big: 1}); err != nil {
		t.Fatal(err)
	}
	if got := list(bakery); got != "Big 1 of 1" {
		t.Errorf("with other places: %s", got)
	}
	_, err = h.svc.plans.RemovePlan(h.owner, &planv1.RemovePlanRequest{Id: big})
	code("a plan with places", err, connect.CodeFailedPrecondition)
}

// TestPlacesAtOnce: a place is not given twice.
func TestPlacesAtOnce(t *testing.T) {
	h := newHarness(t)
	h.addNode("main", time.Second, "web")
	places := placeHandler{h.svc}
	customer, plan := h.customer("Annas Bakery"), h.plan("Small").GetId()
	if _, err := places.SetPlaces(h.owner, &hostingv1.SetPlacesRequest{CustomerId: customer, Places: []*hostingv1.PlaceCount{{PlanId: plan, Places: 3}}}); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	errs := make([]error, 8)
	for i := range errs {
		wg.Go(func() {
			_, errs[i] = places.CreateProject(h.owner, &hostingv1.CreateProjectRequest{CustomerId: customer, PlanId: plan, Name: fmt.Sprintf("shop%d", i)})
		})
	}
	wg.Wait()
	made := 0
	for _, err := range errs {
		switch connect.CodeOf(err) {
		case connect.CodeResourceExhausted:
		default:
			if err != nil {
				t.Error(err)
			}
			made++
		}
	}
	if made != 3 {
		t.Errorf("%d projects in 3 places: %v", made, errs)
	}
}

// TestProjectsADay: whoever makes and removes projects all day uses up user IDs.
func TestProjectsADay(t *testing.T) {
	h := newHarness(t)
	h.addNode("main", time.Second, "web")
	places := placeHandler{h.svc}
	customer, plan := h.customer("Annas Bakery"), h.plan("Small").GetId()
	if _, err := places.SetPlaces(h.owner, &hostingv1.SetPlacesRequest{CustomerId: customer, Places: []*hostingv1.PlaceCount{{PlanId: plan, Places: 1}}}); err != nil {
		t.Fatal(err)
	}
	try := func(i int) error {
		res, err := places.CreateProject(h.owner, &hostingv1.CreateProjectRequest{CustomerId: customer, PlanId: plan, Name: fmt.Sprintf("shop%d", i)})
		if err == nil {
			_, err = places.RemoveProject(h.owner, &hostingv1.RemoveProjectRequest{ProjectId: res.GetProject().GetId()})
		}
		return err
	}
	for i := range maxMadeInADay {
		if err := try(i); err != nil {
			t.Fatal(err)
		}
		h.now = h.now.Add(time.Minute)
	}
	if err := try(100); connect.CodeOf(err) != connect.CodeResourceExhausted || !strings.Contains(err.Error(), "within a day") {
		t.Errorf("one more: %v", err)
	}
	h.now = h.now.Add(24 * time.Hour)
	if err := try(101); err != nil {
		t.Errorf("a day later: %v", err)
	}
}

// TestPermissionsInAProject: a project tells its people all that they may do
// there, which the panel goes by.
func TestPermissionsInAProject(t *testing.T) {
	for _, role := range auth.CustomerRoles() {
		if got := permissionsIn(db.ListHostingAccountsRow{CustomerRole: role.ID}, &auth.Principal{}); !slices.Equal(got, role.Permissions) {
			t.Errorf("a customer's %s may %v, want %v", role.ID, got, role.Permissions)
		}
	}
	if got := permissionsIn(db.ListHostingAccountsRow{GuestRole: auth.CustomerMember}, &auth.Principal{}); !slices.Equal(got, []string{auth.PermHostingRead, auth.PermHostingManage}) {
		t.Errorf("a guest may %v", got)
	}
}
