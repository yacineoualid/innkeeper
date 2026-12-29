// SPDX-License-Identifier: AGPL-3.0-only

package support

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"

	supportv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/support/v1"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// reseller makes one, with Rosa as its owner, Max as a member and Lea who only reads.
func (h *harness) reseller(name string) (org uuid.UUID, rosa, max, lea who) {
	h.t.Helper()
	org = h.customer(name)
	plan := h.one(`INSERT INTO plans (name, created_at, updated_at) VALUES ($1, now(), now()) RETURNING id`, name+"s largest")
	plan = h.one(`INSERT INTO reseller_plans (name, largest_id, created_at, updated_at) VALUES ($1, $2, now(), now()) RETURNING id`, name, plan)
	h.exec(`INSERT INTO resellers (organization_id, plan_id, since) VALUES ($1, $2, now())`, org, plan)
	h.names[org] = name
	rosa, max, lea = h.person("Rosa of "+name, ""), h.person("Max of "+name, ""), h.person("Lea of "+name, "")
	h.joins(rosa, org, "owner")
	h.joins(max, org, "member")
	h.joins(lea, org, "read_only")
	return org, rosa, max, lea
}

// goes gives a customer to a reseller, or with nil to the host, as the service of resellers does.
func (h *harness) goes(customer uuid.UUID, to *uuid.UUID) {
	h.t.Helper()
	h.ok(h.st.Tx(h.t.Context(), func(q *db.Queries) error {
		err := q.SetResellerOfCustomer(h.t.Context(), db.SetResellerOfCustomerParams{ID: customer, ResellerID: to})
		_, moved := q.TicketsGoAlong(h.t.Context(), db.TicketsGoAlongParams{CustomerID: customer})
		return errors.Join(err, moved)
	}))
}

func (h *harness) listed(w who, req *supportv1.ListTicketsRequest) (out []string) {
	h.t.Helper()
	res, err := h.s.ListTickets(w.ctx, req)
	h.ok(err)
	for _, t := range res.GetTickets() {
		out = append(out, t.GetSubject())
	}
	slices.Sort(out)
	return out
}

