// SPDX-License-Identifier: AGPL-3.0-only

package ai

import (
	"context"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"

	aiv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/ai/v1"
	answersv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/answers/v1"
	setupv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/setup/v1"
	"github.com/yacineoualid/innkeeper/internal/ai/llm"
	"github.com/yacineoualid/innkeeper/internal/auth"
)

func TestReadLook(t *testing.T) {
	const ticket = "The subject: Shop\n\nMy shop is DOWN\n since noon, please   hurry!"
	for reply, want := range map[string][4]string{
		`{"line": "The shop\n is down.", "language": "EN", "topic": "trouble", "urgent": "please hurry"}`: {"The shop is down.", "en", "trouble", "please hurry"},
		`{"line": "x", "language": "English please", "topic": "refund", "urgent": "I will sue you"}`:      {"x", "", "", ""},
		`{"line": "` + strings.Repeat("ä", 500) + `", "language": "de", "topic": "other"}`:                {strings.Repeat("ä", longestLine-1) + "…", "de", "other", ""},
		`no JSON`: {},
	} {
		line, language, topic, urgent := readLook(reply, ticket)
		if got := [4]string{line, language, topic, urgent}; got != want {
			t.Errorf("%s: %q", reply, got)
		}
	}
}

func (h *deskHarness) firstLooks() error {
	h.Helper()
	return h.svc.firstLooks(h.Context())
}

func (h *deskHarness) lookOf(id uuid.UUID) (line, topic, urgent string, tries int) {
	h.Helper()
	_ = h.st.Pool().QueryRow(h.Context(), "SELECT line, topic, urgent, tries FROM ai_first_looks WHERE ticket_id = $1", id).Scan(&line, &topic, &urgent, &tries)
	return line, topic, urgent, tries
}

