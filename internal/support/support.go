// SPDX-License-Identifier: AGPL-3.0-only

// Package support is the support desk (ADR-0054): customers ask, and the staff answer. What
// comes in was written by strangers, and is text and nothing else, wherever it is shown.
package support

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"log/slog"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	supportv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/support/v1"
	"github.com/yacineoualid/innkeeper/gen/go/innkeeper/support/v1/supportv1connect"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/hosting/suspend"
	"github.com/yacineoualid/innkeeper/internal/jobs"
	"github.com/yacineoualid/innkeeper/internal/mailer"
	"github.com/yacineoualid/innkeeper/internal/notices"
	"github.com/yacineoualid/innkeeper/internal/sales/form"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

const (
	// eventAnswered has somebody get an answer of the staff by email. Its subject is the message,
	// and its data has the person.
	eventAnswered = "support.answered"
	dataPerson    = "person"

	stateOpen     = "open"
	stateAnswered = "answered"
	stateClosed   = "closed"

	kindCustomer = "customer"
	kindStaff    = "staff"
	kindNote     = "note"

	// silentFor is after how long a ticket closes by itself that waits for whoever asked.
	silentFor = 14 * 24 * time.Hour
	// goesOnFor is for how long an answer opens a closed ticket again.
	goesOnFor = 30 * 24 * time.Hour
	// usualYears is how long closed tickets are kept if nobody said it.
	usualYears = 2
	// clearEvery is how often old tickets are closed and deleted.
	clearEvery = time.Hour

	// askedADay bounds the tickets of one person.
	askedADay = 20
	// writeBurst and writeRefill bound what one person writes in all of theirs.
	writeBurst  = 30
	writeRefill = time.Minute

	maxSubject = 150
	maxText    = 20_000
	maxWhy     = 1000
)

// Config configures the service.
type Config struct {
	// PublicURL is the panel's address, for links.
	PublicURL string
	// Host is who hosts a customer, with the language that they read.
	Host func(ctx context.Context, q *db.Queries, customer uuid.UUID) (suspend.Host, error)
	// Emails says whether there is a relay for emails.
	Emails func(ctx context.Context, q *db.Queries) (bool, error)
	// Send sends one.
	Send func(ctx context.Context, m mailer.Email) error
	// Tell has an email sent to those of the staff who want to hear of something: to one of
	// them, or with uuid.Nil to all. It reports whether anybody did.
	Tell func(ctx context.Context, tx pgx.Tx, q *db.Queries, to uuid.UUID, k notices.Kind, subject, text string) (bool, error)
	// Publish adds an event to a transaction.
	Publish func(ctx context.Context, tx pgx.Tx, e jobs.Event) error
	Now     func() time.Time
}

// Service implements the HelpService and the DeskService.
type Service struct {
	store  *store.Store
	cfg    Config
	log    *slog.Logger
	writes *auth.Limiter
}

var (
	_ supportv1connect.HelpServiceHandler = (*Service)(nil)
	_ supportv1connect.DeskServiceHandler = (*Service)(nil)
)

// New returns the service. Subscribe its Subscribers to the job runner, and run it.
func New(st *store.Store, cfg Config, log *slog.Logger) *Service {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	return &Service{store: st, cfg: cfg, log: log, writes: auth.NewLimiter(writeBurst, writeRefill, cfg.Now)}
}

// Register adds the services to the web API's server.
func (s *Service) Register(server *connect.Server) {
	supportv1connect.RegisterHelpServiceHandler(server, s)
	supportv1connect.RegisterDeskServiceHandler(server, s)
}

func (s *Service) fail(ctx context.Context, doing string, err error) error {
	return form.Fail(ctx, s.log, doing, err)
}

