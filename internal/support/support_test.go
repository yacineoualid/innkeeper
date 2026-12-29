// SPDX-License-Identifier: AGPL-3.0-only

package support

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	supportv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/support/v1"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/hosting/suspend"
	"github.com/yacineoualid/innkeeper/internal/jobs"
	"github.com/yacineoualid/innkeeper/internal/mailer"
	"github.com/yacineoualid/innkeeper/internal/notices"
	"github.com/yacineoualid/innkeeper/internal/secrets"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
	"github.com/yacineoualid/innkeeper/internal/store/storetest"
)

const (
	trouble = supportv1.TicketTopic_TICKET_TOPIC_TROUBLE
	billing = supportv1.TicketTopic_TICKET_TOPIC_BILLING
	open    = supportv1.TicketState_TICKET_STATE_OPEN
	replied = supportv1.TicketState_TICKET_STATE_ANSWERED
	closed  = supportv1.TicketState_TICKET_STATE_CLOSED
)

type harness struct {
	t     *testing.T
	st    *store.Store
	s     *Service
	now   time.Time
	relay bool
	// deaf are those of the staff who do not want to hear of what they look after.
	deaf   map[uuid.UUID]bool
	events []jobs.Event
	sent   []mailer.Email
	// brand is the one of the last email.
	brand uuid.UUID
	told  []string
	node  uuid.UUID
	names map[uuid.UUID]string
	// mu is for the mailboxes, of which several are looked into at once.
	mu      sync.Mutex
	scanner *scanner
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	keyring, err := secrets.NewKeyring(bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatal(err)
	}
	h := &harness{t: t, st: storetest.New(t), now: time.Date(2027, 1, 4, 10, 0, 0, 0, time.UTC), relay: true, deaf: map[uuid.UUID]bool{}, names: map[uuid.UUID]string{uuid.Nil: "all"}, node: uuid.New(), scanner: &scanner{}}
	h.s = New(h.st, Config{
		PublicURL: "https://panel.example.com", Now: func() time.Time { return h.now },
		Host: func(context.Context, *db.Queries, uuid.UUID) (suspend.Host, error) {
			return suspend.Host{Name: "Ada Hosting", Email: "hello@ada.example", Language: "en"}, nil
		},
		Emails: func(context.Context, *db.Queries) (bool, error) { return h.relay, nil },
		Send: func(_ context.Context, brand uuid.UUID, m mailer.Email) error {
			h.sent, h.brand = append(h.sent, m), brand
			return nil
		},
		Tell: func(_ context.Context, _ pgx.Tx, _ *db.Queries, to uuid.UUID, k notices.Kind, subject, text string) (bool, error) {
			if h.deaf[to] {
				return false, nil
			}
			h.mu.Lock()
			defer h.mu.Unlock()
			h.told = append(h.told, fmt.Sprintf("%s %s\n%s\n%s", h.names[to], k, subject, text))
			return true, nil
		},
		TellReseller: func(_ context.Context, _ pgx.Tx, _ *db.Queries, reseller, to uuid.UUID, k notices.Kind, subject, text string) (bool, error) {
			h.told = append(h.told, fmt.Sprintf("%s: %s %s\n%s\n%s", h.names[reseller], h.names[to], k, subject, text))
			return true, nil
		},
		Publish: func(_ context.Context, _ pgx.Tx, e jobs.Event) error {
			h.mu.Lock()
			defer h.mu.Unlock()
			h.events = append(h.events, e)
			return nil
		},
		Sender:  func(context.Context, *db.Queries) (string, error) { return "Panel@ada.example", nil },
		Keyring: keyring, Scanner: h.scanner,
	}, slog.New(slog.DiscardHandler))
	h.exec(`INSERT INTO nodes (id, name, roles, enrolled_at, cert_serial, cert_expires_at, facts) VALUES ($1, 'main', '{web}', now(), 's', now(), '{}')`, h.node)
	return h
}

func (h *harness) exec(sql string, args ...any) {
	h.t.Helper()
	if _, err := h.st.Pool().Exec(h.t.Context(), sql, args...); err != nil {
		h.t.Fatal(err)
	}
}

func (h *harness) one(sql string, args ...any) (id uuid.UUID) {
	h.t.Helper()
	h.ok(h.st.Pool().QueryRow(h.t.Context(), sql, args...).Scan(&id))
	return id
}

func (h *harness) ok(err error) {
	h.t.Helper()
	if err != nil {
		h.t.Fatal(err)
	}
}

func (h *harness) refuses(what string, err error, code connect.Code, words string) {
	h.t.Helper()
	if connect.CodeOf(err) != code || !strings.Contains(fmt.Sprint(err), words) {
		h.t.Errorf("%s: %v, want %v with %q", what, err, code, words)
	}
}

// who is a person, and a context in which they call.
type who struct {
	id  uuid.UUID
	ctx context.Context //nolint:containedctx // for the calls of a test
}

func (h *harness) person(name, role string) who {
	h.t.Helper()
	id := h.one(`INSERT INTO users (email, name, webauthn_handle, email_confirmed_at) VALUES ($1, $2, $3, now()) RETURNING id`, strings.ToLower(name)+"@example.org", name, []byte(name))
	h.names[id] = name
	if role != "" {
		h.exec(`INSERT INTO organizations (name, kind) SELECT 'Host', 'host' WHERE NOT EXISTS (SELECT 1 FROM organizations WHERE kind = 'host')`)
		h.exec(`INSERT INTO memberships (user_id, organization_id, role) SELECT $1, id, $2 FROM organizations WHERE kind = 'host'`, id, role)
	}
	return who{id, auth.WithPrincipal(h.t.Context(), &auth.Principal{UserID: id, Name: name, Role: role})}
}

func (h *harness) customer(name string) uuid.UUID {
	h.t.Helper()
	return h.one(`INSERT INTO organizations (name, kind) VALUES ($1, 'customer') RETURNING id`, name)
}

func (h *harness) joins(w who, customer uuid.UUID, role string) {
	h.t.Helper()
	h.exec(`INSERT INTO memberships (user_id, organization_id, role) VALUES ($1, $2, $3)`, w.id, customer, role)
}