// TestTicketsOfAReseller: what a reseller's customers ask, the reseller's people answer.
func TestTicketsOfAReseller(t *testing.T) {
	h := newHarness(t)
	ben, anna, carl := h.person("Ben", "support"), h.person("Anna", ""), h.person("Carl", "")
	agency, rosa, max, lea := h.reseller("Agency")
	tulips, cafe := h.customer("Tulips"), h.customer("Cafe")
	h.joins(anna, tulips, "owner")
	h.joins(carl, cafe, "owner")
	h.goes(cafe, &agency)
	site := h.project("cafe", &cafe)

	h.asks(anna, &supportv1.AskForHelpRequest{CustomerId: tulips.String(), Topic: supportv1.TicketTopic_TICKET_TOPIC_OTHER, Subject: "Of the host's", Text: "Hello"})
	h.told = nil
	id := h.asks(carl, &supportv1.AskForHelpRequest{CustomerId: cafe.String(), ProjectId: site.String(), Topic: supportv1.TicketTopic_TICKET_TOPIC_TROUBLE, Subject: "Of the reseller's", Text: "It is slow"})
	if len(h.told) != 1 || !strings.HasPrefix(h.told[0], "Agency: all tickets_trouble\nCarl of Cafe asks: Of the reseller's\n") || !strings.Contains(h.told[0], "/console/support/"+id) {
		t.Errorf("told %q", h.told)
	}

	// The staff do not see it among theirs, nor count it.
	for what, c := range map[string]struct {
		req  *supportv1.ListTicketsRequest
		want string
	}{
		"theirs":        {&supportv1.ListTicketsRequest{}, "Of the host's"},
		"of resellers":  {&supportv1.ListTicketsRequest{OfResellers: true}, "Of the reseller's"},
		"of this one":   {&supportv1.ListTicketsRequest{ResellerId: agency.String()}, "Of the reseller's"},
		"of a customer": {&supportv1.ListTicketsRequest{CustomerId: cafe.String()}, "Of the reseller's"},
	} {
		if got := h.listed(ben, c.req); !slices.Equal(got, []string{c.want}) {
			t.Errorf("Ben's list, %s: %q", what, got)
		}
	}
	for _, req := range []*supportv1.ListTicketsRequest{{ResellerId: agency.String()}, {CustomerId: cafe.String()}, {CustomerId: cafe.String(), OfResellers: true}, {ResellerId: agency.String(), OfResellers: true}} {
		if got := h.listed(rosa, req); !slices.Equal(got, []string{"Of the reseller's"}) {
			t.Errorf("Rosa's list with %v: %q", req, got)
		}
	}
	count := func(w who, reseller string) uint32 {
		t.Helper()
		res, err := h.s.CountTickets(w.ctx, &supportv1.CountTicketsRequest{ResellerId: reseller})
		h.ok(err)
		return res.GetOpen()
	}
	if count(ben, "") != 1 || count(rosa, agency.String()) != 1 {
		t.Error("counted otherwise")
	}

	// They read it, and do not answer.
	read := h.reads(ben, id)
	if read.GetTicket().GetResellerId() != agency.String() || read.GetTicket().GetResellerName() != "Agency" {
		t.Errorf("%v", read.GetTicket())
	}
	seen := read.GetMessages()[0].GetId()
	refuses := func(what string, err error) {
		h.refuses("Ben "+what, err, connect.CodeFailedPrecondition, "a reseller looks after this customer")
	}
	_, err := h.s.AnswerTicket(ben.ctx, &supportv1.AnswerTicketRequest{Id: id, Text: "Hello", SeenId: seen})
	refuses("answers", err)
	_, err = h.s.NoteTicket(ben.ctx, &supportv1.NoteTicketRequest{Id: id, Text: "Hello"})
	refuses("notes", err)
	_, err = h.s.TakeTicket(ben.ctx, &supportv1.TakeTicketRequest{Id: id, UserId: ben.id.String()})
	refuses("takes", err)
	_, err = h.s.ChangeTicket(ben.ctx, &supportv1.ChangeTicketRequest{Id: id, Topic: supportv1.TicketTopic_TICKET_TOPIC_OTHER})
	refuses("changes", err)
	_, err = h.s.CloseTicket(ben.ctx, &supportv1.CloseTicketRequest{Id: id, Closed: true})
	refuses("closes", err)
	_, err = h.s.RemoveTicketWriter(ben.ctx, &supportv1.RemoveTicketWriterRequest{Id: id, Address: "x@example.org"})
	refuses("removes an address", err)
	_, err = h.s.WriteTicket(ben.ctx, &supportv1.WriteTicketRequest{CustomerId: cafe.String(), Topic: supportv1.TicketTopic_TICKET_TOPIC_OTHER, Subject: "S", Text: "T"})
	refuses("writes", err)
	_, err = h.s.PassTicketOn(ben.ctx, &supportv1.PassTicketOnRequest{Id: id, Topic: supportv1.TicketTopic_TICKET_TOPIC_OTHER, Subject: "S", Text: "T"})
	refuses("passes on", err)

	// Rosa gives it to Max, and to nobody who does not answer.
	names := []string{}
	for _, p := range h.reads(rosa, id).GetTakers() {
		names = append(names, p.GetName())
	}
	if !slices.Equal(names, []string{"Max of Agency", "Rosa of Agency"}) {
		t.Errorf("it can be given to %q", names)
	}
	for _, w := range []who{lea, ben, anna, carl} {
		_, err := h.s.TakeTicket(rosa.ctx, &supportv1.TakeTicketRequest{Id: id, UserId: w.id.String()})
		h.refuses("given to "+h.names[w.id], err, connect.CodeInvalidArgument, "does not answer tickets for this reseller")
	}
	_, err = h.s.TakeTicket(rosa.ctx, &supportv1.TakeTicketRequest{Id: id, UserId: max.id.String()})
	h.ok(err)
	h.told = nil
	_, err = h.s.AnswerMyTicket(carl.ctx, &supportv1.AnswerMyTicketRequest{Id: id, Text: "It is down now"})
	h.ok(err)
	if len(h.told) != 1 || !strings.HasPrefix(h.told[0], "Agency: Max of Agency tickets_mine\nCarl of Cafe has answered:") {
		t.Errorf("told %q", h.told)
	}
	h.events = nil
	h.answers(max, id, "Try again", false)
	if sent := h.emails(); len(sent) != 1 || sent[0].To != "carl@example.org" || !strings.Contains(sent[0].Text, "Max of Agency, ") {
		t.Errorf("sent %v", sent)
	}

	// Beside it is what is known of the customer, without the host's server and money.
	h.exec(`INSERT INTO alerts (kind, subject, node_id, grave, summary, began_at) VALUES ('server', 'x', $1, true, 'the server main is full', now())`, h.node)
	beside, err := h.s.ReadBeside(rosa.ctx, &supportv1.ReadBesideRequest{TicketId: id})
	h.ok(err)
	if len(beside.GetProjects()) != 1 || len(beside.GetTroubles()) != 1 || strings.Contains(beside.GetTroubles()[0].GetText(), "main") {
		t.Errorf("beside it: %v", beside)
	}
}

