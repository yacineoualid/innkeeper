// SPDX-License-Identifier: AGPL-3.0-only

// Package ai asks language models for the one who runs the servers (ADR-0042). Everything
// that goes to a provider goes through question.ask, which takes secrets and people out of
// it, keeps to the month's budget, and writes it down.
package ai

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	aiv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/ai/v1"
	"github.com/yacineoualid/innkeeper/gen/go/innkeeper/ai/v1/aiv1connect"
	setupv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/setup/v1"
	"github.com/yacineoualid/innkeeper/internal/ai/llm"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

const (
	// keptFor is how long everything that was asked is kept.
	keptFor = 90 * 24 * time.Hour
	// dollar is a dollar in the unit of all amounts.
	dollar = 1_000_000
	// dearest and most are the largest price of a million tokens, and the largest budget.
	dearest = 1_000 * dollar
	most    = 100_000 * dollar
	// perPage is how many questions a page has.
	perPage = 50
)

// Config is what the service needs besides the database.
type Config struct {
	Now func() time.Time
	// Answers returns the provider in the settings, and its key.
	Answers func(ctx context.Context, q *db.Queries) (*setupv1.AISettings, string, error)
	// Call calls a method of Innkeeper's own API, such as
	// "innkeeper.node.v1.NodeService/ListNodes", as whoever makes the call that ctx is of
	// (core.Inside). With the ID of a look at a customer's panel, it is part of that.
	Call func(ctx context.Context, look, method string, request []byte) ([]byte, error)
	// Look begins a look at a customer's panel for whoever calls, which the customer reads of,
	// and EndLook ends it. With a project, it is a look at that one alone.
	Look    func(ctx context.Context, customer uuid.UUID, project *uuid.UUID, reason string, atMost time.Duration) (string, error)
	EndLook func(ctx context.Context, look string) error
	// HelpPages finds the host's pages of help, the best first. customer says that those are among
	// them that only customers read. They are those of the brand that whoever wrote a ticket knows.
	HelpPages func(ctx context.Context, ticket uuid.UUID, words, language string, customer bool, most int) ([]HelpPage, error)
	// Addresses are the host's own, for which nobody has to be warned: of whole machines, such as
	// https://panel.example.com, and of pages: as whoever wrote a ticket knows them.
	Addresses func(ctx context.Context, q *db.Queries, ticket uuid.UUID) ([]string, error)
	// Provider makes one; nil means llm.New.
	Provider func(llm.Config) (llm.Provider, error)
}

// Service serves innkeeper.ai.v1.AiService and DeskAiService.
type Service struct {
	store *store.Store
	cfg   Config
	log   *slog.Logger

	mu sync.Mutex
	// asking counts each person's questions that go on.
	asking map[uuid.UUID]int
	// made are the providers in use, by what they were made from: they remember things
	// about their models.
	made     llm.Provider
	madeFrom llm.Config
	// talks are the conversations that can go on.
	talks map[uuid.UUID]*talk
	// tools are what whoever runs the servers can have it look at, and deskTools what it can for
	// an answer to a customer.
	tools, deskTools []llm.Tool
}

var (
	_ aiv1connect.AiServiceHandler     = (*Service)(nil)
	_ aiv1connect.DeskAiServiceHandler = (*Service)(nil)
)

// New returns the service.
func New(st *store.Store, cfg Config, log *slog.Logger) (*Service, error) {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Provider == nil {
		cfg.Provider = llm.New
	}
	all, err := tools(atServers)
	if err != nil {
		return nil, fmt.Errorf("what the assistant can look at: %w", err)
	}
	theirs, err := tools(atDesk)
	if err != nil {
		return nil, fmt.Errorf("what the assistant can look at for a customer: %w", err)
	}
	return &Service{store: st, cfg: cfg, log: log, asking: map[uuid.UUID]int{}, talks: map[uuid.UUID]*talk{}, tools: all, deskTools: theirs}, nil
}

// Register adds the services to a server.
func (s *Service) Register(server *connect.Server) {
	aiv1connect.RegisterAiServiceHandler(server, s)
	aiv1connect.RegisterDeskAiServiceHandler(server, s)
}

func (s *Service) now() time.Time { return s.cfg.Now().UTC().Truncate(time.Microsecond) }

