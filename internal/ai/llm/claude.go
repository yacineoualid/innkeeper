// SPDX-License-Identifier: AGPL-3.0-only

package llm

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"
)

// claude asks Claude by Anthropic's own interface.
type claude struct {
	client anthropic.Client

	mu sync.Mutex
	// known is what the provider says about a model.
	known map[string]*anthropic.ModelInfo
	// alone are the models that have no other to step in for them.
	alone map[string]bool
}

func newClaude(c Config, h *http.Client) *claude {
	// Nothing of the environment: neither a key nor an address that somebody left there.
	opts := []option.RequestOption{option.WithoutEnvironmentDefaults(), option.WithAPIKey(c.Key), option.WithHTTPClient(h)}
	if c.Base != "" {
		opts = append(opts, option.WithBaseURL(c.Base))
	}
	return &claude{client: anthropic.NewClient(opts...), known: map[string]*anthropic.ModelInfo{}, alone: map[string]bool{}}
}

func (c *claude) Models(ctx context.Context) ([]Model, error) {
	pages := c.client.Models.ListAutoPaging(ctx, anthropic.ModelListParams{})
	var out []Model
	for pages.Next() {
		m := pages.Current()
		if m.Lifecycle == "retired" {
			continue
		}
		name := m.DisplayName
		if m.Lifecycle == "deprecated" {
			name += " (will be gone soon)"
		}
		out = append(out, Model{ID: m.ID, Name: name, Since: m.CreatedAt})
	}
	if err := pages.Err(); err != nil {
		return nil, claudeError(ctx, err)
	}
	slices.SortStableFunc(out, func(a, b Model) int { return cmp.Or(b.Since.Compare(a.Since), cmp.Compare(a.Name, b.Name)) })
	return out, nil
}

