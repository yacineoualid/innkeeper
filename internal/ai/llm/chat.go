// SPDX-License-Identifier: AGPL-3.0-only

package llm

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"
)

const (
	// maxLine is how long a line of an answer may be, and maxReply the whole of it.
	maxLine  = 1 << 20
	maxReply = 8 << 20
	// maxCalls is how many calls one reply may have.
	maxCalls = 64
)

// chat asks by the interface that OpenAI began (`/chat/completions`).
type chat struct {
	base, key string
	kind      Kind
	http      *http.Client
}

type chatMessage struct {
	Role string `json:"role"`
	// Content is not set where there are only calls.
	Content    *string    `json:"content"`
	ToolCalls  []chatCall `json:"tool_calls,omitempty"`
	ToolCallID string     `json:"tool_call_id,omitempty"`
}

type chatCall struct {
	Index    *int   `json:"index,omitempty"`
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
	// Extra is Google's, which wants it back.
	Extra json.RawMessage `json:"extra_content,omitempty"`
}

type chatChunk struct {
	Choices []struct {
		Delta struct {
			Content   string     `json:"content"`
			Refusal   string     `json:"refusal"`
			ToolCalls []chatCall `json:"tool_calls"`
		} `json:"delta"`
		FinishReason string `json:"finish_reason"`
	} `json:"choices"`
	Usage *struct {
		Prompt     int64 `json:"prompt_tokens"`
		Completion int64 `json:"completion_tokens"`
	} `json:"usage"`
	Error json.RawMessage `json:"error"`
}

func (c *chat) request(ctx context.Context, method, path string, body any) (*http.Response, error) {
	var in io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		in = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, in)
	if err != nil {
		return nil, err
	}
	if c.key != "" {
		req.Header.Set("Authorization", "Bearer "+c.key)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := c.http.Do(req)
	if err != nil {
		return nil, unreachable(ctx, err)
	}
	if res.StatusCode == http.StatusOK {
		return res, nil
	}
	defer func() { _ = res.Body.Close() }()
	b, _ := io.ReadAll(io.LimitReader(res.Body, 64<<10))
	if res.StatusCode >= 300 && res.StatusCode < 400 {
		return nil, &Error{Reason: Unreachable, Detail: "it sends one elsewhere, which Innkeeper does not follow with a key"}
	}
	kind, detail := chatError(b)
	return nil, failed(res.StatusCode, kind, cmp.Or(detail, res.Status))
}

// chatError reads what is wrong. Most send {"error": {"message": …, "code": …}}, some a list
// of that, and some only a text.
func chatError(b []byte) (kind, detail string) {
	var list []json.RawMessage
	if json.Unmarshal(b, &list) == nil && len(list) > 0 {
		b = list[0]
	}
	var outer struct {
		Error   json.RawMessage `json:"error"`
		Message string          `json:"message"`
	}
	if json.Unmarshal(b, &outer) != nil {
		return "", ""
	}
	var e struct {
		Message string `json:"message"`
		Type    string `json:"type"`
		Code    any    `json:"code"`
	}
	if len(outer.Error) > 0 {
		if json.Unmarshal(outer.Error, &e.Message) != nil {
			_ = json.Unmarshal(outer.Error, &e)
		}
	}
	kind = e.Type
	if s, ok := e.Code.(string); ok && s != "" {
		kind = s
	}
	return kind, cmp.Or(e.Message, outer.Message)
}

// noTalkers are parts of the names of models that do not write.
var noTalkers = []string{"embed", "tts", "whisper", "dall-e", "image", "imagen", "audio", "realtime", "moderation", "transcribe", "sora", "veo", "ocr"}

