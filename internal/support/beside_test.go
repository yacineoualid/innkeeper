// SPDX-License-Identifier: AGPL-3.0-only

package support

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yacineoualid/innkeeper/internal/store/storetest"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	supportv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/support/v1"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/mailer"
)

func (h *harness) beside(w who, id string) *supportv1.ReadBesideResponse {
	h.t.Helper()
	res, err := h.s.ReadBeside(w.ctx, &supportv1.ReadBesideRequest{TicketId: id})
	h.ok(err)
	return res
}

// sold gives a customer a domain, and a bill that they should have paid the day before.
func (h *harness) sold(customer uuid.UUID) {
	h.t.Helper()
	seller := h.one(`UPDATE sellers SET (legal_name, trade_name, address_lines, city, country, email, currency, created_at, updated_at) = ROW('Ada', 'Ada', '{x}', 'Berlin', 'DE', 'hello@ada.example', 'EUR', now(), now()) RETURNING id`)
	product := h.one(`INSERT INTO products (seller_id, kind, name, shelf, created_at, updated_at) VALUES ((SELECT seller_id FROM brands WHERE host IS NULL), 'domain', '.example', 'on_sale', now(), now()) RETURNING id`)
	price := h.one(`INSERT INTO product_prices (product_id, currency, period, amount, setup, tax_included, created_at) VALUES ($1, 'EUR', 'year', 900, 0, true, now()) RETURNING id`, product)
	registrar := h.one(`INSERT INTO registrars (seller_id, kind, account_id, trial, username, secret_sealed, currency, balance, checked_at, connected_at) VALUES ($1, 'openprovider', '1', false, 'x', 'x', 'EUR', 0, now(), now()) RETURNING id`, seller)
	for name, state := range map[string]string{"tulips.example": "asked", "gone.example": "lost"} {
		sub := h.one(`INSERT INTO subscriptions (customer_id, product_id, price_id, started_at) VALUES ($1, $2, $3, now()) RETURNING id`, customer, product, price)
		h.exec(`INSERT INTO domains (name, customer_id, subscription_id, registrar_id, holder, name_servers, created_at, began_at, state, ended_at) VALUES ($1, $2, $3, $4, '{}', '{ns1.x.example,ns2.x.example}', now(), now(), $5, CASE WHEN $5 = 'lost' THEN now() END)`, name, customer, sub, registrar, state)
	}
	bill := h.one(`INSERT INTO invoices (seller_id, customer_id, kind, currency, net, tax, gross, language, created_at, updated_at) VALUES ($1, $2, 'invoice', 'EUR', 1000, 190, 1190, 'en', now(), now()) RETURNING id`, seller, customer)
	h.exec(`UPDATE invoices SET number = 'R-1', issued_at = now(), issued_on = now()::date - 15, due_on = now()::date - 2 WHERE id = $1`, bill)
	h.exec(`WITH m AS (INSERT INTO ledger_movements (seller_id, key, kind, customer_id, happened_at, created_at) VALUES ((SELECT seller_id FROM brands WHERE host IS NULL), 'a', 'issued', $1, now(), now()) RETURNING id)
		INSERT INTO ledger_entries (movement_id, account, currency, amount, customer_id, invoice_id) SELECT id, 'receivable', 'EUR', 1190, $1::uuid, $2::uuid FROM m UNION ALL SELECT id, 'income', 'EUR', -1190, $1::uuid, NULL FROM m`, customer, bill)
}

