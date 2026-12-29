// SPDX-License-Identifier: AGPL-3.0-only

package support

import (
	"cmp"
	"context"
	"slices"
	"strconv"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/timestamppb"

	supportv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/support/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/plans"
	"github.com/yacineoualid/innkeeper/internal/sales/form"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

const (
	aPage = 50
	// mostPages is how far somebody can go through the list: with more, one looks for words.
	mostPages = 200
)

func ticketMessage(r db.ListTicketsRow) *supportv1.Ticket {
	t := r.Ticket
	out := &supportv1.Ticket{
		ResellerName: r.ResellerName,
		Id:           t.ID.String(), Number: t.Number, Subject: t.Subject, Topic: keyOf(topics, t.Topic), State: keyOf(states, t.State), CustomerName: r.CustomerName, AskedBy: r.AskedByName, About: t.About,
		TakenBy: r.TakenByName, OnTop: t.OnTop, Down: r.Down, Since: timestamppb.New(t.Since), CreatedAt: timestamppb.New(t.CreatedAt), ChangedAt: timestamppb.New(t.ChangedAt),
		Unsure: r.Unsure, LastMessageId: r.LastMessage.String(),
	}
	if out.AskedBy == "" {
		out.AskedBy, out.Sender = r.WriterName, r.Writer
	}
	if r.LookLine != "" {
		out.FirstLook = &supportv1.FirstLook{Line: r.LookLine, Language: r.LookLanguage, Topic: keyOf(topics, r.LookTopic), Urgent: r.LookUrgent}
	}
	for to, id := range map[*string]*uuid.UUID{&out.CustomerId: t.CustomerID, &out.ProjectId: t.ProjectID, &out.TakenById: t.TakenBy, &out.ResellerId: t.ResellerID} {
		if id != nil {
			*to = id.String()
		}
	}
	return out
}

// ListTickets implements the DeskService.
func (s *Service) ListTickets(ctx context.Context, req *supportv1.ListTicketsRequest) (*supportv1.ListTicketsResponse, error) {
	by, err := form.CallerOf(ctx)
	if err != nil {
		return nil, err
	}
	words, err := form.Line("what you look for", req.GetText(), 0, 100)
	if err != nil {
		return nil, err
	}
	page := min(req.GetPage(), mostPages)
	p := db.ListTicketsParams{State: states[req.GetState()], Topic: topics[req.GetTopic()], Words: words, Most: aPage + 1, Skip: int32(page * aPage)} //nolint:gosec // at most 10,000
	if req.GetMine() {
		p.TakenBy = &by.User
	}
	if req.GetCustomerId() != "" {
		id, err := uuid.Parse(req.GetCustomerId())
		if err != nil {
			return nil, form.Invalid("there is no such customer")
		}
		p.CustomerID = &id
	}
	q := s.store.Queries()
	if p.Desk, p.ResellerID, err = desk(ctx, q, req); err != nil {
		return nil, s.fail(ctx, "see whose tickets somebody lists", err)
	}
	rows, err := q.ListTickets(ctx, p)
	if err != nil {
		return nil, s.fail(ctx, "list the tickets", err)
	}
	out := &supportv1.ListTicketsResponse{More: len(rows) > aPage && page < mostPages}
	for _, r := range rows[:min(len(rows), aPage)] {
		out.Tickets = append(out.Tickets, ticketMessage(r))
	}
	return out, nil
}

// CountTickets implements the DeskService.
func (s *Service) CountTickets(ctx context.Context, req *supportv1.CountTicketsRequest) (*supportv1.CountTicketsResponse, error) {
	by, err := form.CallerOf(ctx)
	if err != nil {
		return nil, err
	}
	of, err := parseID(req.GetResellerId())
	if err != nil {
		return nil, err
	}
	n, err := s.store.Queries().CountOpenTickets(ctx, db.CountOpenTicketsParams{UserID: by.User, ResellerID: of})
	if err != nil {
		return nil, s.fail(ctx, "count the tickets", err)
	}
	if of != nil {
		return &supportv1.CountTicketsResponse{Open: uint32(n.Open), Mine: uint32(n.Mine)}, nil //nolint:gosec // far below that
	}
	aside, err := s.store.Queries().CountSetAside(ctx)
	if err != nil {
		return nil, s.fail(ctx, "count the emails that were set aside", err)
	}
	return &supportv1.CountTicketsResponse{Open: uint32(n.Open), Mine: uint32(n.Mine), Aside: uint32(aside)}, nil //nolint:gosec // far below that
}

var messageKinds = map[supportv1.TicketMessageKind]string{
	supportv1.TicketMessageKind_TICKET_MESSAGE_KIND_CUSTOMER: kindCustomer, supportv1.TicketMessageKind_TICKET_MESSAGE_KIND_STAFF: kindStaff, supportv1.TicketMessageKind_TICKET_MESSAGE_KIND_NOTE: kindNote,
}

// ReadTicket implements the DeskService.
func (s *Service) ReadTicket(ctx context.Context, req *supportv1.ReadTicketRequest) (*supportv1.ReadTicketResponse, error) {
	by, err := form.CallerOf(ctx)
	if err != nil {
		return nil, err
	}
	id, err := ticketID(req.GetId())
	if err != nil {
		return nil, err
	}
	out := &supportv1.ReadTicketResponse{}
	err = s.store.Tx(ctx, func(q *db.Queries) error {
		// Of one that was joined into another one, that one.
		if id, err = q.WhereTicketIs(ctx, id); store.IsNotFound(err) {
			return errNoTicket
		} else if err != nil {
			return err
		}
		rows, err := q.ListTickets(ctx, db.ListTicketsParams{ID: &id, Most: 1})
		if err != nil {
			return err
		}
		if len(rows) == 0 {
			return errNoTicket
		}
		t := rows[0].Ticket
		out.Ticket, out.HelpedWhy = ticketMessage(rows[0]), t.HelpedWhy
		if t.Helped.Valid {
			out.Helped = &t.Helped.Bool
		}
		if out.Emails, err = s.cfg.Emails(ctx, q); err != nil {
			return err
		}
		messages, err := q.TicketMessages(ctx, id)
		if err != nil {
			return err
		}
		var whole []uuid.UUID
		if !plans.Held(ctx) { // how it came to the host's mailbox is the host's
			if whole, err = q.WholeEmailsOf(ctx, id); err != nil {
				return err
			}
		}
		files, err := filesIn(ctx, q, id)
		if err != nil {
			return err
		}
		for _, m := range messages {
			msg := &supportv1.TicketMessage{
				Id: m.ID.String(), Kind: keyOf(messageKinds, m.Kind), Name: m.Name, Text: m.Body, At: timestamppb.New(m.At), Mine: m.UserID != nil && *m.UserID == by.User,
				Sender: m.Sender, Hidden: m.Hidden, Quoted: m.Quoted, LeftOut: m.LeftOut, TooLarge: m.TooLarge, Whole: slices.Contains(whole, m.ID),
				Files: files[m.ID], HadSecret: m.HadSecret, SecretThere: m.SecretSealed != nil,
			}
			if m.Sure.Valid {
				msg.Sure = &m.Sure.Bool
			}
			out.Messages = append(out.Messages, msg)
		}
		people, err := q.TicketPeople(ctx, id)
		if err != nil {
			return err
		}
		for _, p := range people {
			problem := ""
			switch {
			case !p.Reads:
				problem = "They are not with this customer any more, or their account is closed."
			case !p.Confirmed:
				problem = "They have not confirmed that this address is theirs. They read your answer in the panel."
			}
			out.People = append(out.People, &supportv1.TicketPerson{Name: p.Name, Email: p.Email, Problem: problem})
		}
		writers, err := q.TicketWriters(ctx, id)
		if err != nil {
			return err
		}
		for _, w := range writers {
			out.People = append(out.People, &supportv1.TicketPerson{Name: w.Name, Email: w.Email, Outside: true})
			if t.CustomerID != nil {
				continue
			}
			owners, err := q.OwnersAt(ctx, w.Email)
			if err != nil {
				return err
			}
			for _, o := range owners {
				out.Guesses = append(out.Guesses, &supportv1.TicketGuess{Address: w.Email, Person: o.Person, CustomerId: o.ID.String(), CustomerName: o.Name})
			}
		}
		drafts, err := q.TicketDrafts(ctx, id)
		if err != nil {
			return err
		}
		for _, d := range drafts {
			if d.UserID == by.User {
				out.Draft = d.Body
				continue
			}
			out.Drafts = append(out.Drafts, &supportv1.TicketDraft{Name: d.Name, At: timestamppb.New(d.UpdatedAt)})
		}
		if err := beyond(ctx, q, t, out); err != nil {
			return err
		}
		after, err := q.TicketsAfter(ctx, id)
		if err != nil {
			return err
		}
		for _, a := range after {
			out.FollowedBy = append(out.FollowedBy, &supportv1.TicketName{Id: a.ID.String(), Number: a.Number})
		}
		if t.Follows == nil {
			return nil
		}
		before, err := q.ListTickets(ctx, db.ListTicketsParams{ID: t.Follows, Most: 1})
		if err == nil && len(before) > 0 && (t.ResellerID == nil || before[0].Ticket.ResellerID != nil && *before[0].Ticket.ResellerID == *t.ResellerID) {
			out.Follows = &supportv1.TicketName{Id: before[0].Ticket.ID.String(), Number: before[0].Ticket.Number}
		}
		return err
	})
	if err != nil {
		return nil, s.fail(ctx, "read a ticket", err)
	}
	return out, nil
}

// staffMember is whoever calls, with their name.
func staffMember(ctx context.Context) (*auth.Principal, form.Caller, error) {
	by, err := form.CallerOf(ctx)
	if err != nil {
		return nil, by, err
	}
	p, _ := auth.PrincipalFrom(ctx)
	return p, by, nil
}

// WriteTicket implements the DeskService.
func (s *Service) WriteTicket(ctx context.Context, req *supportv1.WriteTicketRequest) (*supportv1.WriteTicketResponse, error) {
	p, by, err := staffMember(ctx)
	if err != nil {
		return nil, err
	}
	customer, err := uuid.Parse(req.GetCustomerId())
	if err != nil {
		return nil, form.Invalid("choose a customer")
	}
	a := asks{row: db.InsertTicketParams{CustomerID: &customer, State: stateAnswered, Now: s.cfg.Now(), TakenBy: &by.User}}
	a.row.FirstAnswerAt = &a.row.Now
	if a.row.Topic, err = topicOf(req.GetTopic()); err != nil {
		return nil, err
	}
	if a.row.Subject, err = form.Line("a subject", req.GetSubject(), 1, maxSubject); err != nil {
		return nil, err
	}
	if a.body, err = readText(req.GetText()); err != nil {
		return nil, err
	}
	out := &supportv1.WriteTicketResponse{}
	err = s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		if c, err := q.GetCustomer(ctx, customer); store.IsNotFound(err) {
			return form.Invalid("there is no such customer")
		} else if err != nil {
			return err
		} else if err := answers(ctx, db.Ticket{ResellerID: c.ResellerID}); err != nil {
			return err
		}
		if req.GetProjectId() != "" {
			id, err := uuid.Parse(req.GetProjectId())
			if err != nil {
				return errNotTheirs
			}
			h, err := q.GetHostingAccount(ctx, id)
			if store.IsNotFound(err) || err == nil && (h.CustomerID == nil || *h.CustomerID != customer) {
				return errNotTheirs
			}
			if err != nil {
				return err
			}
			a.row.ProjectID, a.row.About = &id, h.Name
		}
		h, err := s.host(ctx, q, &customer)
		if err != nil {
			return err
		}
		a.row.Language = h.Language
		t, message, err := begin(ctx, q, a, kindStaff, by.User, p.Name)
		if err != nil {
			return err
		}
		if _, err := send(ctx, q, message, by.User, req.GetFileIds()); err != nil {
			return err
		}
		out.Id = t.ID.String()
		n, err := q.AddOwnersToTicket(ctx, t.ID)
		if err != nil {
			return err
		}
		if n == 0 {
			return connect.NewError(connect.CodeFailedPrecondition, "nobody would read this: this customer has no owner yet")
		}
		return s.sendAnswer(ctx, tx, q, t.ID, message)
	})
	if err != nil {
		return nil, s.fail(ctx, "write to a customer", err)
	}
	return out, nil
}

