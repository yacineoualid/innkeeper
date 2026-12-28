// SPDX-License-Identifier: AGPL-3.0-only

package ai

import (
	"context"
	_ "embed"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"

	aiv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/ai/v1"
	"github.com/yacineoualid/innkeeper/gen/go/innkeeper/ai/v1/aiv1connect"
	"github.com/yacineoualid/innkeeper/internal/ai/llm"
)

// about is what the assistant knows of Innkeeper, and how it is to answer.
//
//go:embed about.md
var about string

const (
	// maxRounds is how often the model is asked for one question, and maxLooks at how much
	// it may look (ADR-0042, decision 5).
	maxRounds = 8
	maxLooks  = 20
	// looksAtOnce is how much it looks at at the same time.
	looksAtOnce = 4
	maxQuestion = 8_000
	// A question ends after answerWithin, and a conversation after goesOn without one. A
	// person can have perPerson of them.
	answerWithin = 6 * time.Minute
	lookWithin   = 40 * time.Second
	goesOn       = time.Hour
	perPerson    = 5
	// longestTalk is after how many tokens a conversation has to begin anew: each question
	// sends all of it again.
	longestTalk = 200_000
)

// lastRound is what the model reads with what it saw last.
const lastRound = "\n\n(You can look at nothing more. Answer now with what you know, and say what is missing.)"

// Ask answers a question.
func (s *Service) Ask(ctx context.Context, req *aiv1.AskRequest, stream aiv1connect.AiServiceAskServerStream) error {
	return s.answer(ctx, req, stream.Send)
}

// answer is Ask, sending with send.
func (s *Service) answer(ctx context.Context, req *aiv1.AskRequest, send func(*aiv1.AskResponse) error) error {
	text := strings.TrimSpace(req.GetQuestion())
	if text == "" || utf8.RuneCountInString(text) > maxQuestion {
		return invalid("ask something, in at most %d characters", maxQuestion)
	}
	ctx, cancel := context.WithTimeout(ctx, answerWithin)
	defer cancel()
	t, err := s.talk(ctx, req.GetConversationId())
	if err != nil {
		return s.fail(ctx, "find the conversation", err)
	}
	defer s.leave(t)
	q, err := s.begin(ctx, t, "question", text)
	if err != nil {
		return s.fail(ctx, "begin a question", err)
	}
	a := &answering{question: q, cancel: cancel, send: send}
	a.tell(&aiv1.AskResponse{Part: &aiv1.AskResponse_Begun{Begun: &aiv1.AskBegun{ConversationId: t.id.String(), QuestionId: q.id.String()}}})
	err = a.run(ctx, text)
	if err != nil && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		err = connect.NewError(connect.CodeDeadlineExceeded, "it took too long; ask for something narrower")
	}
	q.end(ctx, err)
	if err != nil {
		return s.fail(ctx, "answer a question", err)
	}
	spent, err := s.store.Queries().AiSpent(ctx, s.month())
	if err != nil {
		return s.fail(ctx, "add up what was spent", err)
	}
	a.tell(&aiv1.AskResponse{Part: &aiv1.AskResponse_Ended{Ended: &aiv1.AskEnded{Cost: q.cost, Spent: spent}}})
	return nil
}

// answering is a question that is being answered.
type answering struct {
	*question
	cancel context.CancelFunc

	mu   sync.Mutex
	send func(*aiv1.AskResponse) error
}

// tell sends a piece of the answer. If nobody is there any more, everything stops.
func (a *answering) tell(r *aiv1.AskResponse) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.send(r) != nil {
		a.cancel()
	}
}

func (a *answering) run(ctx context.Context, text string) error {
	write := func(s string) {
		a.tell(&aiv1.AskResponse{Part: &aiv1.AskResponse_Text{Text: s}})
	}
	// The time is with the question: what comes before it stays the same throughout.
	next := llm.Message{Question: "(It is " + a.s.now().Format("Monday, 2 January 2006, 15:04") + " UTC.)\n\n" + text}
	var titles []string
	looked := 0
	for round := 1; ; round++ {
		r, err := a.ask(ctx, next, titles, write)
		if err != nil {
			return err
		}
		if err := stopped(r); err != nil {
			return err
		}
		if r.Stop == llm.Done {
			if strings.TrimSpace(r.Text) == "" {
				return connect.NewError(connect.CodeUnavailable, "the model answered nothing; try again")
			}
			return nil
		}
		if round == maxRounds {
			return connect.NewError(connect.CodeResourceExhausted, "the model wanted to look at more and more, and was stopped; ask for something narrower")
		}
		var results []llm.Result
		results, titles = a.look(ctx, r.Calls, &looked)
		if err := ctx.Err(); err != nil {
			return err
		}
		if round == maxRounds-1 || looked >= maxLooks {
			results[len(results)-1].Text += lastRound
		}
		next = llm.Message{Results: results}
	}
}

