// SPDX-License-Identifier: AGPL-3.0-only

// Package support is the support desk (ADR-0054): customers ask, and the staff answer. What
// comes in was written by strangers, and is text and nothing else, wherever it is shown.
package support

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/x509"
	"encoding/hex"
	"log/slog"
	"sync"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	supportv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/support/v1"
	"github.com/yacineoualid/innkeeper/gen/go/innkeeper/support/v1/supportv1connect"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/brands"
	"github.com/yacineoualid/innkeeper/internal/hosting/suspend"
	"github.com/yacineoualid/innkeeper/internal/jobs"
	"github.com/yacineoualid/innkeeper/internal/mailer"
	"github.com/yacineoualid/innkeeper/internal/notices"
	"github.com/yacineoualid/innkeeper/internal/sales/form"
	"github.com/yacineoualid/innkeeper/internal/secrets"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

const (
	// eventAnswered has somebody get an answer of the staff by email. Its subject is the message,
	// and its data has the person.
	eventAnswered = "support.answered"
	dataPerson    = "person"
	// eventReceived has whoever wrote an email get the number of their ticket, which is its
	// subject, at an address in its data. dataAddress is also where an answer goes to somebody
	// without an account.
	eventReceived = "support.received"
	dataAddress   = "address"
	// eventTrial has an email sent to a mailbox, with a word in it by which it is known.
	eventTrial = "support.trial"
	dataTrial  = "trial"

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
	Send func(ctx context.Context, brand uuid.UUID, m mailer.Email) error
	// Tell has an email sent to those of the staff who want to hear of something: to one of
	// them, or with uuid.Nil to all. It reports whether anybody did.
	Tell func(ctx context.Context, tx pgx.Tx, q *db.Queries, to uuid.UUID, k notices.Kind, subject, text string) (bool, error)
	// TellReseller is Tell for the people of a reseller who answer tickets.
	TellReseller func(ctx context.Context, tx pgx.Tx, q *db.Queries, reseller, to uuid.UUID, k notices.Kind, subject, text string) (bool, error)
	// Publish adds an event to a transaction.
	Publish func(ctx context.Context, tx pgx.Tx, e jobs.Event) error
	// Sender is the address that emails from here are from. Empty if there are none.
	Sender func(ctx context.Context, q *db.Queries) (string, error)
	// Keyring seals the passwords of mailboxes.
	Keyring *secrets.Keyring
	// Ask sends a request to a server's agent.
	Ask func(ctx context.Context, node uuid.UUID, req *agentv1.AgentRequest, timeout time.Duration) (*agentv1.AgentResponse, error)
	// Answered hears what somebody answered, in the transaction. It may be nil.
	Answered func(ctx context.Context, q *db.Queries, ticket, user uuid.UUID, text string) error
	// Scanner looks at files for viruses.
	Scanner Scanner
	// LookupTXT asks the DNS for the keys with which emails are signed.
	LookupTXT func(ctx context.Context, name string) ([]string, error)
	// Roots are the certificate authorities that a mailbox's may be from; nil means the system's.
	Roots *x509.CertPool
	Now   func() time.Time
}

// Service implements the HelpService, the DeskService, the MailboxService and the TicketFileService.
type Service struct {
	store         *store.Store
	cfg           Config
	log           *slog.Logger
	writes, files *auth.Limiter
	// looking has one file looked at at a time, and scan has those seen to that wait.
	looking, scan chan struct{}
	// wake has the mailboxes looked into at once.
	wake chan struct{}

	mu sync.Mutex
	// trouble counts how often an email could not be taken in.
	trouble map[string]int
}

var (
	_ supportv1connect.HelpServiceHandler           = (*Service)(nil)
	_ supportv1connect.DeskServiceHandler           = (*Service)(nil)
	_ supportv1connect.SupportNumbersServiceHandler = (*Service)(nil)
	_ supportv1connect.BesideServiceHandler         = (*Service)(nil)
	_ supportv1connect.TicketFileServiceHandler     = (*Service)(nil)
	_ supportv1connect.MailboxServiceHandler        = (*Service)(nil)
)

