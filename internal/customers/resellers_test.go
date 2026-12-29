// SPDX-License-Identifier: AGPL-3.0-only

package customers

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"

	customerv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/customer/v1"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/brands"
)

// TestCustomersOfReseller: a reseller's people add customers, who know the host by the reseller's
// brand, and look after them as the staff do after the others (ADR-0068). Whether they may is checked
// before.
func TestCustomersOfReseller(t *testing.T) {
	h := newHarness(t)
	h.relay = true
	blue := h.one(`INSERT INTO brands (seller_id, name, host, created_at, updated_at) VALUES ((SELECT seller_id FROM brands WHERE host IS NULL), 'Blue', 'panel.blue.example', now(), now()) RETURNING id`)
	large := h.one(`INSERT INTO plans (name, created_at, updated_at) VALUES ('Large', now(), now()) RETURNING id`)
	much := h.one(`INSERT INTO reseller_plans (name, most_customers, largest_id, created_at, updated_at) VALUES ('Much', 52, $1, now(), now()) RETURNING id`, large)
	reseller := func(name, owner string, brand uuid.UUID) string {
		id := h.customer(name)
		h.one(`UPDATE organizations SET brand_id = $2 WHERE id = $1 RETURNING id`, id, brand)
		h.id(owner)
		h.one(`UPDATE users SET brand_id = $2 WHERE id = $1 RETURNING id`, h.id(owner), brand)
		h.member(id, owner, auth.CustomerOwner)
		h.one(`INSERT INTO resellers (organization_id, plan_id, since) VALUES ($1, $2, now()) RETURNING organization_id`, id, much)
		return id.String()
	}
	agency, other := reseller("Agency", "Rosa", blue), reseller("Other", "Pit", brands.First)
	rosa, pit := h.as("Rosa"), h.as("Pit")

	made, err := h.s.CreateCustomer(rosa, &customerv1.CreateCustomerRequest{Name: "Bakery", OwnerEmail: "carl@example.com", ResellerId: agency})
	if err != nil || made.GetCustomer().GetResellerId() != agency || made.GetCustomer().GetBrandId() != blue.String() || made.GetUrl() != "" {
		t.Fatalf("%v, %v", made, err)
	}
	// The name is free at somebody else, and with the host.
	for _, of := range []string{other, ""} {
		if _, err := h.s.CreateCustomer(h.staff, &customerv1.CreateCustomerRequest{Name: "Bakery", OwnerEmail: "dana@example.com", ResellerId: of}); err != nil {
			t.Errorf("for %q: %v", of, err)
		}
	}
	_, err = h.s.CreateCustomer(rosa, &customerv1.CreateCustomerRequest{Name: "bakery", OwnerEmail: "carl@example.com", ResellerId: agency})
	if connect.CodeOf(err) != connect.CodeAlreadyExists {
		t.Errorf("twice: %v", err)
	}
	for _, id := range []string{"x", uuid.NewString()} {
		if _, err := h.s.CreateCustomer(h.staff, &customerv1.CreateCustomerRequest{Name: "Nobodys", OwnerEmail: "carl@example.com", ResellerId: id}); connect.CodeOf(err) != connect.CodeNotFound {
			t.Errorf("a reseller who is none: %v", err)
		}
	}

	names := func(of string) string {
		t.Helper()
		res, err := h.s.ListCustomers(h.staff, &customerv1.ListCustomersRequest{ResellerId: of})
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, c := range res.GetCustomers() {
			line := c.GetName()
			if c.GetReseller() {
				line += fmt.Sprintf(" (%d)", c.GetCustomers())
			}
			out = append(out, line)
		}
		return strings.Join(out, ", ")
	}
	if a, b, all := names(agency), names(other), names(""); a != "Bakery" || b != "Bakery" || all != "Agency (1), Bakery, Bakery, Bakery, Other (1)" {
		t.Errorf("%q, %q, %q", a, b, all)
	}

	// Each customer sends an email to somebody whom the reseller names. So there is an end to it.
	n := 0
	for ; n < 60; n++ {
		if _, err = h.s.CreateCustomer(pit, &customerv1.CreateCustomerRequest{Name: fmt.Sprintf("Shop %d", n), OwnerEmail: "x@example.com", ResellerId: other}); err != nil {
			break
		}
	}
	if n != 50 || connect.CodeOf(err) != connect.CodeResourceExhausted {
		t.Errorf("after %d: %v", n, err)
	}
	h.now = h.now.Add(31 * time.Minute)
	if _, err = h.s.CreateCustomer(pit, &customerv1.CreateCustomerRequest{Name: "One more", OwnerEmail: "x@example.com", ResellerId: other}); err != nil {
		t.Errorf("half an hour later: %v", err)
	}

	_, err = h.s.CreateCustomer(pit, &customerv1.CreateCustomerRequest{Name: "Too many", OwnerEmail: "x@example.com", ResellerId: other})
	if h.now = h.now.Add(time.Hour); connect.CodeOf(err) != connect.CodeResourceExhausted {
		t.Errorf("too soon: %v", err)
	}
	_, err = h.s.CreateCustomer(pit, &customerv1.CreateCustomerRequest{Name: "Too many", OwnerEmail: "x@example.com", ResellerId: other})
	if connect.CodeOf(err) != connect.CodeResourceExhausted || !strings.Contains(err.Error(), "at most 52 customers") {
		t.Errorf("one more than the plan has: %v", err)
	}
	if _, err = h.s.CreateCustomer(h.staff, &customerv1.CreateCustomerRequest{Name: "Too many", OwnerEmail: "x@example.com", ResellerId: other}); err != nil {
		t.Errorf("the staff are not held to it: %v", err)
	}

	// Whoever has customers is not removed, not even by the staff.
	_, err = h.s.RemoveCustomer(h.staff, &customerv1.RemoveCustomerRequest{Id: agency})
	if connect.CodeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "still has customers") {
		t.Errorf("a reseller with customers: %v", err)
	}
	if _, err = h.s.RemoveCustomer(rosa, &customerv1.RemoveCustomerRequest{Id: made.GetCustomer().GetId()}); err != nil {
		t.Errorf("her customer: %v", err)
	}
	if _, err = h.s.RemoveCustomer(h.staff, &customerv1.RemoveCustomerRequest{Id: agency}); err != nil {
		t.Errorf("then she herself: %v", err)
	}
}