// Run forgets what was asked long ago, until ctx ends.
func (s *Service) Run(ctx context.Context) {
	// Nobody waits for the answers of the last run any more.
	if err := s.store.Queries().EndOpenAiQuestions(ctx, "Innkeeper was restarted"); err != nil && ctx.Err() == nil {
		s.log.ErrorContext(ctx, "end the questions of the last run", "error", err)
	}
	for {
		if _, err := s.store.Queries().ForgetAiQuestions(ctx, s.now().Add(-keptFor)); err != nil && ctx.Err() == nil {
			s.log.ErrorContext(ctx, "forget old questions", "error", err)
		}
		if err := s.forgetDrafts(ctx); err != nil && ctx.Err() == nil {
			s.log.ErrorContext(ctx, "forget old drafts", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(6 * time.Hour):
		}
	}
}

func (s *Service) fail(ctx context.Context, what string, err error) error {
	if ce := (*connect.Error)(nil); errors.As(err, &ce) {
		return ce
	}
	if e := (*llm.Error)(nil); errors.As(err, &e) {
		return connect.NewError(connect.CodeUnavailable, e.Error())
	}
	if ctx.Err() != nil {
		return connect.NewError(connect.CodeCanceled, "nobody waits for the answer")
	}
	s.log.ErrorContext(ctx, what, "error", err)
	return connect.NewError(connect.CodeInternal, "internal error")
}

// kinds are the providers in the settings.
var kinds = map[setupv1.AiProvider]llm.Kind{
	setupv1.AiProvider_AI_PROVIDER_ANTHROPIC:         llm.Anthropic,
	setupv1.AiProvider_AI_PROVIDER_OPENAI:            llm.OpenAI,
	setupv1.AiProvider_AI_PROVIDER_GOOGLE:            llm.Google,
	setupv1.AiProvider_AI_PROVIDER_MISTRAL:           llm.Mistral,
	setupv1.AiProvider_AI_PROVIDER_OPENAI_COMPATIBLE: llm.Compatible,
}

// current is how it is set up at the moment.
type current struct {
	provider *setupv1.AISettings
	key      string
	set      db.AiSetting
	// missing says why it cannot be asked; empty if it can. noProvider says that it is
	// because of the setup's answers.
	missing    string
	noProvider bool
}

func (c *current) kind() llm.Kind { return kinds[c.provider.GetProvider()] }

// own reports a model of one's own, which costs nothing.
func (c *current) own() bool { return c.kind() == llm.Compatible }

// base is the address of a model of one's own; empty for the others.
func (c *current) base() string {
	if !c.own() {
		return ""
	}
	return c.provider.GetBaseUrl()
}

func (s *Service) current(ctx context.Context, q *db.Queries) (*current, error) {
	a, key, err := s.cfg.Answers(ctx, q)
	if err != nil {
		return nil, err
	}
	set, err := q.GetAiSettings(ctx)
	if err != nil {
		return nil, fmt.Errorf("read the settings for AI: %w", err)
	}
	c := &current{provider: a, key: key, set: set}
	if set.Provider != int32(a.GetProvider()) || set.BaseUrl != c.base() {
		// The model and its price are another provider's.
		c.set.Model, c.set.InputPrice, c.set.OutputPrice = "", 0, 0
	}
	if set.AllowedProvider != int32(a.GetProvider()) || set.AllowedBaseUrl != c.base() {
		c.set.AtDesk, c.set.FirstLook, c.set.AllowedAt, c.set.AllowedBy = false, false, nil, ""
	}
	switch {
	case c.kind() == "":
		c.missing, c.noProvider = "there is no provider of AI in the settings", true
	case key == "" && !c.own():
		c.missing, c.noProvider = "the settings lack the provider's key", true
	case c.own() && a.GetBaseUrl() == "":
		c.missing, c.noProvider = "the settings lack the provider's address", true
	case c.set.Model == "":
		c.missing = "nobody has chosen a model yet"
	}
	return c, nil
}

func (s *Service) provider(c *current) (llm.Provider, error) {
	from := llm.Config{Kind: c.kind(), Key: c.key, Base: c.base()}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.made != nil && s.madeFrom == from {
		return s.made, nil
	}
	p, err := s.cfg.Provider(from)
	if err != nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, err.Error())
	}
	s.made, s.madeFrom = p, from
	return p, nil
}

