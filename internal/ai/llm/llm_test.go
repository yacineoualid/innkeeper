// SPDX-License-Identifier: AGPL-3.0-only

package llm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"
)

// maker is a provider that says what a test wants, and remembers what it was asked.
type maker struct {
	t *testing.T
	*httptest.Server
	models string
	// answers are for the requests in turn: a status, and a body.
	answers []answer
	asked   []map[string]any
	headers []http.Header
}

type answer struct {
	status int
	body   string
}

func newMaker(t *testing.T, models string, answers ...answer) *maker {
	t.Helper()
	m := &maker{t: t, models: models, answers: answers}
	m.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			w.Header().Set("Content-Type", "application/json")
			if m.models == "" {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = io.WriteString(w, `{"error": {"type": "authentication_error", "message": "invalid key"}}`)
				return
			}
			_, _ = io.WriteString(w, m.models)
			return
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		m.asked, m.headers = append(m.asked, body), append(m.headers, r.Header.Clone())
		if len(m.asked) > len(m.answers) {
			w.WriteHeader(http.StatusTeapot)
			return
		}
		a := m.answers[len(m.asked)-1]
		if a.status != http.StatusOK {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(a.status)
		} else {
			w.Header().Set("Content-Type", "text/event-stream")
		}
		_, _ = io.WriteString(w, a.body)
	}))
	t.Cleanup(m.Close)
	return m
}

func (m *maker) provider(kind Kind) Provider {
	m.t.Helper()
	p, err := New(Config{Kind: kind, Key: "the-key", Base: m.URL})
	if err != nil {
		m.t.Fatal(err)
	}
	return p
}

// events writes what Claude's interface sends: each piece is a type and the rest of it.
func events(list ...string) answer {
	var b strings.Builder
	for _, e := range list {
		kind, rest, _ := strings.Cut(e, " ")
		if rest != "" {
			rest = "," + rest
		}
		fmt.Fprintf(&b, "event: %s\ndata: {\"type\":%q%s}\n\n", kind, kind, rest)
	}
	return answer{http.StatusOK, b.String()}
}

func begin(usage string) string {
	return `message_start "message":{"id":"m1","type":"message","role":"assistant","model":"claude-x","content":[],"stop_reason":null,"stop_sequence":null,"usage":` + usage + `}`
}

func block(i int, start string, deltas ...string) []string {
	out := []string{fmt.Sprintf(`content_block_start "index":%d,"content_block":%s`, i, start)}
	for _, d := range deltas {
		out = append(out, fmt.Sprintf(`content_block_delta "index":%d,"delta":%s`, i, d))
	}
	return append(out, fmt.Sprintf(`content_block_stop "index":%d`, i))
}

func end(reason, usage string) []string {
	return []string{fmt.Sprintf(`message_delta "delta":{"stop_reason":%q,"stop_sequence":null},"usage":%s`, reason, usage), "message_stop"}
}

const (
	claudeModel = `{"id":"claude-x","type":"model","display_name":"Claude X","created_at":"2026-12-01T00:00:00Z","lifecycle":"active","max_input_tokens":1000000,"max_tokens":128000,
		"capabilities":{"effort":{"supported":true},"structured_outputs":{"supported":true},"thinking":{"supported":true,"types":{"adaptive":{"supported":true}}}}}`
	oldModel = `{"id":"claude-old","type":"model","display_name":"Claude Old","created_at":"2025-01-01T00:00:00Z","lifecycle":"deprecated","max_tokens":4096,"capabilities":{}}`
	gone     = `{"id":"claude-gone","type":"model","display_name":"Gone","created_at":"2023-01-01T00:00:00Z","lifecycle":"retired","capabilities":{}}`
)

var tools = []Tool{{Name: "look", Description: "Looks.", Fields: map[string]any{"id": map[string]any{"type": "string"}}, Required: []string{"id"}}, {Name: "list", Description: "Lists."}}

