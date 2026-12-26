// SPDX-License-Identifier: AGPL-3.0-only

package ai

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"

	aiv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/ai/v1"
	setupv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/setup/v1"
	"github.com/yacineoualid/innkeeper/internal/ai/llm"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
	"github.com/yacineoualid/innkeeper/internal/store/storetest"
)

// harness is an installation with a made-up provider, which says what a test wants.
type harness struct {
	*testing.T
	st   *store.Store
	svc  *Service
	now  time.Time
	ctx  context.Context
	user uuid.UUID

	provider *setupv1.AISettings
	key      string
	from     []llm.Config

	mu     sync.Mutex
	asked  []llm.Request
	reply  func(ctx context.Context, r llm.Request, text func(string)) (*llm.Reply, error)
	models []llm.Model
}

func (h *harness) Models(context.Context) ([]llm.Model, error) {
	if h.models == nil {
		return nil, &llm.Error{Reason: llm.BadKey}
	}
	return h.models, nil
}

func (h *harness) Ask(ctx context.Context, r llm.Request, text func(string)) (*llm.Reply, error) {
	h.mu.Lock()
	r.Messages = slices.Clone(r.Messages)
	h.asked = append(h.asked, r)
	h.mu.Unlock()
	return h.reply(ctx, r, text)
}

func newHarness(t *testing.T) *harness {
	h := &harness{
		T: t, st: storetest.New(t), now: time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC),
		provider: &setupv1.AISettings{Provider: setupv1.AiProvider_AI_PROVIDER_MISTRAL}, key: "the-provider's-key", models: []llm.Model{{ID: "large", Name: "Large"}, {ID: "small"}},
	}
	h.says("Hello.", llm.Usage{In: 1000, Out: 100})
	svc, err := New(h.st, Config{
		Now:     func() time.Time { return h.now },
		Answers: func(context.Context, *db.Queries) (*setupv1.AISettings, string, error) { return h.provider, h.key, nil },
		Provider: func(c llm.Config) (llm.Provider, error) {
			h.from = append(h.from, c)
			return h, nil
		},
	}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	h.svc = svc
	h.user, h.ctx = h.person("ada@example.com", "Ada")
	return h
}

func (h *harness) person(email, name string) (uuid.UUID, context.Context) {
	h.Helper()
	var id uuid.UUID
	if err := h.st.Pool().QueryRow(h.Context(), "INSERT INTO users (email, name, webauthn_handle, created_at) VALUES ($1, $2, $3, now()) RETURNING id", email, name, []byte(email)).Scan(&id); err != nil {
		h.Fatal(err)
	}
	return id, auth.WithPrincipal(h.Context(), &auth.Principal{UserID: id, Role: auth.RoleOwner})
}

func (h *harness) says(text string, u llm.Usage) {
	h.reply = func(_ context.Context, _ llm.Request, to func(string)) (*llm.Reply, error) {
		to(text)
		return &llm.Reply{Text: text, Stop: llm.Done, Usage: u}, nil
	}
}

// ready chooses a model at $4 and $20.
func (h *harness) ready(budget int64) {
	h.Helper()
	if _, err := h.svc.SetAi(h.ctx, &aiv1.SetAiRequest{Model: "large", Settings: &aiv1.AiSettings{InputPrice: 4 * dollar, OutputPrice: 20 * dollar, MonthlyBudget: budget}}); err != nil {
		h.Fatal(err)
	}
}

func (h *harness) ai() *aiv1.Ai {
	h.Helper()
	r, err := h.svc.GetAi(h.ctx, &aiv1.GetAiRequest{})
	if err != nil {
		h.Fatal(err)
	}
	return r.GetAi()
}

func isCode(err error, want connect.Code) bool {
	var ce *connect.Error
	return errors.As(err, &ce) && ce.Code() == want
}