// month is when the budget began anew.
func (s *Service) month() time.Time {
	return monthOf(s.now())
}

func (s *Service) aiProto(ctx context.Context, q *db.Queries, c *current) (*aiv1.Ai, error) {
	spent, err := q.AiSpent(ctx, s.month())
	if err != nil {
		return nil, err
	}
	itself, err := q.AiSpentByItself(ctx, s.month())
	if err != nil {
		return nil, err
	}
	drafts, err := s.draftNumbers(ctx, q)
	if err != nil {
		return nil, err
	}
	return &aiv1.Ai{
		Drafts: drafts,
		Uses:   c.usesProto(), SpentByItself: itself,
		Provider: c.provider.GetProvider(), Ready: c.missing == "", Missing: c.missing, Model: c.set.Model, Spent: spent,
		Settings: &aiv1.AiSettings{InputPrice: c.set.InputPrice, OutputPrice: c.set.OutputPrice, MonthlyBudget: c.set.MonthlyBudget, SendPeople: c.set.SendPeople},
	}, nil
}

// GetAi says whether there is a model to ask.
func (s *Service) GetAi(ctx context.Context, _ *aiv1.GetAiRequest) (*aiv1.GetAiResponse, error) {
	q := s.store.Queries()
	c, err := s.current(ctx, q)
	if err != nil {
		return nil, s.fail(ctx, "read how AI is set up", err)
	}
	ai, err := s.aiProto(ctx, q, c)
	if err != nil {
		return nil, s.fail(ctx, "read how AI is set up", err)
	}
	return &aiv1.GetAiResponse{Ai: ai}, nil
}

// from is the address that somebody calls from, if it is known.
func from(ctx context.Context) *netip.Addr {
	if a := auth.PeerAddr(ctx); a.IsValid() {
		return &a
	}
	return nil
}

func invalid(format string, a ...any) error {
	return connect.NewError(connect.CodeInvalidArgument, fmt.Sprintf(format, a...))
}

// SetAi chooses the model, its price and the budget.
func (s *Service) SetAi(ctx context.Context, req *aiv1.SetAiRequest) (*aiv1.SetAiResponse, error) {
	who, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	c, err := s.current(ctx, s.store.Queries())
	if err != nil {
		return nil, s.fail(ctx, "read how AI is set up", err)
	}
	if c.noProvider {
		return nil, connect.NewError(connect.CodeFailedPrecondition, c.missing)
	}
	set := req.GetSettings()
	model := strings.TrimSpace(req.GetModel())
	switch {
	case model == "" || len(model) > 200 || !utf8.ValidString(model) || strings.ContainsFunc(model, func(r rune) bool { return r <= ' ' || r == 0x7f }):
		return nil, invalid("choose a model")
	case set.GetInputPrice() < 0 || set.GetOutputPrice() < 0 || set.GetInputPrice() > dearest || set.GetOutputPrice() > dearest:
		return nil, invalid("a million tokens cost between $0 and $1,000")
	case !c.own() && (set.GetInputPrice() == 0 || set.GetOutputPrice() == 0):
		return nil, invalid("enter what the model costs, from the provider's page of prices: the budget is kept with it")
	case set.GetMonthlyBudget() < 0 || set.GetMonthlyBudget() > most:
		return nil, invalid("the budget is between $0 and $100,000 a month")
	}
	// It is asked for, so that a slip of the pen shows now and not at the first question.
	if model != c.set.Model {
		p, err := s.provider(c)
		if err != nil {
			return nil, err
		}
		models, err := p.Models(ctx)
		if err != nil {
			return nil, s.fail(ctx, "ask for the provider's models", err)
		}
		found := false
		for _, m := range models {
			found = found || m.ID == model
		}
		if !found {
			return nil, invalid("the provider has no model %q", model)
		}
	}
	var ai *aiv1.Ai
	err = s.store.Tx(ctx, func(q *db.Queries) error {
		if _, err := q.LockAiSettings(ctx); err != nil {
			return err
		}
		now, err := s.current(ctx, q)
		if err != nil {
			return err
		}
		if now.provider.GetProvider() != c.provider.GetProvider() || now.base() != c.base() {
			return connect.NewError(connect.CodeAborted, "somebody chose another provider in the meantime; look again")
		}
		if err := q.SaveAiSettings(ctx, db.SaveAiSettingsParams{
			Provider: int32(now.provider.GetProvider()), BaseUrl: now.base(), Model: model,
			InputPrice: set.GetInputPrice(), OutputPrice: set.GetOutputPrice(), MonthlyBudget: set.GetMonthlyBudget(), SendPeople: set.GetSendPeople(),
		}); err != nil {
			return err
		}
		people := "hidden"
		if set.GetSendPeople() {
			people = "sent"
		}
		if _, err := audit.Append(ctx, q, s.now(), audit.Event{
			Action: audit.ActionAiChanged, ActorUserID: &who.UserID, ActorIP: from(ctx), TargetType: "installation", TargetID: "ai",
			Details: map[string]string{"model": model, "monthly_budget": Dollars(set.GetMonthlyBudget()), "people": people},
		}); err != nil {
			return err
		}
		if now, err = s.current(ctx, q); err != nil {
			return err
		}
		ai, err = s.aiProto(ctx, q, now)
		return err
	})
	if err != nil {
		return nil, s.fail(ctx, "save the settings for AI", err)
	}
	return &aiv1.SetAiResponse{Ai: ai}, nil
}

