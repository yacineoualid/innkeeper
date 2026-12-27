// SPDX-License-Identifier: AGPL-3.0-only

package customers

import (
	"slices"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"

	customerv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/customer/v1"
	"github.com/yacineoualid/innkeeper/internal/hosting/suspend"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// TestNewcomers: a customer is new for 30 days, or until the staff know them, or for longer
// (ADR-0052, decision 9).
func TestNewcomers(t *testing.T) {
	h := newHarness(t)
	anna, bert := h.customer("Anna"), h.customer("Bert")
	shop, _ := h.project("shop", &anna), h.project("bikes", &bert)
	until := func(name string) time.Time {
		t.Helper()
		res, err := h.s.ListCustomers(h.staff, &customerv1.ListCustomersRequest{})
		h.ok("list", err)
		for _, c := range res.GetCustomers() {
			if c.GetName() == name && c.GetNewUntil() != nil {
				return c.GetNewUntil().AsTime()
			}
		}
		return time.Time{}
	}
	set := func(id string, known bool) error {
		_, err := h.s.SetCustomerKnown(h.staff, &customerv1.SetCustomerKnownRequest{Id: id, Known: known})
		return err
	}
	told := func(what string, want ...uuid.UUID) {
		t.Helper()
		if !slices.Equal(h.changed, want) {
			t.Errorf("%s: %v learned of it, want %v", what, h.changed, want)
		}
		h.changed = nil
	}
	if !until("Anna").IsZero() {
		t.Error("a customer that the staff added is new")
	}
	h.ok("know somebody whom everybody knows", set(anna.String(), true))
	told("no change")
	h.ok("look longer", set(anna.String(), false))
	if got := until("Anna"); !got.Equal(h.now.Add(suspend.NewFor)) {
		t.Errorf("new until %s", got)
	}
	told("now new", shop)
	h.now = h.now.Add(10 * 24 * time.Hour)
	h.ok("look longer still", set(anna.String(), false))
	if got := until("Anna"); !got.Equal(h.now.Add(suspend.NewFor)) {
		t.Errorf("new until %s", got)
	}
	told("new as before")
	h.ok("know her", set(anna.String(), true))
	if !until("Anna").IsZero() {
		t.Error("she is new still")
	}
	told("now known", shop)
	h.code("nobody", set(uuid.NewString(), true), connect.CodeNotFound, "no customer")
	h.code("the host", set(h.host.String(), false), connect.CodeNotFound, "no customer")

	// Time does it as well, for whoever had their time.
	h.ok("look longer", set(anna.String(), false))
	h.now = h.now.Add(suspend.NewFor - time.Minute)
	h.ok("look longer", set(bert.String(), false))
	h.changed = nil
	h.ok("too early", h.s.GrowUp(t.Context()))
	told("too early")
	h.now = h.now.Add(time.Minute)
	h.ok("in time", h.s.GrowUp(t.Context()))
	told("in time", shop)
	if !until("Anna").IsZero() || until("Bert").IsZero() {
		t.Error("Anna is new still, or Bert is not")
	}
	if got := h.audited("customers."); !slices.Equal(got, []string{"customers.new_again", "customers.new_again", "customers.known", "customers.new_again", "customers.new_again", "customers.known"}) {
		t.Errorf("audited %q", got)
	}

	// Something was wrong: only who is new stays so for longer.
	h.now = h.now.Add(20 * 24 * time.Hour)
	for _, c := range []struct {
		project  string
		customer string
		want     time.Time
	}{{"shop", "Anna", time.Time{}}, {"bikes", "Bert", h.now.Add(suspend.NewFor)}} {
		id := h.one(`SELECT id FROM hosting_accounts WHERE name = $1`, c.project)
		h.ok("stays new", h.st.Queries().StaysNew(t.Context(), db.StaysNewParams{AccountID: id, Until: h.now.Add(suspend.NewFor)}))
		if got := until(c.customer); !got.Equal(c.want) {
			t.Errorf("%s is new until %s, want %s", c.customer, got, c.want)
		}
	}
}
