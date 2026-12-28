// SPDX-License-Identifier: AGPL-3.0-only

package ai

import (
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect/v2"

	aiv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/ai/v1"
	setupv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/setup/v1"
	"github.com/yacineoualid/innkeeper/internal/ai/llm"
)

func TestNames(t *testing.T) {
	h := newHarness(t)
	h.ready(10 * dollar)
	h.says(`Here: {"names": ["tulpenwelt", "blumen24"]}`, llm.Usage{In: 1000, Out: 100})
	finds := func() bool {
		t.Helper()
		on, err := h.svc.FindsNames(t.Context(), h.st.Queries())
		if err != nil {
			t.Fatal(err)
		}
		return on
	}
	if finds() {
		t.Error("it is on at first")
	}
	if _, err := h.svc.Names(t.Context(), "tulips", "de", 25); err == nil || len(h.asked) != 0 {
		t.Errorf("turned off: %v, asked %d times", err, len(h.asked))
	}
	h.exec("UPDATE ai_settings SET shop_names = true")
	if !finds() {
		t.Error("it is not on")
	}
	got, err := h.svc.Names(t.Context(), "tulips from Holland", "de", 25)
	if err != nil || !slices.Equal(got, []string{"tulpenwelt", "blumen24"}) {
		t.Errorf("%q, %v", got, err)
	}
	if q := h.asked[0].Messages[0].Question; !strings.Contains(q, "tulips from Holland") || !strings.Contains(q, "25 names") || len(h.asked[0].Tools) != 0 {
		t.Errorf("asked %q", q)
	}
	// What a visitor said is nowhere, and what it cost is.
	l, err := h.svc.ListQuestions(h.ctx, &aiv1.ListQuestionsRequest{})
	if err != nil || len(l.GetQuestions()) != 1 {
		t.Fatalf("%v, %v", l, err)
	}
	q := l.GetQuestions()[0]
	if q.GetKind() != aiv1.QuestionKind_QUESTION_KIND_NAMES || !q.GetByItself() || q.GetCost() != 6000 || q.GetState() != aiv1.QuestionState_QUESTION_STATE_ANSWERED {
		t.Errorf("the record: %v", q)
	}
	var there int
	if err := h.st.Pool().QueryRow(t.Context(), "SELECT count(*) FROM ai_questions q WHERE q::text ~* 'tulips|holland|tulpenwelt'").Scan(&there); err != nil || there != 0 {
		t.Errorf("%d have words of it, %v", there, err)
	}
	h.says("Tulips are nice.", llm.Usage{In: 1000, Out: 100})
	if _, err := h.svc.Names(t.Context(), "tulips", "de", 25); !isCode(err, connect.CodeUnavailable) {
		t.Errorf("no names: %v", err)
	}
	// It has its share, and is not offered once that is used up.
	h.exec("UPDATE ai_settings SET own_share = 12000")
	if finds() {
		t.Error("it is offered with nothing left of its share")
	}
	h.exec("UPDATE ai_settings SET own_share = 1000000, monthly_budget = 12000")
	if finds() {
		t.Error("it is offered with nothing left of the budget")
	}
	h.exec("UPDATE ai_settings SET monthly_budget = 1000000")
	h.provider = &setupv1.AISettings{Provider: setupv1.AiProvider_AI_PROVIDER_OPENAI}
	if finds() {
		t.Error("it is offered without a model")
	}
	h.provider = &setupv1.AISettings{Provider: setupv1.AiProvider_AI_PROVIDER_OPENAI_COMPATIBLE, BaseUrl: "http://localhost:1/v1"}
	h.exec("UPDATE ai_settings SET provider = $1, base_url = 'http://localhost:1/v1', monthly_budget = 0, own_share = 0", int32(h.provider.GetProvider()))
	if !finds() {
		t.Error("a model of one's own costs nothing, and is not offered")
	}
}
