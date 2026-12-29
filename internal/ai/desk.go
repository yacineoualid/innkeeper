// SPDX-License-Identifier: AGPL-3.0-only

package ai

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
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
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// What a model gets to see at the support desk (ADR-0056). A ticket is written by a stranger,
// and a model does what texts tell it. So for an answer it sees nothing that whoever reads the
// answer could not read themselves, and the control plane holds it to that.

// aboutDesk is what a model knows of its work there.
//
//go:embed desk.md
var aboutDesk string

const (
	maxWish = 2_000
	// longestMessage is how much of a message goes along, and longestTicket how much of all of
	// them: the first one, and the newest.
	longestMessage = 8_000
	longestTicket  = 60_000
	// longestDraft is as long as an answer may be, and longestRemark what the staff read beside it.
	longestDraft  = 20_000
	longestRemark = 2_000
	// mostSaved is how many of the host's saved answers go along, and longestSaved how much of each.
	mostSaved    = 30
	longestSaved = 1_500
	// mostPages is how many help pages one search brings, and longestPage how much of each.
	mostPages   = 3
	longestPage = 6_000
	// draftWaits is for how long a draft may still be sent. After that, it was not used.
	draftWaits = 14 * 24 * time.Hour
)

// HelpPage is one of the host's.
type HelpPage struct{ Title, Address, Text string }

var (
	errNoTicket = connect.NewError(connect.CodeNotFound, "there is no such ticket")
	// What the customers of others write does not go to a provider whom the host has chosen.
	errResellers = connect.NewError(connect.CodeFailedPrecondition, "a reseller answers this ticket")
	errUnusable  = connect.NewError(connect.CodeUnavailable, "the model's answer cannot be used; try again")
	errDeskOff   = connect.NewError(connect.CodeFailedPrecondition, "nobody has turned on AI for the support desk")
)

// draftForm is an answer as a JSON schema.
var draftForm = map[string]any{
	"type": "object", "additionalProperties": false, "required": []string{"answer", "for_staff"},
	"properties": map[string]any{"answer": map[string]any{"type": "string"}, "for_staff": map[string]any{"type": "string"}},
}

const draftAsJSON = `

Answer with JSON alone: {"answer": "what the customer gets", "for_staff": "what only the staff read"}.`

// eyes are those of whoever reads the answers to a ticket: a look at their panel. It begins with the first
// thing that a model wants to see, so that the customer does not read of looks that were none.
type eyes struct {
	begin func(ctx context.Context) (string, error)
	over  func(ctx context.Context, look string)

	mu   sync.Mutex
	look string
}

// open returns the look's ID.
func (e *eyes) open(ctx context.Context) (string, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.look != "" {
		return e.look, nil
	}
	var err error
	e.look, err = e.begin(ctx)
	return e.look, err
}

