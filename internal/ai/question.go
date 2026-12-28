// SPDX-License-Identifier: AGPL-3.0-only

package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"

	aiv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/ai/v1"
	"github.com/yacineoualid/innkeeper/internal/ai/hide"
	"github.com/yacineoualid/innkeeper/internal/ai/llm"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

const (
	// longestAnswer is how many tokens a model may write at once, what it thinks among
	// them, and shortestAnswer how few are worth a question.
	longestAnswer  = 16_000
	shortestAnswer = 2_000
	// atOnce is how many questions of one person may go on at the same time.
	atOnce = 2
)

// talk is a conversation. What was sent stays in it as it was sent.
type talk struct {
	id uuid.UUID
	// user is who asks; uuid.Nil if nobody clicked, and it runs by itself.
	user uuid.UUID
	// ticket is what it is about, if it is about one. What was sent goes with that.
	ticket   *uuid.UUID
	own      bool
	set      db.AiSetting
	provider llm.Provider
	hider    *hide.Hider
	// secrets are those that the hider knows.
	secrets []string

	// hidden says that what people are called stays hidden in what comes back, too.
	hidden bool
	// unwritten says that no word of it is written down, only what it cost.
	unwritten bool

	system   string
	tools    []llm.Tool
	form     map[string]any
	messages []llm.Message

	// seen are the names of things by their ID.
	seen names
	// at is when somebody last asked in it, and busy that a question goes on. The service's
	// mutex guards both.
	at   time.Time
	busy bool
}

// newTalk begins one with the model that is chosen, for whoever calls.
func (s *Service) newTalk(ctx context.Context) (*talk, error) {
	who, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	return s.talkFor(ctx, who.UserID)
}

// talkFor begins one for somebody, or for nobody.
func (s *Service) talkFor(ctx context.Context, user uuid.UUID) (*talk, error) {
	c, err := s.current(ctx, s.store.Queries())
	if err != nil {
		return nil, err
	}
	if c.missing != "" {
		return nil, connect.NewError(connect.CodeFailedPrecondition, c.missing)
	}
	p, err := s.provider(c)
	if err != nil {
		return nil, err
	}
	c.set.Provider = int32(c.provider.GetProvider())
	return &talk{id: uuid.New(), user: user, own: c.own(), set: c.set, provider: p, hider: hide.New(!c.set.SendPeople, c.key), secrets: []string{c.key}, seen: names{}}, nil
}

// question is one of a conversation: what is asked, until there is an answer.
type question struct {
	s    *Service
	t    *talk
	id   uuid.UUID
	from int // how many messages there were before it
	cost int64
}

// begin writes down that somebody asks something. Whoever begins one has to end it.
func (s *Service) begin(ctx context.Context, t *talk, kind, about string) (*question, error) {
	s.mu.Lock()
	if s.asking[t.user] >= atOnce {
		s.mu.Unlock()
		return nil, connect.NewError(connect.CodeResourceExhausted, "wait for the answers to your other questions first")
	}
	s.asking[t.user]++
	s.mu.Unlock()
	q := &question{s: s, t: t, id: uuid.New(), from: len(t.messages)}
	about = t.hider.Text(strings.Join(strings.Fields(about), " "))
	if r := []rune(about); len(r) > 200 {
		about = string(r[:199]) + "…"
	}
	p := db.AddAiQuestionParams{
		ID: q.id, ConversationID: t.id, UserID: &t.user, Kind: kind, At: s.now(), Provider: t.set.Provider, Model: t.set.Model, About: about, TicketID: t.ticket,
	}
	if t.user == uuid.Nil {
		p.UserID, p.ByItself = nil, true
	}
	err := s.store.Queries().AddAiQuestion(ctx, p)
	if err != nil {
		s.release(t.user)
		return nil, err
	}
	return q, nil
}

func (s *Service) release(user uuid.UUID) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.asking[user]--; s.asking[user] <= 0 {
		delete(s.asking, user)
	}
}