// TestBeside: what stands beside a ticket is this customer's, and sums are for those who see bills.
func TestBeside(t *testing.T) {
	h := newHarness(t)
	h.now = time.Now().UTC()
	olga, eve, ben, bill := h.person("Olga", ""), h.person("Eve", ""), h.person("Ben", auth.RoleSupport), h.person("Bill", auth.RoleBilling)
	tulips, bikes := h.customer("Tulips"), h.customer("Bikes")
	h.joins(olga, tulips, auth.CustomerOwner)
	h.joins(eve, bikes, auth.CustomerOwner)
	h.exec(`INSERT INTO plans (id, name, created_at, updated_at) VALUES (gen_random_uuid(), 'Small', now(), now())`)
	shop, blog, wheels := h.project("shop", &tulips), h.project("blog", &tulips), h.project("wheels", &bikes)
	h.exec(`UPDATE hosting_accounts SET plan_id = (SELECT id FROM plans) WHERE id = $1`, shop)
	h.exec(`INSERT INTO suspensions (account_id, kind, at, reason) VALUES ($1, 'staff', now(), 'Spam')`, blog)
	h.down(shop)
	h.down(wheels)
	for _, b := range []struct {
		project uuid.UUID
		state   string
		ago     string
	}{{blog, "failed", "2 hours"}, {blog, "failed", "2 days"}, {shop, "succeeded", "1 hour"}} {
		snapshot := ""
		if b.state == "succeeded" {
			snapshot = "s"
		}
		h.exec(`INSERT INTO backups (account_id, kind, state, snapshot, created_at, started_at, ended_at) VALUES ($1, 'manual', $2, $3, now() - $4::interval, now() - $4::interval, now() - $4::interval)`, b.project, b.state, snapshot, b.ago)
	}
	node := h.one(`SELECT node_id FROM hosting_accounts WHERE id = $1`, shop)
	other := h.one(`INSERT INTO nodes (id, name, roles, enrolled_at, cert_serial, cert_expires_at, facts) VALUES (gen_random_uuid(), 'web2', '{web}', now(), 't', now(), '{}') RETURNING id`)
	alert := func(node uuid.UUID, kind, words string, project *uuid.UUID, ended string) {
		h.exec(`INSERT INTO alerts (kind, subject, node_id, account_id, grave, summary, began_at, ended_at) VALUES ($1, $2, $3, $4, true, $2, now() - interval '9 days', now() - NULLIF($5, '')::interval)`, kind, words, node, project, ended)
	}
	alert(node, "mail", "the mailbox info@tulips.example cannot send mail for now", &shop, "")
	alert(node, "limit", "the project shop reached its limits", &shop, "2 days")
	alert(node, "mail", "the project wheels cannot send mail for now", &wheels, "")
	alert(node, "service", "MariaDB does not run on web1", nil, "3 hours")
	alert(node, "disk", "the disk / of web1 is full", nil, "")
	alert(other, "server", "the server web2 has not been heard from", nil, "")
	var ids []string
	for i := range mostOthers + 2 {
		h.now = h.now.Add(time.Minute)
		ids = append(ids, h.asks(olga, &supportv1.AskForHelpRequest{CustomerId: tulips.String(), Topic: trouble, Subject: fmt.Sprint("t", i), Text: "t", ProjectId: blog.String()}))
	}
	h.exec(`UPDATE tickets SET state = 'closed' WHERE subject = $1`, fmt.Sprint("t", mostOthers+1)) // the newest all the same
	h.asks(eve, &supportv1.AskForHelpRequest{CustomerId: bikes.String(), Topic: trouble, Subject: "hers", Text: "t"})

	b := h.beside(ben, ids[0])
	if b.GetCustomerSince() == nil || len(b.GetOthers()) != mostOthers || b.GetOthers()[0].GetSubject() != fmt.Sprint("t", mostOthers+1) || b.GetOthers()[mostOthers-1].GetSubject() != "t2" {
		t.Errorf("others: %v", b.GetOthers())
	}
	if p := b.GetProjects(); len(p) != 2 || p[0].GetName() != "blog" || p[0].GetSuspendedFor() != "Spam" || p[0].GetSuspendedAt() == nil || p[1].GetPlan() != "Small" || p[1].GetSuspendedAt() != nil {
		t.Errorf("projects: %v", p)
	}
	var troubles []string
	for _, x := range b.GetTroubles() {
		troubles = append(troubles, fmt.Sprintf("%s: %s %v", x.GetProject(), x.GetText(), x.GetEndedAt() != nil))
	}
	if got := strings.Join(troubles, "\n"); got != "shop: It is down. false\nshop: The mailbox info@tulips.example cannot send mail for now. false\nblog: The backup failed. true\n: MariaDB does not run on web1. true" {
		t.Errorf("troubles:\n%s", got)
	}

	// Somebody without a customer: what the same address has written, and nothing else.
	h.exec(`UPDATE tickets SET customer_id = NULL, asked_by = NULL, project_id = NULL WHERE subject IN ('t0', 't1')`)
	h.exec(`INSERT INTO ticket_writers (ticket_id, email, name, added_at) SELECT id, 'x@evil.example', 'X', now() FROM tickets WHERE subject IN ('t0', 't1', 'hers')`)
	b = h.beside(ben, ids[0])
	if b.GetCustomerSince() != nil || len(b.GetProjects()) != 0 || len(b.GetTroubles()) != 0 || len(b.GetOthers()) != 2 {
		t.Errorf("of a stranger: %v", b)
	}

	// A domain, and a bill that is late.
	h.sold(tulips)
	for _, w := range []who{ben, bill} {
		b = h.beside(w, ids[2])
		if len(b.GetDomains()) != 1 || b.GetDomains()[0].GetName() != "tulips.example" || len(b.GetLateBills()) != 1 || b.GetLateBills()[0].GetNumber() != "R-1" || (b.GetLateBills()[0].GetOwed() != nil) != (w == bill) {
			t.Errorf("%s sees %v and %v", h.names[w.id], b.GetDomains(), b.GetLateBills())
		}
	}
	if m := h.beside(bill, ids[2]).GetLateBills()[0].GetOwed(); m.GetUnits() != 1190 || m.GetCurrency() != "EUR" {
		t.Errorf("owed is %v", m)
	}
	_, err := h.s.ReadBeside(ben.ctx, &supportv1.ReadBesideRequest{TicketId: uuid.NewString()})
	h.refuses("no ticket", err, connect.CodeNotFound, "no such ticket")
}