func TestSettings(t *testing.T) {
	h := newHarness(t)
	h.provider = &setupv1.AISettings{Provider: setupv1.AiProvider_AI_PROVIDER_NONE}
	price := &aiv1.AiSettings{InputPrice: 4 * dollar, OutputPrice: 20 * dollar, MonthlyBudget: 5 * dollar}
	if a := h.ai(); a.GetReady() || a.GetMissing() == "" || a.GetSettings().GetMonthlyBudget() != 10*dollar || a.GetSettings().GetSendPeople() {
		t.Errorf("without a provider: %v", a)
	}
	for _, f := range []func() error{
		func() error {
			_, err := h.svc.SetAi(h.ctx, &aiv1.SetAiRequest{Model: "large", Settings: price})
			return err
		},
		func() error { _, err := h.svc.ListModels(h.ctx, &aiv1.ListModelsRequest{}); return err },
		func() error { _, err := h.svc.TryAi(h.ctx, &aiv1.TryAiRequest{}); return err },
	} {
		if err := f(); !isCode(err, connect.CodeFailedPrecondition) {
			t.Errorf("without a provider: %v", err)
		}
	}
	h.provider, h.key = &setupv1.AISettings{Provider: setupv1.AiProvider_AI_PROVIDER_ANTHROPIC}, ""
	if a := h.ai(); a.GetReady() || !strings.Contains(a.GetMissing(), "key") {
		t.Errorf("without a key: %v", a)
	}
	h.key = "k-123456"
	if a := h.ai(); a.GetReady() || !strings.Contains(a.GetMissing(), "model") {
		t.Errorf("without a model: %v", a)
	}
	if r, err := h.svc.ListModels(h.ctx, &aiv1.ListModelsRequest{}); err != nil || len(r.GetModels()) != 2 || r.GetModels()[0].GetName() != "Large" || r.GetModels()[1].GetName() != "small" {
		t.Errorf("models: %v, %v", r, err)
	}
	for what, req := range map[string]*aiv1.SetAiRequest{
		"no model":        {Settings: price},
		"an unknown one":  {Model: "huge", Settings: price},
		"no price":        {Model: "large", Settings: &aiv1.AiSettings{MonthlyBudget: dollar}},
		"half a price":    {Model: "large", Settings: &aiv1.AiSettings{InputPrice: 1, MonthlyBudget: dollar}},
		"below nothing":   {Model: "large", Settings: &aiv1.AiSettings{InputPrice: -1, OutputPrice: 1}},
		"a slip":          {Model: "large", Settings: &aiv1.AiSettings{InputPrice: 4000 * dollar, OutputPrice: 1}},
		"too much budget": {Model: "large", Settings: &aiv1.AiSettings{InputPrice: 1, OutputPrice: 1, MonthlyBudget: most + 1}},
		"no settings":     {Model: "large"},
	} {
		if _, err := h.svc.SetAi(h.ctx, req); !isCode(err, connect.CodeInvalidArgument) {
			t.Errorf("%s: %v", what, err)
		}
	}
	r, err := h.svc.SetAi(h.ctx, &aiv1.SetAiRequest{Model: "large", Settings: price})
	if err != nil || !r.GetAi().GetReady() || r.GetAi().GetModel() != "large" || r.GetAi().GetSettings().GetOutputPrice() != 20*dollar {
		t.Errorf("chosen: %v, %v", r, err)
	}
	var details string
	if err := h.st.Pool().QueryRow(t.Context(), "SELECT details::text FROM audit_events WHERE action = 'ai.changed'").Scan(&details); err != nil || !strings.Contains(details, `$5.00`) || !strings.Contains(details, "hidden") {
		t.Errorf("the audit log has %q, %v", details, err)
	}
	// Another provider has other models, and other prices.
	h.provider = &setupv1.AISettings{Provider: setupv1.AiProvider_AI_PROVIDER_OPENAI}
	if a := h.ai(); a.GetReady() || a.GetModel() != "" || a.GetSettings().GetInputPrice() != 0 || a.GetSettings().GetMonthlyBudget() != 5*dollar {
		t.Errorf("with another provider: %v", a)
	}
	// A model of one's own costs nothing, and needs no key.
	h.provider, h.key = &setupv1.AISettings{Provider: setupv1.AiProvider_AI_PROVIDER_OPENAI_COMPATIBLE, BaseUrl: "http://10.0.0.5:11434/v1"}, ""
	if r, err := h.svc.SetAi(h.ctx, &aiv1.SetAiRequest{Model: "small", Settings: &aiv1.AiSettings{}}); err != nil || !r.GetAi().GetReady() {
		t.Errorf("one's own: %v, %v", r, err)
	}
	if last := h.from[len(h.from)-1]; last != (llm.Config{Kind: llm.Compatible, Base: "http://10.0.0.5:11434/v1"}) {
		t.Errorf("made from %+v", last)
	}
	h.provider = &setupv1.AISettings{Provider: setupv1.AiProvider_AI_PROVIDER_OPENAI_COMPATIBLE, BaseUrl: "http://10.0.0.6:11434/v1"}
	if a := h.ai(); a.GetReady() {
		t.Error("the model of one machine is asked at another one")
	}
	h.models = nil
	if _, err := h.svc.ListModels(h.ctx, &aiv1.ListModelsRequest{}); !isCode(err, connect.CodeUnavailable) || !strings.Contains(err.Error(), "does not accept the key") {
		t.Errorf("the provider refuses: %v", err)
	}
}