func (c *chat) Models(ctx context.Context) ([]Model, error) {
	res, err := c.request(ctx, http.MethodGet, "/models", nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = res.Body.Close() }()
	var list struct {
		Data []struct {
			ID      string `json:"id"`
			Created int64  `json:"created"`
		} `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, maxReply)).Decode(&list); err != nil {
		return nil, &Error{Detail: "its list of models cannot be read"}
	}
	var out []Model
	for _, m := range list.Data {
		if m.ID == "" || slices.ContainsFunc(noTalkers, func(s string) bool { return c.kind != Compatible && strings.Contains(m.ID, s) }) {
			continue
		}
		o := Model{ID: m.ID, Name: strings.TrimPrefix(m.ID, "models/")}
		if m.Created > 0 {
			o.Since = time.Unix(m.Created, 0).UTC()
		}
		out = append(out, o)
	}
	slices.SortStableFunc(out, func(a, b Model) int { return cmp.Or(b.Since.Compare(a.Since), cmp.Compare(a.Name, b.Name)) })
	return out, nil
}

func (c *chat) Ask(ctx context.Context, r Request, text func(string)) (*Reply, error) {
	body := map[string]any{"model": r.Model, "stream": true, "stream_options": map[string]any{"include_usage": true}}
	// OpenAI's own newer models know only this name, and others only the older one.
	limit := "max_tokens"
	if c.kind == OpenAI {
		limit = "max_completion_tokens"
	}
	body[limit] = r.MaxTokens
	messages := []chatMessage{{Role: "system", Content: &r.System}}
	for _, m := range r.Messages {
		switch {
		case m.Reply != nil:
			o := chatMessage{Role: "assistant"}
			if m.Reply.Text != "" || len(m.Reply.Calls) == 0 {
				o.Content = &m.Reply.Text
			}
			for _, call := range m.Reply.Calls {
				t := chatCall{ID: call.ID, Type: "function", Extra: call.extra}
				t.Function.Name, t.Function.Arguments = call.Name, string(call.Input)
				o.ToolCalls = append(o.ToolCalls, t)
			}
			messages = append(messages, o)
		case m.Results != nil:
			for _, res := range m.Results {
				t := res.Text
				if res.Failed {
					t = "Failed: " + t
				}
				messages = append(messages, chatMessage{Role: "tool", ToolCallID: res.ID, Content: &t})
			}
		default:
			messages = append(messages, chatMessage{Role: "user", Content: &m.Question})
		}
	}
	body["messages"] = messages
	if len(r.Tools) > 0 {
		var tools []any
		for _, t := range r.Tools {
			form := map[string]any{"type": "object", "properties": t.Fields}
			if t.Fields == nil {
				form["properties"] = map[string]any{}
			}
			if len(t.Required) > 0 {
				form["required"] = t.Required
			}
			tools = append(tools, map[string]any{"type": "function", "function": map[string]any{"name": t.Name, "description": t.Description, "parameters": form}})
		}
		body["tools"] = tools
	}
	if r.Answer != nil {
		body["response_format"] = map[string]any{"type": "json_schema", "json_schema": map[string]any{"name": "answer", "strict": true, "schema": r.Answer}}
	}
	res, err := c.request(ctx, http.MethodPost, "/chat/completions", body)
	if err != nil {
		return nil, err
	}
	defer func() { _ = res.Body.Close() }()
	reply, usage, err := readChat(ctx, res.Body, text)
	if usage == nil {
		// Some do not say what they took. It is guessed, and more rather than less.
		b, _ := json.Marshal(body)
		usage = &Usage{In: int64(len(b) / 3), Out: brokenOff(len(reply.Text))}
	}
	reply.Usage = *usage
	return reply, err
}

// readChat reads an answer that comes in pieces, as events.
func readChat(ctx context.Context, in io.Reader, text func(string)) (*Reply, *Usage, error) {
	r := &Reply{}
	var usage *Usage
	var words strings.Builder
	var calls []*chatCall
	finish := ""
	lines := bufio.NewScanner(io.LimitReader(in, maxReply))
	lines.Buffer(nil, maxLine)
	for lines.Scan() {
		data, ok := strings.CutPrefix(lines.Text(), "data:")
		if !ok {
			continue
		}
		if data = strings.TrimSpace(data); data == "[DONE]" {
			break
		}
		var chunk chatChunk
		if err := json.Unmarshal([]byte(data), &chunk); err != nil {
			r.Text = words.String()
			return r, usage, &Error{Detail: "its answer cannot be read"}
		}
		if len(chunk.Error) > 0 && string(chunk.Error) != "null" {
			r.Text = words.String()
			kind, detail := chatError([]byte(data))
			return r, usage, failed(http.StatusBadGateway, kind, detail)
		}
		if u := chunk.Usage; u != nil {
			usage = &Usage{In: u.Prompt, Out: u.Completion}
		}
		if len(chunk.Choices) == 0 {
			continue
		}
		choice := chunk.Choices[0]
		if choice.FinishReason != "" {
			finish = choice.FinishReason
		}
		if choice.Delta.Refusal != "" {
			finish = "content_filter"
		}
		if t := choice.Delta.Content; t != "" {
			words.WriteString(t)
			text(t)
		}
		for _, d := range choice.Delta.ToolCalls {
			var err error
			if calls, err = addCall(calls, d); err != nil {
				r.Text = words.String()
				return r, usage, err
			}
		}
	}
	r.Text = words.String()
	if err := lines.Err(); err != nil {
		return r, usage, unreachable(ctx, err)
	}
	if finish == "" {
		return r, usage, &Error{Reason: Unreachable, Detail: "the answer broke off"}
	}
	switch {
	case finish == "content_filter":
		r.Stop = Refused
	case finish == "length":
		r.Stop = CutOff
	case len(calls) > 0: // some say "stop" here
		r.Stop = Calls
		for i, call := range calls {
			if call.ID == "" {
				call.ID = fmt.Sprintf("call_%d", i+1)
			}
			input := call.Function.Arguments
			if strings.TrimSpace(input) == "" {
				input = "{}"
			}
			r.Calls = append(r.Calls, Call{ID: call.ID, Name: call.Function.Name, Input: json.RawMessage(input), extra: call.Extra})
		}
	case finish == "stop":
		r.Stop = Done
	}
	return r, usage, nil
}

// addCall adds a piece of a call. The first has its name, and the others more of its input.
func addCall(calls []*chatCall, d chatCall) ([]*chatCall, error) {
	at := len(calls) - 1
	if d.Index != nil {
		at = slices.IndexFunc(calls, func(c *chatCall) bool { return c.Index != nil && *c.Index == *d.Index })
	}
	// Some give all calls of a reply the same number.
	if at < 0 || d.ID != "" && calls[at].ID != "" && d.ID != calls[at].ID {
		if len(calls) >= maxCalls {
			return calls, &Error{Detail: "it wants too much at once"}
		}
		if d.Function.Name == "" {
			return calls, &Error{Detail: "its answer cannot be read"}
		}
		return append(calls, &d), nil
	}
	c := calls[at]
	c.Function.Arguments += d.Function.Arguments
	if len(d.Extra) > 0 {
		c.Extra = d.Extra
	}
	return calls, nil
}