var errNotTheirs = form.Invalid("this project is not this customer's")

// locked locks a ticket for one of those who answer it.
func locked(ctx context.Context, q *db.Queries, id string) (db.Ticket, error) {
	at, err := ticketID(id)
	if err != nil {
		return db.Ticket{}, err
	}
	t, err := q.LockTicket(ctx, at)
	if t, err = whereItIs(ctx, q, t, err); store.IsNotFound(err) {
		err = errNoTicket
	}
	if err == nil {
		err = answers(ctx, t)
	}
	return t, err
}

// whereItIs locks the ticket into which a locked one was joined, perhaps while it was waited for.
func whereItIs(ctx context.Context, q *db.Queries, t db.Ticket, err error) (db.Ticket, error) {
	for err == nil && t.JoinedInto != nil {
		t, err = q.LockTicket(ctx, *t.JoinedInto)
	}
	return t, err
}

// AnswerTicket implements the DeskService.
func (s *Service) AnswerTicket(ctx context.Context, req *supportv1.AnswerTicketRequest) (*supportv1.AnswerTicketResponse, error) {
	p, by, err := staffMember(ctx)
	if err != nil {
		return nil, err
	}
	body, err := readText(req.GetText())
	if err != nil {
		return nil, err
	}
	meanwhile := ""
	err = s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		t, err := locked(ctx, q, req.GetId())
		if err != nil {
			return err
		}
		meanwhile, err = s.answer(ctx, tx, q, p, by, t, body, req.GetSeenId(), req.GetClose(), req.GetFileIds())
		return err
	})
	if err == nil && meanwhile != "" {
		err = connect.NewError(connect.CodeAborted, meanwhile+" has written something meanwhile. Read that first: your answer is kept, and nobody has got it yet")
	}
	if err != nil {
		return nil, s.fail(ctx, "answer a ticket", err)
	}
	return &supportv1.AnswerTicketResponse{}, nil
}