// Dollars writes an amount, such as $4.20.
func Dollars(n int64) string {
	if n > 0 && n < dollar/100 {
		return "less than $0.01"
	}
	return fmt.Sprintf("$%d.%02d", n/dollar, n%dollar/(dollar/100))
}

// ListModels asks the provider which models it has.
func (s *Service) ListModels(ctx context.Context, _ *aiv1.ListModelsRequest) (*aiv1.ListModelsResponse, error) {
	c, err := s.current(ctx, s.store.Queries())
	if err != nil {
		return nil, s.fail(ctx, "read how AI is set up", err)
	}
	if c.noProvider {
		return nil, connect.NewError(connect.CodeFailedPrecondition, c.missing)
	}
	p, err := s.provider(c)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	models, err := p.Models(ctx)
	if err != nil {
		return nil, s.fail(ctx, "ask for the provider's models", err)
	}
	out := &aiv1.ListModelsResponse{}
	for _, m := range models[:min(len(models), 500)] {
		o := &aiv1.AiModel{Id: m.ID, Name: cmp.Or(m.Name, m.ID)}
		if !m.Since.IsZero() {
			o.Since = timestamppb.New(m.Since)
		}
		out.Models = append(out.Models, o)
	}
	return out, nil
}

// TryAi has the model say hello.
func (s *Service) TryAi(ctx context.Context, _ *aiv1.TryAiRequest) (*aiv1.TryAiResponse, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	t, err := s.newTalk(ctx)
	if err != nil {
		return nil, s.fail(ctx, "begin a conversation", err)
	}
	t.system = "You are the assistant in a control panel for web servers. Somebody just set you up, and tries whether you answer."
	const hello = "Say hello in one short sentence."
	q, err := s.begin(ctx, t, "try", hello)
	if err != nil {
		return nil, s.fail(ctx, "begin a question", err)
	}
	began := s.cfg.Now()
	r, err := q.ask(ctx, llm.Message{Question: hello}, nil, func(string) {})
	if err == nil {
		err = stopped(r)
	}
	q.end(ctx, err)
	if err != nil {
		return nil, s.fail(ctx, "try the model", err)
	}
	return &aiv1.TryAiResponse{Answer: r.Text, Milliseconds: uint32(max(0, s.cfg.Now().Sub(began).Milliseconds())), Cost: q.cost}, nil //nolint:gosec // at most two minutes
}

var (
	kindOf = map[string]aiv1.QuestionKind{
		"try": aiv1.QuestionKind_QUESTION_KIND_TRY, "question": aiv1.QuestionKind_QUESTION_KIND_QUESTION, "advice": aiv1.QuestionKind_QUESTION_KIND_ADVICE,
		kindDraft: aiv1.QuestionKind_QUESTION_KIND_DRAFT, kindFirstLook: aiv1.QuestionKind_QUESTION_KIND_FIRST_LOOK, kindSummary: aiv1.QuestionKind_QUESTION_KIND_SUMMARY,
		kindHelpPage: aiv1.QuestionKind_QUESTION_KIND_HELP_PAGE, kindNames: aiv1.QuestionKind_QUESTION_KIND_NAMES,
	}
	stateOf = map[string]aiv1.QuestionState{"open": aiv1.QuestionState_QUESTION_STATE_OPEN, "answered": aiv1.QuestionState_QUESTION_STATE_ANSWERED, "failed": aiv1.QuestionState_QUESTION_STATE_FAILED}
)