func (h *harness) project(name string, customer *uuid.UUID) uuid.UUID {
	h.t.Helper()
	return h.one(`INSERT INTO hosting_accounts (id, customer_id, node_id, name, cpu_percent, memory_bytes, processes, disk_bytes, created_at, updated_at) VALUES (gen_random_uuid(), $1, $2, $3, 100, 1073741824, 100, 0, now(), now()) RETURNING id`, customer, h.node, name)
}

// down has a site of a project be down.
func (h *harness) down(project uuid.UUID) {
	h.t.Helper()
	site := h.one(`INSERT INTO sites (account_id, name, kind, preview, created_at, updated_at) VALUES ($1, 'main', 'static', gen_random_uuid()::text, now(), now()) RETURNING id`, project)
	h.exec(`INSERT INTO alerts (kind, subject, node_id, site_id, grave, summary, began_at) VALUES ('site', 'x', $1, $2, true, 'It is down', now())`, h.node, site)
}

func (h *harness) asks(w who, req *supportv1.AskForHelpRequest) string {
	h.t.Helper()
	res, err := h.s.AskForHelp(w.ctx, req)
	h.ok(err)
	return res.GetId()
}

func (h *harness) mine(w who, id string) *supportv1.ReadMyTicketResponse {
	h.t.Helper()
	res, err := h.s.ReadMyTicket(w.ctx, &supportv1.ReadMyTicketRequest{Id: id})
	h.ok(err)
	return res
}

func (h *harness) reads(w who, id string) *supportv1.ReadTicketResponse {
	h.t.Helper()
	res, err := h.s.ReadTicket(w.ctx, &supportv1.ReadTicketRequest{Id: id})
	h.ok(err)
	return res
}

// answers has somebody of the staff answer after they have read all.
func (h *harness) answers(w who, id, text string, closes bool) {
	h.t.Helper()
	all := h.reads(w, id).GetMessages()
	_, err := h.s.AnswerTicket(w.ctx, &supportv1.AnswerTicketRequest{Id: id, Text: text, SeenId: all[len(all)-1].GetId(), Close: closes})
	h.ok(err)
}

// emails does the jobs that wait, and returns what goes out.
func (h *harness) emails() []mailer.Email {
	h.t.Helper()
	events := h.events
	h.events, h.sent = nil, nil
	for _, e := range events {
		if err := h.s.handle(h.t.Context(), e); errors.Is(err, jobs.Again(0)) {
			h.events = append(h.events, e) // later
		} else {
			h.ok(err)
		}
	}
	return h.sent
}

func (h *harness) list(w who, req *supportv1.ListTicketsRequest) string {
	h.t.Helper()
	res, err := h.s.ListTickets(w.ctx, req)
	h.ok(err)
	var out []string
	for _, t := range res.GetTickets() {
		out = append(out, t.GetSubject())
	}
	return strings.Join(out, ", ")
}

// texts are the messages of a ticket in short.
func texts[M interface{ GetText() string }](all []M) string {
	var out []string
	for _, m := range all {
		out = append(out, m.GetText())
	}
	return strings.Join(out, " | ")
}