func TestFirstLooks(t *testing.T) {
	h := newDesk(t)
	said := `{"line": "[person-1] has a slow shop.", "language": "en", "topic": "billing", "urgent": "right now"}`
	var asked []llm.Request
	h.reply = func(_ context.Context, r llm.Request, _ func(string)) (*llm.Reply, error) {
		asked = append(asked, r)
		return &llm.Reply{Text: said, Stop: llm.Done, Usage: llm.Usage{In: 1000, Out: 100}}, nil
	}
	begin := func(number, kind string, customer *uuid.UUID) uuid.UUID {
		t.Helper()
		id := h.ticket(number, customer)
		h.exec("UPDATE tickets SET created_at = $2 WHERE id = $1", id, h.now)
		h.says(id, kind, "Bert Baker", "Mend it right now")
		return id
	}
	early := begin("T-1", "customer", &h.bikes)
	if err := h.firstLooks(); err != nil || len(asked) != 0 {
		t.Fatalf("it is off: %v, asked %d times", err, len(asked))
	}
	h.now = h.now.Add(time.Minute)
	h.ctx = auth.WithPrincipal(t.Context(), &auth.Principal{UserID: h.user, Role: auth.RoleOwner, Name: "Ada"})
	uses := func(u *aiv1.AiUses) {
		t.Helper()
		if _, err := h.svc.SetAiUses(h.ctx, &aiv1.SetAiUsesRequest{Uses: u, Contract: true, PrivacyNotice: true}); err != nil {
			t.Fatal(err)
		}
	}
	uses(&aiv1.AiUses{AtDesk: true, FirstLook: true, OwnShare: dollar})
	h.now = h.now.Add(time.Minute)
	of, stranger, ours := begin("T-2", "customer", &h.bikes), begin("T-3", "customer", nil), begin("T-4", "staff", &h.bikes)
	closed := begin("T-5", "customer", &h.bikes)
	h.exec("UPDATE tickets SET state = 'closed' WHERE id = $1", closed)
	// Turning something else on does not begin anew.
	h.now = h.now.Add(time.Minute)
	uses(&aiv1.AiUses{AtDesk: true, FirstLook: true, ShopNames: true, OwnShare: dollar})
	if err := h.firstLooks(); err != nil || len(asked) != 2 {
		t.Fatalf("%v, asked %d times", err, len(asked))
	}
	if line, topic, urgent, _ := h.lookOf(of); line != "Bert Baker has a slow shop." || topic != "billing" || urgent != "right now" {
		t.Errorf("the line: %q, %q, %q", line, topic, urgent)
	}
	for _, id := range []uuid.UUID{early, ours, closed} {
		if line, _, _, tries := h.lookOf(id); tries != 0 {
			t.Errorf("looked at %s: %q", id, line)
		}
	}
	if line, _, _, _ := h.lookOf(stranger); line == "" {
		t.Error("the stranger's has no line")
	}
	if r := asked[0]; len(r.Tools) != 0 || strings.Contains(r.Messages[0].Question, "Bert") || h.looked != nil {
		t.Errorf("the model got %d tools, and reads %s", len(r.Tools), r.Messages[0].Question)
	}
	if err := h.firstLooks(); err != nil || len(asked) != 2 {
		t.Errorf("again: %v, asked %d times", err, len(asked))
	}
	l, err := h.svc.ListQuestions(h.ctx, &aiv1.ListQuestionsRequest{})
	if q := l.GetQuestions()[0]; err != nil || !q.GetByItself() || q.GetKind() != aiv1.QuestionKind_QUESTION_KIND_FIRST_LOOK || q.GetTicketNumber() == "" {
		t.Errorf("the record: %v, %v", l, err)
	}

	// What cannot be read is tried three times, with some time between.
	said = "Sorry, I cannot."
	bad := begin("T-6", "customer", &h.bikes)
	for i, wait := range []time.Duration{0, 0, lookAgain + time.Second, lookAgain + time.Second, lookAgain + time.Second, lookAgain + time.Second} {
		h.now = h.now.Add(wait)
		if err := h.firstLooks(); err != nil {
			t.Fatal(err)
		}
		if _, _, _, tries := h.lookOf(bad); tries != []int{1, 1, 2, 3, 3, 3}[i] {
			t.Errorf("after %d rounds, tried %d times", i+1, tries)
		}
	}

	// Without money it is nobody's fault, and it waits. After a day nobody needs the line any more.
	said = `{"line": "x", "language": "en", "topic": "other", "urgent": ""}`
	late := begin("T-7", "customer", &h.bikes)
	h.exec("UPDATE ai_settings SET own_share = 0")
	if err := h.firstLooks(); !isExhausted(err) {
		t.Errorf("without money: %v", err)
	}
	if _, _, _, tries := h.lookOf(late); tries != 0 {
		t.Errorf("without money, tried %d times", tries)
	}
	h.exec("UPDATE ai_settings SET own_share = 1000000")
	h.now = h.now.Add(lookBack + time.Minute)
	n := len(asked)
	if err := h.firstLooks(); err != nil || len(asked) != n {
		t.Errorf("after a day: %v, asked %d times", err, len(asked)-n)
	}
	// Another provider gets none.
	begin("T-8", "customer", &h.bikes)
	h.provider = &setupv1.AISettings{Provider: setupv1.AiProvider_AI_PROVIDER_OPENAI}
	if err := h.firstLooks(); err != nil || len(asked) != n {
		t.Errorf("with another provider: %v, asked %d times", err, len(asked)-n)
	}
	h.exec("UPDATE ai_settings SET provider = $1", int32(setupv1.AiProvider_AI_PROVIDER_OPENAI))
	if a := h.ai(); !a.GetReady() {
		t.Fatalf("the other provider is not ready: %v", a)
	}
	if err := h.firstLooks(); err != nil || len(asked) != n {
		t.Errorf("with a model of another provider, and nobody confirmed: %v, asked %d times", err, len(asked)-n)
	}
}