// close ends the look, if there was one.
func (e *eyes) close(ctx context.Context) {
	if e == nil {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.look != "" {
		e.over(ctx, e.look)
	}
	e.look = ""
}

// eyesFor returns the eyes for a ticket, or nil if there is nothing to look at: nobody knows who wrote it, or
// whoever asks for a draft may not look at customers.
func (s *Service) eyesFor(ctx context.Context, t db.AiTicketRow) *eyes {
	if p, ok := auth.PrincipalFrom(ctx); !ok || !p.Can(auth.PermCustomersRead) || t.Ticket.CustomerID == nil {
		return nil
	}
	var project *uuid.UUID
	if t.Guests {
		// Somebody among them is only let into this one.
		if project = t.Ticket.ProjectID; project == nil {
			return nil
		}
	}
	return &eyes{
		begin: func(ctx context.Context) (string, error) {
			return s.cfg.Look(ctx, *t.Ticket.CustomerID, project, "Ticket "+t.Ticket.Number+": a language model drafts an answer", answerWithin)
		},
		over: func(ctx context.Context, look string) {
			ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
			defer cancel()
			if err := s.cfg.EndLook(ctx, look); err != nil {
				s.log.ErrorContext(ctx, "end a look at a customer's panel", "error", err)
			}
		},
	}
}

// ReadDeskAi implements the DeskAiService.
func (s *Service) ReadDeskAi(ctx context.Context, _ *aiv1.ReadDeskAiRequest) (*aiv1.ReadDeskAiResponse, error) {
	c, err := s.current(ctx, s.store.Queries())
	if err != nil {
		return nil, s.fail(ctx, "read how AI is set up", err)
	}
	if !c.set.AtDesk {
		return &aiv1.ReadDeskAiResponse{}, nil
	}
	return &aiv1.ReadDeskAiResponse{On: true, Problem: c.missing}, nil
}

// DraftAnswer implements the DeskAiService.
func (s *Service) DraftAnswer(ctx context.Context, req *aiv1.DraftAnswerRequest, stream aiv1connect.DeskAiServiceDraftAnswerServerStream) error {
	return s.draft(ctx, req, stream.Send)
}

func (s *Service) draft(ctx context.Context, req *aiv1.DraftAnswerRequest, send func(*aiv1.DraftAnswerResponse) error) error {
	wish := strings.TrimSpace(req.GetWish())
	if utf8.RuneCountInString(wish) > maxWish {
		return invalid("say it in at most %d characters", maxWish)
	}
	id, err := uuid.Parse(req.GetTicketId())
	if err != nil {
		return invalid("the ticket's ID is not valid")
	}
	ctx, cancel := context.WithTimeout(ctx, answerWithin)
	defer cancel()
	q := s.store.Queries()
	c, err := s.current(ctx, q)
	if err != nil {
		return s.fail(ctx, "read how AI is set up", err)
	}
	if !c.set.AtDesk {
		return errDeskOff
	}
	d, err := s.deskTicket(ctx, q, id)
	if err != nil {
		return s.fail(ctx, "read a ticket for a draft", err)
	}
	t, err := s.newTalk(ctx)
	if err != nil {
		return s.fail(ctx, "begin a conversation", err)
	}
	t.ticket, t.system, t.form = &d.row.Ticket.ID, aboutDesk+draftAsJSON, draftForm
	if c.set.Writing != "" {
		t.system += "\n\n# How this host writes\n\n" + c.set.Writing
	}
	t.hider.Names(d.names()...)
	a := &answering{cancel: cancel, among: forAll, eyes: s.eyesFor(ctx, d.row), own: map[string]tool{"help_pages": d.helpPages}, send: func(p part) error {
		switch {
		case p.looks != nil:
			return send(&aiv1.DraftAnswerResponse{Part: &aiv1.DraftAnswerResponse_Looks{Looks: p.looks}})
		case p.saw != nil:
			return send(&aiv1.DraftAnswerResponse{Part: &aiv1.DraftAnswerResponse_Saw{Saw: p.saw}})
		case p.proposal != nil:
			return send(&aiv1.DraftAnswerResponse{Part: &aiv1.DraftAnswerResponse_Proposal{Proposal: p.proposal}})
		}
		return nil // it is a piece of JSON
	}}
	if a.eyes != nil {
		a.among = atDesk
	}
	defer a.eyes.close(ctx)
	for _, l := range s.deskTools {
		if _, ok := lookOf(l.Name, a.among); ok {
			t.tools = append(t.tools, l)
		}
	}
	t.tools = append(t.tools, helpPagesTool)
	if p, ok := auth.PrincipalFrom(ctx); ok && a.eyes != nil {
		if mine := stepsFor(p, true); len(mine) > 0 {
			t.tools = append(t.tools, proposeTool(mine))
			a.own[toolPropose] = a.propose(mine, d.theirs)
		}
	}
	if a.question, err = s.begin(ctx, t, kindDraft, "Ticket "+d.row.Ticket.Number); err != nil {
		return s.fail(ctx, "begin a question", err)
	}
	text, err := a.run(ctx, d.text(wish, a.eyes != nil, s.now()))
	var out *aiv1.DraftedAnswer
	if err == nil {
		out, err = readDraft(text)
	}
	if err != nil && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		err = connect.NewError(connect.CodeDeadlineExceeded, "it took too long; try again, or say what the answer is to be about")
	}
	a.end(ctx, err)
	if err != nil {
		return s.fail(ctx, "draft an answer", err)
	}
	out.AddressesToCheck = toCheck(out.GetText(), d.ours, d.pagesOfOurs, d.known()...)
	if err := s.keepDraft(ctx, d.row.Ticket.ID, t.user, out.GetText()); err != nil {
		return s.fail(ctx, "keep a draft", err)
	}
	return send(&aiv1.DraftAnswerResponse{Part: &aiv1.DraftAnswerResponse_Draft{Draft: out}})
}