// Run closes and deletes what is old, until ctx ends.
func (s *Service) Run(ctx context.Context) {
	clear := time.NewTicker(clearEvery)
	defer clear.Stop()
	for {
		if err := s.clear(ctx); err != nil && ctx.Err() == nil {
			s.log.ErrorContext(ctx, "clear old tickets", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-clear.C:
		}
	}
}

func (s *Service) clear(ctx context.Context) error {
	q, now := s.store.Queries(), s.cfg.Now()
	set, err := settingsOf(ctx, q)
	if err != nil {
		return err
	}
	if _, err := q.CloseSilentTickets(ctx, db.CloseSilentTicketsParams{Now: now, Before: now.Add(-silentFor)}); err != nil {
		return err
	}
	n, err := q.DeleteOldTickets(ctx, now.AddDate(-int(set.KeepYears), 0, 0))
	if n > 0 {
		s.log.InfoContext(ctx, "deleted tickets that were closed long ago", "tickets", n)
	}
	return err
}

func settingsOf(ctx context.Context, q *db.Queries) (db.SupportSetting, error) {
	set, err := q.GetSupportSettings(ctx)
	if store.IsNotFound(err) {
		return db.SupportSetting{Offered: true, KeepYears: usualYears}, nil
	}
	return set, err
}

var topics = map[supportv1.TicketTopic]string{
	supportv1.TicketTopic_TICKET_TOPIC_TROUBLE: "trouble", supportv1.TicketTopic_TICKET_TOPIC_BILLING: "billing", supportv1.TicketTopic_TICKET_TOPIC_OTHER: "other",
}

// aboutTopic is which emails of the staff's are about a topic.
var aboutTopic = map[string]notices.Kind{"trouble": notices.TicketsTrouble, "billing": notices.TicketsBilling, "other": notices.TicketsOther}

var states = map[supportv1.TicketState]string{
	supportv1.TicketState_TICKET_STATE_OPEN: stateOpen, supportv1.TicketState_TICKET_STATE_ANSWERED: stateAnswered, supportv1.TicketState_TICKET_STATE_CLOSED: stateClosed,
}

// keyOf finds what the contract calls a word of the database's.
func keyOf[K comparable](m map[K]string, word string) (out K) {
	for k, w := range m {
		if w == word {
			return k
		}
	}
	return out
}

func topicOf(t supportv1.TicketTopic) (string, error) {
	if w := topics[t]; w != "" {
		return w, nil
	}
	return "", form.Invalid("choose what it is about")
}

var errNoTicket = connect.NewError(connect.CodeNotFound, "there is no such ticket")

// ticketID reads the ID of a ticket: one that is none is that of no ticket.
func ticketID(id string) (uuid.UUID, error) {
	out, err := uuid.Parse(id)
	if err != nil {
		return out, errNoTicket
	}
	return out, nil
}

// newTicket makes up the number of a ticket, such as "T-7KQM-X2PD", without the characters that
// people take for one another, and the name that stands in all emails about it.
func newTicket() (number, thread string) {
	const from = "23456789ABCDEFGHJKMNPQRSTVWXYZ" // 30 of them
	b, out := make([]byte, 1), []byte("T-")
	for len(out) < 11 {
		if len(out) == 6 {
			out = append(out, '-')
		}
		if _, _ = rand.Read(b); int(b[0]) < 256/len(from)*len(from) {
			out = append(out, from[int(b[0])%len(from)])
		}
	}
	name := make([]byte, 20)
	_, _ = rand.Read(name)
	return string(out), hex.EncodeToString(name)
}

// deliver writes an answer to one of those who take part, if they may read it still.
func (s *Service) deliver(ctx context.Context, e jobs.Event) error {
	id, err := uuid.Parse(e.Subject)
	person, perr := uuid.Parse(e.Data[dataPerson])
	if err := errors.Join(err, perr); err != nil {
		return jobs.GiveUp(err)
	}
	q := s.store.Queries()
	row, err := q.GetTicketMessage(ctx, id)
	if store.IsNotFound(err) {
		return nil // somebody has deleted the ticket meanwhile
	}
	if err != nil {
		return err
	}
	people, err := q.TicketPeople(ctx, row.Ticket.ID)
	if err != nil {
		return err
	}
	for _, p := range people {
		if p.ID != person || !p.Reads || !p.Confirmed {
			continue
		}
		h, err := s.host(ctx, q, row.Ticket.CustomerID)
		if err != nil {
			return err
		}
		subject, text := answered(row.Ticket, row.TicketMessage, h.Name, s.cfg.PublicURL)
		return s.cfg.Send(ctx, mailer.Email{To: p.Email, From: h.Name, ReplyTo: h.Email, Subject: subject, Text: text, Thread: row.Ticket.Thread, Person: true})
	}
	return nil
}

func (s *Service) host(ctx context.Context, q *db.Queries, customer *uuid.UUID) (suspend.Host, error) {
	id := uuid.Nil
	if customer != nil {
		id = *customer
	}
	return s.cfg.Host(ctx, q, id)
}

// Subscribers returns the job that sends the answers.
func (s *Service) Subscribers() []jobs.Subscriber {
	return []jobs.Subscriber{{Name: "support", Types: []string{eventAnswered}, Handle: s.deliver}}
}

// sendAnswer has a message of the staff's sent to all who take part in a ticket.
func (s *Service) sendAnswer(ctx context.Context, tx pgx.Tx, q *db.Queries, ticket, message uuid.UUID) error {
	if ok, err := s.cfg.Emails(ctx, q); err != nil || !ok {
		return err
	}
	people, err := q.TicketPeople(ctx, ticket)
	if err != nil {
		return err
	}
	for _, p := range people {
		if err := s.cfg.Publish(ctx, tx, jobs.Event{Type: eventAnswered, Subject: message.String(), Data: map[string]string{dataPerson: p.ID.String()}}); err != nil {
			return err
		}
	}
	return nil
}

// tellStaff writes to the staff about something new in a ticket: to whoever looks after it, or
// else to all who want to hear of its topic.
func (s *Service) tellStaff(ctx context.Context, tx pgx.Tx, q *db.Queries, t db.Ticket, isNew bool, customer, name, body string) error {
	subject, text := staffNotice(t, isNew, customer, name, body, s.cfg.PublicURL)
	if t.TakenBy != nil {
		if told, err := s.cfg.Tell(ctx, tx, q, *t.TakenBy, notices.TicketsMine, subject, text); err != nil || told {
			return err
		}
	}
	_, err := s.cfg.Tell(ctx, tx, q, uuid.Nil, aboutTopic[t.Topic], subject, text)
	return err
}
