// SPDX-License-Identifier: AGPL-3.0-only

package customers

import (
	"context"
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"

	customerv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/customer/v1"
	"github.com/yacineoualid/innkeeper/internal/auth"
)

// TestNotes: the staff and a reseller's people each have a note of their own on a customer, and neither reads that of the
// other. Who may ask at all is checked before.
func TestNotes(t *testing.T) {
	h := newHarness(t)
	agency, bakery := h.customer("Agency"), h.customer("Bakery")
	h.one(`INSERT INTO resellers (organization_id, since) VALUES ($1, now()) RETURNING organization_id`, agency)
	h.one(`UPDATE organizations SET reseller_id = $1 WHERE id = $2 RETURNING id`, agency, bakery)
	h.member(agency, "Rosa", auth.CustomerOwner)
	rosa := h.as("Rosa")
	read := func(ctx context.Context) *customerv1.CustomerNote {
		t.Helper()
		r, err := h.s.ReadCustomerNote(ctx, &customerv1.ReadCustomerNoteRequest{CustomerId: bakery.String()})
		h.ok("read a note", err)
		return r.GetNote()
	}
	save := func(ctx context.Context, text string) (*customerv1.CustomerNote, error) {
		r, err := h.s.SaveCustomerNote(ctx, &customerv1.SaveCustomerNoteRequest{CustomerId: bakery.String(), Text: text})
		return r.GetNote(), err
	}
	if n := read(h.staff); n.GetText() != "" || n.GetAt() != nil {
		t.Errorf("before anybody wrote one: %v", n)
	}
	n, err := save(h.staff, "  Carl is on the phone in the morning.\r\n\r\nReads mail after 14:00. ")
	h.ok("save a note", err)
	p, _ := auth.PrincipalFrom(h.staff)
	if n.GetText() != "Carl is on the phone in the morning.\n\nReads mail after 14:00." || n.GetAt() == nil {
		t.Errorf("what was saved: %v", n)
	}
	if got := read(h.staff); got.GetText() != n.GetText() {
		t.Errorf("what is read: %v, written by %s", got, p.Name)
	}
	if got := read(rosa); got.GetText() != "" {
		t.Errorf("a reseller reads what the host wrote: %v", got)
	}
	_, err = save(rosa, "Pays late, and always pays.")
	h.ok("save a reseller's", err)
	if got := read(rosa); got.GetText() != "Pays late, and always pays." || got.GetName() != "Rosa" {
		t.Errorf("a reseller's own: %v", got)
	}
	if got := read(h.staff); got.GetText() != n.GetText() {
		t.Errorf("the host's after that: %v", got)
	}
	// The same once more is no change.
	_, err = save(rosa, "Pays late, and always pays.")
	h.ok("save the same", err)
	_, err = save(rosa, strings.Repeat("x", 2001))
	h.code("too long", err, connect.CodeInvalidArgument, "2000")
	n, err = save(h.staff, " ")
	h.ok("empty it", err)
	if n.GetText() != "" || read(h.staff).GetText() != "" || read(rosa).GetText() == "" {
		t.Errorf("an empty one deletes the host's alone: %v", n)
	}
	if got := h.audited("customers.noted"); len(got) != 3 {
		t.Errorf("the log has %v", got)
	}
	var details []byte
	h.ok("read the log", h.st.Pool().QueryRow(t.Context(), `SELECT coalesce(string_agg(details::text, ' '), '') FROM audit_events WHERE action = 'customers.noted'`).Scan(&details))
	if slices.ContainsFunc([]string{"phone", "late"}, func(w string) bool { return strings.Contains(string(details), w) }) {
		t.Errorf("the log says what the note says: %s", details)
	}
	for _, id := range []string{"x", uuid.NewString()} {
		_, err := h.s.ReadCustomerNote(h.staff, &customerv1.ReadCustomerNoteRequest{CustomerId: id})
		h.code("nobody's", err, connect.CodeNotFound, "")
		_, err = h.s.SaveCustomerNote(h.staff, &customerv1.SaveCustomerNoteRequest{CustomerId: id, Text: "x"})
		h.code("nobody's", err, connect.CodeNotFound, "")
	}
	// It goes with the customer.
	_, err = h.s.RemoveCustomer(h.staff, &customerv1.RemoveCustomerRequest{Id: bakery.String()})
	h.ok("remove the customer", err)
	var left int
	h.ok("count the notes", h.st.Pool().QueryRow(t.Context(), `SELECT count(*) FROM customer_notes`).Scan(&left))
	if left != 0 {
		t.Errorf("%d notes are left", left)
	}
}