// TestCustomerGoes: with a customer goes what is not closed, without what those wrote for themselves who
// answered before.
func TestCustomerGoes(t *testing.T) {
	h := newHarness(t)
	ben, carl := h.person("Ben", "support"), h.person("Carl", "")
	first, rosa, _, _ := h.reseller("First")
	second, pit, _, _ := h.reseller("Second")
	cafe := h.customer("Cafe")
	h.joins(carl, cafe, "owner")
	ask := func(subject string) string {
		return h.asks(carl, &supportv1.AskForHelpRequest{CustomerId: cafe.String(), Topic: supportv1.TicketTopic_TICKET_TOPIC_OTHER, Subject: subject, Text: "Hello"})
	}
	old, waits := ask("Done before"), ask("Waits")
	h.answers(ben, old, "Done", true)
	note := func(w who, id, text string) {
		t.Helper()
		_, err := h.s.NoteTicket(w.ctx, &supportv1.NoteTicketRequest{Id: id, Text: text})
		h.ok(err)
	}
	texts := func(w who, id string) (out []string) {
		t.Helper()
		for _, m := range h.reads(w, id).GetMessages() {
			out = append(out, m.GetText())
		}
		return out
	}
	note(ben, waits, "He is difficult")
	_, err := h.s.KeepAnswer(ben.ctx, &supportv1.KeepAnswerRequest{Id: waits, Text: "Dear Carl"})
	h.ok(err)
	_, err = h.s.TakeTicket(ben.ctx, &supportv1.TakeTicketRequest{Id: waits, UserId: ben.id.String()})
	h.ok(err)

	h.goes(cafe, &first)
	if got := h.listed(rosa, &supportv1.ListTicketsRequest{ResellerId: first.String()}); !slices.Equal(got, []string{"Waits"}) {
		t.Errorf("Rosa has %q", got)
	}
	r := h.reads(rosa, waits)
	if got := texts(rosa, waits); !slices.Equal(got, []string{"Hello"}) || r.GetTicket().GetTakenBy() != "" || len(r.GetDrafts()) != 0 {
		t.Errorf("Rosa reads %q of %v", got, r)
	}
	// Nor does she find what she cannot read.
	if got := h.listed(rosa, &supportv1.ListTicketsRequest{ResellerId: first.String(), Text: "difficult"}); len(got) != 0 {
		t.Errorf("by a word of the note she finds %q", got)
	}
	// The note is the last message, and does not stand in the way of her answer.
	h.answers(rosa, waits, "I look", false)
	note(rosa, waits, "Costs me an hour")
	if got := texts(rosa, waits); !slices.Equal(got, []string{"Hello", "I look", "Costs me an hour"}) {
		t.Errorf("Rosa reads %q", got)
	}
	h.goes(cafe, &second)
	if got := texts(pit, waits); !slices.Equal(got, []string{"Hello", "I look"}) {
		t.Errorf("Pit reads %q", got)
	}
	if got := h.listed(rosa, &supportv1.ListTicketsRequest{ResellerId: first.String()}); len(got) != 0 {
		t.Errorf("Rosa has %q still", got)
	}

	// What was closed goes along once he writes again.
	if got := h.reads(ben, old).GetTicket().GetResellerId(); got != "" {
		t.Errorf("the old one is with %s", got)
	}
	h.told = nil
	_, err = h.s.AnswerMyTicket(carl.ctx, &supportv1.AnswerMyTicketRequest{Id: old, Text: "It is not"})
	h.ok(err)
	if h.reads(pit, old).GetTicket().GetResellerId() != second.String() || len(h.told) != 1 || !strings.HasPrefix(h.told[0], "Second: ") {
		t.Errorf("told %q", h.told)
	}
	// The host reads all, once it is theirs again.
	h.goes(cafe, nil)
	if got := texts(ben, waits); !slices.Equal(got, []string{"Hello", "He is difficult", "I look", "Costs me an hour"}) {
		t.Errorf("Ben reads %q", got)
	}
	h.answers(ben, waits, "Hello again", false)
}