func TestClaude(t *testing.T) {
	first := slices.Concat([]string{begin(`{"input_tokens":100,"cache_creation_input_tokens":50,"cache_read_input_tokens":7,"output_tokens":1}`)},
		block(0, `{"type":"thinking","thinking":"","signature":""}`, `{"type":"signature_delta","signature":"c2ln"}`),
		block(1, `{"type":"text","text":""}`, `{"type":"text_delta","text":"Let me "}`, `{"type":"text_delta","text":"look."}`),
		block(2, `{"type":"tool_use","id":"t1","name":"look","input":{}}`, `{"type":"input_json_delta","partial_json":"{\"id\":"}`, `{"type":"input_json_delta","partial_json":"\"a\"}"}`),
		end("tool_use", `{"output_tokens":40}`))
	second := slices.Concat([]string{begin(`{"input_tokens":10,"output_tokens":1}`)}, block(0, `{"type":"text","text":""}`, `{"type":"text_delta","text":"All is well."}`), end("end_turn", `{"output_tokens":5}`))
	m := newMaker(t, claudeModel, events(first...), events(second...))
	p := m.provider(Anthropic)
	var text strings.Builder
	write := func(s string) { text.WriteString(s) }
	r := Request{Model: "claude-x", System: "Be brief.", Tools: tools, MaxTokens: 16000, Messages: []Message{{Question: "How is a?"}}}
	got, err := p.Ask(t.Context(), r, write)
	if err != nil {
		t.Fatal(err)
	}
	if got.Text != "Let me look." || text.String() != got.Text || got.Stop != Calls || len(got.Calls) != 1 || got.Calls[0].ID != "t1" || got.Calls[0].Name != "look" || string(got.Calls[0].Input) != `{"id":"a"}` {
		t.Errorf("the first reply: %+v, written %q", got, text.String())
	}
	if want := (Usage{In: 100, CacheWrite: 50, CacheRead: 7, Out: 40}); got.Usage != want {
		t.Errorf("it took %+v, want %+v", got.Usage, want)
	}
	r.Messages = append(r.Messages, Message{Reply: got}, Message{Results: []Result{{ID: "t1", Text: "well"}}})
	if got, err = p.Ask(t.Context(), r, write); err != nil || got.Text != "All is well." || got.Stop != Done || len(got.Calls) != 0 {
		t.Errorf("the second reply: %+v, %v", got, err)
	}
	// The first request is the beginning of the second one, thoughts and all.
	a, b := m.asked[0], m.asked[1]
	for _, k := range []string{"system", "tools", "model", "max_tokens", "thinking", "output_config", "cache_control", "fallbacks"} {
		if x, y := js(a[k]), js(b[k]); x != y || x == "null" {
			t.Errorf("%s: %s, then %s", k, x, y)
		}
	}
	messages := b["messages"].([]any)
	if len(messages) != 3 || js(messages[0]) != js(a["messages"].([]any)[0]) {
		t.Errorf("the second request: %s", js(messages))
	}
	reply := js(messages[1])
	for _, want := range []string{`"role":"assistant"`, `"signature":"c2ln"`, `"type":"thinking"`, `"text":"Let me look."`, `"input":{"id":"a"}`} {
		if !strings.Contains(reply, want) {
			t.Errorf("the reply that goes back lacks %s: %s", want, reply)
		}
	}
	if res := js(messages[2]); !strings.Contains(res, `"tool_use_id":"t1"`) || !strings.Contains(res, `"text":"well"`) {
		t.Errorf("the result: %s", res)
	}
	if h := m.headers[0]; h.Get("Authorization") != "Bearer the-key" || h.Get("Anthropic-Beta") == "" {
		t.Errorf("headers: %v", h)
	}
	if o := js(a["output_config"]); o != `{"effort":"medium"}` {
		t.Errorf("effort: %s", o)
	}
}

func js(v any) string { b, _ := json.Marshal(v); return string(b) }

func TestClaudeOlderModel(t *testing.T) {
	done := events(slices.Concat([]string{begin(`{"input_tokens":1,"output_tokens":1}`)}, block(0, `{"type":"text","text":""}`, `{"type":"text_delta","text":"Hm."}`), block(1, `{"type":"text","text":""}`, `{"type":"text_delta","text":"{}"}`), end("end_turn", `{"output_tokens":2}`))...)
	refused := answer{http.StatusBadRequest, `{"type":"error","error":{"type":"invalid_request_error","message":"fallbacks: not for this model"}}`}
	m := newMaker(t, oldModel, refused, done, done)
	p := m.provider(Anthropic)
	r := Request{Model: "claude-old", System: "x", MaxTokens: 16000, Messages: []Message{{Question: "?"}}, Answer: map[string]any{"type": "object"}}
	for range 2 {
		if got, err := p.Ask(t.Context(), r, func(string) {}); err != nil || got.Text != "{}" {
			t.Fatalf("%+v, %v", got, err)
		}
	}
	if len(m.asked) != 3 || m.asked[0]["fallbacks"] == nil || m.asked[1]["fallbacks"] != nil || m.asked[2]["fallbacks"] != nil {
		t.Errorf("it asked %d times: %s", len(m.asked), js(m.asked))
	}
	for _, k := range []string{"thinking", "output_config"} {
		if m.asked[1][k] != nil {
			t.Errorf("%s for a model that does not know it: %s", k, js(m.asked[1][k]))
		}
	}
	if m.asked[1]["max_tokens"] != float64(4096) {
		t.Errorf("at most %v tokens, and it can write 4096", m.asked[1]["max_tokens"])
	}
}