// end writes down how it went. After a failure, the conversation is as it was before.
func (q *question) end(ctx context.Context, err error) {
	q.s.release(q.t.user)
	p := db.EndAiQuestionParams{ID: q.id, State: "answered"}
	if err != nil {
		q.t.messages = slices.Clip(q.t.messages[:q.from])
		p.State, p.Problem = "failed", problem(err)
	}
	if err := q.s.store.Queries().EndAiQuestion(context.WithoutCancel(ctx), p); err != nil {
		q.s.log.ErrorContext(ctx, "write down how a question went", "error", err)
	}
}

func problem(err error) string {
	if ce := (*connect.Error)(nil); errors.As(err, &ce) {
		return ce.Message()
	}
	if e := (*llm.Error)(nil); errors.As(err, &e) {
		return e.Error()
	}
	if errors.Is(err, context.Canceled) {
		return "nobody waited for the answer"
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "it took too long"
	}
	return "internal error"
}

// exchanged is a piece of what went out or came back, as it is kept.
type exchanged struct {
	Kind  string `json:"kind"`
	Title string `json:"title,omitempty"`
	Text  string `json:"text"`
}

var exchangeKinds = map[string]aiv1.Exchanged_Kind{
	"beginning": aiv1.Exchanged_KIND_BEGINNING, "question": aiv1.Exchanged_KIND_QUESTION, "look": aiv1.Exchanged_KIND_LOOK, "seen": aiv1.Exchanged_KIND_SEEN, "answer": aiv1.Exchanged_KIND_ANSWER,
}

// ask sends the next message of a conversation, and returns what the model replied. It is
// the only way out to a provider. titles are what the message's results are about, in the
// words of the panel. text gets the answer as it is written.
func (q *question) ask(ctx context.Context, m llm.Message, titles []string, text func(string)) (*llm.Reply, error) {
	t := q.t
	var kept []exchanged
	if len(t.messages) == 0 {
		b := t.system
		for _, tool := range t.tools {
			b += "\n\n" + tool.Name + ": " + tool.Description
		}
		kept = append(kept, exchanged{Kind: "beginning", Text: b})
	}
	if m.Results == nil {
		m.Question = t.hider.Text(m.Question)
		kept = append(kept, exchanged{Kind: "question", Text: m.Question})
	} else {
		m.Results = slices.Clone(m.Results)
		for i := range m.Results {
			r := &m.Results[i]
			r.Text = t.hider.Text(r.Text)
			e := exchanged{Kind: "seen", Text: r.Text}
			if i < len(titles) {
				e.Title = titles[i]
			}
			kept = append(kept, e)
		}
	}
	t.messages = append(t.messages, m)
	r := llm.Request{Model: t.set.Model, System: t.system, Tools: t.tools, Messages: t.messages, Answer: t.form}
	in := size(r)
	aside, longest, err := q.putAside(ctx, in)
	if err != nil {
		return nil, err
	}
	r.MaxTokens = longest

	w := t.hider.Writer(text)
	reply, err := t.provider.Ask(ctx, r, w.Write)
	w.End()
	var used llm.Usage
	switch {
	case reply != nil:
		used = reply.Usage
	case ctx.Err() != nil:
		used.In = in // it was sent, and nobody heard what it took
	}
	cost := t.price(used)
	if reply != nil {
		if reply.Text != "" {
			kept = append(kept, exchanged{Kind: "answer", Text: reply.Text})
		}
		for _, c := range reply.Calls {
			kept = append(kept, exchanged{Kind: "look", Title: c.Name, Text: string(c.Input)})
		}
	}
	if t.unwritten {
		kept = []exchanged{}
	}
	b, jerr := json.Marshal(kept)
	if jerr != nil {
		return nil, jerr
	}
	// PostgreSQL keeps no NUL.
	b = []byte(strings.ReplaceAll(string(b), `\u0000`, ""))
	if serr := q.s.store.Queries().EndAiRound(context.WithoutCancel(ctx), db.EndAiRoundParams{
		ID: q.id, Difference: cost - aside, TokensRead: used.In + used.CacheRead + used.CacheWrite, TokensWritten: used.Out, Exchange: b,
	}); serr != nil {
		return nil, fmt.Errorf("write down what was asked: %w", serr)
	}
	q.cost += cost
	if err != nil {
		return nil, err
	}
	t.messages = append(t.messages, llm.Message{Reply: reply})
	// Whoever asked reads who it is about. In the conversation, it stays hidden.
	back := t.hider.Back
	if t.hidden {
		back = func(s string) string { return s }
	} else if t.form != nil {
		back = t.hider.BackInJSON
	}
	out := &llm.Reply{Text: back(reply.Text), Stop: reply.Stop, Usage: reply.Usage, Calls: slices.Clone(reply.Calls)}
	for i := range out.Calls {
		out.Calls[i].Input = json.RawMessage(t.hider.BackInJSON(string(out.Calls[i].Input)))
	}
	return out, nil
}