// answer gives an answer in a ticket that is locked. If somebody has written since whoever answers has read
// it, it returns who, and only keeps the answer.
func (s *Service) answer(ctx context.Context, tx pgx.Tx, q *db.Queries, p *auth.Principal, by form.Caller, t db.Ticket, body, seen string, closes bool, files []string) (meanwhile string, err error) {
	now := s.cfg.Now()
	last, err := q.LastTicketMessage(ctx, t.ID)
	if err != nil {
		return "", err
	}
	if last.ID.String() != seen {
		// Kept, so that nobody has to write it again.
		return cmp.Or(last.Name, "Somebody"), q.SaveTicketDraft(ctx, db.SaveTicketDraftParams{TicketID: t.ID, UserID: by.User, Body: body, Now: now})
	}
	id, err := q.InsertTicketMessage(ctx, db.InsertTicketMessageParams{TicketID: t.ID, Kind: kindStaff, UserID: &by.User, Name: p.Name, Body: body, Now: now})
	if err != nil {
		return "", err
	}
	if err := s.filesReach(ctx, q, t.ID, id, by.User, files); err != nil {
		return "", err
	}
	state := stateAnswered
	if closes {
		state = stateClosed
	}
	if err := q.SetTicketAnswered(ctx, db.SetTicketAnsweredParams{ID: t.ID, State: state, Now: now, UserID: by.User}); err != nil {
		return "", err
	}
	if err := q.DeleteTicketDraft(ctx, db.DeleteTicketDraftParams{TicketID: t.ID, UserID: by.User}); err != nil {
		return "", err
	}
	if s.cfg.Answered != nil {
		if err := s.cfg.Answered(ctx, q, t.ID, by.User, body); err != nil {
			return "", err
		}
	}
	return "", s.sendAnswer(ctx, tx, q, t.ID, id)
}