func TestSummary(t *testing.T) {
	h := newDesk(t)
	id := h.ticket("T-1", &h.bikes)
	h.exec("INSERT INTO ticket_people (ticket_id, user_id) VALUES ($1, $2)", id, h.bert)
	read := func() *aiv1.TicketSummary {
		t.Helper()
		r, err := h.svc.ReadTicketSummary(h.ctx, &aiv1.ReadTicketSummaryRequest{TicketId: id.String()})
		if err != nil {
			t.Fatal(err)
		}
		return r.GetSummary()
	}
	sum := func() (*aiv1.TicketSummary, error) {
		r, err := h.svc.SumTicketUp(h.ctx, &aiv1.SumTicketUpRequest{TicketId: id.String()})
		return r.GetSummary(), err
	}
	if _, err := sum(); !isCode(err, connect.CodeFailedPrecondition) {
		t.Errorf("an empty ticket: %v", err)
	}
	h.says(id, "customer", "Bert Baker", "It is slow")
	h.says(id, "note", "Ada", "the unspoken note")
	h.says(id, "staff", "Ada", "We look")
	if read() != nil {
		t.Error("there is a summary before there is one")
	}
	h.reply = func(context.Context, llm.Request, func(string)) (*llm.Reply, error) {
		return &llm.Reply{Text: `{"asked": "[person-1] wants\na fast shop.", "done": ["The host looks.", " "], "open": []}`, Stop: llm.Done}, nil
	}
	got, err := sum()
	if err != nil || got.GetAsked() != "Bert Baker wants a fast shop." || len(got.GetDone()) != 1 || len(got.GetOpen()) != 0 {
		t.Errorf("%v, %v", got, err)
	}
	if q := h.harness.asked[0].Messages[0].Question; strings.Contains(q, "unspoken") || strings.Contains(q, "Bert") || !strings.Contains(q, "We look") {
		t.Errorf("the model reads %s", q)
	}
	if kept := read(); kept.GetAsked() != got.GetAsked() || !kept.GetAt().AsTime().Equal(h.now) {
		t.Errorf("kept: %v", kept)
	}
	// A note does not make it old, and a message does.
	h.says(id, "note", "Ada", "another note")
	if read() == nil {
		t.Error("a note made it old")
	}
	h.says(id, "customer", "Bert Baker", "And?")
	if s := read(); s != nil {
		t.Errorf("an old one: %v", s)
	}
	h.exec("UPDATE ai_settings SET at_desk = false")
	if _, err := sum(); !isCode(err, connect.CodeFailedPrecondition) || read() != nil {
		t.Errorf("turned off: %v", err)
	}
}

// TestHelpPageOfAnswer: nobody is on a page for everybody, whatever the settings say.
func TestHelpPageOfAnswer(t *testing.T) {
	h := newDesk(t)
	h.exec("UPDATE ai_settings SET send_people = true")
	id := h.ticket("T-1", &h.bikes)
	h.says(id, "customer", "Bert Baker", "I am Bert, bert@example.com. It is slow")
	h.says(id, "staff", "Ada Lovelace", "Bert, turn the cache on")
	h.says(id, "customer", "Bert Baker", "What came later")
	message := func(body string) string {
		t.Helper()
		return h.id("SELECT id FROM ticket_messages WHERE body = $1", body).String()
	}
	h.reply = func(context.Context, llm.Request, func(string)) (*llm.Reply, error) {
		return &llm.Reply{Text: `{"title": "A slow\nsite", "subject": "nonsense", "text": "## Why\r\n\r\nAsk [person-2] at [email-1]."}`, Stop: llm.Done}, nil
	}
	page := func(ctx context.Context, message, language string) (*aiv1.DraftHelpPageResponse, error) {
		return h.svc.DraftHelpPage(ctx, &aiv1.DraftHelpPageRequest{TicketId: id.String(), MessageId: message, Language: language})
	}
	got, err := page(h.ctx, message("Bert, turn the cache on"), "de")
	if err != nil || got.GetTitle() != "A slow site" || got.GetSubject() != answersv1.PageSubject_PAGE_SUBJECT_OTHER || got.GetText() != "## Why\n\nAsk [person-2] at [email-1]." {
		t.Errorf("%v, %v", got, err)
	}
	q := h.harness.asked[0].Messages[0].Question
	for _, bad := range []string{"Bert", "bert@", "Lovelace", "came later"} {
		if strings.Contains(q, bad) {
			t.Errorf("the model reads %q in %s", bad, q)
		}
	}
	if !strings.Contains(q, "turn the cache on") || !strings.Contains(q, "in German") {
		t.Errorf("the model reads %s", q)
	}
	if _, err := page(h.ctx, message("What came later"), "en"); !isCode(err, connect.CodeNotFound) {
		t.Errorf("of what a customer wrote: %v", err)
	}
	if _, err := page(h.ctx, message("Bert, turn the cache on"), "fr"); !isCode(err, connect.CodeInvalidArgument) {
		t.Errorf("in French: %v", err)
	}
	if _, err := page(auth.WithPrincipal(t.Context(), &auth.Principal{UserID: h.user, Role: "writer"}), message("Bert, turn the cache on"), "en"); !isCode(err, connect.CodePermissionDenied) {
		t.Errorf("for whoever reads no tickets: %v", err)
	}
}