func TestWhatLeaves(t *testing.T) {
	h := newHarness(t)
	h.ready(10 * dollar)
	talk, err := h.svc.newTalk(h.ctx)
	if err != nil {
		t.Fatal(err)
	}
	talk.system, talk.tools = "Be brief.", []llm.Tool{{Name: "look", Description: "Looks."}}
	q, err := h.svc.begin(h.ctx, talk, "question", "Who is 203.0.113.9?\nPASSWORD=hunter22")
	if err != nil {
		t.Fatal(err)
	}
	h.reply = func(_ context.Context, _ llm.Request, to func(string)) (*llm.Reply, error) {
		to("Let me see [addr")
		to("ess-1].")
		return &llm.Reply{Text: "Let me see [address-1].", Stop: llm.Calls, Calls: []llm.Call{{ID: "1", Name: "look", Input: json.RawMessage(`{"at":"[address-1]"}`)}}, Usage: llm.Usage{In: 10, Out: 10}}, nil
	}
	var text strings.Builder
	r, err := q.ask(h.ctx, llm.Message{Question: "Who is 203.0.113.9? PASSWORD=hunter22 the-provider's-key"}, nil, func(s string) { text.WriteString(s) })
	if err != nil {
		t.Fatal(err)
	}
	// Whoever asks reads who it is, and a look is for who it is.
	if text.String() != "Let me see 203.0.113.9." || r.Text != text.String() || string(r.Calls[0].Input) != `{"at":"203.0.113.9"}` {
		t.Errorf("they read %q, and it looks for %s", text.String(), r.Calls[0].Input)
	}
	h.says("It is [email-1].", llm.Usage{In: 20, Out: 5})
	r, err = q.ask(h.ctx, llm.Message{Results: []llm.Result{{ID: "1", Text: `{"by":"anna@example.com","from":"203.0.113.9","token":"abcdef\u0000"}`}}}, []string{"The log of shop"}, func(string) {})
	if err != nil || r.Text != "It is anna@example.com." {
		t.Fatalf("%+v, %v", r, err)
	}
	q.end(h.ctx, nil)

	sent := h.asked[1]
	all := sent.System
	for _, m := range sent.Messages {
		all += "\n" + m.Question
		for _, x := range m.Results {
			all += "\n" + x.Text
		}
	}
	for _, bad := range []string{"203.0.113.9", "hunter22", "the-provider's-key", "anna@", "abcdef"} {
		if strings.Contains(all, bad) {
			t.Errorf("%q left: %s", bad, all)
		}
	}
	if len(sent.Messages) != 3 || sent.Messages[0].Question != h.asked[0].Messages[0].Question || !strings.Contains(sent.Messages[0].Question, "Who is [address-1]? PASSWORD=[secret]") {
		t.Errorf("the conversation: %+v", sent.Messages)
	}
	list, err := h.svc.ListQuestions(h.ctx, &aiv1.ListQuestionsRequest{})
	if err != nil || len(list.GetQuestions()) != 1 {
		t.Fatalf("%v, %v", list, err)
	}
	o := list.GetQuestions()[0]
	if o.GetBy() != "Ada" || o.GetAbout() != "Who is [address-1]? PASSWORD=[secret]" || o.GetRounds() != 2 || o.GetTokensRead() != 30 || o.GetTokensWritten() != 15 || o.GetState() != aiv1.QuestionState_QUESTION_STATE_ANSWERED || o.GetCost() != 40+200+80+100 {
		t.Errorf("the record: %v", o)
	}
	read, err := h.svc.ReadQuestion(h.ctx, &aiv1.ReadQuestionRequest{Id: o.GetId()})
	if err != nil {
		t.Fatal(err)
	}
	var kinds []string
	for _, e := range read.GetExchange() {
		kinds = append(kinds, strings.TrimPrefix(e.GetKind().String(), "KIND_"))
		if strings.Contains(e.GetText(), "203.0") || strings.Contains(e.GetText(), "hunter") {
			t.Errorf("the record has %q", e.GetText())
		}
	}
	if got := strings.Join(kinds, " "); got != "BEGINNING QUESTION ANSWER LOOK SEEN ANSWER" || read.GetExchange()[4].GetTitle() != "The log of shop" || !strings.Contains(read.GetExchange()[0].GetText(), "look: Looks.") {
		t.Errorf("the record: %s, %v", got, read.GetExchange())
	}
	if _, err := h.svc.ReadQuestion(h.ctx, &aiv1.ReadQuestionRequest{Id: uuid.NewString()}); !isCode(err, connect.CodeNotFound) {
		t.Errorf("a question that nobody asked: %v", err)
	}
}