// TestAsksAndAnswers goes the way of a ticket: somebody asks, one of the staff answers and notes, and
// so on until it is closed.
func TestAsksAndAnswers(t *testing.T) {
	h := newHarness(t)
	anna, ben, mia := h.person("Anna", ""), h.person("Ben", auth.RoleSupport), h.person("Mia", auth.RoleOwner)
	tulips := h.customer("Tulips")
	h.joins(anna, tulips, auth.CustomerOwner)
	shop := h.project("shop", &tulips)

	help, err := h.s.ReadHelp(anna.ctx, nil)
	h.ok(err)
	if !help.GetOffered() || help.GetHost() != "Ada Hosting" || len(help.GetPlaces()) != 1 || help.GetPlaces()[0].GetName() != "Tulips" || help.GetPlaces()[0].GetProjects()[0].GetName() != "shop" {
		t.Errorf("she can ask: %v", help)
	}
	id := h.asks(anna, &supportv1.AskForHelpRequest{CustomerId: tulips.String(), Topic: trouble, Subject: "  My site\nis slow ", Text: "Since this morning.\r\n\r\nPlease help.\x00\n", ProjectId: shop.String()})
	if len(h.told) != 1 || !strings.HasPrefix(h.told[0], "all tickets_trouble\nInnkeeper: Anna of Tulips asks: My site is slow\nAnna of Tulips has asked for help. The ticket has the number T-") ||
		!strings.Contains(h.told[0], "Something does not work: shop\n\n> Since this morning.\n>\n> Please help.\n\nAnswer here:\nhttps://panel.example.com/console/support/"+id) {
		t.Errorf("the staff read %q", h.told)
	}
	m := h.mine(anna, id)
	if tk := m.GetTicket(); tk.GetState() != open || tk.GetTopic() != trouble || tk.GetSubject() != "My site is slow" || tk.GetAbout() != "shop" || tk.GetProjectId() != shop.String() || !tk.GetMine() || tk.GetAskedBy() != "Anna" || tk.GetCustomer() != "Tulips" {
		t.Errorf("her ticket is %v", tk)
	}
	if got := texts(m.GetMessages()); got != "Since this morning.\n\nPlease help." || m.GetMessages()[0].GetFromHost() {
		t.Errorf("it has %q", got)
	}
	if len(h.emails()) != 0 {
		t.Error("she gets an email about what she has just written")
	}

	// Ben notes something, which she does not see, and answers.
	h.now = h.now.Add(time.Hour)
	_, err = h.s.NoteTicket(ben.ctx, &supportv1.NoteTicketRequest{Id: id, Text: "Her database is full."})
	h.ok(err)
	h.answers(ben, id, "It is better now.", false)
	if len(h.told) != 1 {
		t.Errorf("the staff read of their own answers: %q", h.told)
	}
	m = h.mine(anna, id)
	if got := texts(m.GetMessages()); got != "Since this morning.\n\nPlease help. | It is better now." || !m.GetMessages()[1].GetFromHost() || m.GetMessages()[1].GetName() != "Ben" || m.GetTicket().GetState() != replied {
		t.Errorf("then she has %v", m)
	}
	mails := h.emails()
	if len(mails) != 1 {
		t.Fatalf("she gets %v", mails)
	}
	e := mails[0]
	if e.To != "anna@example.org" || e.From != "Ada Hosting" || e.ReplyTo != "hello@ada.example" || !e.Person || len(e.Thread) != 40 || e.Subject != "My site is slow ["+m.GetTicket().GetNumber()+"]" ||
		!strings.HasPrefix(e.Text, "It is better now.\n\nBen, Ada Hosting\n\n-- \n") || !strings.Contains(e.Text, "https://panel.example.com/panel/help/"+id+"\n") || strings.Contains(e.Text, "full") {
		t.Errorf("she gets %+v", e)
	}
	r := h.reads(mia, id)
	if tk := r.GetTicket(); tk.GetTakenBy() != "Ben" || tk.GetState() != replied || !tk.GetSince().AsTime().Equal(h.now) || tk.GetCustomerName() != "Tulips" || tk.GetAskedBy() != "Anna" {
		t.Errorf("Mia sees %v", tk)
	}
	if got := texts(r.GetMessages()); got != "Since this morning.\n\nPlease help. | Her database is full. | It is better now." || r.GetMessages()[1].GetKind() != supportv1.TicketMessageKind_TICKET_MESSAGE_KIND_NOTE {
		t.Errorf("Mia reads %q", got)
	}

	// What she writes now goes to Ben alone, as long as he wants that.
	h.told = nil
	h.now = h.now.Add(time.Hour)
	writes := func(text string) string {
		res, err := h.s.AnswerMyTicket(anna.ctx, &supportv1.AnswerMyTicketRequest{Id: id, Text: text})
		h.ok(err)
		return res.GetId()
	}
	if got := writes("It is slow again."); got != id {
		t.Errorf("her answer is in %s", got)
	}
	began := h.now
	h.deaf[ben.id] = true
	h.now = h.now.Add(time.Hour)
	writes("Hello?")
	if len(h.told) != 2 || !strings.HasPrefix(h.told[0], "Ben tickets_mine\nInnkeeper: Anna of Tulips has answered: My site is slow\n") || !strings.HasPrefix(h.told[1], "all tickets_trouble\n") {
		t.Errorf("the staff read %q", h.told)
	}
	if tk := h.reads(ben, id).GetTicket(); tk.GetState() != open || !tk.GetSince().AsTime().Equal(began) {
		t.Errorf("it waits since her last word, and not since her first: %v", tk)
	}

	// He closes it with an answer. She says whether it has helped.
	_, err = h.s.RateMyTicket(anna.ctx, &supportv1.RateMyTicketRequest{Id: id, Helped: true})
	h.refuses("a rating of an open one", err, connect.CodeFailedPrecondition, "not closed yet")
	h.answers(ben, id, "Your database was full.", true)
	if e := h.emails(); len(e) != 1 || !strings.Contains(e[0].Text, "have closed your ticket") {
		t.Errorf("she gets %+v", e)
	}
	_, err = h.s.RateMyTicket(anna.ctx, &supportv1.RateMyTicketRequest{Id: id, Helped: false, Why: "It took a day."})
	h.ok(err)
	if r := h.reads(ben, id); r.GetTicket().GetState() != closed || r.Helped == nil || *r.Helped || r.GetHelpedWhy() != "It took a day." || !h.mine(anna, id).GetTicket().GetRated() {
		t.Errorf("at the end it is %v", r)
	}
}

// TestWhoReads: whoever asked and the customer's owners read a ticket, and nobody else.
func TestWhoReads(t *testing.T) {
	h := newHarness(t)
	olga, max, tom, gus, eve := h.person("Olga", ""), h.person("Max", ""), h.person("Tom", ""), h.person("Gus", ""), h.person("Eve", "")
	tulips, bikes := h.customer("Tulips"), h.customer("Bikes")
	h.joins(olga, tulips, auth.CustomerOwner)
	h.joins(max, tulips, auth.CustomerMember)
	h.joins(tom, tulips, auth.CustomerReadOnly)
	h.joins(eve, bikes, auth.CustomerOwner)
	shop := h.project("shop", &tulips)
	h.exec(`INSERT INTO project_members (account_id, user_id, role, created_at) VALUES ($1, $2, 'read_only', now())`, shop, gus.id)

	byMax := h.asks(max, &supportv1.AskForHelpRequest{CustomerId: tulips.String(), Topic: trouble, Subject: "By Max", Text: "x", ProjectId: shop.String()})
	byGus := h.asks(gus, &supportv1.AskForHelpRequest{Topic: trouble, Subject: "By Gus", Text: "x", ProjectId: shop.String()})
	byOlga := h.asks(olga, &supportv1.AskForHelpRequest{CustomerId: tulips.String(), Topic: billing, Subject: "By Olga", Text: "x"})
	sees := func(w who) string {
		res, err := h.s.ListMyTickets(w.ctx, nil)
		h.ok(err)
		out := []string{}
		for _, tk := range res.GetTickets() {
			out = append(out, tk.GetSubject())
		}
		for id, name := range map[string]string{byMax: "By Max", byGus: "By Gus", byOlga: "By Olga"} {
			can := strings.Contains(strings.Join(out, ","), name)
			_, err := h.s.ReadMyTicket(w.ctx, &supportv1.ReadMyTicketRequest{Id: id})
			_, err2 := h.s.AnswerMyTicket(w.ctx, &supportv1.AnswerMyTicketRequest{Id: id, Text: "y"})
			if can != (err == nil) || can != (err2 == nil) || !can && (connect.CodeOf(err) != connect.CodeNotFound || connect.CodeOf(err2) != connect.CodeNotFound) {
				t.Errorf("%s: in the list %v, read %v, answered %v", name, can, err, err2)
			}
			if !can {
				_, err = h.s.CloseMyTicket(w.ctx, &supportv1.CloseMyTicketRequest{Id: id})
				h.refuses("close "+name, err, connect.CodeNotFound, "no such ticket")
				_, err = h.s.RateMyTicket(w.ctx, &supportv1.RateMyTicketRequest{Id: id})
				h.refuses("rate "+name, err, connect.CodeNotFound, "no such ticket")
			}
		}
		h.now = h.now.Add(time.Hour)
		return strings.Join(out, ", ")
	}
	for _, c := range []struct {
		who  who
		want string
	}{{olga, "By Max, By Gus, By Olga"}, {max, "By Max"}, {tom, ""}, {gus, "By Gus"}, {eve, ""}} {
		if got := sees(c.who); strings.Count(got, "By") != strings.Count(c.want, "By") || !hasAll(got, c.want) {
			t.Errorf("%s sees %q, want %q", h.names[c.who.id], got, c.want)
		}
	}
	if a, b := h.mine(gus, byGus).GetTicket().GetCustomer(), h.mine(olga, byGus).GetTicket(); a != "" || b.GetCustomer() != "Tulips" || b.GetAskedBy() != "Gus" || b.GetMine() || !strings.Contains(h.told[1], "Gus of Tulips asks") {
		t.Errorf("a guest reads %q, the owner %v, the staff %q", a, b, h.told[1])
	}
	// Once they are gone, they read nothing any more, and get no emails.
	h.exec(`DELETE FROM memberships WHERE user_id = $1`, max.id)
	h.exec(`DELETE FROM project_members WHERE user_id = $1`, gus.id)
	if got := sees(max) + sees(gus); got != "" {
		t.Errorf("those who are gone see %q", got)
	}
	ben := h.person("Ben", auth.RoleSupport)
	h.answers(ben, byMax, "Here you are.", false)
	mails := h.emails()
	if len(mails) != 1 || mails[0].To != "olga@example.org" { // she has written there, too
		t.Errorf("emails go to %+v", mails)
	}
	if p := h.reads(ben, byMax).GetPeople(); len(p) != 2 || !strings.Contains(p[0].GetProblem(), "not with this customer any more") || p[1].GetProblem() != "" {
		t.Errorf("the staff see %v", p)
	}
}