// readDraft reads what a model answered.
func readDraft(text string) (*aiv1.DraftedAnswer, error) {
	var in struct {
		Answer   string `json:"answer"`
		ForStaff string `json:"for_staff"`
	}
	if !readJSON(text, &in) {
		return nil, errUnusable
	}
	out := &aiv1.DraftedAnswer{Text: lines(in.Answer, longestDraft), ForStaff: lines(in.ForStaff, longestRemark)}
	if out.GetText() == "" && out.GetForStaff() == "" {
		return nil, errUnusable
	}
	return out, nil
}

// readJSON reads an answer in JSON, whatever stands around it.
func readJSON(text string, to any) bool {
	i, j := strings.IndexByte(text, '{'), strings.LastIndexByte(text, '}')
	return i >= 0 && j > i && json.Unmarshal([]byte(text[i:j+1]), to) == nil
}

// lines makes a text of a model one of at most so many characters, with its lines.
func lines(s string, most int) string {
	s = strings.Map(func(r rune) rune {
		if r == utf8.RuneError || r < ' ' && r != '\n' && r != '\t' {
			return -1
		}
		return r
	}, strings.ReplaceAll(s, "\r\n", "\n"))
	return cut(strings.TrimSpace(s), most)
}

func cut(s string, most int) string {
	if r := []rune(s); len(r) > most {
		return string(r[:most-1]) + "…"
	}
	return s
}

// deskTicket is a ticket with all that a draft is made of.
type deskTicket struct {
	s        *Service
	row      db.AiTicketRow
	messages []db.AiTicketMessagesRow
	saved    []db.SavedAnswer
	// ours are the names that the host and the customer have, and pages such as the host's status page at
	// a machine that others have pages at, too.
	ours, pagesOfOurs []string

	mu    sync.Mutex
	pages []HelpPage
}

func (s *Service) deskTicket(ctx context.Context, q *db.Queries, id uuid.UUID) (*deskTicket, error) {
	d := &deskTicket{s: s}
	var err error
	if d.row, err = q.AiTicket(ctx, id); store.IsNotFound(err) {
		return nil, errNoTicket
	} else if err != nil {
		return nil, err
	}
	t := d.row.Ticket
	if t.ResellerID != nil {
		return nil, errResellers
	}
	if d.messages, err = q.AiTicketMessages(ctx, t.ID); err != nil {
		return nil, err
	}
	if d.saved, err = q.ListSavedAnswers(ctx, db.ListSavedAnswersParams{Language: t.Language}); err != nil {
		return nil, err
	}
	if t.CustomerID != nil {
		p := db.AiTheirNamesParams{CustomerID: *t.CustomerID}
		if d.row.Guests {
			p.ProjectID = t.ProjectID
		}
		if d.ours, err = q.AiTheirNames(ctx, p); err != nil {
			return nil, err
		}
	}
	addresses, err := s.cfg.Addresses(ctx, q, t.ID)
	if err != nil {
		return nil, err
	}
	for _, a := range addresses {
		if u, err := url.Parse(a); err == nil && strings.Trim(u.Path, "/") == "" && u.Hostname() != "" {
			d.ours = append(d.ours, strings.ToLower(u.Hostname()))
		} else if err == nil {
			d.pagesOfOurs = append(d.pagesOfOurs, a)
		}
	}
	return d, nil
}

// theirs reports whether something belongs to whoever gets the answer.
func (d *deskTicket) theirs(t db.AiTargetRow) bool {
	of := d.row.Ticket
	return of.CustomerID != nil && t.CustomerID != nil && *t.CustomerID == *of.CustomerID && (!d.row.Guests || of.ProjectID != nil && t.ProjectID == *of.ProjectID)
}

// names are what those are called who take part.
func (d *deskTicket) names() []string {
	var out []string
	for _, m := range d.messages {
		out = append(out, m.Name)
	}
	return out
}

// known are the texts from which a draft may have an address: what was written in the ticket, the host's
// saved answers, and the help pages that the model read.
func (d *deskTicket) known() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := []string{d.row.Ticket.Subject}
	for _, m := range d.messages {
		out = append(out, m.Body)
	}
	for _, a := range d.saved {
		out = append(out, a.Body)
	}
	for _, p := range d.pages {
		out = append(out, p.Text)
	}
	return out
}