func TestBudget(t *testing.T) {
	h := newHarness(t)
	h.ready(dollar) // a try puts $0.32 aside for what it may write
	r, err := h.svc.TryAi(h.ctx, &aiv1.TryAiRequest{})
	if err != nil || r.GetAnswer() != "Hello." || r.GetCost() != 1000*4+100*20 || h.ai().GetSpent() != 6000 {
		t.Fatalf("%v, %v; spent: %d", r, err, h.ai().GetSpent())
	}
	if h.asked[0].MaxTokens != longestAnswer {
		t.Errorf("at most %d tokens", h.asked[0].MaxTokens)
	}

	// Many at once: together they may not put aside more than there is.
	var wg sync.WaitGroup
	in, out := make(chan struct{}, 10), make(chan struct{})
	h.reply = func(context.Context, llm.Request, func(string)) (*llm.Reply, error) {
		in <- struct{}{}
		<-out
		return &llm.Reply{Text: "x", Stop: llm.Done, Usage: llm.Usage{In: 1000, Out: 16000}}, nil
	}
	errs := make(chan error, 6)
	for i := range 6 {
		_, ctx := h.person(strings.Repeat("x", i+1)+"@example.com", "X")
		wg.Go(func() { _, err := h.svc.TryAi(ctx, &aiv1.TryAiRequest{}); errs <- err })
	}
	refused := 0
	for range 2 { // four fit, the last of them with a shorter answer or not at all
		if err := <-errs; !isCode(err, connect.CodeResourceExhausted) || !strings.Contains(err.Error(), "budget") {
			t.Errorf("without money: %v", err)
		}
		refused++
	}
	if spent := h.ai().GetSpent(); spent > dollar {
		t.Errorf("%d are put aside, of %d", spent, dollar)
	}
	close(out)
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			refused++
		}
	}
	if len(in) != 6-refused {
		t.Errorf("%d were asked, and %d refused", len(in), refused)
	}
	if spent := h.ai().GetSpent(); spent < 900_000 {
		t.Errorf("spent: %d", spent)
	}

	// The next month begins anew.
	h.now = time.Date(2027, 1, 1, 0, 0, 1, 0, time.UTC)
	if h.ai().GetSpent() != 0 {
		t.Error("the new month begins with a debt")
	}
	// An answer that fails still costs what it took, and one that nobody heard what was sent.
	h.reply = func(context.Context, llm.Request, func(string)) (*llm.Reply, error) {
		return &llm.Reply{Usage: llm.Usage{In: 1000}}, &llm.Error{Reason: llm.Busy}
	}
	if _, err := h.svc.TryAi(h.ctx, &aiv1.TryAiRequest{}); !isCode(err, connect.CodeUnavailable) || h.ai().GetSpent() != 4000 {
		t.Errorf("%v; spent %d", err, h.ai().GetSpent())
	}
	h.reply = func(context.Context, llm.Request, func(string)) (*llm.Reply, error) {
		return nil, &llm.Error{Reason: llm.TooOften}
	}
	if _, err := h.svc.TryAi(h.ctx, &aiv1.TryAiRequest{}); err == nil || h.ai().GetSpent() != 4000 {
		t.Errorf("a refusal: %v; spent %d", err, h.ai().GetSpent())
	}
	ctx, cancel := context.WithCancel(h.ctx)
	h.reply = func(ctx context.Context, _ llm.Request, _ func(string)) (*llm.Reply, error) {
		cancel()
		return nil, ctx.Err()
	}
	if _, err := h.svc.TryAi(ctx, &aiv1.TryAiRequest{}); !isCode(err, connect.CodeCanceled) || h.ai().GetSpent() <= 4000 {
		t.Errorf("nobody waited: %v; spent %d", err, h.ai().GetSpent())
	}
	// A model of one's own has no budget.
	h.provider = &setupv1.AISettings{Provider: setupv1.AiProvider_AI_PROVIDER_OPENAI_COMPATIBLE, BaseUrl: "http://10.0.0.5/v1"}
	if _, err := h.svc.SetAi(h.ctx, &aiv1.SetAiRequest{Model: "large", Settings: &aiv1.AiSettings{}}); err != nil {
		t.Fatal(err)
	}
	h.says("Hi.", llm.Usage{In: 1e6, Out: 1e6})
	if r, err := h.svc.TryAi(h.ctx, &aiv1.TryAiRequest{}); err != nil || r.GetCost() != 0 {
		t.Errorf("one's own: %v, %v", r, err)
	}
}