// TestJoin: two tickets of one customer become one, and all that led to the first leads to the second.
func TestJoin(t *testing.T) {
	p := newPost(t)
	olga, max, eve := p.person("Olga", ""), p.person("Max", ""), p.person("Eve", "")
	tulips, bikes := p.customer("Tulips"), p.customer("Bikes")
	p.joins(olga, tulips, auth.CustomerOwner)
	p.joins(max, tulips, auth.CustomerMember)
	p.joins(eve, bikes, auth.CustomerOwner)
	p.connect()
	ask := func(w who, customer uuid.UUID, subject, secret string) string {
		p.now = p.now.Add(time.Hour)
		return p.asks(w, &supportv1.AskForHelpRequest{CustomerId: customer.String(), Topic: trouble, Subject: subject, Text: "in " + subject, Secret: secret, FileIds: []string{p.file(w, subject+".txt", "x")}})
	}
	first := ask(max, tulips, "first", "pw")
	_, thread := p.last()
	since := p.now
	number := p.reads(p.ada, first).GetTicket().GetNumber()
	second := ask(olga, tulips, "second", "")
	hers := ask(eve, bikes, "hers", "")
	p.answers(p.ada, second, "Look there", false)
	join := func(from, into string) error {
		_, err := p.s.JoinTickets(p.ada.ctx, &supportv1.JoinTicketsRequest{FromId: from, IntoId: into})
		return err
	}
	p.refuses("with another customer's", join(first, hers), connect.CodeFailedPrecondition, "same customer")
	p.refuses("with itself", join(first, first), connect.CodeInvalidArgument, "two tickets")
	p.refuses("with none", join(first, uuid.NewString()), connect.CodeNotFound, "no such ticket")
	if _, err := p.s.ReadMyTicket(max.ctx, &supportv1.ReadMyTicketRequest{Id: second}); connect.CodeOf(err) != connect.CodeNotFound {
		t.Errorf("Max reads hers before: %v", err)
	}
	// Ada looks after the first one, has begun an answer there, and a later one goes on from it.
	_, err := p.s.TakeTicket(p.ada.ctx, &supportv1.TakeTicketRequest{Id: first, UserId: p.ada.id.String()})
	p.ok(err)
	_, err = p.s.KeepAnswer(p.ada.ctx, &supportv1.KeepAnswerRequest{Id: first, Text: "Begun"})
	p.ok(err)
	p.exec(`UPDATE tickets SET taken_by = NULL WHERE id = $1`, second)
	later := ask(olga, tulips, "later", "")
	p.exec(`UPDATE tickets SET follows = $1 WHERE id = $2`, first, later)
	p.exec(`INSERT INTO ticket_writers (ticket_id, email, name, added_at) VALUES ($1, 'web@agency.example', 'Web', now())`, first)
	p.ok(join(first, second))
	if n := p.number(`SELECT count(*) FROM ticket_drafts WHERE ticket_id = $1`, first); n != 0 {
		t.Error("a draft is where nobody finds it")
	}
	if f := p.reads(p.ada, later).GetFollows(); f.GetId() != second {
		t.Errorf("the later one goes on from %v", f)
	}
	p.exec(`DELETE FROM tickets WHERE id = $1`, later)

	r := p.reads(p.ada, second)
	if got := texts(r.GetMessages()); got != "in first | in second | Look there | The ticket "+number+", “first”, is in this one now." || r.GetMessages()[0].GetFiles()[0].GetName() != "first.txt" || !r.GetMessages()[0].GetSecretThere() || len(r.GetPeople()) != 3 {
		t.Errorf("then it is %q, %v", got, r.GetPeople())
	}
	// Max waits since he asked: that they have an answer to something else does not change it.
	if tk := r.GetTicket(); tk.GetTakenById() != p.ada.id.String() || tk.GetState() != open || !tk.GetSince().AsTime().Equal(since) {
		t.Errorf("it waits since %v, %v", tk.GetSince().AsTime(), tk.GetState())
	}
	// The old links and numbers lead there, for both sides, and nobody finds two.
	for _, w := range []who{olga, max} {
		if m := p.mine(w, first); m.GetTicket().GetId() != second || strings.Contains(texts(m.GetMessages()), "is in this one now") {
			t.Errorf("%s reads %v", p.names[w.id], m)
		}
	}
	if p.reads(p.ada, first).GetTicket().GetId() != second || p.list(p.ada, &supportv1.ListTicketsRequest{Text: strings.ToLower(number)}) != "second" || p.list(p.ada, &supportv1.ListTicketsRequest{CustomerId: tulips.String()}) != "second" {
		t.Error("the old one is found")
	}
	if mine, err := p.s.ListMyTickets(olga.ctx, nil); err != nil || len(mine.GetTickets()) != 1 {
		t.Errorf("she has %v, %v", mine, err)
	}
	p.writes(letter{from: "max@example.org", re: thread, text: "By the old name"})
	p.writes(letter{from: "max@example.org", subject: "Re: x [" + number + "]", text: "By the old number", signed: true})
	p.visit()
	_, err = p.s.AnswerMyTicket(max.ctx, &supportv1.AnswerMyTicketRequest{Id: first, Text: "In the panel"})
	p.ok(err)
	if got := texts(p.mine(max, second).GetMessages()); !strings.HasSuffix(got, "By the old name | By the old number | In the panel") {
		t.Errorf("then it has %q", got)
	}
	// Once more, into a third one: all three lead there.
	third := ask(olga, tulips, "third", "")
	p.answers(p.ada, third, "Done", true)
	p.ok(join(second, third))
	for _, id := range []string{first, second} {
		if got := p.reads(p.ada, id).GetTicket(); got.GetId() != third || got.GetState() != open {
			t.Errorf("%s leads to %v", id, got)
		}
	}
	p.refuses("what is one already", join(first, third), connect.CodeInvalidArgument, "one already")
	if n := p.number(`SELECT count(*) FROM audit_events WHERE action = 'support.tickets_joined'`); n != 2 {
		t.Errorf("%d entries in the log", n)
	}
	// What is secret goes when the one is closed that it is in.
	if n := p.number(`SELECT count(*) FROM ticket_messages WHERE secret_sealed IS NOT NULL`); n != 1 {
		t.Errorf("%d are secret", n)
	}
	p.answers(p.ada, third, "Done", true)
	if n := p.number(`SELECT count(*) FROM ticket_messages WHERE secret_sealed IS NOT NULL`); n != 0 {
		t.Error("something secret is left")
	}

	// Two that one stranger wrote, and one of somebody else.
	p.writes(letter{from: "a@evil.example", subject: "one", text: "x"})
	p.writes(letter{from: "a@evil.example", subject: "two", text: "x"})
	p.writes(letter{from: "b@evil.example", subject: "three", text: "x"})
	p.visit()
	id := func(subject string) string {
		return p.one(`SELECT id FROM tickets WHERE subject = $1`, subject).String()
	}
	p.refuses("two strangers", join(id("one"), id("three")), connect.CodeFailedPrecondition, "same address")
	p.refuses("a stranger and a customer", join(id("one"), third), connect.CodeFailedPrecondition, "same address")
	p.ok(join(id("one"), id("two")))
	if n := p.number(`SELECT count(*) FROM support_email_texts WHERE ticket_id = $1`, id("two")); n != 2 {
		t.Errorf("%d emails are in it", n)
	}
	// If the second one is deleted, the first one goes, too.
	_, err = p.s.DeleteTicket(p.ada.ctx, &supportv1.DeleteTicketRequest{Id: id("two")})
	p.ok(err)
	if n := p.number(`SELECT count(*) FROM tickets WHERE subject = 'one'`); n != 0 {
		t.Error("the first one is there still")
	}
}