// TestPassOn: a reseller asks the host about what a customer has asked, who does not hear of it.
func TestPassOn(t *testing.T) {
	h := newHarness(t)
	ben, carl := h.person("Ben", "support"), h.person("Carl", "")
	agency, rosa, max, _ := h.reseller("Agency")
	cafe := h.customer("Cafe")
	h.joins(carl, cafe, "owner")
	h.goes(cafe, &agency)
	site := h.project("cafe", &cafe)
	id := h.asks(carl, &supportv1.AskForHelpRequest{CustomerId: cafe.String(), ProjectId: site.String(), Topic: supportv1.TicketTopic_TICKET_TOPIC_TROUBLE, Subject: "Slow", Text: "It is slow"})
	h.told = nil
	res, err := h.s.PassTicketOn(max.ctx, &supportv1.PassTicketOnRequest{Id: id, Topic: supportv1.TicketTopic_TICKET_TOPIC_TROUBLE, Subject: "The server is slow", Text: "Is it?"})
	h.ok(err)
	if len(h.told) != 1 || !strings.HasPrefix(h.told[0], "all tickets_trouble\nInnkeeper: Max of Agency of Agency asks: The server is slow\n") || !strings.Contains(h.told[0], "a customer of theirs has asked") {
		t.Errorf("told %q", h.told)
	}
	// It is one of the host's, of the reseller, about the customer's project.
	asked := h.reads(ben, res.GetId())
	if a := asked.GetTicket(); a.GetCustomerId() != agency.String() || a.GetResellerId() != "" || a.GetProjectId() != site.String() || a.GetAbout() != "cafe" || asked.GetPassedFrom().GetId() != id {
		t.Errorf("%v", asked)
	}
	if got := h.listed(ben, &supportv1.ListTicketsRequest{}); !slices.Equal(got, []string{"The server is slow"}) {
		t.Errorf("Ben has %q", got)
	}
	passed := func() string {
		t.Helper()
		p := h.reads(rosa, id).GetPassedOn()
		if len(p) != 1 || p[0].GetNumber() != res.GetNumber() {
			t.Fatalf("%v", p)
		}
		return p[0].GetState().String()
	}
	if got := passed(); got != "TICKET_STATE_OPEN" {
		t.Errorf("it is %s", got)
	}
	h.events = nil
	h.answers(ben, res.GetId(), "Not any more", false)
	if sent := h.emails(); len(sent) != 1 || sent[0].To != "max of agency@example.org" {
		t.Errorf("sent %v", sent)
	}
	if got := passed(); got != "TICKET_STATE_ANSWERED" {
		t.Errorf("it is %s", got)
	}
	if m := h.mine(max, res.GetId()); m.GetPassedFrom().GetId() != id {
		t.Errorf("%v", m)
	}
	// Carl hears nothing.
	mine, err := h.s.ListMyTickets(carl.ctx, &supportv1.ListMyTicketsRequest{})
	h.ok(err)
	if len(mine.GetTickets()) != 1 || len(h.mine(carl, id).GetMessages()) != 1 {
		t.Errorf("%v", mine)
	}
	// Whoever has the customer next does not hear of it either, nor does the one before see more of him.
	second, pit, _, _ := h.reseller("Second")
	h.goes(cafe, &second)
	if p := h.reads(pit, id).GetPassedOn(); len(p) != 0 {
		t.Errorf("Pit sees %v", p)
	}
	if m := h.mine(max, res.GetId()); m.GetPassedFrom() != nil {
		t.Errorf("Max is led to %v", m.GetPassedFrom())
	}
}