func hasAll(got, want string) bool {
	for w := range strings.SplitSeq(want, ", ") {
		if !strings.Contains(got, w) {
			return false
		}
	}
	return true
}

// TestAsksAboutTheirs: somebody asks about what is theirs, and about nothing else.
func TestAsksAboutTheirs(t *testing.T) {
	h := newHarness(t)
	olga, max, eve, gus := h.person("Olga", ""), h.person("Max", ""), h.person("Eve", ""), h.person("Gus", "")
	tulips, bikes := h.customer("Tulips"), h.customer("Bikes")
	h.joins(olga, tulips, auth.CustomerOwner)
	h.joins(max, tulips, auth.CustomerMember)
	shop, wheels, own := h.project("shop", &tulips), h.project("wheels", &bikes), h.project("own", nil)
	h.exec(`INSERT INTO project_members (account_id, user_id, role, created_at) VALUES ($1, $2, 'member', now())`, own, gus.id)
	h.exec(`UPDATE sellers SET (legal_name, trade_name, address_lines, city, country, email, currency, created_at, updated_at) = ROW('Ada', 'Ada', '{x}', 'Berlin', 'DE', 'hello@ada.example', 'EUR', now(), now())`)
	product := h.one(`INSERT INTO products (seller_id, kind, name, shelf, created_at, updated_at) VALUES ((SELECT seller_id FROM brands WHERE host IS NULL), 'domain', '.example', 'on_sale', now(), now()) RETURNING id`)
	price := h.one(`INSERT INTO product_prices (product_id, currency, period, amount, setup, tax_included, created_at) VALUES ($1, 'EUR', 'year', 900, 0, true, now()) RETURNING id`, product)
	registrar := h.one(`INSERT INTO registrars (seller_id, kind, account_id, trial, username, secret_sealed, currency, balance, checked_at, connected_at) SELECT id, 'openprovider', '1', false, 'x', 'x', 'EUR', 0, now(), now() FROM sellers RETURNING id`)
	sub := h.one(`INSERT INTO subscriptions (customer_id, product_id, price_id, started_at) VALUES ($1, $2, $3, now()) RETURNING id`, tulips, product, price)
	domain := h.one(`INSERT INTO domains (name, customer_id, subscription_id, registrar_id, holder, name_servers, created_at, began_at) VALUES ('tulips.example', $1, $2, $3, '{}', '{}', now(), now()) RETURNING id`, tulips, sub, registrar)

	at := func(change func(*supportv1.AskForHelpRequest)) *supportv1.AskForHelpRequest {
		r := &supportv1.AskForHelpRequest{CustomerId: tulips.String(), Topic: trouble, Subject: "s", Text: "t"}
		if change != nil {
			change(r)
		}
		return r
	}
	if got := h.mine(olga, h.asks(olga, at(func(r *supportv1.AskForHelpRequest) { r.DomainId = domain.String() }))).GetTicket().GetAbout(); got != "tulips.example" {
		t.Errorf("it is about %q", got)
	}
	if tk := h.mine(gus, h.asks(gus, at(func(r *supportv1.AskForHelpRequest) { r.CustomerId, r.ProjectId = "", own.String() }))).GetTicket(); tk.GetAbout() != "own" || tk.GetCustomer() != "" {
		t.Errorf("a guest in one of the host's own asks %v", tk)
	}
	help, err := h.s.ReadHelp(max.ctx, nil)
	h.ok(err)
	if p := help.GetPlaces()[0]; len(p.GetProjects()) != 1 || len(p.GetDomains()) != 0 || len(p.GetBills()) != 0 {
		t.Errorf("a member can ask about %v", p)
	}
	notYours := "there is no such thing, or it is not yours"
	for what, c := range map[string]struct {
		w      who
		change func(*supportv1.AskForHelpRequest)
		code   connect.Code
		words  string
	}{
		"another customer":           {olga, func(r *supportv1.AskForHelpRequest) { r.CustomerId = bikes.String() }, connect.CodeNotFound, notYours},
		"another's project":          {olga, func(r *supportv1.AskForHelpRequest) { r.ProjectId = wheels.String() }, connect.CodeNotFound, notYours},
		"a domain, as a member":      {max, func(r *supportv1.AskForHelpRequest) { r.DomainId = domain.String() }, connect.CodeNotFound, notYours},
		"a bill that is none":        {olga, func(r *supportv1.AskForHelpRequest) { r.BillId = "x" }, connect.CodeNotFound, notYours},
		"somebody with nothing":      {eve, nil, connect.CodeNotFound, notYours},
		"a guest without project":    {gus, func(r *supportv1.AskForHelpRequest) { r.CustomerId = "" }, connect.CodeNotFound, notYours},
		"a guest elsewhere":          {gus, func(r *supportv1.AskForHelpRequest) { r.CustomerId, r.ProjectId = "", shop.String() }, connect.CodeNotFound, notYours},
		"a guest as the customer":    {gus, func(r *supportv1.AskForHelpRequest) { r.ProjectId = own.String() }, connect.CodeNotFound, notYours},
		"two things":                 {olga, func(r *supportv1.AskForHelpRequest) { r.ProjectId, r.DomainId = shop.String(), domain.String() }, connect.CodeInvalidArgument, "one thing"},
		"no topic":                   {olga, func(r *supportv1.AskForHelpRequest) { r.Topic = 0 }, connect.CodeInvalidArgument, "choose what it is about"},
		"no subject":                 {olga, func(r *supportv1.AskForHelpRequest) { r.Subject = " \n" }, connect.CodeInvalidArgument, "enter a subject"},
		"no text":                    {olga, func(r *supportv1.AskForHelpRequest) { r.Text = " \n\n" }, connect.CodeInvalidArgument, "write something"},
		"a text that is too long":    {olga, func(r *supportv1.AskForHelpRequest) { r.Text = strings.Repeat("ä", maxText+1) }, connect.CodeInvalidArgument, "more than 20000 characters"},
		"a subject that is too long": {olga, func(r *supportv1.AskForHelpRequest) { r.Subject = strings.Repeat("ä", maxSubject+1) }, connect.CodeInvalidArgument, "more than 150 characters"},
	} {
		_, err := h.s.AskForHelp(c.w.ctx, at(c.change))
		h.refuses(what, err, c.code, c.words)
	}
	_, err = h.s.AskForHelp(t.Context(), at(nil))
	h.refuses("nobody", err, connect.CodeUnauthenticated, "sign in")

	// Until the host turns it off.
	ben := h.person("Ben", auth.RoleOwner)
	_, err = h.s.SaveDeskSettings(ben.ctx, &supportv1.SaveDeskSettingsRequest{Settings: &supportv1.DeskSettings{Offered: false, KeepYears: 3}})
	h.ok(err)
	_, err = h.s.AskForHelp(olga.ctx, at(nil))
	h.refuses("when it is off", err, connect.CodeFailedPrecondition, "nobody answers here")
	if help, err := h.s.ReadHelp(olga.ctx, nil); err != nil || help.GetOffered() {
		t.Errorf("it is offered: %v, %v", help, err)
	}
	if set, err := h.s.ReadDeskSettings(ben.ctx, nil); err != nil || set.GetSettings().GetKeepYears() != 3 || set.GetSettings().GetOffered() {
		t.Errorf("the settings are %v, %v", set, err)
	}
	_, err = h.s.SaveDeskSettings(ben.ctx, &supportv1.SaveDeskSettingsRequest{Settings: &supportv1.DeskSettings{KeepYears: 11}})
	h.refuses("eleven years", err, connect.CodeInvalidArgument, "one to ten years")
}