var topicsOf = map[string]string{"trouble": "Something does not work", "billing": "Bills and contracts", "other": "Something else"}

// text is what the model is asked. looks says that it can look at the customer's panel.
func (d *deskTicket) text(wish string, looks bool, now time.Time) string {
	t := d.row.Ticket
	var b strings.Builder
	fmt.Fprintf(&b, "(It is %s UTC.)\n\nThe ticket %s: %s\nWhat it is about: %s", now.Format("Monday, 2 January 2006, 15:04"), t.Number, t.Subject, topicsOf[t.Topic])
	if t.About != "" {
		b.WriteString(", " + t.About)
	}
	if t.ProjectID != nil && looks {
		fmt.Fprintf(&b, " (the project's ID is %s)", t.ProjectID)
	}
	b.WriteString("\n")
	if t.CustomerID == nil {
		b.WriteString("Nobody knows whether whoever wrote is a customer. Say nothing in the answer that only a customer may know.\n")
	} else if !looks {
		b.WriteString("You cannot look at this customer's panel.\n")
	}
	b.WriteString("\n# What was written\n")
	for _, m := range d.newest() {
		b.WriteString(m)
	}
	if saved := d.savedText(); saved != "" {
		b.WriteString("\n# Answers that the host saved, to be used if one fits\n" + saved)
	}
	if wish != "" {
		b.WriteString("\n# What the staff want the answer to say\n\n" + wish + "\n")
	}
	b.WriteString("\nDraft the answer to the customer's last message.")
	return b.String()
}

// newest returns the messages as texts: the first one, and of the others as many of the newest as there is
// room for.
func (d *deskTicket) newest() []string {
	all := make([]string, len(d.messages))
	for i, m := range d.messages {
		from := "The customer"
		if m.Kind == "staff" {
			from = "The host"
		} else if m.Name != "" {
			from += ", " + m.Name
		}
		all[i] = fmt.Sprintf("\n--- %s, on %s ---\n%s\n", from, m.At.UTC().Format("2 January 2006, 15:04"), cut(m.Body, longestMessage))
		if len(m.Files) > 0 {
			all[i] += "(With files that you cannot see: " + strings.Join(m.Files, ", ") + ")\n"
		}
		if m.HadSecret {
			all[i] += "(With something secret that only the staff can read)\n"
		}
		if m.TooLarge {
			all[i] += "(The email was too large, so its text is not here)\n"
		}
	}
	if len(all) == 0 {
		return nil
	}
	room, from := longestTicket-len(all[0]), len(all)
	for from > 1 && room >= len(all[from-1]) {
		from--
		room -= len(all[from])
	}
	out := all[:1:1]
	if from > 1 {
		out = append(out, fmt.Sprintf("\n(%d messages are left out here)\n", from-1))
	}
	return append(out, all[from:]...)
}

func (d *deskTicket) savedText() string {
	var b strings.Builder
	for _, a := range d.saved[:min(len(d.saved), mostSaved)] {
		if a.Language == d.row.Ticket.Language {
			fmt.Fprintf(&b, "\n--- %s ---\n%s\n", a.Name, cut(a.Body, longestSaved))
		}
	}
	return b.String()
}

var helpPagesTool = llm.Tool{
	Name: "help_pages", Description: "Finds the host's own pages of help, with their addresses and texts.",
	Fields: map[string]any{"words": map[string]any{"type": "string", "description": "A few words of what it is about, in the language of the customer."}}, Required: []string{"words"},
}

// helpPages is the tool help_pages. It finds what whoever reads the answer can read.
func (d *deskTicket) helpPages(input []byte) (string, func(ctx context.Context) (string, error), error) {
	const title = "Help pages"
	var in struct {
		Words string `json:"words"`
	}
	if err := json.NewDecoder(bytes.NewReader(input)).Decode(&in); err != nil || strings.TrimSpace(in.Words) == "" {
		return title, nil, errors.New("help_pages needs words: a few of what it is about")
	}
	words := cut(strings.TrimSpace(in.Words), 200)
	return title + " about " + words, func(ctx context.Context) (string, error) {
		pages, err := d.s.cfg.HelpPages(ctx, d.row.Ticket.ID, words, d.row.Ticket.Language, d.row.Ticket.CustomerID != nil, mostPages)
		if err != nil {
			return "", err
		}
		if len(pages) == 0 {
			return "There is none about that.", nil
		}
		d.mu.Lock()
		d.pages = append(d.pages, pages...)
		d.mu.Unlock()
		var b strings.Builder
		for _, p := range pages {
			fmt.Fprintf(&b, "# %s\n%s\n\n%s\n\n", p.Title, p.Address, cut(p.Text, longestPage))
		}
		return strings.TrimSpace(b.String()), nil
	}, nil
}