// TestSavedAnswersOfAReseller: each has their own.
func TestSavedAnswersOfAReseller(t *testing.T) {
	h := newHarness(t)
	ben := h.person("Ben", "support")
	first, rosa, _, _ := h.reseller("First")
	second, pit, _, _ := h.reseller("Second")
	save := func(w who, reseller, id, text string) (string, error) {
		res, err := h.s.SaveSavedAnswer(w.ctx, &supportv1.SaveSavedAnswerRequest{ResellerId: reseller, Answer: &supportv1.SavedAnswer{Id: id, Name: "Restart", Language: "en", Text: text}})
		return res.GetId(), err
	}
	hosts, err := save(ben, "", "", "of the host")
	h.ok(err)
	theirs, err := save(rosa, first.String(), "", "of the first")
	h.ok(err)
	_, err = save(pit, second.String(), "", "of the second")
	h.ok(err)
	_, err = save(rosa, first.String(), "", "once more")
	h.refuses("the same name", err, connect.CodeAlreadyExists, "this name")
	for _, id := range []string{hosts, theirs} {
		_, err = save(pit, second.String(), id, "mine now")
		h.refuses("somebody else's", err, connect.CodeNotFound, "not saved")
		_, err = h.s.DeleteSavedAnswer(pit.ctx, &supportv1.DeleteSavedAnswerRequest{Id: id, ResellerId: second.String()})
		h.refuses("somebody else's", err, connect.CodeNotFound, "not saved")
	}
	for _, c := range []struct {
		w        who
		reseller string
		want     string
	}{{ben, "", "of the host"}, {rosa, first.String(), "of the first"}, {pit, second.String(), "of the second"}} {
		res, err := h.s.ListSavedAnswers(c.w.ctx, &supportv1.ListSavedAnswersRequest{ResellerId: c.reseller})
		h.ok(err)
		if len(res.GetAnswers()) != 1 || res.GetAnswers()[0].GetText() != c.want {
			t.Errorf("%s has %v", h.names[c.w.id], res)
		}
	}
	// Beside a ticket, too.
	carl, cafe := h.person("Carl", ""), h.customer("Cafe")
	h.joins(carl, cafe, "owner")
	h.goes(cafe, &first)
	id := h.asks(carl, &supportv1.AskForHelpRequest{CustomerId: cafe.String(), Topic: supportv1.TicketTopic_TICKET_TOPIC_OTHER, Subject: "S", Text: "T"})
	res, err := h.s.ListSavedAnswers(rosa.ctx, &supportv1.ListSavedAnswersRequest{TicketId: id})
	h.ok(err)
	if len(res.GetAnswers()) != 1 || res.GetAnswers()[0].GetText() != "of the first" {
		t.Errorf("beside a ticket: %v", res)
	}
}