// New returns the service. Subscribe its Subscribers to the job runner, and run it.
func New(st *store.Store, cfg Config, log *slog.Logger) *Service {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	return &Service{store: st, cfg: cfg, log: log, writes: auth.NewLimiter(writeBurst, writeRefill, cfg.Now), files: auth.NewLimiter(fileBurst, fileRefill, cfg.Now), looking: make(chan struct{}, 1), scan: make(chan struct{}, 1), wake: make(chan struct{}, 1), trouble: map[string]int{}}
}

// Register adds the services to the web API's server.
func (s *Service) Register(server *connect.Server) {
	supportv1connect.RegisterHelpServiceHandler(server, s)
	supportv1connect.RegisterDeskServiceHandler(server, s)
	supportv1connect.RegisterSupportNumbersServiceHandler(server, s)
	supportv1connect.RegisterMailboxServiceHandler(server, s)
	supportv1connect.RegisterTicketFileServiceHandler(server, s)
	supportv1connect.RegisterBesideServiceHandler(server, s)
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
	if err := q.ForgetSupportEmailTexts(ctx, now.Add(-keepEmails)); err != nil {
		return err
	}
	if err := q.DeleteUnsentTicketFiles(ctx, now.Add(-unsentFor)); err != nil {
		return err
	}
	if n, err := q.ClearTicketFiles(ctx, now.AddDate(0, -filesFor, 0)); err != nil {
		return err
	} else if n > 0 {
		s.log.InfoContext(ctx, "deleted files of tickets that were closed long ago", "files", n)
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
	if err != nil {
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
	people, err := s.reached(ctx, q, row.Ticket.ID)
	if err != nil {
		return err
	}
	for _, r := range people {
		if r.data()[dataPerson] != e.Data[dataPerson] || r.data()[dataAddress] != e.Data[dataAddress] {
			continue
		}
		brand, h, address, err := s.from(ctx, q, row.Ticket)
		if err != nil {
			return err
		}
		files, later, more, err := goAlong(ctx, q, id)
		if err != nil {
			return err
		}
		if later {
			return jobs.Again(scanEvery)
		}
		subject, text := answered(row.Ticket, row.TicketMessage, h.Name, s.cfg.PublicURL, r.person != uuid.Nil, address != "", more)
		return s.cfg.Send(ctx, brand, mailer.Email{To: r.email, From: h.Name, ReplyTo: cmp.Or(address, h.Email), Subject: subject, Text: text, Thread: row.Ticket.Thread, Person: true, Files: files})
	}
	return nil // they take no part any more
}

// reached is somebody who gets the answers in a ticket by email.
type reached struct {
	// person is unset for somebody without an account.
	person uuid.UUID
	email  string
}

func (r reached) data() map[string]string {
	if r.person == uuid.Nil {
		return map[string]string{dataAddress: r.email}
	}
	return map[string]string{dataPerson: r.person.String()}
}

func (s *Service) reached(ctx context.Context, q *db.Queries, ticket uuid.UUID) ([]reached, error) {
	people, err := q.TicketPeople(ctx, ticket)
	if err != nil {
		return nil, err
	}
	var out []reached
	for _, p := range people {
		if p.Reads && p.Confirmed {
			out = append(out, reached{p.ID, p.Email})
		}
	}
	writers, err := q.TicketWriters(ctx, ticket)
	for _, w := range writers {
		out = append(out, reached{email: w.Email})
	}
	return out, err
}

// from is who writes to a customer, in the name of which brand, and the address at which their answers
// arrive here. That is empty if there is no mailbox.
func (s *Service) from(ctx context.Context, q *db.Queries, t db.Ticket) (uuid.UUID, suspend.Host, string, error) {
	brand, err := q.BrandOfTicket(ctx, t.ID)
	if err != nil {
		return brand, suspend.Host{}, "", err
	}
	h, err := s.host(brands.With(ctx, brands.Brand{ID: brand}), q, t.CustomerID)
	if err != nil {
		return brand, h, "", err
	}
	address, err := q.AnswersGoTo(ctx, db.AnswersGoToParams{BrandID: brand, ID: t.MailboxID, Topic: t.Topic})
	if store.IsNotFound(err) {
		return brand, h, "", nil
	}
	return brand, h, address, err
}

// sendReceived tells whoever wrote an email that it is here.
func (s *Service) sendReceived(ctx context.Context, e jobs.Event) error {
	id, err := uuid.Parse(e.Subject)
	if err != nil {
		return jobs.GiveUp(err)
	}
	q := s.store.Queries()
	rows, err := q.ListTickets(ctx, db.ListTicketsParams{ID: &id, Most: 1})
	if err != nil || len(rows) == 0 {
		return err
	}
	t := rows[0].Ticket
	brand, h, address, err := s.from(ctx, q, t)
	if err != nil {
		return err
	}
	subject, text := received(t, h.Name)
	return s.cfg.Send(ctx, brand, mailer.Email{To: e.Data[dataAddress], From: h.Name, ReplyTo: cmp.Or(address, h.Email), Subject: subject, Text: text, Thread: t.Thread, Language: t.Language})
}

func (s *Service) handle(ctx context.Context, e jobs.Event) error {
	switch e.Type {
	case eventReceived:
		return s.sendReceived(ctx, e)
	case eventTrial:
		return s.sendTrial(ctx, e)
	}
	return s.deliver(ctx, e)
}

func (s *Service) host(ctx context.Context, q *db.Queries, customer *uuid.UUID) (suspend.Host, error) {
	id := uuid.Nil
	if customer != nil {
		id = *customer
	}
	return s.cfg.Host(ctx, q, id)
}

// Subscribers returns the job that sends emails.
func (s *Service) Subscribers() []jobs.Subscriber {
	return []jobs.Subscriber{{Name: "support", Types: []string{eventAnswered, eventReceived, eventTrial}, Handle: s.handle}}
}

// sendAnswer has a message of the staff's sent to all who take part in a ticket.
func (s *Service) sendAnswer(ctx context.Context, tx pgx.Tx, q *db.Queries, ticket, message uuid.UUID) error {
	if ok, err := s.cfg.Emails(ctx, q); err != nil || !ok {
		return err
	}
	people, err := s.reached(ctx, q, ticket)
	if err != nil {
		return err
	}
	for _, r := range people {
		if err := s.cfg.Publish(ctx, tx, jobs.Event{Type: eventAnswered, Subject: message.String(), Data: r.data()}); err != nil {
			return err
		}
	}
	return nil
}

// tellStaff writes to those who answer a ticket about something new in it, who are the staff or a
// reseller's people: to whoever looks after it, or else to all who want to hear of its topic.
func (s *Service) tellStaff(ctx context.Context, tx pgx.Tx, q *db.Queries, n news) error {
	subject, text := staffNotice(n, s.cfg.PublicURL)
	tell := s.cfg.Tell
	if of := n.ticket.ResellerID; of != nil {
		tell = func(ctx context.Context, tx pgx.Tx, q *db.Queries, to uuid.UUID, k notices.Kind, subject, text string) (bool, error) {
			return s.cfg.TellReseller(ctx, tx, q, *of, to, k, subject, text)
		}
	}
	if n.ticket.TakenBy != nil {
		if told, err := tell(ctx, tx, q, *n.ticket.TakenBy, notices.TicketsMine, subject, text); err != nil || told {
			return err
		}
	}
	_, err := tell(ctx, tx, q, uuid.Nil, aboutTopic[n.ticket.Topic], subject, text)
	return err
}