// look has the model see what it wants to, some of it at the same time. looked counts it.
func (a *answering) look(ctx context.Context, calls []llm.Call, looked *int) ([]llm.Result, []string) {
	results, titles := make([]llm.Result, len(calls)), make([]string, len(calls))
	places := make(chan struct{}, looksAtOnce)
	var wg sync.WaitGroup
	for i, c := range calls {
		results[i].ID = c.ID
		l, ok := lookOf(c.Name, atServers)
		if !ok {
			// Whatever a log has told it.
			results[i].Failed, results[i].Text = true, "There is no tool "+short(c.Name)+"."
			continue
		}
		request, in, err := l.request(c.Input)
		titles[i] = l.title
		if err != nil {
			results[i].Failed, results[i].Text = true, err.Error()
			continue
		}
		titles[i] = a.titleOf(l, in)
		if *looked >= maxLooks {
			results[i].Failed, results[i].Text = true, "You have looked at enough."
			continue
		}
		*looked++
		id := uuid.NewString()
		a.tell(&aiv1.AskResponse{Part: &aiv1.AskResponse_Looks{Looks: &aiv1.AskLooks{Id: id, Title: titles[i]}}})
		wg.Go(func() {
			places <- struct{}{}
			defer func() { <-places }()
			ctx, cancel := context.WithTimeout(ctx, lookWithin)
			defer cancel()
			text, learnt, err := a.s.see(ctx, "", l, request)
			if err != nil {
				results[i].Failed, text = true, a.whyNot(ctx, l, err)
			}
			a.mu.Lock()
			for id, name := range learnt {
				a.t.seen[id] = name
			}
			a.mu.Unlock()
			results[i].Text = text
			a.tell(&aiv1.AskResponse{Part: &aiv1.AskResponse_Saw{Saw: &aiv1.AskSaw{Id: id, Failed: results[i].Failed, Text: text}}})
		})
	}
	wg.Wait()
	return results, titles
}

func (a *answering) titleOf(l look, in map[string]any) string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.t.seen.titleOf(l, in)
}

// whyNot says why there is nothing to see, for the model and for whoever asks.
func (a *answering) whyNot(ctx context.Context, l look, err error) string {
	if ce := (*connect.Error)(nil); errors.As(err, &ce) {
		return ce.Message()
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "It took too long."
	}
	a.s.log.ErrorContext(ctx, "look at something for the assistant", "look", l.name, "error", err)
	return "It did not work."
}

func short(s string) string {
	if len(s) > 60 {
		s = s[:60] + "…"
	}
	return strings.ToValidUTF8(s, "")
}

// talk returns the conversation with an ID that can go on, or begins one. Whoever gets it
// has to leave it.
func (s *Service) talk(ctx context.Context, id string) (*talk, error) {
	fresh, err := s.newTalk(ctx)
	if err != nil {
		return nil, err
	}
	fresh.system, fresh.tools = about, s.tools
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	for k, t := range s.talks {
		if !t.busy && now.Sub(t.at) > goesOn {
			delete(s.talks, k)
		}
	}
	if id == "" {
		mine := []*talk{}
		for _, t := range s.talks {
			if t.user == fresh.user && !t.busy {
				mine = append(mine, t)
			}
		}
		slices.SortFunc(mine, func(a, b *talk) int { return a.at.Compare(b.at) })
		for _, t := range mine[:max(0, len(mine)-perPerson+1)] {
			delete(s.talks, t.id)
		}
		fresh.busy, fresh.at = true, now
		s.talks[fresh.id] = fresh
		return fresh, nil
	}
	key, err := uuid.Parse(id)
	t := s.talks[key]
	if err != nil || t == nil || t.user != fresh.user || t.set != fresh.set || t.provider != fresh.provider {
		return nil, connect.NewError(connect.CodeNotFound, "this conversation is over; begin a new one")
	}
	if t.busy {
		return nil, connect.NewError(connect.CodeFailedPrecondition, "wait for the answer to your last question")
	}
	if size(llm.Request{Messages: t.messages}) > longestTalk {
		return nil, connect.NewError(connect.CodeResourceExhausted, "this conversation became very long, and each question sends all of it; begin a new one")
	}
	t.busy, t.at = true, now
	return t, nil
}

func (s *Service) leave(t *talk) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t.busy, t.at = false, s.now()
	if len(t.messages) == 0 {
		delete(s.talks, t.id) // it never began
	}
}