func questionProto(r db.ListAiQuestionsRow) *aiv1.Question {
	return &aiv1.Question{
		Id: r.ID.String(), Kind: kindOf[r.Kind], State: stateOf[r.State], At: timestamppb.New(r.At), By: r.ByName, Provider: setupv1.AiProvider(r.Provider), Model: r.Model, About: r.About,
		Rounds: uint32(max(r.Rounds, 0)), TokensRead: r.TokensRead, TokensWritten: r.TokensWritten, Cost: r.Cost, Problem: r.Problem, ConversationId: r.ConversationID.String(), //nolint:gosec // it counts up from 0
		TicketId: idText(r.TicketID), TicketNumber: r.TicketNumber, ByItself: r.ByItself, Forgotten: r.Forgotten,
	}
}

// ListQuestions lists what was asked.
func (s *Service) ListQuestions(ctx context.Context, req *aiv1.ListQuestionsRequest) (*aiv1.ListQuestionsResponse, error) {
	p := db.ListAiQuestionsParams{Most: perPage + 1}
	if b := req.GetBeforeId(); b != "" {
		id, err := uuid.Parse(b)
		if err != nil {
			return nil, invalid("the question's ID is not valid")
		}
		p.Before = &id
	}
	rows, err := s.store.Queries().ListAiQuestions(ctx, p)
	if err != nil {
		return nil, s.fail(ctx, "list what was asked", err)
	}
	out := &aiv1.ListQuestionsResponse{More: len(rows) > perPage}
	for _, r := range rows[:min(len(rows), perPage)] {
		out.Questions = append(out.Questions, questionProto(r))
	}
	return out, nil
}

func idText(id *uuid.UUID) string {
	if id == nil {
		return ""
	}
	return id.String()
}

// ReadQuestion returns all that went out and came back for a question.
func (s *Service) ReadQuestion(ctx context.Context, req *aiv1.ReadQuestionRequest) (*aiv1.ReadQuestionResponse, error) {
	id, err := uuid.Parse(req.GetId())
	if err != nil {
		return nil, invalid("the question's ID is not valid")
	}
	r, err := s.store.Queries().GetAiQuestion(ctx, id)
	if store.IsNotFound(err) {
		return nil, connect.NewError(connect.CodeNotFound, "there is no such question, or it is older than 90 days")
	}
	if err != nil {
		return nil, s.fail(ctx, "read a question", err)
	}
	// Who may read the audit log may not read what customers wrote for that.
	if p, ok := auth.PrincipalFrom(ctx); r.TicketID != nil && (!ok || !p.Can(auth.PermSupportRead)) {
		return nil, connect.NewError(connect.CodePermissionDenied, "this is about a ticket, and your role does not read those")
	}
	var kept []exchanged
	if err := json.Unmarshal(r.Exchange, &kept); err != nil {
		return nil, s.fail(ctx, "read a question", err)
	}
	out := &aiv1.ReadQuestionResponse{Question: questionProto(db.ListAiQuestionsRow{
		ID: r.ID, ConversationID: r.ConversationID, Kind: r.Kind, State: r.State, At: r.At, Provider: r.Provider, Model: r.Model, About: r.About,
		Rounds: r.Rounds, TokensRead: r.TokensRead, TokensWritten: r.TokensWritten, Cost: r.Cost, Problem: r.Problem, ByName: r.ByName,
		TicketID: r.TicketID, TicketNumber: r.TicketNumber, ByItself: r.ByItself, Forgotten: r.Forgotten,
	})}
	for _, e := range kept {
		out.Exchange = append(out.Exchange, &aiv1.Exchanged{Kind: exchangeKinds[e.Kind], Title: e.Title, Text: e.Text})
	}
	return out, nil
}