func TestClaudeStops(t *testing.T) {
	text := block(0, `{"type":"text","text":""}`, `{"type":"text_delta","text":"So"}`)
	call := block(1, `{"type":"tool_use","id":"t1","name":"look","input":{}}`, `{"type":"input_json_delta","partial_json":"{\"id\":\"a\"}"}`)
	for reason, want := range map[string]Stop{"max_tokens": CutOff, "refusal": Refused, "schema_enforcement_failed": Broken, "model_context_window_exceeded": CutOff, "something_new": Broken} {
		m := newMaker(t, claudeModel, events(slices.Concat([]string{begin(`{"input_tokens":1,"output_tokens":1}`)}, text, call, end(reason, `{"output_tokens":2}`))...))
		if got, err := m.provider(Anthropic).Ask(t.Context(), Request{Model: "claude-x", MaxTokens: 10, Messages: []Message{{Question: "?"}}}, func(string) {}); err != nil || got.Stop != want || len(got.Calls) != 0 {
			t.Errorf("%s: %+v, %v", reason, got, err)
		}
	}
	// It breaks off: what was used until then is known.
	m := newMaker(t, claudeModel, events(slices.Concat([]string{begin(`{"input_tokens":900,"output_tokens":1}`)}, text, []string{`error "error":{"type":"overloaded_error","message":"Overloaded"}`})...))
	got, err := m.provider(Anthropic).Ask(t.Context(), Request{Model: "claude-x", MaxTokens: 10, Messages: []Message{{Question: "?"}}}, func(string) {})
	if err == nil || got == nil || got.Usage.In != 900 || got.Usage.Out < 1000 {
		t.Errorf("an answer that breaks off: %+v, %v", got, err)
	}
	// Another model steps in: both are paid, and what the first one thought stays away.
	m = newMaker(t, claudeModel, events(slices.Concat([]string{begin(`{"input_tokens":1,"output_tokens":1}`)},
		block(0, `{"type":"thinking","thinking":"","signature":""}`, `{"type":"signature_delta","signature":"b2xk"}`),
		block(1, `{"type":"text","text":""}`, `{"type":"text_delta","text":"One "}`),
		block(2, `{"type":"fallback","from":{"model":"claude-x"},"to":{"model":"claude-y"}}`),
		block(3, `{"type":"text","text":""}`, `{"type":"text_delta","text":"two."}`),
		end("end_turn", `{"output_tokens":9,"iterations":[{"type":"message","model":"claude-x","input_tokens":100,"output_tokens":20},{"type":"fallback_message","model":"claude-y","input_tokens":100,"output_tokens":9}]}`))...))
	got, err = m.provider(Anthropic).Ask(t.Context(), Request{Model: "claude-x", MaxTokens: 10, Messages: []Message{{Question: "?"}}}, func(string) {})
	if err != nil || got.Text != "One two." || got.Usage != (Usage{In: 200, Out: 29}) {
		t.Errorf("another model stepped in: %+v, %v", got, err)
	}
	if back := js(got.raw); strings.Contains(back, "b2xk") || !strings.Contains(back, `"fallback"`) || !strings.Contains(back, "One ") {
		t.Errorf("what goes back: %s", back)
	}
}

func TestModels(t *testing.T) {
	m := newMaker(t, `{"data":[`+oldModel+`,`+gone+`,`+claudeModel+`],"has_more":false,"first_id":"claude-old","last_id":"claude-x"}`)
	list, err := m.provider(Anthropic).Models(t.Context())
	if err != nil || len(list) != 2 || list[0].ID != "claude-x" || list[0].Name != "Claude X" || list[1].Name != "Claude Old (will be gone soon)" {
		t.Errorf("Claude: %+v, %v", list, err)
	}
	m = newMaker(t, `{"object":"list","data":[{"id":"small","created":1700000000},{"id":"text-embedding-3","created":1900000000},{"id":"large","created":1800000000},{"id":""}]}`)
	list, err = m.provider(OpenAI).Models(t.Context())
	if err != nil || len(list) != 2 || list[0].ID != "large" || list[1].ID != "small" || !list[0].Since.Equal(time.Unix(1800000000, 0)) {
		t.Errorf("OpenAI: %+v, %v", list, err)
	}
	if list, err = m.provider(Compatible).Models(t.Context()); err != nil || len(list) != 3 {
		t.Errorf("one's own: %+v, %v", list, err)
	}
	for _, k := range []Kind{Anthropic, Mistral} {
		var e *Error
		if _, err := newMaker(t, "").provider(k).Models(t.Context()); !errors.As(err, &e) || e.Reason != BadKey || !strings.Contains(err.Error(), "does not accept the key") {
			t.Errorf("%s with a wrong key: %v", k, err)
		}
	}
}