// filesReach sends files with an answer. Those without an account can only have them by email.
func (s *Service) filesReach(ctx context.Context, q *db.Queries, ticket, message, user uuid.UUID, files []string) error {
	size, err := send(ctx, q, message, user, files)
	if err != nil || size <= byEmail {
		return err
	}
	writers, err := q.TicketWriters(ctx, ticket)
	if err == nil && len(writers) > 0 {
		err = form.Invalid("%s has no panel, and gets files by email alone: they can have 15 MB together", writers[0].Email)
	}
	return err
}

// NoteTicket implements the DeskService.
func (s *Service) NoteTicket(ctx context.Context, req *supportv1.NoteTicketRequest) (*supportv1.NoteTicketResponse, error) {
	p, by, err := staffMember(ctx)
	if err != nil {
		return nil, err
	}
	body, err := readText(req.GetText())
	if err != nil {
		return nil, err
	}
	err = s.store.Tx(ctx, func(q *db.Queries) error {
		t, err := locked(ctx, q, req.GetId())
		if err != nil {
			return err
		}
		if _, err := q.InsertTicketMessage(ctx, db.InsertTicketMessageParams{TicketID: t.ID, Kind: kindNote, UserID: &by.User, Name: p.Name, Body: body, Now: s.cfg.Now()}); err != nil {
			return err
		}
		return q.SetTicketChanged(ctx, db.SetTicketChangedParams{ID: t.ID, Now: s.cfg.Now()})
	})
	if err != nil {
		return nil, s.fail(ctx, "note something in a ticket", err)
	}
	return &supportv1.NoteTicketResponse{}, nil
}