// TestLook: whoever looks at a customer's panel sees no tickets there.
func TestLook(t *testing.T) {
	h := newHarness(t)
	olga := h.person("Olga", "")
	tulips := h.customer("Tulips")
	h.joins(olga, tulips, auth.CustomerOwner)
	id := h.asks(olga, &supportv1.AskForHelpRequest{CustomerId: tulips.String(), Topic: billing, Subject: "s", Text: "t"})
	// Also if they have some of their own there.
	looks := auth.WithPrincipal(t.Context(), &auth.Principal{UserID: olga.id, Name: "Olga", Look: &auth.Look{Customer: tulips}})
	if res, err := h.s.ListMyTickets(looks, nil); err != nil || len(res.GetTickets()) != 0 {
		t.Errorf("they see %v, %v", res, err)
	}
	if res, err := h.s.ReadHelp(looks, nil); err != nil || res.GetOffered() || len(res.GetPlaces()) != 0 {
		t.Errorf("they can ask: %v, %v", res, err)
	}
	_, err := h.s.ReadMyTicket(looks, &supportv1.ReadMyTicketRequest{Id: id})
	h.refuses("a ticket", err, connect.CodeNotFound, "no such ticket")
}

// TestTooMuch: nobody buries the staff in tickets.
func TestTooMuch(t *testing.T) {
	h := newHarness(t)
	olga := h.person("Olga", "")
	tulips := h.customer("Tulips")
	h.joins(olga, tulips, auth.CustomerOwner)
	req := &supportv1.AskForHelpRequest{CustomerId: tulips.String(), Topic: billing, Subject: "s", Text: "t"}
	id := ""
	for range askedADay {
		id = h.asks(olga, req)
	}
	_, err := h.s.AskForHelp(olga.ctx, req)
	h.refuses("one more", err, connect.CodeResourceExhausted, "asked very often today")
	answer := &supportv1.AnswerMyTicketRequest{Id: id, Text: "x"}
	for range writeBurst - askedADay - 1 { // the refused one counts
		_, err := h.s.AnswerMyTicket(olga.ctx, answer)
		h.ok(err)
	}
	_, err = h.s.AnswerMyTicket(olga.ctx, answer)
	h.refuses("one more answer", err, connect.CodeResourceExhausted, "wait some minutes")
	h.now = h.now.Add(25 * time.Hour)
	h.asks(olga, req)
}