// pieces writes what OpenAI's interface sends.
func pieces(list ...string) answer {
	return answer{http.StatusOK, ": hello\n\ndata: " + strings.Join(list, "\n\ndata: ") + "\n\ndata: [DONE]\n\n"}
}

func TestChat(t *testing.T) {
	m := newMaker(
		t, "",
		pieces(`{"choices":[{"delta":{"role":"assistant","content":"Let me "}}]}`, `{"choices":[{"delta":{"content":"look."}}]}`,
			`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"c1","type":"function","function":{"name":"look","arguments":""},"extra_content":{"google":{"thought_signature":"c2ln"}}}]}}]}`,
			`{"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"{\"id\":"}}]}}]}`, `{"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"\"a\"}"}}]}}]}`,
			`{"choices":[{"delta":{"tool_calls":[{"index":1,"id":"c2","type":"function","function":{"name":"list","arguments":""}}]}}]}`,
			`{"choices":[{"delta":{},"finish_reason":"tool_calls"}]}`, `{"choices":[],"usage":{"prompt_tokens":100,"completion_tokens":40}}`),
		pieces(`{"choices":[{"delta":{"content":"Well."},"finish_reason":"stop"}]}`),
	)
	p := m.provider(OpenAI)
	r := Request{Model: "large", System: "Be brief.", Tools: tools, MaxTokens: 500, Messages: []Message{{Question: "How is a?"}}, Answer: map[string]any{"type": "object"}}
	var text strings.Builder
	got, err := p.Ask(t.Context(), r, func(s string) { text.WriteString(s) })
	if err != nil {
		t.Fatal(err)
	}
	if got.Text != "Let me look." || text.String() != got.Text || got.Stop != Calls || len(got.Calls) != 2 || string(got.Calls[0].Input) != `{"id":"a"}` || got.Calls[1].Name != "list" || string(got.Calls[1].Input) != "{}" || got.Usage != (Usage{In: 100, Out: 40}) {
		t.Errorf("the first reply: %+v", got)
	}
	r.Messages = append(r.Messages, Message{Reply: got}, Message{Results: []Result{{ID: "c1", Text: "well"}, {ID: "c2", Text: "no", Failed: true}}})
	if got, err = p.Ask(t.Context(), r, func(string) {}); err != nil || got.Stop != Done || got.Usage.In == 0 || got.Usage.Out < 1000 {
		t.Errorf("the second reply, of which nobody said what it took: %+v, %v", got, err)
	}
	b := m.asked[1]
	if b["max_completion_tokens"] != float64(500) || b["max_tokens"] != nil || b["response_format"] == nil || m.headers[0].Get("Authorization") != "Bearer the-key" {
		t.Errorf("the request: %s", js(b))
	}
	want := `[{"role":"system","content":"Be brief."},{"role":"user","content":"How is a?"},` +
		`{"role":"assistant","content":"Let me look.","tool_calls":[{"id":"c1","type":"function","function":{"name":"look","arguments":"{\"id\":\"a\"}"},"extra_content":{"google":{"thought_signature":"c2ln"}}},` +
		`{"id":"c2","type":"function","function":{"name":"list","arguments":"{}"}}]},` +
		`{"role":"tool","content":"well","tool_call_id":"c1"},{"role":"tool","content":"Failed: no","tool_call_id":"c2"}]`
	var w any
	if err := json.Unmarshal([]byte(want), &w); err != nil {
		t.Fatal(err)
	}
	if js(b["messages"]) != js(w) {
		t.Errorf("the conversation:\n%s\nwant\n%s", js(b["messages"]), js(w))
	}
	if f := js(b["tools"]); !strings.Contains(f, `"required":["id"]`) || !strings.Contains(f, `"properties":{}`) {
		t.Errorf("the tools: %s", f)
	}
}

