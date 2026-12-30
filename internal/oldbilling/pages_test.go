// SPDX-License-Identifier: AGPL-3.0-only

package oldbilling

import (
	"testing"

	"github.com/google/uuid"

	oldbillingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/oldbilling/v1"
)

// TestMeant: a service is offered the projects that it can have, the likely ones first.
func TestMeant(t *testing.T) {
	hers, other := uuid.New(), uuid.New()
	project := func(name string, customer *uuid.UUID, sold bool, domains ...string) Project {
		return Project{ID: uuid.New(), Name: name, Customer: customer, Sold: sold, Domains: domains, Account: "of-" + name}
	}
	v := &view{here: Here{Projects: []Project{
		project("nobodys", nil, false), project("hers", &hers, false), project("others", &other, false), project("called-so", &other, false), project("site", &other, false, "shoes.example"),
		project("sold", &hers, true, "shoes.example"), project("sold-too", nil, true),
	}}}
	names := func(c *Client, th *Thing) (out string) {
		for _, m := range v.meant(c, th) {
			out += m.GetName() + " "
		}
		return out
	}
	if got := names(&Client{Customer: &hers}, &Thing{Domain: "shoes.example", User: "called-so"}); got != "site called-so hers nobodys " {
		t.Errorf("of somebody who is here: %s", got)
	}
	if got := names(&Client{}, &Thing{User: "of-called-so"}); got != "called-so nobodys " {
		t.Errorf("of somebody new: %s", got)
	}
}

// TestListReady: the list of those who can come has nobody else in it.
func TestListReady(t *testing.T) {
	h, _, _ := one(t, nil)
	ready := func() uint32 {
		r, err := h.s.ListOldClients(h.ctx, &oldbillingv1.ListOldClientsRequest{Shown: oldbillingv1.OldClientsShown_OLD_CLIENTS_SHOWN_READY})
		h.ok("list who can come", err)
		if want := h.day().GetReady(); r.GetAll() != want {
			t.Errorf("%d are in the list, and %d can come", r.GetAll(), want)
		}
		return r.GetAll()
	}
	if n := ready(); n != 1 {
		t.Errorf("%d can come", n)
	}
	_, err := h.s.MoveOldClients(h.ctx, &oldbillingv1.MoveOldClientsRequest{Numbers: []uint64{1}, EvenSo: true})
	h.ok("ask", err)
	if n := ready(); n != 0 {
		t.Errorf("%d can come, and all are on their way", n)
	}
	h.ok("a round", h.s.MoveRound(t.Context()))
	h.allCame()
	if n := ready(); n != 0 {
		t.Errorf("%d can come, and all are here", n)
	}
}