// KeepAnswer implements the DeskService.
func (s *Service) KeepAnswer(ctx context.Context, req *supportv1.KeepAnswerRequest) (*supportv1.KeepAnswerResponse, error) {
	by, err := form.CallerOf(ctx)
	if err != nil {
		return nil, err
	}
	body, err := form.Paragraphs("your text", req.GetText(), maxText)
	if err != nil {
		return nil, err
	}
	err = s.store.Tx(ctx, func(q *db.Queries) error {
		t, err := locked(ctx, q, req.GetId())
		if err != nil {
			return err
		}
		if body == "" {
			return q.DeleteTicketDraft(ctx, db.DeleteTicketDraftParams{TicketID: t.ID, UserID: by.User})
		}
		last, err := q.LastTicketMessage(ctx, t.ID)
		if err != nil {
			return err
		}
		if last.UserID != nil && *last.UserID == by.User && last.Body == body {
			return nil // it was on its way when they sent it
		}
		return q.SaveTicketDraft(ctx, db.SaveTicketDraftParams{TicketID: t.ID, UserID: by.User, Body: body, Now: s.cfg.Now()})
	})
	if err != nil {
		return nil, s.fail(ctx, "keep what somebody has begun to write", err)
	}
	return &supportv1.KeepAnswerResponse{}, nil
}

// TakeTicket implements the DeskService.
func (s *Service) TakeTicket(ctx context.Context, req *supportv1.TakeTicketRequest) (*supportv1.TakeTicketResponse, error) {
	var to *uuid.UUID
	if req.GetUserId() != "" {
		u, err := uuid.Parse(req.GetUserId())
		if err != nil {
			return nil, errNotStaff
		}
		to = &u
	}
	err := s.store.Tx(ctx, func(q *db.Queries) error {
		t, err := locked(ctx, q, req.GetId())
		if err != nil {
			return err
		}
		if to != nil {
			if err := inTeam(ctx, q, t.ResellerID, *to); err != nil {
				return err
			}
		}
		return q.SetTicketTaken(ctx, db.SetTicketTakenParams{ID: t.ID, UserID: to})
	})
	if err != nil {
		return nil, s.fail(ctx, "give a ticket to somebody", err)
	}
	return &supportv1.TakeTicketResponse{}, nil
}

var errNotStaff = form.Invalid("this person does not answer tickets")

// ChangeTicket implements the DeskService.
func (s *Service) ChangeTicket(ctx context.Context, req *supportv1.ChangeTicketRequest) (*supportv1.ChangeTicketResponse, error) {
	topic, err := topicOf(req.GetTopic())
	if err != nil {
		return nil, err
	}
	err = s.store.Tx(ctx, func(q *db.Queries) error {
		t, err := locked(ctx, q, req.GetId())
		if err != nil {
			return err
		}
		return q.ChangeTicket(ctx, db.ChangeTicketParams{ID: t.ID, Topic: topic, OnTop: req.GetOnTop()})
	})
	if err != nil {
		return nil, s.fail(ctx, "change a ticket", err)
	}
	return &supportv1.ChangeTicketResponse{}, nil
}

