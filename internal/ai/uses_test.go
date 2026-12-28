// SPDX-License-Identifier: AGPL-3.0-only

package ai

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"

	aiv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/ai/v1"
	setupv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/setup/v1"
	"github.com/yacineoualid/innkeeper/internal/ai/llm"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/store"
)

func (h *harness) id(sql string, args ...any) uuid.UUID {
	h.Helper()
	var id uuid.UUID
	if err := h.st.Pool().QueryRow(h.Context(), sql, args...).Scan(&id); err != nil {
		h.Fatalf("%s: %v", sql, err)
	}
	return id
}

// ticket adds one, of nobody if customer is nil.
func (h *harness) ticket(number string, customer *uuid.UUID) uuid.UUID {
	h.Helper()
	return h.id(`INSERT INTO tickets (number, thread, customer_id, topic, subject, since, language, created_at, changed_at)
		VALUES ($1, 'thread-' || $1, $2, 'trouble', 'The shop is slow', now(), 'en', now(), now()) RETURNING id`, number, customer)
}

func (h *harness) customer(name string) uuid.UUID {
	h.Helper()
	return h.id(`INSERT INTO organizations (name, kind) VALUES ($1, 'customer') RETURNING id`, name)
}

func TestUses(t *testing.T) {
	h := newHarness(t)
	set := func(u *aiv1.AiUses, contract, notice bool) (*aiv1.AiUses, error) {
		r, err := h.svc.SetAiUses(h.ctx, &aiv1.SetAiUsesRequest{Uses: u, Contract: contract, PrivacyNotice: notice})
		return r.GetAi().GetUses(), err
	}
	if u := h.ai().GetUses(); u.GetAtDesk() || u.GetFirstLook() || u.GetShopNames() || u.GetOwnShare() != 3*dollar || u.GetAllowedAt() != nil {
		t.Errorf("at first: %v", u)
	}
	// What sees tickets needs both sentences, and names for a domain neither.
	for _, u := range []*aiv1.AiUses{{AtDesk: true, OwnShare: dollar}, {FirstLook: true, OwnShare: dollar}} {
		for _, c := range [][2]bool{{false, false}, {true, false}, {false, true}} {
			if _, err := set(u, c[0], c[1]); !isCode(err, connect.CodeFailedPrecondition) || !strings.Contains(err.Error(), "contract") {
				t.Errorf("%v with %v: %v", u, c, err)
			}
		}
	}
	for _, share := range []int64{-1, most + 1} {
		if _, err := set(&aiv1.AiUses{OwnShare: share}, true, true); !isCode(err, connect.CodeInvalidArgument) {
			t.Errorf("a share of %d: %v", share, err)
		}
	}
	if u, err := set(&aiv1.AiUses{ShopNames: true, OwnShare: 2 * dollar}, false, false); err != nil || !u.GetShopNames() || u.GetOwnShare() != 2*dollar || u.GetAllowedAt() != nil {
		t.Errorf("names for a domain: %v, %v", u, err)
	}
	h.exec("UPDATE users SET name = 'Ada' WHERE id = $1", h.user)
	h.ctx = auth.WithPrincipal(t.Context(), &auth.Principal{UserID: h.user, Role: auth.RoleOwner, Name: "Ada"})
	if u, err := set(&aiv1.AiUses{AtDesk: true, ShopNames: true, OwnShare: dollar}, true, true); err != nil || !u.GetAtDesk() || u.GetAllowedBy() != "Ada" || !u.GetAllowedAt().AsTime().Equal(h.now) {
		t.Errorf("at the desk: %v, %v", u, err)
	}
	// It is said once. Somebody else who changes something is not who said it.
	h.now = h.now.Add(time.Hour)
	_, other := h.person("bo@example.com", "Bo")
	r, err := h.svc.SetAiUses(other, &aiv1.SetAiUsesRequest{Uses: &aiv1.AiUses{AtDesk: true, FirstLook: true, ShopNames: true, OwnShare: dollar}})
	if u := r.GetAi().GetUses(); err != nil || !u.GetFirstLook() || u.GetAllowedBy() != "Ada" || !u.GetAllowedAt().AsTime().Equal(h.now.Add(-time.Hour)) {
		t.Errorf("one more: %v, %v", u, err)
	}
	var details string
	if err := h.st.Pool().QueryRow(t.Context(), "SELECT string_agg(details::text, '|' ORDER BY id) FROM audit_events WHERE action = 'ai.uses_changed'").Scan(&details); err != nil || strings.Count(details, "|") != 2 || strings.Count(details, "contract") != 1 || !strings.Contains(details, "support desk, new tickets, names in the shop") {
		t.Errorf("the audit log: %q, %v", details, err)
	}

	// Another provider gets nothing of customers until somebody says so again. The names go on.
	for _, p := range []*setupv1.AISettings{
		{Provider: setupv1.AiProvider_AI_PROVIDER_OPENAI},
		{Provider: setupv1.AiProvider_AI_PROVIDER_OPENAI_COMPATIBLE, BaseUrl: "http://localhost:11434/v1"},
	} {
		h.provider = p
		if u := h.ai().GetUses(); u.GetAtDesk() || u.GetFirstLook() || !u.GetShopNames() || u.GetAllowedAt() != nil || u.GetAllowedBy() != "" {
			t.Errorf("with %v: %v", p, u)
		}
		if _, err := set(&aiv1.AiUses{AtDesk: true}, false, false); !isCode(err, connect.CodeFailedPrecondition) {
			t.Errorf("with %v, not said again: %v", p, err)
		}
	}
	if u, err := set(&aiv1.AiUses{AtDesk: true}, true, true); err != nil || !u.GetAtDesk() {
		t.Errorf("a model of one's own: %v, %v", u, err)
	}
	h.provider = &setupv1.AISettings{Provider: setupv1.AiProvider_AI_PROVIDER_OPENAI_COMPATIBLE, BaseUrl: "http://elsewhere.example/v1"}
	if u := h.ai().GetUses(); u.GetAtDesk() {
		t.Errorf("at another address: %v", u)
	}
	h.provider.BaseUrl = "http://localhost:11434/v1"
	if u := h.ai().GetUses(); !u.GetAtDesk() {
		t.Errorf("back at the address: %v", u)
	}
	// Whoever turns it off and on says it again.
	if _, err := set(&aiv1.AiUses{}, false, false); err != nil {
		t.Error(err)
	}
	if _, err := set(&aiv1.AiUses{AtDesk: true}, false, false); !isCode(err, connect.CodeFailedPrecondition) {
		t.Errorf("off and on: %v", err)
	}
	h.provider = &setupv1.AISettings{Provider: setupv1.AiProvider_AI_PROVIDER_NONE}
	if _, err := set(&aiv1.AiUses{ShopNames: true}, true, true); !isCode(err, connect.CodeFailedPrecondition) {
		t.Errorf("without a provider: %v", err)
	}
}