// info says what a model can do; nil if that is not known.
func (c *claude) info(ctx context.Context, model string) (*anthropic.ModelInfo, error) {
	c.mu.Lock()
	m := c.known[model]
	c.mu.Unlock()
	if m != nil {
		return m, nil
	}
	m, err := c.client.Models.Get(ctx, model, anthropic.ModelGetParams{})
	if err != nil {
		return nil, claudeError(ctx, err)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.known[model] = m
	return m, nil
}

func (c *claude) Ask(ctx context.Context, r Request, text func(string)) (*Reply, error) {
	info, err := c.info(ctx, r.Model)
	if err != nil {
		return nil, err
	}
	p := anthropic.BetaMessageNewParams{
		Model:     r.Model,
		MaxTokens: r.MaxTokens,
		// What does not change comes first, and the provider remembers it for some minutes.
		CacheControl: anthropic.NewBetaCacheControlEphemeralParam(),
		System:       []anthropic.BetaTextBlockParam{{Text: r.System}},
	}
	if info.MaxTokens > 0 {
		p.MaxTokens = min(p.MaxTokens, info.MaxTokens)
	}
	if info.Capabilities.Thinking.Types.Adaptive.Supported {
		p.Thinking = anthropic.BetaThinkingConfigParamUnion{OfAdaptive: &anthropic.BetaThinkingConfigAdaptiveParam{}}
	}
	if info.Capabilities.Effort.Supported {
		p.OutputConfig.Effort = anthropic.BetaOutputConfigEffortMedium
	}
	if r.Answer != nil && info.Capabilities.StructuredOutputs.Supported {
		p.OutputConfig.Format = anthropic.BetaJSONOutputFormatParam{Schema: r.Answer}
	}
	for _, t := range r.Tools {
		p.Tools = append(p.Tools, anthropic.BetaToolUnionParam{OfTool: &anthropic.BetaToolParam{
			Name: t.Name, Description: anthropic.String(t.Description),
			InputSchema: anthropic.BetaToolInputSchemaParam{Properties: t.Fields, Required: t.Required},
		}})
	}
	for _, m := range r.Messages {
		switch {
		case m.Reply != nil:
			raw, ok := m.Reply.raw.([]anthropic.BetaContentBlockParamUnion)
			if !ok {
				return nil, errors.New("the conversation is with another provider")
			}
			p.Messages = append(p.Messages, anthropic.BetaMessageParam{OfAssistant: &anthropic.BetaAssistantMessageParam{Content: raw}})
		case m.Results != nil:
			var blocks []anthropic.BetaContentBlockParamUnion
			for _, res := range m.Results {
				blocks = append(blocks, anthropic.NewBetaToolResultBlock(res.ID, res.Text, res.Failed))
			}
			p.Messages = append(p.Messages, anthropic.NewBetaUserMessage(blocks...))
		default:
			p.Messages = append(p.Messages, anthropic.NewBetaUserMessage(anthropic.NewBetaTextBlock(m.Question)))
		}
	}

	// A log full of attacks may look like one. If a model may not answer that, the provider
	// has another of its models do it.
	c.mu.Lock()
	alone := c.alone[r.Model]
	c.mu.Unlock()
	if !alone {
		p.Fallbacks = anthropic.BetaFallbacksParamOfDefault()
		p.Betas = []anthropic.AnthropicBeta{anthropic.AnthropicBetaServerSideFallback2026_07_01}
	}
	reply, begun, err := c.stream(ctx, p, r.Answer != nil, text)
	if e := (*anthropic.Error)(nil); !alone && !begun && errors.As(err, &e) && e.StatusCode == http.StatusBadRequest {
		// Not every model has one. If that was not the reason, it is refused again.
		p.Fallbacks, p.Betas = anthropic.BetaFallbacksParamUnion{}, nil
		if reply, _, err = c.stream(ctx, p, r.Answer != nil, text); err == nil {
			c.mu.Lock()
			c.alone[r.Model] = true
			c.mu.Unlock()
		}
	}
	if err != nil {
		return reply, claudeError(ctx, err)
	}
	return reply, nil
}

// stream asks once. begun says that the answer began.
func (c *claude) stream(ctx context.Context, p anthropic.BetaMessageNewParams, form bool, text func(string)) (reply *Reply, begun bool, err error) {
	s := c.client.Beta.Messages.NewStreaming(ctx, p)
	defer func() { _ = s.Close() }()
	var m anthropic.BetaMessage
	written := 0
	for s.Next() {
		begun = true
		ev := s.Current()
		if err := m.Accumulate(ev); err != nil {
			return &Reply{Usage: usageOf(&m, written)}, true, &Error{Detail: "its answer cannot be read"}
		}
		if d, ok := ev.AsAny().(anthropic.BetaRawContentBlockDeltaEvent); ok {
			if t, ok := d.Delta.AsAny().(anthropic.BetaTextDelta); ok && t.Text != "" {
				written += len(t.Text)
				text(t.Text)
			}
		}
	}
	if err := s.Err(); err != nil {
		if !begun {
			return nil, false, err
		}
		return &Reply{Usage: usageOf(&m, written)}, true, err
	}
	r := &Reply{Usage: usageOf(&m, 0)}
	switch m.StopReason {
	case anthropic.BetaStopReasonEndTurn, anthropic.BetaStopReasonStopSequence:
		r.Stop = Done
	case anthropic.BetaStopReasonToolUse:
		r.Stop = Calls
	case anthropic.BetaStopReasonMaxTokens, anthropic.BetaStopReasonModelContextWindowExceeded:
		r.Stop = CutOff
	case anthropic.BetaStopReasonRefusal:
		r.Stop = Refused
	default: // also an answer that does not fit its form
		r.Stop = Broken
	}
	var parts []string
	for _, b := range m.Content {
		switch b := b.AsAny().(type) {
		case anthropic.BetaTextBlock:
			parts = append(parts, b.Text)
		case anthropic.BetaToolUseBlock:
			if r.Stop == Calls {
				r.Calls = append(r.Calls, Call{ID: b.ID, Name: b.Name, Input: []byte(b.JSON.Input.Raw())})
			}
		}
	}
	if form && len(parts) > 1 {
		parts = parts[len(parts)-1:]
	}
	r.Text = strings.Join(parts, "")
	r.raw = echo(&m)
	return r, true, nil
}

// echo is a reply as the provider wants it back: as it was. Only where another model stepped
// in, what the first one thought and called before that is left out.
func echo(m *anthropic.BetaMessage) []anthropic.BetaContentBlockParamUnion {
	last := -1
	for i, b := range m.Content {
		if b.Type == "fallback" {
			last = i
		}
	}
	var out []anthropic.BetaContentBlockParamUnion
	for i, b := range m.ToParam().OfAssistant.Content {
		if i < last && m.Content[i].Type != "text" && m.Content[i].Type != "fallback" {
			continue
		}
		out = append(out, b)
	}
	return out
}

// usageOf is what a message took. If it broke off, written is how much text there was.
func usageOf(m *anthropic.BetaMessage, written int) Usage {
	u := Usage{In: m.Usage.InputTokens, CacheRead: m.Usage.CacheReadInputTokens, CacheWrite: m.Usage.CacheCreationInputTokens, Out: m.Usage.OutputTokens}
	if len(m.Usage.Iterations) > 0 {
		// Each model that tried has its own.
		u = Usage{}
		for _, i := range m.Usage.Iterations {
			u = u.add(Usage{In: i.InputTokens, CacheRead: i.CacheReadInputTokens, CacheWrite: i.CacheCreationInputTokens, Out: i.OutputTokens})
		}
	}
	if written > 0 {
		u.Out = max(u.Out, brokenOff(written))
	}
	return u
}

// brokenOff guesses the tokens of an answer that ended in the middle: what was written, and
// what may have been thought before that.
func brokenOff(written int) int64 { return int64(written/3) + 1000 }

func claudeError(ctx context.Context, err error) error {
	var known *Error
	if errors.As(err, &known) {
		return known
	}
	var e *anthropic.Error
	if errors.As(err, &e) {
		return failed(e.StatusCode, string(e.Type()), e.Message)
	}
	return unreachable(ctx, err)
}