// CloseTicket implements the DeskService.
func (s *Service) CloseTicket(ctx context.Context, req *supportv1.CloseTicketRequest) (*supportv1.CloseTicketResponse, error) {
	state := stateOpen
	if req.GetClosed() {
		state = stateClosed
	}
	err := s.store.Tx(ctx, func(q *db.Queries) error {
		t, err := locked(ctx, q, req.GetId())
		if err != nil {
			return err
		}
		return q.SetTicketState(ctx, db.SetTicketStateParams{ID: t.ID, State: state, Now: s.cfg.Now()})
	})
	if err != nil {
		return nil, s.fail(ctx, "close a ticket", err)
	}
	return &supportv1.CloseTicketResponse{}, nil
}

// DeleteTicket implements the DeskService.
func (s *Service) DeleteTicket(ctx context.Context, req *supportv1.DeleteTicketRequest) (*supportv1.DeleteTicketResponse, error) {
	by, err := form.CallerOf(ctx)
	if err != nil {
		return nil, err
	}
	id, err := ticketID(req.GetId())
	if err != nil {
		return nil, err
	}
	err = s.store.Tx(ctx, func(q *db.Queries) error {
		t, err := q.DeleteTicket(ctx, id)
		if store.IsNotFound(err) {
			return errNoTicket
		}
		if err != nil {
			return err
		}
		return by.Record(ctx, q, audit.ActionTicketDeleted, "ticket", id, s.cfg.Now(), map[string]string{"number": t.Number})
	})
	if err != nil {
		return nil, s.fail(ctx, "delete a ticket", err)
	}
	return &supportv1.DeleteTicketResponse{}, nil
}

// ReadDeskSettings implements the DeskService.
func (s *Service) ReadDeskSettings(ctx context.Context, _ *supportv1.ReadDeskSettingsRequest) (*supportv1.ReadDeskSettingsResponse, error) {
	q := s.store.Queries()
	set, err := settingsOf(ctx, q)
	if err != nil {
		return nil, s.fail(ctx, "read the settings of the support", err)
	}
	bytes, err := q.SupportBytes(ctx)
	if err != nil {
		return nil, s.fail(ctx, "add up what the support has", err)
	}
	there, err := s.cfg.Scanner.There(ctx, q)
	if err != nil {
		return nil, s.fail(ctx, "see whether somebody looks for viruses", err)
	}
	return &supportv1.ReadDeskSettingsResponse{Bytes: uint64(bytes), Scanner: there, Settings: &supportv1.DeskSettings{Offered: set.Offered, KeepYears: uint32(set.KeepYears)}}, nil //nolint:gosec // 1 to 10
}

// SaveDeskSettings implements the DeskService.
func (s *Service) SaveDeskSettings(ctx context.Context, req *supportv1.SaveDeskSettingsRequest) (*supportv1.SaveDeskSettingsResponse, error) {
	by, err := form.CallerOf(ctx)
	if err != nil {
		return nil, err
	}
	set := req.GetSettings()
	if y := set.GetKeepYears(); y < 1 || y > 10 {
		return nil, form.Invalid("closed tickets are kept for one to ten years")
	}
	now := s.cfg.Now()
	err = s.store.Tx(ctx, func(q *db.Queries) error {
		if err := q.SaveSupportSettings(ctx, db.SaveSupportSettingsParams{Offered: set.GetOffered(), KeepYears: int32(set.GetKeepYears()), Now: now}); err != nil { //nolint:gosec // 1 to 10
			return err
		}
		return by.Record(ctx, q, audit.ActionSupportSettingsSaved, "settings", uuid.Nil, now, map[string]string{"offered": strconv.FormatBool(set.GetOffered()), "keep_years": strconv.Itoa(int(set.GetKeepYears()))})
	})
	if err != nil {
		return nil, s.fail(ctx, "save the settings of the support", err)
	}
	return &supportv1.SaveDeskSettingsResponse{}, nil
}