// TestJoinMeanwhile: an answer that waits while two tickets are joined goes into the one that is left.
func TestJoinMeanwhile(t *testing.T) {
	h := newHarness(t)
	olga, ben, tulips := h.person("Olga", ""), h.person("Ben", auth.RoleSupport), h.customer("Tulips")
	h.joins(olga, tulips, auth.CustomerOwner)
	ask := func(subject string) string {
		return h.asks(olga, &supportv1.AskForHelpRequest{CustomerId: tulips.String(), Topic: trouble, Subject: subject, Text: "in " + subject})
	}
	first, since := ask("first"), h.now
	h.now = h.now.Add(time.Hour)
	second := ask("second")
	// Somebody holds the first one, so that all others stand in a line.
	tx, err := h.st.Pool().Begin(t.Context())
	h.ok(err)
	_, err = tx.Exec(t.Context(), `SELECT 1 FROM tickets WHERE id = $1 FOR UPDATE`, first)
	h.ok(err)
	done := make(chan error, 2)
	waiting := func(n int) {
		t.Helper()
		for range 500 {
			if h.number(`SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'`) == n {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("there are not %d who wait", n)
	}
	go func() {
		_, err := h.s.JoinTickets(ben.ctx, &supportv1.JoinTicketsRequest{FromId: first, IntoId: second})
		done <- err
	}()
	waiting(1)
	go func() {
		_, err := h.s.AnswerMyTicket(olga.ctx, &supportv1.AnswerMyTicketRequest{Id: first, Text: "And this"})
		done <- err
	}()
	waiting(2)
	h.ok(tx.Commit(t.Context()))
	h.ok(<-done)
	h.ok(<-done)
	if got := texts(h.mine(olga, second).GetMessages()); got != "in first | in second | And this" {
		t.Errorf("then it has %q", got)
	}
	if got := h.reads(ben, second).GetTicket().GetSince().AsTime(); !got.Equal(since) {
		t.Errorf("she waits since %v", got)
	}
	storetest.Happened(t, h.st, "customer.created ticket.opened ticket.opened ticket.closed ticket.customer_wrote")
}

// TestJoinGuest: a guest of a project does not get to read what a customer has asked.
func TestJoinGuest(t *testing.T) {
	h := newHarness(t)
	olga, gus, ben, tulips := h.person("Olga", ""), h.person("Gus", ""), h.person("Ben", auth.RoleSupport), h.customer("Tulips")
	h.joins(olga, tulips, auth.CustomerOwner)
	shop := h.project("shop", &tulips)
	h.exec(`INSERT INTO project_members (account_id, user_id, role, created_at) VALUES ($1, $2, 'read_only', now())`, shop, gus.id)
	ask := func(w who, customer, subject string) string {
		return h.asks(w, &supportv1.AskForHelpRequest{CustomerId: customer, Topic: trouble, Subject: subject, Text: subject, ProjectId: shop.String()})
	}
	hers, his, again := ask(olga, tulips.String(), "hers"), ask(gus, "", "his"), ask(gus, "", "again")
	join := func(from, into string) error {
		_, err := h.s.JoinTickets(ben.ctx, &supportv1.JoinTicketsRequest{FromId: from, IntoId: into})
		return err
	}
	h.refuses("into his", join(hers, his), connect.CodeFailedPrecondition, "only works in one project")
	h.refuses("into hers", join(his, hers), connect.CodeFailedPrecondition, "only works in one project")
	h.ok(join(his, again))
	if got := texts(h.mine(gus, his).GetMessages()); got != "his | again" {
		t.Errorf("he reads %q", got)
	}
}

// TestAnswerTogether: each gets the answer as their own, and nobody who has written meanwhile.
func TestAnswerTogether(t *testing.T) {
	h := newHarness(t)
	ben := h.person("Ben", auth.RoleSupport)
	var all []*supportv1.TicketSeen
	var ids []string
	for i, name := range []string{"Anna", "Bert", "Carl"} {
		w, c := h.person(name, ""), h.customer(name+"s")
		h.joins(w, c, auth.CustomerOwner)
		req := &supportv1.AskForHelpRequest{CustomerId: c.String(), Topic: trouble, Subject: "Down " + name, Text: "t"}
		if i < 2 {
			req.ProjectId = h.project("shop"+strings.ToLower(name), &c).String()
		}
		ids = append(ids, h.asks(w, req))
	}
	h.exec(`INSERT INTO ticket_messages (ticket_id, kind, name, body, at) VALUES ($1, 'customer', 'Carl', 'And this', now())`, ids[2])
	list, err := h.s.ListTickets(ben.ctx, &supportv1.ListTicketsRequest{})
	h.ok(err)
	for _, tk := range list.GetTickets() {
		all = append(all, &supportv1.TicketSeen{TicketId: tk.GetId(), SeenId: tk.GetLastMessageId()})
	}
	send := func(text string, tickets []*supportv1.TicketSeen) (*supportv1.AnswerTogetherResponse, error) {
		return h.s.AnswerTogether(ben.ctx, &supportv1.AnswerTogetherRequest{Tickets: tickets, Text: text, Close: true})
	}
	_, err = send("Hello {name}, {project} is back.", all)
	h.refuses("one without a project", err, connect.CodeInvalidArgument, "nobody knows what to put in for {project} in T-")
	_, err = send("x", nil)
	h.refuses("none", err, connect.CodeInvalidArgument, "up to a hundred")
	if h.number(`SELECT count(*) FROM ticket_messages WHERE kind = 'staff'`) != 0 {
		t.Error("some have it already")
	}
	// One of them writes meanwhile.
	h.now = h.now.Add(time.Minute)
	bert := h.one(`SELECT asked_by FROM tickets WHERE id = $1`, ids[1])
	_, err = h.s.AnswerMyTicket(who{bert, auth.WithPrincipal(t.Context(), &auth.Principal{UserID: bert, Name: "Bert"})}.ctx, &supportv1.AnswerMyTicketRequest{Id: ids[1], Text: "And this"})
	h.ok(err)
	res, err := send("Hello {name} of {customer}, your ticket {number} is done.", append(all, &supportv1.TicketSeen{TicketId: uuid.NewString(), SeenId: "x"}))
	h.ok(err)
	left := h.reads(ben, ids[1])
	if res.GetAnswered() != 2 || len(res.GetLeftOut()) != 1 || res.GetLeftOut()[0] != left.GetTicket().GetNumber() || left.GetTicket().GetState() != open || !strings.HasPrefix(left.GetDraft(), "Hello Bert of Berts") {
		t.Errorf("answered: %v, and one has %v", res, left)
	}
	mails := h.emails()
	slices.SortFunc(mails, func(a, b mailer.Email) int { return strings.Compare(a.To, b.To) })
	if len(mails) != 2 || !strings.HasPrefix(mails[0].Text, "Hello Anna of Annas, your ticket T-") || strings.Contains(mails[0].Text, "Carl") || !strings.Contains(mails[1].Text, "Hello Carl of Carls") || h.reads(ben, ids[2]).GetTicket().GetState() != closed {
		t.Errorf("they get %+v", mails)
	}
}

func TestSavedAnswers(t *testing.T) {
	h := newHarness(t)
	olga, ben := h.person("Olga", ""), h.person("Ben", auth.RoleSupport)
	tulips := h.customer("Tulips")
	h.joins(olga, tulips, auth.CustomerOwner)
	shop := h.project("shop", &tulips)
	save := func(id, name, language, text string) (string, error) {
		res, err := h.s.SaveSavedAnswer(ben.ctx, &supportv1.SaveSavedAnswerRequest{Answer: &supportv1.SavedAnswer{Id: id, Name: name, Language: language, Text: text}})
		return res.GetId(), err
	}
	id, err := save("", "Hello", "en", "Hello {name}, about {project}: {number}. {else}")
	h.ok(err)
	_, err = save("", "Hallo", "de", "Hallo {name}")
	h.ok(err)
	_, err = save("", "Hello", "en", "x")
	h.refuses("the same name", err, connect.CodeAlreadyExists, "with this name")
	for what, a := range map[string][3]string{"no name": {"", "en", "x"}, "no language": {"a", "fr", "x"}, "no text": {"a", "en", " "}} {
		_, err = save("", a[0], a[1], a[2])
		h.refuses(what, err, connect.CodeInvalidArgument, "")
	}
	ticket := h.asks(olga, &supportv1.AskForHelpRequest{CustomerId: tulips.String(), Topic: trouble, Subject: "s", Text: "t", ProjectId: shop.String()})
	number := h.reads(ben, ticket).GetTicket().GetNumber()
	list := func(ticket string) string {
		res, err := h.s.ListSavedAnswers(ben.ctx, &supportv1.ListSavedAnswersRequest{TicketId: ticket})
		h.ok(err)
		return texts(res.GetAnswers())
	}
	if got := list(""); got != "Hello {name}, about {project}: {number}. {else} | Hallo {name}" {
		t.Errorf("as they were saved: %q", got)
	}
	if got := list(ticket); got != "Hello Olga, about shop: "+number+". {else} | Hallo Olga" {
		t.Errorf("for a ticket: %q", got)
	}
	// Those in the customer's language come first, and what nobody knows stays, so that it is seen.
	h.exec(`UPDATE tickets SET language = 'de', project_id = NULL`)
	if got := list(ticket); got != "Hallo Olga | Hello Olga, about {project}: "+number+". {else}" {
		t.Errorf("for a German one: %q", got)
	}
	// What is put in is left as it is.
	h.exec(`UPDATE users SET name = '{number}' WHERE id = $1`, olga.id)
	if got := list(ticket); !strings.HasPrefix(got, "Hallo {number} | ") {
		t.Errorf("for somebody with an odd name: %q", got)
	}
	_, err = save(id, "Hello!", "en", "Hi")
	h.ok(err)
	_, err = h.s.DeleteSavedAnswer(ben.ctx, &supportv1.DeleteSavedAnswerRequest{Id: id})
	h.ok(err)
	_, err = h.s.DeleteSavedAnswer(ben.ctx, &supportv1.DeleteSavedAnswerRequest{Id: id})
	h.refuses("twice", err, connect.CodeNotFound, "not saved any more")
	_, err = save(id, "x", "en", "Hi")
	h.refuses("one that is deleted", err, connect.CodeNotFound, "not saved any more")
	if got := list(""); got != "Hallo {name}" {
		t.Errorf("left: %q", got)
	}
}

// TestBesideJobs: the servers are asked which jobs failed, and it says where nobody knows.
func TestBesideJobs(t *testing.T) {
	h := newHarness(t)
	h.now = time.Now().UTC().Truncate(time.Second)
	olga, ben := h.person("Olga", ""), h.person("Ben", auth.RoleSupport)
	tulips, bikes := h.customer("Tulips"), h.customer("Bikes")
	h.joins(olga, tulips, auth.CustomerOwner)
	job := func(project uuid.UUID, name, kind, created string) {
		schedule := ""
		if kind == "scheduled" {
			schedule = "0 * * * *"
		}
		h.exec(`INSERT INTO processes (account_id, node_id, name, kind, command, runtime_kind, schedule, created_at, updated_at) SELECT id, node_id, $2, $3, 'x', 'none', $4, now() - $5::interval, now() FROM hosting_accounts WHERE id = $1`, project, name, kind, schedule, created)
	}
	shop, blog, wheels := h.project("shop", &tulips), h.project("blog", &tulips), h.project("wheels", &bikes)
	for _, name := range []string{"bad", "good", "late", "new"} {
		job(shop, name, "scheduled", "9 days")
	}
	job(shop, "worker", "worker", "9 days")
	job(blog, "young", "scheduled", "1 hour")
	job(wheels, "hers", "scheduled", "9 days")
	run := func(ago time.Duration, state agentv1.ProcessRun_State) *agentv1.ProcessRun {
		return &agentv1.ProcessRun{State: state, StartedAt: timestamppb.New(h.now.Add(-ago)), EndedAt: timestamppb.New(h.now.Add(time.Minute - ago))}
	}
	runs := map[string][]*agentv1.ProcessRun{
		"bad":   {run(time.Hour, agentv1.ProcessRun_STATE_SUCCEEDED), run(2*time.Hour, agentv1.ProcessRun_STATE_OUT_OF_MEMORY), run(3*time.Hour, agentv1.ProcessRun_STATE_FAILED)},
		"good":  {run(time.Hour, agentv1.ProcessRun_STATE_SUCCEEDED), run(2*time.Hour, agentv1.ProcessRun_STATE_STOPPED)},
		"late":  {{State: agentv1.ProcessRun_STATE_TIMED_OUT, StartedAt: timestamppb.New(h.now)}},
		"young": {run(time.Minute, agentv1.ProcessRun_STATE_FAILED)},
	}
	var asked []string
	away := false
	h.s.cfg.Ask = func(_ context.Context, _ uuid.UUID, req *agentv1.AgentRequest, timeout time.Duration) (*agentv1.AgentResponse, error) {
		r := req.GetListProcessRuns()
		asked = append(asked, fmt.Sprintf("%s/%s %d", r.GetAccount(), r.GetName(), int(h.now.Sub(r.GetSince().AsTime()).Round(time.Hour).Hours())))
		if timeout != askJobs {
			t.Errorf("it may take %v", timeout)
		}
		if away {
			return nil, context.DeadlineExceeded
		}
		if r.GetName() == "new" {
			return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_Error{Error: &agentv1.AgentError{Code: agentv1.AgentError_CODE_NOT_FOUND}}}, nil
		}
		return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_ListProcessRuns{ListProcessRuns: &agentv1.ListProcessRunsResponse{Runs: runs[r.GetName()]}}}, nil
	}
	ticket := h.asks(olga, &supportv1.AskForHelpRequest{CustomerId: tulips.String(), Topic: trouble, Subject: "s", Text: "t", ProjectId: shop.String()})
	res, err := h.s.ReadBesideJobs(ben.ctx, &supportv1.ReadBesideJobsRequest{TicketId: ticket})
	h.ok(err)
	var got []string
	for _, x := range res.GetTroubles() {
		got = append(got, x.GetProject()+": "+x.GetText())
		if x.GetEndedAt() == nil {
			t.Errorf("%s goes on", x.GetText())
		}
	}
	if s := strings.Join(got, "\n"); s != "shop: The job “bad” ran out of memory. 2 of its last 3 runs went wrong.\nshop: The job “late” was ended at its time limit.\nblog: The job “young” failed." || len(res.GetUnknown()) != 0 {
		t.Errorf("%s\nand unknown: %v", s, res.GetUnknown())
	}
	if s := strings.Join(asked, ", "); s != "shop/bad 24, shop/good 24, shop/late 24, shop/new 24, blog/young 1" {
		t.Errorf("asked for %s", s)
	}
	// A server that is away is asked once, and not for each job.
	asked, away = nil, true
	res, err = h.s.ReadBesideJobs(ben.ctx, &supportv1.ReadBesideJobsRequest{TicketId: ticket})
	h.ok(err)
	if len(asked) != 1 || strings.Join(res.GetUnknown(), " ") != "shop blog" || len(res.GetTroubles()) != 0 {
		t.Errorf("asked for %v, and know nothing of %v", asked, res.GetUnknown())
	}
	_, err = h.s.ReadBesideJobs(ben.ctx, &supportv1.ReadBesideJobsRequest{TicketId: uuid.NewString()})
	h.refuses("no ticket", err, connect.CodeNotFound, "no such ticket")
}