// stopped says why a reply is no answer; nil if it is one, or if the model waits for what
// its calls bring.
func stopped(r *llm.Reply) error {
	switch r.Stop {
	case llm.Done:
		return nil
	case llm.Calls:
		if len(r.Calls) > 0 {
			return nil
		}
	case llm.CutOff:
		return connect.NewError(connect.CodeUnavailable, "the answer became too long, and was cut off; ask for less at once")
	case llm.Refused:
		return connect.NewError(connect.CodeUnavailable, "the provider lets no model answer that; logs of attacks can look like one, so ask without them")
	case llm.Broken:
	}
	return connect.NewError(connect.CodeUnavailable, "the model's answer cannot be used; try again")
}

// size guesses how many tokens a request has, and rather more than fewer: text has three to
// five characters in each, and numbers fewer.
func size(r llm.Request) int64 {
	n := len(r.System)
	for _, t := range r.Tools {
		b, _ := json.Marshal(t.Fields)
		n += len(t.Name) + len(t.Description) + len(b) + 100
	}
	if r.Answer != nil {
		b, _ := json.Marshal(r.Answer)
		n += len(b)
	}
	thought := int64(0)
	for _, m := range r.Messages {
		n += len(m.Question) + 40
		for _, x := range m.Results {
			n += len(x.Text) + 60
		}
		if m.Reply != nil {
			n += len(m.Reply.Text)
			thought += m.Reply.Usage.Out
		}
	}
	return int64(n)*2/5 + thought + 500
}

// price is what something cost. What a provider remembered is cheaper, and to have it
// remembered is dearer.
func (t *talk) price(u llm.Usage) int64 {
	if t.own {
		return 0
	}
	in := u.In + u.CacheRead/10 + u.CacheWrite*5/4
	return (in*t.set.InputPrice + u.Out*t.set.OutputPrice + dollar - 1) / dollar
}

// putAside takes what a round can cost out of the month's budget, before it begins, and
// says how long its answer may be.
func (q *question) putAside(ctx context.Context, in int64) (aside, longest int64, err error) {
	t := q.t
	if t.own {
		return 0, longestAnswer, nil
	}
	err = q.s.store.Tx(ctx, func(d *db.Queries) error {
		// One after the other, so that nobody spends what somebody else is about to.
		set, err := d.LockAiSettings(ctx)
		if err != nil {
			return err
		}
		spent, err := d.AiSpent(ctx, q.s.month())
		if err != nil {
			return err
		}
		left, all, whose := set.MonthlyBudget-spent, set.MonthlyBudget, "this month's budget for AI"
		if t.user == uuid.Nil {
			// It has a share of its own, so that strangers cannot use up what the staff need.
			itself, err := d.AiSpentByItself(ctx, q.s.month())
			if err != nil {
				return err
			}
			if share := set.OwnShare - itself; share < left {
				left, spent, all, whose = share, itself, set.OwnShare, "this month's share for what the AI does by itself"
			}
		}
		longest = longestAnswer
		reads := t.price(llm.Usage{CacheWrite: in})
		if aside = reads + t.price(llm.Usage{Out: longest}); aside > left {
			longest = max(left-reads, 0) * dollar / t.set.OutputPrice
			if longest < shortestAnswer {
				return connect.NewError(connect.CodeResourceExhausted, fmt.Sprintf(
					"%s is used up: %s of %s are spent, and this needs more than what is left. Whoever looks after the settings can raise it", whose, Dollars(spent), Dollars(all)))
			}
			aside = reads + t.price(llm.Usage{Out: longest})
		}
		return d.PutAsideForAi(ctx, db.PutAsideForAiParams{ID: q.id, Amount: aside})
	})
	return aside, longest, err
}