func TestPrice(t *testing.T) {
	k := &talk{set: db.AiSetting{InputPrice: 4 * dollar, OutputPrice: 20 * dollar}}
	for _, x := range []struct {
		u    llm.Usage
		want int64
	}{{llm.Usage{}, 0}, {llm.Usage{In: 1}, 4}, {llm.Usage{In: 1e6, Out: 1e6}, 24 * dollar}, {llm.Usage{CacheRead: 1e6}, 400_000}, {llm.Usage{CacheWrite: 1e6}, 5 * dollar}} {
		if got := k.price(x.u); got != x.want {
			t.Errorf("%+v costs %d, want %d", x.u, got, x.want)
		}
	}
	for n, want := range map[int64]string{0: "$0.00", 5: "less than $0.01", 4_200_000: "$4.20", 12_345_678: "$12.34"} {
		if got := Dollars(n); got != want {
			t.Errorf("%d is %s, want %s", n, got, want)
		}
	}
}

func TestHowItEnds(t *testing.T) {
	h := newHarness(t)
	h.ready(100 * dollar)
	talk, err := h.svc.newTalk(h.ctx)
	if err != nil {
		t.Fatal(err)
	}
	ask := func(stop llm.Stop) error {
		q, err := h.svc.begin(h.ctx, talk, "question", "?")
		if err != nil {
			t.Fatal(err)
		}
		h.reply = func(context.Context, llm.Request, func(string)) (*llm.Reply, error) {
			return &llm.Reply{Stop: stop}, nil
		}
		r, err := q.ask(h.ctx, llm.Message{Question: "?"}, nil, func(string) {})
		if err == nil {
			err = stopped(r)
		}
		q.end(h.ctx, err)
		return err
	}
	if err := ask(llm.Done); err != nil || len(talk.messages) != 2 {
		t.Fatalf("%v, %d messages", err, len(talk.messages))
	}
	for _, stop := range []llm.Stop{llm.CutOff, llm.Refused, llm.Broken} {
		// The conversation goes on from where it was good.
		if err := ask(stop); !isCode(err, connect.CodeUnavailable) || len(talk.messages) != 2 {
			t.Errorf("%v: %v, %d messages", stop, err, len(talk.messages))
		}
	}
	// Two questions of one person, and no third.
	var open []*question
	for range atOnce {
		q, err := h.svc.begin(h.ctx, talk, "question", strings.Repeat("ä", 300))
		if err != nil {
			t.Fatal(err)
		}
		open = append(open, q)
	}
	if _, err := h.svc.begin(h.ctx, talk, "question", "?"); !isCode(err, connect.CodeResourceExhausted) {
		t.Errorf("a third question: %v", err)
	}
	open[0].end(h.ctx, nil)
	if _, err := h.svc.begin(h.ctx, talk, "question", "?"); err != nil {
		t.Error(err)
	}

	// After a restart, nothing is open, and what is old is forgotten.
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	h.exec("UPDATE ai_questions SET at = at - interval '91 days' WHERE state = 'answered'")
	go func() { h.svc.Run(ctx); close(done) }()
	for range 100 {
		var opened, old int
		if err := h.st.Pool().QueryRow(t.Context(), "SELECT count(*) FILTER (WHERE state = 'open'), count(*) FILTER (WHERE state = 'answered') FROM ai_questions").Scan(&opened, &old); err != nil {
			t.Fatal(err)
		}
		if opened+old == 0 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	cancel()
	<-done
	list, err := h.svc.ListQuestions(h.ctx, &aiv1.ListQuestionsRequest{})
	if err != nil || len(list.GetQuestions()) != 5 {
		t.Fatalf("%d questions, %v", len(list.GetQuestions()), err)
	}
	for _, q := range list.GetQuestions() {
		if q.GetState() != aiv1.QuestionState_QUESTION_STATE_FAILED || q.GetProblem() == "" {
			t.Errorf("after a restart: %v", q)
		}
	}

	// Pages.
	h.exec("INSERT INTO ai_questions (id, conversation_id, kind, at, provider, model) SELECT gen_random_uuid(), gen_random_uuid(), 'try', now(), 1, 'x' FROM generate_series(1, 60)")
	first, err := h.svc.ListQuestions(h.ctx, &aiv1.ListQuestionsRequest{})
	if err != nil || len(first.GetQuestions()) != perPage || !first.GetMore() {
		t.Fatalf("%d, %v, %v", len(first.GetQuestions()), first.GetMore(), err)
	}
	second, err := h.svc.ListQuestions(h.ctx, &aiv1.ListQuestionsRequest{BeforeId: first.GetQuestions()[perPage-1].GetId()})
	if err != nil || len(second.GetQuestions()) != 15 || second.GetMore() {
		t.Errorf("%d, %v, %v", len(second.GetQuestions()), second.GetMore(), err)
	}
}

func (h *harness) exec(sql string, args ...any) {
	h.Helper()
	if _, err := h.st.Pool().Exec(h.Context(), sql, args...); err != nil {
		h.Fatal(err)
	}
}