// TestResellerLetsBackIn: where a customer has it that somebody decides who gets back in, it is the
// reseller for its owners, as it is the host for others.
func TestResellerLetsBackIn(t *testing.T) {
	h := newHarness(t)
	agency, bakery, cafe := h.customer("Agency"), h.customer("Bakery"), h.customer("Cafe")
	h.member(agency, "Rosa", auth.CustomerOwner)
	h.member(agency, "Max", auth.CustomerMember)
	h.member(bakery, "Carl", auth.CustomerOwner)
	h.one(`INSERT INTO resellers (organization_id, since) VALUES ($1, now()) RETURNING organization_id`, agency)
	h.one(`UPDATE organizations SET reseller_id = $1, email_recovery = false WHERE id = $2 RETURNING id`, agency, bakery)
	send := func(by string) error {
		_, err := h.s.SendRecovery(h.as(by), &customerv1.SendRecoveryRequest{CustomerId: bakery.String(), UserId: h.id("Carl").String()})
		return err
	}
	if err := send("Max"); connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Errorf("a member of hers: %v", err)
	}
	if err := send("Rosa"); err != nil || len(h.sent) != 1 {
		t.Errorf("Rosa: %v, %q", err, h.sent)
	}
	// Carl is with somebody else, too, who is not hers and wants to decide it.
	h.member(cafe, "Carl", auth.CustomerMember)
	h.one(`UPDATE organizations SET email_recovery = false WHERE id = $1 RETURNING id`, cafe)
	if err := send("Rosa"); connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Errorf("with a customer of the host's: %v", err)
	}
}

// TestMoveToAReseller: a project that goes to the customer of somebody else takes no plan along, and
// one that stays with the same keeps it.
func TestMoveToAReseller(t *testing.T) {
	h := newHarness(t)
	agency, bakery, cafe, bikes := h.customer("Agency"), h.customer("Bakery"), h.customer("Cafe"), h.customer("Bikes")
	h.member(agency, "Rosa", auth.CustomerOwner)
	h.one(`INSERT INTO resellers (organization_id, since) VALUES ($1, now()) RETURNING organization_id`, agency)
	for _, c := range []uuid.UUID{bakery, cafe} {
		h.one(`UPDATE organizations SET reseller_id = $1 WHERE id = $2 RETURNING id`, agency, c)
	}
	theirs := h.one(`INSERT INTO plans (name, reseller_id, created_at, updated_at) VALUES ('Small', $1, now(), now()) RETURNING id`, agency)
	h.one(`INSERT INTO plan_limits (plan_id, kind, most) VALUES ($1, 'disk_space', 5368709120) RETURNING plan_id`, theirs)
	p := h.project("shop", &bakery)
	h.one(`UPDATE hosting_accounts SET plan_id = $1 WHERE id = $2 RETURNING id`, theirs, p)
	h.one(`INSERT INTO suspensions (account_id, kind, at, reason) VALUES ($1, 'reseller', now(), 'A bill.') RETURNING account_id`, p)
	is := func(what, want string) {
		t.Helper()
		var got string
		if err := h.st.Pool().QueryRow(t.Context(), `SELECT coalesce((SELECT name FROM plans WHERE id = plan_id), 'no plan') || ', ' || disk_bytes || ', ' || (SELECT string_agg(kind, ' ') FROM suspensions WHERE account_id = a.id) FROM hosting_accounts a WHERE id = $1`, p).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Errorf("%s: %s, want %s", what, got, want)
		}
	}
	move := func(to string) error {
		_, err := h.s.MoveProject(h.as("Rosa"), &customerv1.MoveProjectRequest{ProjectId: p.String(), CustomerId: to})
		return err
	}
	h.ok("to another customer of hers", move(cafe.String()))
	is("with the reseller still", "Small, 5368709120, reseller")
	h.code("to nobody", move(""), connect.CodeInvalidArgument, "choose the customer")
	_, err := h.s.MoveProject(h.staff, &customerv1.MoveProjectRequest{ProjectId: p.String(), CustomerId: bikes.String()})
	h.ok("the staff take it", err)
	is("with the host", "no plan, 5368709120, staff")

	// Of a customer who is removed, what can come back is the host's.
	gone := h.project("gone", &bakery)
	h.one(`UPDATE hosting_accounts SET plan_id = $1, removed_at = now(), kept_until = now() + interval '1 day' WHERE id = $2 RETURNING id`, theirs, gone)
	_, err = h.s.RemoveCustomer(h.staff, &customerv1.RemoveCustomerRequest{Id: bakery.String()})
	h.ok("remove the customer", err)
	h.one(`SELECT id FROM hosting_accounts WHERE id = $1 AND plan_id IS NULL AND customer_id IS NULL`, gone)
}