// TestClosesAndGoesOn: a ticket that nobody answers closes by itself, an answer opens it again, and
// after a month it becomes a new one.
func TestClosesAndGoesOn(t *testing.T) {
	h := newHarness(t)
	olga, ben := h.person("Olga", ""), h.person("Ben", auth.RoleSupport)
	tulips := h.customer("Tulips")
	h.joins(olga, tulips, auth.CustomerOwner)
	shop := h.project("shop", &tulips)
	waits := h.asks(olga, &supportv1.AskForHelpRequest{CustomerId: tulips.String(), Topic: billing, Subject: "Waits for the host", Text: "t"})
	id := h.asks(olga, &supportv1.AskForHelpRequest{CustomerId: tulips.String(), Topic: trouble, Subject: "Answered", Text: "t", ProjectId: shop.String()})
	h.answers(ben, id, "Try this.", false)
	state := func(id string) supportv1.TicketState { return h.mine(olga, id).GetTicket().GetState() }
	clear := func(d time.Duration) {
		h.now = h.now.Add(d)
		h.ok(h.s.clear(t.Context()))
	}
	clear(silentFor)
	if state(id) != replied {
		t.Error("it closes too early")
	}
	clear(time.Minute)
	if state(id) != closed || state(waits) != open {
		t.Errorf("then they are %v and %v", state(id), state(waits))
	}
	h.now = h.now.Add(goesOnFor)
	res, err := h.s.AnswerMyTicket(olga.ctx, &supportv1.AnswerMyTicketRequest{Id: id, Text: "It came back."})
	h.ok(err)
	if res.GetId() != id || state(id) != open {
		t.Errorf("her answer is in %s, which is %v", res.GetId(), state(id))
	}
	_, err = h.s.CloseMyTicket(olga.ctx, &supportv1.CloseMyTicketRequest{Id: id})
	h.ok(err)
	end := h.now
	h.now = h.now.Add(goesOnFor + time.Minute)
	res, err = h.s.AnswerMyTicket(olga.ctx, &supportv1.AnswerMyTicketRequest{Id: id, Text: "And again."})
	h.ok(err)
	next := h.mine(olga, res.GetId())
	if res.GetId() == id || state(id) != closed || next.GetFollows().GetId() != id || next.GetTicket().GetSubject() != "Answered" || next.GetTicket().GetAbout() != "shop" || texts(next.GetMessages()) != "And again." {
		t.Errorf("the next one is %v", next)
	}
	if r := h.reads(ben, id); len(r.GetFollowedBy()) != 1 || r.GetFollowedBy()[0].GetId() != res.GetId() || h.reads(ben, res.GetId()).GetFollows().GetId() != id {
		t.Errorf("the staff see %v", r)
	}

	// Two years later, those that were closed are gone.
	h.exec(`UPDATE tickets SET state = 'answered', since = $2 WHERE id = $1`, uuid.MustParse(res.GetId()), end.AddDate(2, 0, 0))
	h.now = end.AddDate(2, 0, 0)
	clear(0)
	h.mine(olga, id)
	clear(time.Minute)
	_, err = h.s.ReadMyTicket(olga.ctx, &supportv1.ReadMyTicketRequest{Id: id})
	h.refuses("the old one", err, connect.CodeNotFound, "no such ticket")
	if next = h.mine(olga, res.GetId()); next.GetFollows() != nil || state(waits) != open {
		t.Errorf("left are %v", next)
	}
}

// TestDesk: what comes first, who looks after what, and what somebody finds.
// TestFirstLook: what a language model says of a ticket is there for the staff, and moves nothing in the list.
func TestFirstLook(t *testing.T) {
	h := newHarness(t)
	anna, ben := h.person("Anna", ""), h.person("Ben", auth.RoleSupport)
	tulips := h.customer("Tulips")
	h.joins(anna, tulips, auth.CustomerOwner)
	first := h.asks(anna, &supportv1.AskForHelpRequest{CustomerId: tulips.String(), Topic: supportv1.TicketTopic_TICKET_TOPIC_OTHER, Subject: "First", Text: "x"})
	h.now = h.now.Add(time.Minute)
	second := h.asks(anna, &supportv1.AskForHelpRequest{CustomerId: tulips.String(), Topic: supportv1.TicketTopic_TICKET_TOPIC_OTHER, Subject: "Second", Text: "x"})
	h.exec(`INSERT INTO ai_first_looks (ticket_id, at, line, language, topic, urgent) VALUES ($1, now(), 'A second one.', 'de', 'billing', 'at once'), ($2, now(), '', '', '', '')`, second, first)
	if got := h.list(ben, &supportv1.ListTicketsRequest{}); got != "First, Second" {
		t.Errorf("the order is %s", got)
	}
	l := h.reads(ben, second).GetTicket().GetFirstLook()
	if l.GetLine() != "A second one." || l.GetLanguage() != "de" || l.GetTopic() != supportv1.TicketTopic_TICKET_TOPIC_BILLING || l.GetUrgent() != "at once" {
		t.Errorf("the look: %v", l)
	}
	if l := h.reads(ben, first).GetTicket().GetFirstLook(); l != nil {
		t.Errorf("one that failed: %v", l)
	}
}