// itself asks something that nobody clicked for.
func (h *harness) itself(ticket *uuid.UUID) (*question, error) {
	h.Helper()
	h.now = h.now.Add(time.Second) // the record has the newest first
	k, err := h.svc.talkFor(h.Context(), uuid.Nil)
	if err != nil {
		h.Fatal(err)
	}
	k.ticket = ticket
	q, err := h.svc.begin(h.Context(), k, kindFirstLook, "Ticket")
	if err != nil {
		h.Fatal(err)
	}
	_, err = q.ask(h.Context(), llm.Message{Question: "What is it about?"}, nil, func(string) {})
	q.end(h.Context(), err)
	return q, err
}

// TestOwnShare: what runs by itself cannot use up what the staff need.
func TestOwnShare(t *testing.T) {
	h := newHarness(t)
	h.ready(10 * dollar)
	h.exec("UPDATE ai_settings SET own_share = 1000000")
	// $0.40 for reading, and $0.20 for writing.
	h.says("A shop.", llm.Usage{In: 100_000, Out: 10_000})
	if _, err := h.itself(nil); err != nil {
		t.Fatal(err)
	}
	if a := h.ai(); a.GetSpent() != 600_000 || a.GetSpentByItself() != 600_000 {
		t.Errorf("spent %d, %d of it by itself", a.GetSpent(), a.GetSpentByItself())
	}
	if _, err := h.itself(nil); err != nil {
		t.Errorf("a second one, for which there is a little left: %v", err)
	}
	if _, err := h.itself(nil); !isCode(err, connect.CodeResourceExhausted) || !strings.Contains(err.Error(), "$1.20 of $1.00") || !strings.Contains(err.Error(), "by itself") {
		t.Errorf("a third one: %v", err)
	}
	// Somebody who clicks goes on, and does not count.
	if _, _, err := h.ask(h.ctx, "", "Why?"); err != nil {
		t.Errorf("somebody asks: %v", err)
	}
	if a := h.ai(); a.GetSpent() != 1_800_000 || a.GetSpentByItself() != 1_200_000 {
		t.Errorf("spent %d, %d of it by itself", a.GetSpent(), a.GetSpentByItself())
	}
	// The month's budget is above the share.
	h.exec("UPDATE ai_settings SET own_share = 100000000, monthly_budget = 1800000")
	if _, err := h.itself(nil); !isCode(err, connect.CodeResourceExhausted) || !strings.Contains(err.Error(), "this month's budget") {
		t.Errorf("without a budget: %v", err)
	}
	l, err := h.svc.ListQuestions(h.ctx, &aiv1.ListQuestionsRequest{})
	if err != nil || len(l.GetQuestions()) != 5 || !l.GetQuestions()[0].GetByItself() || l.GetQuestions()[0].GetBy() != "" || l.GetQuestions()[0].GetKind() != aiv1.QuestionKind_QUESTION_KIND_FIRST_LOOK {
		t.Errorf("the record: %v, %v", l, err)
	}
}

