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
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/store/db"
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
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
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
	a := &answering{question: q, cancel: cancel, among: atServers, asCaller: true, send: func(p part) error {
		switch {
		case p.looks != nil:
			return send(&aiv1.AskResponse{Part: &aiv1.AskResponse_Looks{Looks: p.looks}})
		case p.saw != nil:
			return send(&aiv1.AskResponse{Part: &aiv1.AskResponse_Saw{Saw: p.saw}})
		case p.proposal != nil:
			return send(&aiv1.AskResponse{Part: &aiv1.AskResponse_Proposal{Proposal: p.proposal}})
		}
		return send(&aiv1.AskResponse{Part: &aiv1.AskResponse_Text{Text: p.text}})
	}}
	if mine := stepsFor(p, false); len(mine) > 0 {
		a.own = map[string]tool{toolPropose: a.propose(mine, func(db.AiTargetRow) bool { return true })}
	}
	if err := send(&aiv1.AskResponse{Part: &aiv1.AskResponse_Begun{Begun: &aiv1.AskBegun{ConversationId: t.id.String(), QuestionId: q.id.String()}}}); err != nil {
		cancel()
	}
	_, err = a.run(ctx, text)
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
	_ = send(&aiv1.AskResponse{Part: &aiv1.AskResponse_Ended{Ended: &aiv1.AskEnded{Cost: q.cost, Spent: spent}}}) // nobody waits, or they have it
	return nil
}

// part is a piece of what somebody hears while a question is answered.
type part struct {
	text     string
	looks    *aiv1.AskLooks
	saw      *aiv1.AskSaw
	proposal *aiv1.AskProposal
}

// answering is a question that is being answered.
type answering struct {
	*question
	cancel context.CancelFunc
	// among are the looks that there are for it. eyes are those of the customer who gets the
	// answer. asCaller says that it looks with the rights of whoever asks instead.
	among    func(look) bool
	eyes     *eyes
	asCaller bool
	// own are tools besides the looks.
	own map[string]tool

	mu   sync.Mutex
	send func(part) error
}

// noToolError is what a model reads if it asks for something that is not there.
type noToolError string

func (t noToolError) Error() string { return "There is no tool " + string(t) + "." }

// tool is something else that a model can ask for. It returns what that is about, for people, and what
// gets it. If it is about nothing that one looks at, people hear nothing of it.
type tool func(input []byte) (title string, get func(ctx context.Context) (string, error), err error)

// tell sends a piece of the answer. If nobody is there any more, everything stops.
func (a *answering) tell(p part) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.send(p) != nil {
		a.cancel()
	}
}

// run asks, and lets the model look, until there is an answer.
func (a *answering) run(ctx context.Context, text string) (string, error) {
	write := func(s string) { a.tell(part{text: s}) }
	// The time is with the question: what comes before it stays the same throughout.
	next := llm.Message{Question: "(It is " + a.s.now().Format("Monday, 2 January 2006, 15:04") + " UTC.)\n\n" + text}
	var titles []string
	looked := 0
	for round := 1; ; round++ {
		r, err := a.ask(ctx, next, titles, write)
		if err != nil {
			return "", err
		}
		if err := stopped(r); err != nil {
			return "", err
		}
		if r.Stop == llm.Done {
			if strings.TrimSpace(r.Text) == "" {
				return "", connect.NewError(connect.CodeUnavailable, "the model answered nothing; try again")
			}
			return r.Text, nil
		}
		if round == maxRounds {
			return "", connect.NewError(connect.CodeResourceExhausted, "the model wanted to look at more and more, and was stopped; ask for something narrower")
		}
		var results []llm.Result
		results, titles = a.look(ctx, r.Calls, &looked)
		if err := ctx.Err(); err != nil {
			return "", err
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
		title, get, err := a.toolOf(c)
		titles[i] = title
		if err != nil {
			results[i].Failed, results[i].Text = true, err.Error()
			continue
		}
		if *looked >= maxLooks {
			results[i].Failed, results[i].Text = true, "You have looked at enough."
			continue
		}
		*looked++
		id := uuid.NewString()
		tell := func(p part) {
			if title != "" {
				a.tell(p)
			}
		}
		tell(part{looks: &aiv1.AskLooks{Id: id, Title: title}})
		wg.Go(func() {
			places <- struct{}{}
			defer func() { <-places }()
			ctx, cancel := context.WithTimeout(ctx, lookWithin)
			defer cancel()
			text, err := get(ctx)
			if err != nil {
				results[i].Failed, text = true, a.whyNot(ctx, c.Name, err)
			}
			results[i].Text = text
			tell(part{saw: &aiv1.AskSaw{Id: id, Failed: results[i].Failed, Text: text}})
		})
	}
	wg.Wait()
	return results, titles
}

// toolOf returns what a call is about, for people, and what gets it. An error is for the model.
func (a *answering) toolOf(c llm.Call) (title string, get func(ctx context.Context) (string, error), err error) {
	if own, ok := a.own[c.Name]; ok {
		return own(c.Input)
	}
	l, ok := lookOf(c.Name, a.among)
	if !ok || !a.asCaller && a.eyes == nil && !l.open {
		// Whatever a log has told it.
		return "", nil, noToolError(short(c.Name))
	}
	request, in, err := l.request(c.Input)
	if err != nil {
		return l.title, nil, err
	}
	return a.titleOf(l, in), func(ctx context.Context) (string, error) {
		as := ""
		if a.eyes != nil {
			if as, err = a.eyes.open(ctx); err != nil {
				return "", err
			}
		}
		text, learnt, err := a.s.see(ctx, as, l, request)
		a.mu.Lock()
		defer a.mu.Unlock()
		for id, name := range learnt {
			a.t.seen[id] = name
		}
		return text, err
	}, nil
}

func (a *answering) titleOf(l look, in map[string]any) string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.t.seen.titleOf(l, in)
}

// whyNot says why there is nothing to see, for the model and for whoever asks.
func (a *answering) whyNot(ctx context.Context, name string, err error) string {
	if ce := (*connect.Error)(nil); errors.As(err, &ce) {
		return ce.Message()
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "It took too long."
	}
	a.s.log.ErrorContext(ctx, "look at something for the assistant", "look", name, "error", err)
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
	if p, ok := auth.PrincipalFrom(ctx); ok {
		if mine := stepsFor(p, false); len(mine) > 0 {
			fresh.tools = append(slices.Clip(fresh.tools), proposeTool(mine))
		}
	}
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