func TestDesk(t *testing.T) {
	h := newHarness(t)
	olga, eve, ben, mia := h.person("Olga", ""), h.person("Eve", ""), h.person("Ben", auth.RoleSupport), h.person("Mia", auth.RoleBilling)
	tulips, bikes := h.customer("Tulips"), h.customer("Bikes")
	h.joins(olga, tulips, auth.CustomerOwner)
	h.joins(eve, bikes, auth.CustomerOwner)
	shop, blog := h.project("shop", &tulips), h.project("blog", &tulips)
	ask := func(w who, at uuid.UUID, topic supportv1.TicketTopic, subject, text string, project uuid.UUID) string {
		h.now = h.now.Add(time.Hour)
		r := &supportv1.AskForHelpRequest{CustomerId: at.String(), Topic: topic, Subject: subject, Text: text}
		if project != uuid.Nil {
			r.ProjectId = project.String()
		}
		return h.asks(w, r)
	}
	first := ask(eve, bikes, billing, "First", "My invoice is wrong", uuid.Nil)
	second := ask(olga, tulips, trouble, "Second", "A white page", blog)
	third := ask(olga, tulips, trouble, "Third", "Nothing opens", shop)
	fourth := ask(olga, tulips, trouble, "Fourth", "And this", uuid.Nil)
	all := &supportv1.ListTicketsRequest{}
	if got := h.list(ben, all); got != "First, Second, Third, Fourth" {
		t.Errorf("the list is %q", got)
	}
	// One whose site is down now comes first, also if they did not say which.
	h.down(shop)
	if got := h.list(ben, all); got != "Third, Fourth, First, Second" {
		t.Errorf("with a site that is down, it is %q", got)
	}
	if r := h.reads(ben, third).GetTicket(); !r.GetDown() || h.reads(ben, second).GetTicket().GetDown() {
		t.Errorf("down is %v", r)
	}
	h.exec(`UPDATE alerts SET ended_at = now()`)
	if h.reads(ben, third).GetTicket().GetDown() {
		t.Error("it is up again")
	}
	_, err := h.s.ChangeTicket(ben.ctx, &supportv1.ChangeTicketRequest{Id: second, Topic: billing, OnTop: true})
	h.ok(err)
	h.now = h.now.Add(time.Hour)
	h.answers(ben, first, "It is right.", false)
	if got := h.list(ben, all); got != "Second, Third, Fourth, First" {
		t.Errorf("then it is %q", got)
	}
	h.now = h.now.Add(time.Hour)
	_, err = h.s.CloseTicket(ben.ctx, &supportv1.CloseTicketRequest{Id: fourth, Closed: true})
	h.ok(err)

	for what, c := range map[string]struct {
		req  *supportv1.ListTicketsRequest
		want string
	}{
		"open":              {&supportv1.ListTicketsRequest{State: open}, "Second, Third"},
		"closed":            {&supportv1.ListTicketsRequest{State: closed}, "Fourth"},
		"about bills":       {&supportv1.ListTicketsRequest{Topic: billing}, "Second, First"},
		"Ben's":             {&supportv1.ListTicketsRequest{Mine: true}, "First"},
		"of a customer":     {&supportv1.ListTicketsRequest{CustomerId: bikes.String()}, "First"},
		"a word in a text":  {&supportv1.ListTicketsRequest{Text: "invoice"}, "First"},
		"two words":         {&supportv1.ListTicketsRequest{Text: "page white"}, "Second"},
		"a customer's name": {&supportv1.ListTicketsRequest{Text: "tuli"}, "Second, Third, Fourth"},
		"a number":          {&supportv1.ListTicketsRequest{Text: strings.ToLower(h.reads(ben, third).GetTicket().GetNumber())}, "Third"},
		"nothing":           {&supportv1.ListTicketsRequest{Text: `100% "of_`}, ""},
		"the next page":     {&supportv1.ListTicketsRequest{Page: 1}, ""},
	} {
		if got := h.list(ben, c.req); got != c.want {
			t.Errorf("%s: %q, want %q", what, got, c.want)
		}
	}

	take := func(id, to string) error {
		_, err := h.s.TakeTicket(ben.ctx, &supportv1.TakeTicketRequest{Id: id, UserId: to})
		return err
	}
	h.ok(take(second, mia.id.String()))
	if n, err := h.s.CountTickets(mia.ctx, nil); err != nil || n.GetOpen() != 2 || n.GetMine() != 1 || h.reads(ben, second).GetTicket().GetTakenById() != mia.id.String() {
		t.Errorf("Mia has %v, %v", n, err)
	}
	h.ok(take(second, ""))
	h.refuses("to a customer", take(second, olga.id.String()), connect.CodeInvalidArgument, "does not answer tickets")
	h.refuses("to an auditor", take(second, h.person("Aud", auth.RoleAuditor).id.String()), connect.CodeInvalidArgument, "does not answer tickets")
	h.refuses("one that is none", take(uuid.NewString(), ""), connect.CodeNotFound, "no such ticket")
	_, err = h.s.CloseTicket(ben.ctx, &supportv1.CloseTicketRequest{Id: fourth})
	h.ok(err)
	if h.reads(ben, fourth).GetTicket().GetState() != open {
		t.Error("it stays closed")
	}

	// One can be deleted, which the audit log knows without a word of what was in it.
	number := h.reads(ben, first).GetTicket().GetNumber()
	_, err = h.s.DeleteTicket(ben.ctx, &supportv1.DeleteTicketRequest{Id: first})
	h.ok(err)
	_, err = h.s.ReadTicket(ben.ctx, &supportv1.ReadTicketRequest{Id: first})
	h.refuses("the deleted one", err, connect.CodeNotFound, "no such ticket")
	var details string
	h.ok(h.st.Pool().QueryRow(t.Context(), `SELECT details::text FROM audit_events WHERE action = 'support.ticket_deleted'`).Scan(&details))
	if details != `{"number": "`+number+`"}` {
		t.Errorf("the log has %s", details)
	}
	storetest.Happened(t, h.st, "customer.created customer.created project.created project.created ticket.opened ticket.opened ticket.opened ticket.opened site.created alert.began alert.ended ticket.answered ticket.closed ticket.removed")
}