// TestForgotten: what was sent about a ticket goes with it, and what it cost stays.
func TestForgotten(t *testing.T) {
	h := newHarness(t)
	h.ready(10 * dollar)
	h.says("It is about hunting for a shop.", llm.Usage{In: 1000, Out: 100})
	bikes := h.customer("Bikes")
	byStaff, byCustomer := h.ticket("T-1", nil), h.ticket("T-2", &bikes)
	joined := h.ticket("T-3", &bikes)
	h.exec("UPDATE tickets SET joined_into = $1 WHERE id = $2", byCustomer, joined)
	var ids []string
	for _, id := range []uuid.UUID{byStaff, byCustomer, joined} {
		q, err := h.itself(&id)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, q.id.String())
	}
	read := func(ctx context.Context, id string) (*aiv1.ReadQuestionResponse, error) {
		return h.svc.ReadQuestion(ctx, &aiv1.ReadQuestionRequest{Id: id})
	}
	auditor := auth.WithPrincipal(t.Context(), &auth.Principal{UserID: h.user, Role: auth.RoleAuditor})
	for i, id := range ids {
		r, err := read(h.ctx, id)
		if err != nil || r.GetQuestion().GetTicketNumber() != "T-"+string(rune('1'+i)) || len(r.GetExchange()) == 0 || r.GetQuestion().GetForgotten() {
			t.Errorf("%v, %v", r, err)
		}
		// Who reads the audit log reads no tickets for that.
		if r, err := read(auditor, id); !isCode(err, connect.CodePermissionDenied) {
			t.Errorf("an auditor reads %v, %v", r, err)
		}
	}

	// One goes on while its ticket is deleted.
	h.reply = func(context.Context, llm.Request, func(string)) (*llm.Reply, error) {
		h.exec("DELETE FROM tickets WHERE id = $1", byStaff) //nolint:contextcheck // the test's own is right
		return &llm.Reply{Text: "It is about hunting for a shop.", Stop: llm.Done, Usage: llm.Usage{In: 1000, Out: 100}}, nil
	}
	late, err := h.itself(&byStaff)
	if err != nil {
		t.Fatal(err)
	}
	h.exec("DELETE FROM organizations WHERE id = $1", bikes)
	for _, id := range append(slices.Clone(ids), late.id.String()) {
		r, err := read(auditor, id)
		if q := r.GetQuestion(); err != nil || !q.GetForgotten() || q.GetTicketId() != "" || q.GetTicketNumber() != "" || q.GetAbout() != "" || q.GetCost() != 6000 || len(r.GetExchange()) != 0 {
			t.Errorf("after the ticket was deleted: %v, %v", r, err)
		}
	}
	var there int
	if err := h.st.Pool().QueryRow(t.Context(), "SELECT count(*) FROM ai_questions q WHERE q::text LIKE '%hunting%'").Scan(&there); err != nil || there != 0 {
		t.Errorf("%d have words still, %v", there, err)
	}
}