// TestWhatIsTheirs: files, secrets and addresses of a ticket are for those who answer it.
func TestWhatIsTheirs(t *testing.T) {
	h := newHarness(t)
	ben, carl := h.person("Ben", "support"), h.person("Carl", "")
	agency, rosa, _, lea := h.reseller("Agency")
	_, pit, _, _ := h.reseller("Second")
	cafe := h.customer("Cafe")
	h.joins(carl, cafe, "owner")
	h.goes(cafe, &agency)
	id := h.asks(carl, &supportv1.AskForHelpRequest{CustomerId: cafe.String(), Topic: supportv1.TicketTopic_TICKET_TOPIC_OTHER, Subject: "S", Text: "T", Secret: "hunter2"})
	message := h.reads(rosa, id).GetMessages()[0].GetId()
	file := h.one(`INSERT INTO ticket_files (message_id, name, size, state, content, created_at) VALUES ($1, 'log.txt', 2, 'clean', 'hi', now()) RETURNING id`, message)
	for _, c := range []struct {
		w   who
		may bool
	}{{rosa, true}, {lea, true}, {carl, true}, {ben, true}, {pit, false}} {
		_, err := h.s.ReadTicketFile(c.w.ctx, &supportv1.ReadTicketFileRequest{Id: file.String()})
		if c.may {
			h.ok(err)
		} else {
			h.refuses(h.names[c.w.id], err, connect.CodeNotFound, "no such file")
		}
	}
	_, err := h.s.ReadTicketSecret(ben.ctx, &supportv1.ReadTicketSecretRequest{MessageId: message})
	h.refuses("what is secret, for the staff", err, connect.CodeFailedPrecondition, "a reseller looks after")
	res, err := h.s.ReadTicketSecret(rosa.ctx, &supportv1.ReadTicketSecretRequest{MessageId: message})
	h.ok(err)
	if res.GetSecret() != "hunter2" {
		t.Error(res)
	}

	// The host's mailbox is in no email that comes from a brand of the reseller's. Without one, their
	// customers know the host, and answers arrive there.
	h.exec(`INSERT INTO support_mailboxes (address, topic, host, port, username, password_sealed, trial, visited_at, created_at) VALUES ('help@ada.example', 'other', 'x', 995, 'x', 'x', '', now(), now())`)
	replies := func() string {
		t.Helper()
		h.events = nil
		h.answers(rosa, id, "Hello", false)
		sent := h.emails()
		if len(sent) != 1 {
			t.Fatalf("sent %v", sent)
		}
		return sent[0].ReplyTo
	}
	if got := replies(); got != "help@ada.example" {
		t.Errorf("answers go to %q", got)
	}
	brand := h.one(`INSERT INTO brands (seller_id, name, host, email, reseller_id, created_at, updated_at) VALUES ((SELECT seller_id FROM brands WHERE host IS NULL), 'Rosa Hosting', 'panel.rosa.example', '', $1, now(), now()) RETURNING id`, agency)
	h.exec(`UPDATE organizations SET brand_id = $1 WHERE id = $2`, brand, cafe)
	if got := replies(); strings.Contains(got, "help@") {
		t.Errorf("with a brand, answers go to %q", got)
	}
}

// TestByEmailToAReseller: if a ticket turns out to be of a reseller's customer, the reseller hears of it.
func TestByEmailToAReseller(t *testing.T) {
	h := newHarness(t)
	ben := h.person("Ben", "support")
	agency, rosa, _, _ := h.reseller("Agency")
	cafe := h.customer("Cafe")
	h.goes(cafe, &agency)
	id := h.one(`INSERT INTO tickets (number, thread, topic, subject, state, since, language, created_at, changed_at) VALUES ('T-1', 'x', 'other', 'By email', 'open', now(), 'en', now(), now()) RETURNING id`)
	h.exec(`INSERT INTO ticket_messages (ticket_id, kind, name, body, at, sender) VALUES ($1, 'customer', 'Carl', 'Please help', now(), 'carl@example.org')`, id)
	_, err := h.s.SetTicketCustomer(ben.ctx, &supportv1.SetTicketCustomerRequest{Id: id.String(), CustomerId: cafe.String()})
	h.ok(err)
	if len(h.told) != 1 || !strings.HasPrefix(h.told[0], "Agency: all tickets_other\nCarl of Cafe asks: By email\n") {
		t.Errorf("told %q", h.told)
	}
	if got := h.listed(rosa, &supportv1.ListTicketsRequest{ResellerId: agency.String()}); !slices.Equal(got, []string{"By email"}) {
		t.Errorf("Rosa has %q", got)
	}
}