func TestChatStops(t *testing.T) {
	reasons := []struct {
		name string
		answer
		stop   Stop
		reason Reason
		fails  bool
		calls  int
	}{
		{"cut off", pieces(`{"choices":[{"delta":{"content":"So"},"finish_reason":"length"}]}`), CutOff, 0, false, 0},
		{"refused", pieces(`{"choices":[{"delta":{},"finish_reason":"content_filter"}]}`), Refused, 0, false, 0},
		{"refused by OpenAI", pieces(`{"choices":[{"delta":{"refusal":"I will not"}}]}`, `{"choices":[{"delta":{}}]}`), Refused, 0, false, 0},
		{"calls that say stop, all with the same number", pieces(`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"a","function":{"name":"x","arguments":"{}"}},{"index":0,"id":"b","function":{"name":"y","arguments":"{}"}}]},"finish_reason":"stop"}]}`), Calls, 0, false, 2},
		{"a call without a name", pieces(`{"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"{}"}}]}}]}`), Broken, Other, true, 0},
		{"breaks off", answer{200, "data: {\"choices\":[{\"delta\":{\"content\":\"So\"}}]}\n\n"}, Broken, Unreachable, true, 0},
		{"is no JSON", answer{200, "data: <html>\n\n"}, Broken, Other, true, 0},
		{"fails in the middle", pieces(`{"error":{"message":"out of memory"}}`), Broken, Busy, true, 0},
		{"no money", answer{429, `{"error":{"message":"You exceeded your quota","type":"insufficient_quota","code":"insufficient_quota"}}`}, Broken, NoMoney, true, 0},
		{"too often", answer{429, `{"error":{"message":"slow down","code":429}}`}, Broken, TooOften, true, 0},
		{"no model", answer{404, `{"error":"model 'x' not found"}`}, Broken, NoModel, true, 0},
		{"too long", answer{400, `{"error":{"message":"too long","code":"context_length_exceeded"}}`}, Broken, TooLong, true, 0},
		{"Google's list", answer{403, `[{"error":{"message":"not in this country","code":403}}]`}, Broken, NotAllowed, true, 0},
		{"Google's wrong key", answer{400, `[{"error":{"message":"Please pass a valid API key","code":400}}]`}, Broken, BadKey, true, 0},
		{"elsewhere", answer{302, ``}, Broken, Unreachable, true, 0},
	}
	for _, x := range reasons {
		m := newMaker(t, "", x.answer)
		got, err := m.provider(Compatible).Ask(t.Context(), Request{Model: "x", MaxTokens: 10, Messages: []Message{{Question: "?"}}}, func(string) {})
		if (err != nil) != x.fails {
			t.Errorf("%s: %+v, %v", x.name, got, err)
			continue
		}
		if err != nil {
			if e := (*Error)(nil); !errors.As(err, &e) || e.Reason != x.reason || strings.Contains(err.Error(), m.URL) {
				t.Errorf("%s: %v", x.name, err)
			}
			continue
		}
		if got.Stop != x.stop || len(got.Calls) != x.calls {
			t.Errorf("%s: %+v", x.name, got)
		}
		if m.asked[0]["max_tokens"] != float64(10) {
			t.Errorf("%s: %s", x.name, js(m.asked[0]))
		}
	}
}

func TestBase(t *testing.T) {
	for base, ok := range map[string]bool{
		"https://ai.example.com/v1": true, "http://127.0.0.1:11434/v1": true, "http://10.0.0.5/v1": true, "http://[fd00::1]:8000": true, "http://localhost:11434/v1": true, "http://gpu.lan/v1": true,
		"http://8.8.8.8/v1": false, "http://[2606:4700::1]/v1": false, "ftp://10.0.0.5": false, "https://": false, "": false, "ai.example.com": false, "https://u:p@ai.example.com/v1": false, "https://ai.example.com/v1?key=1": false,
	} {
		if _, err := CheckBase(base); (err == nil) != ok {
			t.Errorf("%q: %v", base, err)
		}
	}
	// A name says nothing about where it leads.
	c := client(true)
	if _, err := c.Transport.(*http.Transport).DialContext(t.Context(), "tcp", "192.0.2.1:80"); !errors.Is(err, errNotPrivate) {
		t.Errorf("without HTTPS, to a public address: %v", err)
	}
	if _, err := New(Config{Kind: "else"}); err == nil {
		t.Error("an unknown provider")
	}
	for _, k := range []Kind{Anthropic, OpenAI, Google, Mistral} {
		if _, err := New(Config{Kind: k, Key: "x"}); err != nil {
			t.Errorf("%s: %v", k, err)
		}
	}
	// Whoever closes the page ends the request.
	block := make(chan struct{})
	s := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		close(block)
		<-r.Context().Done()
	}))
	defer s.Close()
	p, _ := New(Config{Kind: Compatible, Base: s.URL})
	ctx, cancel := context.WithCancel(t.Context())
	go func() { <-block; cancel() }()
	if _, err := p.Ask(ctx, Request{}, func(string) {}); !errors.Is(err, context.Canceled) {
		t.Errorf("a request that nobody waits for: %v", err)
	}
}
