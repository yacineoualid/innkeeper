// SPDX-License-Identifier: AGPL-3.0-only

package support

import (
	"cmp"
	"context"
	"strings"
	"testing"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"

	supportv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/support/v1"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/brands"
	"github.com/yacineoualid/innkeeper/internal/hosting/suspend"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// TestOneAddressTwoBrands: whoever is with two brands has two accounts with one email address. An
// email of theirs says nothing of which it is from, and a ticket does.
func TestOneAddressTwoBrands(t *testing.T) {
	p := newPost(t)
	brand := p.one(`INSERT INTO brands (seller_id, name, host, created_at, updated_at) VALUES ((SELECT seller_id FROM brands WHERE host IS NULL), 'Blue', 'panel.blue.example', now(), now()) RETURNING id`)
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

// TestTicketsOfABrand: answers come from the brand of the customer, and go to a mailbox that has its
// name, or none (ADR-0067, decision 22).
func TestTicketsOfABrand(t *testing.T) {
	p := newPost(t)
	p.s.cfg.Host = func(ctx context.Context, q *db.Queries, of uuid.UUID) (suspend.Host, error) {
		s, err := brands.SellerFor(ctx, q, db.Seller{LegalName: "Ada Hosting", Email: "hello@ada.example"}, of)
		return suspend.Host{Name: cmp.Or(s.TradeName, s.LegalName), Email: s.Email, Language: "en"}, err
	}
	blue := p.one(`INSERT INTO brands (seller_id, name, host, email, created_at, updated_at) VALUES ((SELECT seller_id FROM brands WHERE host IS NULL), 'Blue', 'panel.blue.example', 'hello@blue.example', now(), now()) RETURNING id`)
	bikes := p.one(`INSERT INTO organizations (name, kind, brand_id) VALUES ('Bikes', 'customer', $1) RETURNING id`, blue)
	bert := who{id: p.one(`INSERT INTO users (email, name, webauthn_handle, email_confirmed_at, brand_id) VALUES ('bert@example.org', 'Bert', 'bert', now(), $1) RETURNING id`, blue)}
	bert.ctx = brands.With(auth.WithPrincipal(t.Context(), &auth.Principal{UserID: bert.id, Name: "Bert", Email: "bert@example.org"}), brands.Brand{ID: blue})
	p.joins(bert, bikes, auth.CustomerOwner)
	anna := p.person("Anna", "")
	p.joins(anna, p.customer("Tulips"), auth.CustomerOwner)
	p.connect()

	where := func(w who) string {
		t.Helper()
		r, err := p.s.ReadHelp(w.ctx, nil)
		p.ok(err)
		return r.GetHost() + " " + r.GetAddress()
	}
	answered := func(w who, customer uuid.UUID) string {
		t.Helper()
		id := p.asks(w, &supportv1.AskForHelpRequest{CustomerId: customer.String(), Topic: other, Subject: "Help", Text: "It is slow."})
		p.sent = nil
		p.answers(p.ada, id, "It is fast again.", false)
		m := p.emails()
		if len(m) != 1 {
			t.Fatalf("emails %+v", m)
		}
		for _, name := range []string{"Ada Hosting", "ada.example"} {
			if w.id == bert.id && strings.Contains(m[0].Subject+m[0].Text+m[0].From, name) {
				t.Errorf("he reads %q in\n%s\n%s", name, m[0].Subject, m[0].Text)
			}
		}
		return p.brand.String() + " " + m[0].From + " " + m[0].ReplyTo
	}
	tulips := p.one(`SELECT id FROM organizations WHERE name = 'Tulips'`)
	for _, step := range []struct {
		does      string
		do        func()
		bert      string
		answersTo string
	}{
		{"the mailbox is that of the first", func() {}, "Blue ", "hello@blue.example"},
		{"it is for every brand", func() { p.exec(`UPDATE support_mailboxes SET brand_id = NULL`) }, "Blue " + ourHelp, ourHelp},
		{"and Blue has one of its own", func() {
			p.exec(`INSERT INTO support_mailboxes (address, topic, host, port, username, password_sealed, trial, visited_at, created_at, brand_id) VALUES ('help@blue.example', 'billing', 'h', 995, 'u', '', '', now(), now(), $1)`, blue)
		}, "Blue help@blue.example", "help@blue.example"},
	} {
		step.do()
		if got := where(bert); got != step.bert {
			t.Errorf("%s: he can write to %q, want %q", step.does, got, step.bert)
		}
		if got := where(anna); got != "Ada Hosting "+ourHelp {
			t.Errorf("%s: she can write to %q", step.does, got)
		}
		if got, want := answered(bert, bikes), blue.String()+" Blue "+step.answersTo; got != want {
			t.Errorf("%s: he hears from %q, want %q", step.does, got, want)
		}
		if got, want := answered(anna, tulips), brands.First.String()+" Ada Hosting "+ourHelp; got != want {
			t.Errorf("%s: she hears from %q, want %q", step.does, got, want)
		}
	}
}
