// SPDX-License-Identifier: AGPL-3.0-only

package oldbilling

import (
	"strings"
	"testing"

	"github.com/google/uuid"

	oldbillingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/oldbilling/v1"
)

// TestWhoseAddress: whoever orders something with somebody else's address, or has them join, does not get what they have.
func TestWhoseAddress(t *testing.T) {
	h, _, _ := one(t, nil)
	h.exec(`DELETE FROM elsewhere_clients`)
	stranger := h.one(`INSERT INTO organizations (name, kind, brand_id, created_at) SELECT 'Stranger', 'customer', id, now() FROM brands WHERE host IS NULL RETURNING id`)
	person := func(email string, day int) uuid.UUID {
		id := h.one(`INSERT INTO users (email, name, webauthn_handle) VALUES ($1::text, 'P', gen_random_uuid()::text::bytea) RETURNING id`, email)
		h.exec(`INSERT INTO memberships (user_id, organization_id, role, created_at) VALUES ($1, $2, 'owner', timestamptz '2026-01-01' + $3 * interval '1 day')`, id, stranger, day)
		return id
	}
	is := func(what, want string) {
		t.Helper()
		r, err := h.s.ReadOldClient(h.ctx, &oldbillingv1.ReadOldClientRequest{Number: 1})
		h.ok("read a client", err)
		if c := r.GetClient(); !strings.HasPrefix(c.GetText(), want) || (c.GetCustomerId() == stranger.String()) != strings.HasPrefix(want, "They are") || len(r.GetCustomers()) != 1 {
			t.Errorf("%s: %v, and they could be %v", what, c, r.GetCustomers())
		}
	}
	john := person("John@shoes.example", 1)
	is("said, and not shown", "They become a new customer. An owner of Stranger has given this email address, too.")
	h.exec(`UPDATE users SET email_confirmed_at = now() WHERE id = $1`, john)
	is("shown", "They are Stranger, who is here. Their owner has the same email address.")
	first := person("stranger@home.example", 0)
	h.exec(`UPDATE users SET email_confirmed_at = now() WHERE id = $1`, first)
	is("of somebody who joined them", "They become a new customer. An owner of Stranger")
	h.exec(`DELETE FROM users WHERE id = $1`, first)
	h.exec(`UPDATE users SET email_confirmed_at = NULL WHERE id = $1`, john)

	h.comes(1)
	h.allCame()
	if n := h.number(`SELECT count(*) FROM old_clients WHERE state = 'here' AND customer_id <> $1`, stranger); n != 1 {
		t.Error("they came to whoever has only said that the address is theirs")
	}
	if n := h.number(`SELECT count(*) FROM subscriptions WHERE customer_id = $1`, stranger) + h.number(`SELECT count(*) FROM hosting_accounts WHERE customer_id = $1`, stranger); n != 0 {
		t.Error("the stranger has got something")
	}
}