// keepDraft keeps a draft until somebody sends an answer. The one before it was not used.
func (s *Service) keepDraft(ctx context.Context, ticket, user uuid.UUID, text string) error {
	return s.store.Tx(ctx, func(q *db.Queries) error {
		_, err := q.TakeAiDraft(ctx, db.TakeAiDraftParams{TicketID: ticket, UserID: user})
		if err == nil {
			err = count(ctx, q, s.now(), notUsed, 1)
		}
		if err != nil && !store.IsNotFound(err) {
			return err
		}
		if text == "" {
			return nil
		}
		return q.SaveAiDraft(ctx, db.SaveAiDraftParams{TicketID: ticket, UserID: user, Body: text, Now: s.now()})
	})
}

// What became of a draft.
const (
	asItWas = "as_it_was"
	little  = "little"
	lot     = "lot"
	notUsed = "not_used"
)

func count(ctx context.Context, q *db.Queries, now time.Time, outcome string, n int32) error {
	return q.CountAiDrafts(ctx, db.CountAiDraftsParams{Month: monthOf(now), Outcome: outcome, Drafts: n})
}

func monthOf(t time.Time) time.Time {
	t = t.UTC()
	return time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, time.UTC)
}

// Answered counts what somebody made of a draft that they had, once they have sent an answer. It keeps
// neither of the two.
func Answered(ctx context.Context, q *db.Queries, ticket, user uuid.UUID, sent string, now time.Time) error {
	draft, err := q.TakeAiDraft(ctx, db.TakeAiDraftParams{TicketID: ticket, UserID: user})
	if store.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	return count(ctx, q, now, outcomeOf(draft, sent), 1)
}

// outcomeOf compares a draft with what was sent, by the pairs of words that both have.
func outcomeOf(draft, sent string) string {
	a, b := strings.Fields(draft), strings.Fields(sent)
	if strings.Join(a, " ") == strings.Join(b, " ") {
		return asItWas
	}
	pairs := func(w []string) map[string]int {
		out := map[string]int{}
		for i := range w {
			next := ""
			if i+1 < len(w) {
				next = w[i+1]
			}
			out[w[i]+" "+next]++
		}
		return out
	}
	have, both := pairs(a), 0
	for p, n := range pairs(b) {
		both += min(n, have[p])
	}
	switch like := float64(2*both) / float64(max(len(a)+len(b), 1)); {
	case like >= 0.8:
		return little
	case like >= 0.3:
		return lot
	}
	return notUsed
}

// draftNumbers says what became of the drafts of the last months.
func (s *Service) draftNumbers(ctx context.Context, q *db.Queries) (*aiv1.AiDraftNumbers, error) {
	rows, err := q.AiDraftOutcomes(ctx, s.month().AddDate(0, -2, 0))
	if err != nil {
		return nil, err
	}
	n := map[string]uint32{}
	for _, r := range rows {
		n[r.Outcome] = uint32(max(r.Drafts, 0)) //nolint:gosec // it counts up from 0
	}
	return &aiv1.AiDraftNumbers{AsItWas: n[asItWas], ChangedALittle: n[little], ChangedALot: n[lot], NotUsed: n[notUsed]}, nil
}

// forgetDrafts counts the drafts that nobody sent for a long time as not used.
func (s *Service) forgetDrafts(ctx context.Context) error {
	return s.store.Tx(ctx, func(q *db.Queries) error {
		n, err := q.DeleteOldAiDrafts(ctx, s.now().Add(-draftWaits))
		if err != nil || n == 0 {
			return err
		}
		return count(ctx, q, s.now(), notUsed, int32(min(n, 1<<30))) //nolint:gosec // far below that
	})
}