// TestEyes: with whose eyes a model looks, depends on who reads the answer.
func TestEyes(t *testing.T) {
	h := newHarness(t)
	type looked struct {
		customer uuid.UUID
		project  *uuid.UUID
		reason   string
	}
	var got []looked
	ended := ""
	h.svc.cfg.Look = func(_ context.Context, customer uuid.UUID, project *uuid.UUID, reason string, _ time.Duration) (string, error) {
		got = append(got, looked{customer, project, reason})
		return "a-look", nil
	}
	h.svc.cfg.EndLook = func(ctx context.Context, look string) error {
		if ctx.Err() == nil {
			ended = look
		}
		return ctx.Err()
	}
	bikes := h.customer("Bikes")
	node := h.id(`INSERT INTO nodes (id, name, roles, enrolled_at, cert_serial, cert_expires_at, facts) VALUES (gen_random_uuid(), 'web1', '{web}', now(), 's', now(), '{}') RETURNING id`)
	project := h.id(`INSERT INTO hosting_accounts (name, node_id, cpu_percent, memory_bytes, processes, created_at, updated_at, customer_id) VALUES ('shop', $1, 100, 1073741824, 100, now(), now(), $2) RETURNING id`, node, bikes)
	owner, _ := h.person("bert@example.com", "Bert")
	guest, _ := h.person("gus@example.com", "Gus")
	gone, _ := h.person("mia@example.com", "Mia")
	h.exec("INSERT INTO memberships (user_id, organization_id, role) VALUES ($1, $2, 'owner')", owner, bikes)
	h.exec("INSERT INTO project_members (account_id, user_id, role, created_at) VALUES ($1, $2, 'member', now())", project, guest)

	eyes := func(number string, customer *uuid.UUID, project *uuid.UUID, asked *uuid.UUID, people ...uuid.UUID) *eyes {
		t.Helper()
		id := h.ticket(number, customer)
		h.exec("UPDATE tickets SET project_id = $2, asked_by = $3 WHERE id = $1", id, project, asked)
		for _, p := range people {
			h.exec("INSERT INTO ticket_people (ticket_id, user_id) VALUES ($1, $2)", id, p)
		}
		row, err := h.st.Queries().AiTicket(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		got = nil
		ctx, cancel := context.WithCancel(h.ctx)
		e := h.svc.eyesFor(ctx, row)
		if e != nil {
			if got != nil {
				t.Errorf("a look before there is something to see: %v", got)
			}
			for range 2 {
				if look, err := e.open(ctx); err != nil || look != "a-look" {
					t.Fatalf("%q, %v", look, err)
				}
			}
		}
		cancel()
		e.close(ctx)
		return e
	}
	if e := eyes("T-1", nil, nil, nil); e != nil || got != nil {
		t.Errorf("of nobody: %v, %v", e, got)
	}
	e := eyes("T-2", &bikes, &project, &owner, owner)
	if e == nil || len(got) != 1 || got[0].customer != bikes || got[0].project != nil || !strings.Contains(got[0].reason, "T-2") {
		t.Fatalf("of the customer: %v, %v", e, got)
	}
	// The look ends also if nobody waits any more.
	if ended != "a-look" {
		t.Errorf("ended %q", ended)
	}
	if eyes("T-3", &bikes, &project, &guest, guest); len(got) != 1 || got[0].project == nil || *got[0].project != project {
		t.Errorf("of a guest: %v", got)
	}
	if eyes("T-4", &bikes, &project, &guest, guest, owner); len(got) != 1 || got[0].project == nil {
		t.Errorf("of a guest and an owner: %v", got)
	}
	// Mia is with them no more, and gets no answer.
	if eyes("T-5", &bikes, &project, &gone, gone, owner); len(got) != 1 || got[0].project != nil {
		t.Errorf("of an owner, and somebody who is gone: %v", got)
	}
	if _, err := h.st.Queries().AiTicket(t.Context(), uuid.New()); !store.IsNotFound(err) {
		t.Errorf("no ticket: %v", err)
	}
}
