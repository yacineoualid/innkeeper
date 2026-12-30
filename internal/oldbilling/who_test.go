// SPDX-License-Identifier: AGPL-3.0-only

package oldbilling

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	oldbillingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/oldbilling/v1"
	"github.com/yacineoualid/innkeeper/internal/migrate/whmcs"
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

// TestOnce: two clients cannot have one domain, or one account. The host says whose it is, and the other one waits.
func TestOnce(t *testing.T) {
	b, f := small()
	h := Here{
		Customers: []Customer{{ID: id(1), Name: "John"}}, Plans: []Plan{{ID: id(11), Name: "Starter"}}, Projects: []Project{{ID: id(31), Name: "shoes", Domains: []string{"shoes.example"}}},
		Clients: map[string]uuid.UUID{}, Services: map[string]uuid.UUID{}, Domains: map[string]uuid.UUID{}, Accounts: map[string]time.Time{"shoes.example": day(2027, 6, 1)}, Endings: map[string]uuid.UUID{"example": id(41)}, Tax: german, Lead: 14,
	}
	other, service := *b.Clients[1], *b.Services[0]
	other.ID, other.Email, service.ID, service.Client = 2, "mallory@evil.example", 8, 2
	b.Clients[2], b.Services = &other, append(b.Services, &service)
	for n := range int64(2) {
		b.Domains = append(b.Domains, &whmcs.Domain{ID: 40 + n, Client: 1 + n, Name: "shoes.example", Status: "Active", Years: 1, Amount: 100_000, NextDue: day(2027, 6, 1), Expires: day(2027, 6, 1)})
	}
	look := func(a Answers) (out []string) {
		got, err := Look(b, f, h, a)
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range got.Clients {
			for _, x := range c.Things {
				out = append(out, fmt.Sprintf("%d %s %s", c.Number, x.What, x.Word))
				if x.Word == Decide && !strings.Contains(x.Text, "Clients 1 and 2 have it in WHMCS") {
					t.Errorf("client %d, %s: %s", c.Number, x.What, x.Text)
				}
			}
		}
		slices.Sort(out)
		return out
	}
	if got, want := look(Answers{}), []string{"1 domain decide", "1 service decide", "2 domain decide", "2 service decide"}; !slices.Equal(got, want) {
		t.Errorf("both want it: %v", got)
	}
	said := Answers{Things: map[string]ThingAnswer{"service:7": {Project: ptr(31)}, "domain:41": {Behind: true}, "service:8": {None: true}}}
	if got, want := look(said), []string{"1 domain comes", "1 service comes", "2 domain behind", "2 service comes"}; !slices.Equal(got, want) {
		t.Errorf("once somebody has said whose it is: %v", got)
	}
	said.Things["service:8"] = ThingAnswer{Project: ptr(31)}
	if got, want := look(said), []string{"1 domain comes", "1 service decide", "2 domain behind", "2 service decide"}; !slices.Equal(got, want) {
		t.Errorf("once somebody has said that it is both's: %v", got)
	}
	// John has the domain here already. Nobody takes it from him by a line in WHMCS.
	h.Clients["1"], h.Domains["shoes.example"] = id(1), id(1)
	other.Email = "mary@shoes.example"
	got, err := Look(b, f, h, Answers{})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range got.Clients {
		x := c.Things[1]
		if x.What != "domain" || (x.Word == Comes) != (c.Number == 1) || c.Number == 2 && x.Text != "Another customer has it here." {
			t.Errorf("client %d, once John has it: %s %s: %s", c.Number, x.What, x.Word, x.Text)
		}
	}
}
