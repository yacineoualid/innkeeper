// SPDX-License-Identifier: AGPL-3.0-only

package support

import (
	"testing"

	"connectrpc.com/connect/v2"

	supportv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/support/v1"
	"github.com/yacineoualid/innkeeper/internal/auth"
)

// TestOneAddressTwoBrands: whoever is with two brands has two accounts with one email address. An
// email of theirs says nothing of which it is from, and a ticket does.
func TestOneAddressTwoBrands(t *testing.T) {
	p := newPost(t)
	brand := p.one(`INSERT INTO brands (name, host, created_at, updated_at) VALUES ('Blue', 'panel.blue.example', now(), now()) RETURNING id`)
	anna := p.person("Anna", "")
	p.joins(anna, p.customer("Tulips"), auth.CustomerOwner)
	bikes := p.one(`INSERT INTO organizations (name, kind, brand_id) VALUES ('Bikes', 'customer', $1) RETURNING id`, brand)
	there := who{id: p.one(`INSERT INTO users (email, name, webauthn_handle, email_confirmed_at, brand_id) VALUES ('anna@example.org', 'Anna', 'there', now(), $1) RETURNING id`, brand)}
	there.ctx = auth.WithPrincipal(t.Context(), &auth.Principal{UserID: there.id, Name: "Anna", Email: "anna@example.org"})
	p.joins(there, bikes, auth.CustomerOwner)
	p.connect()

	p.writes(letter{from: "Anna <anna@example.org>", subject: "Help", text: "My site is slow.", signed: true})
	p.visit()
	id, thread := p.last()
	r := p.reads(p.ada, id)
	if r.GetTicket().GetCustomerId() != "" || len(r.GetGuesses()) != 2 {
		t.Errorf("the ticket is %v, and may be of %v", r.GetTicket(), r.GetGuesses())
	}
	if n := p.count(`SELECT count(*) FROM ticket_messages WHERE user_id IS NOT NULL`); n != 0 {
		t.Error("somebody has said which of the two it is")
	}
	for _, w := range []who{anna, there} {
		_, err := p.s.ReadMyTicket(w.ctx, &supportv1.ReadMyTicketRequest{Id: id})
		p.refuses("a ticket of nobody", err, connect.CodeNotFound, "no such ticket")
	}

	// The staff say it. What comes later belongs there, too.
	_, err := p.s.SetTicketCustomer(p.ada.ctx, &supportv1.SetTicketCustomerRequest{Id: id, CustomerId: bikes.String()})
	p.ok(err)
	p.writes(letter{from: "Anna <anna@example.org>", subject: "Re: Help", re: thread, text: "It is fast again.", signed: true})
	p.visit()
	if got := texts(p.mine(there, id).GetMessages()); got != "My site is slow. | It is fast again." {
		t.Errorf("she reads %q", got)
	}
	if n := p.count(`SELECT count(*) FROM ticket_messages WHERE ticket_id = $1 AND user_id = $2`, id, there.id); n != 2 {
		t.Errorf("%d messages are hers", n)
	}
	_, err = p.s.ReadMyTicket(anna.ctx, &supportv1.ReadMyTicketRequest{Id: id})
	p.refuses("the ticket of the other account", err, connect.CodeNotFound, "no such ticket")
}