// TestMeanwhile: nobody answers past what somebody else has just written, and what they wrote is kept.
func TestMeanwhile(t *testing.T) {
	h := newHarness(t)
	olga, ben, mia := h.person("Olga", ""), h.person("Ben", auth.RoleSupport), h.person("Mia", auth.RoleOwner)
	tulips := h.customer("Tulips")
	h.joins(olga, tulips, auth.CustomerOwner)
	id := h.asks(olga, &supportv1.AskForHelpRequest{CustomerId: tulips.String(), Topic: trouble, Subject: "s", Text: "t"})
	seen := h.reads(ben, id).GetMessages()[0].GetId()
	save := func(w who, text string) {
		_, err := h.s.KeepAnswer(w.ctx, &supportv1.KeepAnswerRequest{Id: id, Text: text})
		h.ok(err)
	}
	save(ben, "Have you tried")
	if r := h.reads(mia, id); r.GetDraft() != "" || len(r.GetDrafts()) != 1 || r.GetDrafts()[0].GetName() != "Ben" || h.reads(ben, id).GetDraft() != "Have you tried" || len(h.reads(ben, id).GetDrafts()) != 0 {
		t.Errorf("Mia sees %v", r)
	}
	h.answers(mia, id, "All is well.", false)
	h.emails()
	late := &supportv1.AnswerTicketRequest{Id: id, Text: "Have you tried it again?", SeenId: seen}
	_, err := h.s.AnswerTicket(ben.ctx, late)
	h.refuses("an answer past hers", err, connect.CodeAborted, "Mia has written something meanwhile")
	r := h.reads(ben, id)
	if r.GetDraft() != "Have you tried it again?" || len(r.GetMessages()) != 2 || len(h.emails()) != 0 {
		t.Errorf("Ben has %v", r)
	}
	late.SeenId = r.GetMessages()[1].GetId()
	_, err = h.s.AnswerTicket(ben.ctx, late)
	h.ok(err)
	if r = h.reads(ben, id); r.GetDraft() != "" || r.GetTicket().GetTakenBy() != "Mia" {
		t.Errorf("then he has %v", r)
	}
	save(ben, "Have you tried it again?")
	if h.reads(ben, id).GetDraft() != "" {
		t.Error("what he has just sent is kept as if he had not")
	}
	if all := h.reads(ben, id).GetMessages(); !all[len(all)-1].GetMine() || h.reads(mia, id).GetMessages()[len(all)-1].GetMine() {
		t.Error("who wrote the last message?")
	}
	save(ben, "x")
	save(ben, "")
	if h.reads(ben, id).GetDraft() != "" || len(h.reads(mia, id).GetDrafts()) != 0 {
		t.Error("an empty draft is kept")
	}
}

// TestWritesFirst: the staff begin a ticket, and the customer's owners read it.
func TestWritesFirst(t *testing.T) {
	h := newHarness(t)
	olga, max, ben := h.person("Olga", ""), h.person("Max", ""), h.person("Ben", auth.RoleSupport)
	tulips, bikes, empty := h.customer("Tulips"), h.customer("Bikes"), h.customer("Empty")
	h.joins(olga, tulips, auth.CustomerOwner)
	h.joins(max, tulips, auth.CustomerMember)
	shop, wheels := h.project("shop", &tulips), h.project("wheels", &bikes)
	write := func(customer uuid.UUID, project string) (string, error) {
		res, err := h.s.WriteTicket(ben.ctx, &supportv1.WriteTicketRequest{CustomerId: customer.String(), Topic: trouble, Subject: "Your call", Text: "As we said on the phone.", ProjectId: project})
		return res.GetId(), err
	}
	id, err := write(tulips, shop.String())
	h.ok(err)
	mails := h.emails()
	if len(mails) != 1 || mails[0].To != "olga@example.org" || !strings.HasPrefix(mails[0].Text, "As we said on the phone.\n\nBen, Ada Hosting") || len(h.told) != 0 {
		t.Errorf("emails %+v, the staff read %q", mails, h.told)
	}
	if m := h.mine(olga, id); m.GetTicket().GetState() != replied || m.GetTicket().GetAskedBy() != "" || m.GetTicket().GetMine() || m.GetTicket().GetAbout() != "shop" || h.reads(ben, id).GetTicket().GetTakenBy() != "Ben" {
		t.Errorf("she has %v", m)
	}
	if help, err := h.s.ReadHelp(olga.ctx, nil); err != nil || help.GetAnswered() != 1 || help.GetTickets() != 1 {
		t.Errorf("%v wait for her, %v", help, err)
	}
	_, err = write(tulips, wheels.String())
	h.refuses("about another's project", err, connect.CodeInvalidArgument, "not this customer's")
	_, err = write(empty, "")
	h.refuses("to nobody", err, connect.CodeFailedPrecondition, "nobody would read this")
	_, err = write(uuid.New(), "")
	h.refuses("to a customer that is none", err, connect.CodeInvalidArgument, "no such customer")
	if h.list(ben, &supportv1.ListTicketsRequest{}) != "Your call" {
		t.Error("what was refused is there")
	}
}

// TestNoEmails: without a relay, or an address that is theirs, nothing goes out, and the page says why.
func TestNoEmails(t *testing.T) {
	h := newHarness(t)
	olga, ben := h.person("Olga", ""), h.person("Ben", auth.RoleSupport)
	tulips := h.customer("Tulips")
	h.joins(olga, tulips, auth.CustomerOwner)
	id := h.asks(olga, &supportv1.AskForHelpRequest{CustomerId: tulips.String(), Topic: trouble, Subject: "s", Text: "t"})
	h.relay = false
	h.answers(ben, id, "a", false)
	if len(h.events) != 0 || h.reads(ben, id).GetEmails() {
		t.Error("without a relay, an email waits")
	}
	h.relay = true
	h.exec(`UPDATE users SET email_confirmed_at = NULL WHERE id = $1`, olga.id)
	h.answers(ben, id, "b", false)
	if len(h.emails()) != 0 || !strings.Contains(h.reads(ben, id).GetPeople()[0].GetProblem(), "not confirmed") {
		t.Error("an email goes to an address that nobody has confirmed")
	}
	// The ticket is deleted before the email goes out.
	h.exec(`UPDATE users SET email_confirmed_at = now() WHERE id = $1`, olga.id)
	h.answers(ben, id, "c", false)
	_, err := h.s.DeleteTicket(ben.ctx, &supportv1.DeleteTicketRequest{Id: id})
	h.ok(err)
	if len(h.emails()) != 0 {
		t.Error("an email goes out from a deleted ticket")
	}
}
