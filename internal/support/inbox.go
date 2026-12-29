// SPDX-License-Identifier: AGPL-3.0-only

package support

import (
	"cmp"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	supportv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/support/v1"
	"github.com/yacineoualid/innkeeper/internal/jobs"
	"github.com/yacineoualid/innkeeper/internal/notices"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
	"github.com/yacineoualid/innkeeper/internal/support/mailbox"
)

const (
	// visitEvery is how often the mailboxes are looked into, and atOnce how many at a time.
	visitEvery = time.Minute
	atOnce     = 4
	// aVisit is how many emails are fetched in one visit. The others come with the next one.
	aVisit = 100
	// tries is how often an email is tried that makes trouble.
	tries = 3
	// keepEmails is how long emails stay in the mailbox, and here as a whole.
	keepEmails = 30 * 24 * time.Hour
	// tellAfter is after how long a mailbox that cannot be read is told to the staff.
	tellAfter = time.Hour

	// fromOne bounds the emails of one address, and fromStrangers the new tickets of all of
	// whom nobody is sure, both in an hour. What is above that stands aside.
	fromOne       = 20
	fromStrangers = 100
	// mostRoom bounds what is kept of whole emails. The words in the tickets do not count.
	mostRoom = 2 << 30
	// maxEmailText bounds the words of an email in a ticket.
	maxEmailText = 50_000
	// maxBegins is how much of an email stands in the list of those that were set aside.
	maxBegins = 300

	outcomeTrial     = "trial"
	outcomeBefore    = "before"
	outcomeTaken     = "taken"
	outcomeSpam      = "spam"
	outcomeHeld      = "held"
	outcomeBroken    = "broken"
	outcomeRefused   = "refused"
	outcomeOwn       = "own"
	outcomeTwice     = "twice"
	outcomeAutomatic = "automatic"
)

func mailboxAAD(id uuid.UUID) []byte { return []byte("support mailbox " + id.String()) }

// RunMailboxes fetches emails, until ctx ends.
func (s *Service) RunMailboxes(ctx context.Context) {
	tick := time.NewTicker(visitEvery)
	defer tick.Stop()
	for {
		s.visitAll(ctx)
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		case <-s.wake:
		}
	}
}

func (s *Service) visitAll(ctx context.Context) {
	boxes, err := s.store.Queries().ListSupportMailboxes(ctx)
	if err != nil {
		if ctx.Err() == nil {
			s.log.ErrorContext(ctx, "list the support's mailboxes", "error", err)
		}
		return
	}
	var all sync.WaitGroup
	free := make(chan struct{}, atOnce)
	for _, box := range boxes {
		all.Go(func() {
			free <- struct{}{}
			defer func() { <-free }()
			if err := s.visited(ctx, box, s.visit(ctx, box)); err != nil && ctx.Err() == nil {
				s.log.ErrorContext(ctx, "look into a mailbox of the support", "mailbox", box.Address, "error", err)
			}
		})
	}
	all.Wait()
}

// visited writes down how a visit went.
func (s *Service) visited(ctx context.Context, box db.SupportMailbox, err error) error {
	if ctx.Err() != nil {
		return nil //nolint:nilerr // it ended with the program
	}
	now := s.cfg.Now()
	var why *mailbox.Error
	if !errors.As(err, &why) {
		if err != nil {
			return err
		}
		return s.store.Queries().SetMailboxVisited(ctx, db.SetMailboxVisitedParams{ID: box.ID, Now: now})
	}
	s.log.WarnContext(ctx, "a mailbox of the support cannot be read", "mailbox", box.Address, "problem", why.Reason)
	return s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		tell, err := q.SetMailboxProblem(ctx, db.SetMailboxProblemParams{ID: box.ID, Problem: why.Reason, Now: now, Before: now.Add(-tellAfter)})
		if err != nil || !tell {
			if store.IsNotFound(err) {
				return nil // disconnected meanwhile
			}
			return err
		}
		subject, text := unreadNotice(box.Address, why.Reason, s.cfg.PublicURL)
		_, err = s.cfg.Tell(ctx, tx, q, uuid.Nil, notices.Servers, subject, text)
		return err
	})
}

func (s *Service) account(box db.SupportMailbox) (mailbox.Account, error) {
	password, err := s.cfg.Keyring.Open(box.PasswordSealed, mailboxAAD(box.ID))
	return mailbox.Account{Host: box.Host, Port: int(box.Port), User: box.Username, Password: string(password), Roots: s.cfg.Roots}, err
}

// visit fetches what is new in a mailbox, and deletes there what is old.
func (s *Service) visit(ctx context.Context, box db.SupportMailbox) error {
	q := s.store.Queries()
	a, err := s.account(box)
	if err != nil {
		return err
	}
	v, err := mailbox.Open(ctx, a)
	if err != nil {
		return err
	}
	defer v.Close()
	all, err := v.List()
	if err != nil {
		return err
	}
	rows, err := q.SupportEmailsOf(ctx, box.ID)
	if err != nil {
		return err
	}
	seen := make(map[string]db.SupportEmailsOfRow, len(rows))
	for _, r := range rows {
		seen[r.Uid] = r
	}
	old, fetched := s.cfg.Now().Add(-keepEmails), 0
	there := make([]string, 0, len(all))
	for _, e := range all {
		there = append(there, e.UID)
		r, ok := seen[e.UID]
		switch {
		case ok && (r.Outcome == outcomeTrial || r.Outcome != outcomeBefore && r.CameAt.Before(old)):
			if err := v.Delete(e); err != nil {
				return err
			}
		case !ok && fetched < aVisit:
			fetched++
			outcome, err := s.fetch(ctx, v, box, e)
			if err != nil {
				return err
			}
			if outcome == outcomeTrial {
				if err := v.Delete(e); err != nil {
					return err
				}
			}
		}
	}
	// Only now does the server delete anything.
	if err := v.Done(); err != nil {
		return err
	}
	return q.ForgetSupportEmails(ctx, db.ForgetSupportEmailsParams{MailboxID: box.ID, Before: old, There: there})
}

// arrived is an email that has come.
type arrived struct {
	mailbox.Email
	raw  []byte
	size int64
	// sure says that it is from whom it says, and large that only its header is here.
	sure, large bool
}

// fetch takes one email in, and returns what it was. One that makes trouble each time is set aside, so
// that it does not stand in the way of the others.
func (s *Service) fetch(ctx context.Context, v *mailbox.Visit, box db.SupportMailbox, e mailbox.Entry) (string, error) {
	in := arrived{size: e.Size, large: e.Size > mailbox.Largest}
	key := box.ID.String() + " " + e.UID
	var err error
	if in.large {
		in.raw, err = v.Top(e)
	} else {
		in.raw, err = v.Fetch(e)
	}
	if err != nil {
		if !s.enough(key) {
			return "", err
		}
		// The connection is of no use after that. The next visit goes on behind it.
		_, terr := s.take(ctx, box, e.UID, in)
		return "", errors.Join(err, terr)
	}
	if in.Email, err = mailbox.Read(in.raw); err == nil {
		mine, merr := s.ownAddresses(ctx)
		if merr != nil {
			return "", merr
		}
		if in.sure, err = mailbox.Sure(ctx, in.raw, in.Email, mine, s.cfg.LookupTXT); err != nil && !s.enough(key) {
			return "", nil // the DNS did not answer: the next visit asks again
		}
	}
	outcome, err := s.take(ctx, box, e.UID, in)
	if err == nil {
		if len(in.Files) > 0 {
			s.wakeScanner()
		}
		return outcome, nil
	}
	if ctx.Err() != nil || !s.enough(key) {
		return "", err
	}
	s.log.ErrorContext(ctx, "an email to the support cannot be taken in", "mailbox", box.Address, "error", err)
	return s.take(ctx, box, e.UID, arrived{size: e.Size})
}

// enough counts how often an email has made trouble, and reports whether it is enough.
func (s *Service) enough(key string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.trouble[key]++; s.trouble[key] < tries {
		return false
	}
	delete(s.trouble, key)
	return true
}

func (s *Service) ownAddresses(ctx context.Context) ([]string, error) {
	boxes, err := s.store.Queries().ListSupportMailboxes(ctx)
	out := make([]string, 0, len(boxes))
	for _, b := range boxes {
		out = append(out, b.Address)
	}
	return out, err
}

// digest is the same for an email that came to two mailboxes. nil if it has no name.
func (in arrived) digest() []byte {
	if in.ID == "" {
		return nil
	}
	sum := sha256.Sum256([]byte(in.Address + "\x00" + in.ID))
	return sum[:]
}

// take keeps an email that is new in a mailbox, and returns what it was.
func (s *Service) take(ctx context.Context, box db.SupportMailbox, uid string, in arrived) (outcome string, err error) {
	err = s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		if err := q.LockSupportEmails(ctx); err != nil {
			return err
		}
		box, err := q.GetSupportMailbox(ctx, box.ID)
		if store.IsNotFound(err) {
			return nil // disconnected meanwhile
		}
		if err != nil {
			return err
		}
		id, err := q.AddSupportEmail(ctx, db.AddSupportEmailParams{MailboxID: box.ID, Uid: uid, Digest: in.digest(), Now: s.cfg.Now()})
		if store.IsNotFound(err) {
			return nil // another one has just taken it
		}
		if err != nil {
			return err
		}
		if outcome, err = s.sort(ctx, tx, q, box, id, in); err != nil {
			return err
		}
		return q.SetSupportEmailOutcome(ctx, db.SetSupportEmailOutcomeParams{ID: id, Outcome: outcome})
	})
	return outcome, err
}

// sort sees what an email is, and does with it what belongs to that. It returns its outcome.
func (s *Service) sort(ctx context.Context, tx pgx.Tx, q *db.Queries, box db.SupportMailbox, id uuid.UUID, in arrived) (string, error) {
	now := s.cfg.Now()
	if box.Trial != "" && strings.Contains(in.Subject, box.Trial) {
		return outcomeTrial, q.SetMailboxTrialCame(ctx, db.SetMailboxTrialCameParams{ID: box.ID, Now: now})
	}
	if in.Address == "" {
		return outcomeBroken, s.keep(ctx, q, id, in, kept{})
	}
	// Our own notices would make tickets, of which there would be notices.
	mine, err := s.ownAddresses(ctx)
	if err != nil {
		return "", err
	}
	sender, err := s.cfg.Sender(ctx, q)
	if err != nil {
		return "", err
	}
	if in.Address == strings.ToLower(sender) || slices.Contains(mine, in.Address) {
		return outcomeOwn, nil
	}
	if refused, err := q.IsRefused(ctx, sendersOf(in.Address)); err != nil || refused {
		return outcomeRefused, err
	}
	if d := in.digest(); d != nil {
		if twice, err := q.SupportEmailCameTwice(ctx, db.SupportEmailCameTwiceParams{Digest: d, ID: id, Since: now.Add(-keepEmails)}); err != nil || twice {
			return outcomeTwice, err
		}
	}
	at, err := belongs(ctx, q, in)
	if err != nil {
		return "", err
	}
	if in.Automatic && at.ticket != nil {
		// No answer to an absence, or two machines write to each other for ever (RFC 3834).
		if in.Bounced {
			err = q.InsertTicketRemark(ctx, db.InsertTicketRemarkParams{TicketID: at.ticket.ID, Body: bouncedRemark(in), Now: now})
		}
		return outcomeAutomatic, err
	}
	hour := now.Add(-time.Hour)
	n, err := q.CountEmailsFrom(ctx, db.CountEmailsFromParams{Sender: in.Address, Since: hour})
	if err != nil {
		return "", err
	}
	outcome := outcomeTaken
	switch {
	case n >= fromOne:
		outcome = outcomeHeld
	case in.Spam && !at.takesPart:
		outcome = outcomeSpam
	case at.ticket == nil && !in.sure:
		if n, err = q.CountEmailsOfStrangers(ctx, hour); err != nil {
			return "", err
		}
		if n >= fromStrangers {
			outcome = outcomeHeld
		}
	}
	if outcome != outcomeTaken {
		return outcome, s.keep(ctx, q, id, in, kept{})
	}
	k, err := s.file(ctx, tx, q, box, in, at)
	if err != nil {
		return "", err
	}
	return outcomeTaken, s.keep(ctx, q, id, in, k)
}

// sendersOf returns what can be refused of an address: itself, its domain and all above it.
func sendersOf(address string) []string {
	out := []string{address}
	_, domain, _ := strings.Cut(address, "@")
	for domain != "" {
		out = append(out, domain)
		_, domain, _ = strings.Cut(domain, ".")
	}
	return out
}

// place is where an email belongs.
type place struct {
	ticket *db.Ticket
	// named says that it repeats the name of the ticket, which only those know who got an email
	// about it. takesPart says that answers go to the address that it is from.
	named, takesPart bool
}

var (
	threadName   = regexp.MustCompile(`(?:^|[^0-9a-f])([0-9a-f]{40})@`)
	ticketNumber = regexp.MustCompile(`(?i)\bT-[2-9A-HJKMNP-TV-Z]{4}-[2-9A-HJKMNP-TV-Z]{4}\b`)
)

// belongs finds the ticket that an email answers (ADR-0054, decision 13).
func belongs(ctx context.Context, q *db.Queries, in arrived) (place, error) {
	var out place
	answers := strings.Join(in.Answers, " ")
	if in.Bounced {
		answers += " " + string(in.raw) // the email that did not arrive is in there
	}
	var names []string
	for _, m := range threadName.FindAllStringSubmatch(answers, 100) {
		names = append(names, m[1])
	}
	if len(names) > 0 {
		t, err := q.TicketByThread(ctx, names)
		if t, err = whereItIs(ctx, q, t, err); err != nil && !store.IsNotFound(err) {
			return out, err
		}
		if err == nil {
			out.ticket, out.named = &t, true
		}
	}
	if number := ticketNumber.FindString(in.Subject); out.ticket == nil && number != "" {
		t, err := q.TicketByNumber(ctx, strings.ToUpper(number))
		if t, err = whereItIs(ctx, q, t, err); err != nil && !store.IsNotFound(err) {
			return out, err
		}
		if err == nil {
			out.ticket = &t
		}
	}
	if out.ticket == nil {
		return out, nil
	}
	var err error
	if out.takesPart, err = q.TakesPartInTicket(ctx, db.TakesPartInTicketParams{TicketID: out.ticket.ID, Email: in.Address}); err != nil {
		return out, err
	}
	if !out.named && !out.takesPart && !in.Bounced {
		out.ticket = nil // anybody can write a number into a subject
	}
	return out, nil
}

// kept is what became of an email that is in a ticket.
type kept struct {
	ticket, message *uuid.UUID
	confirmed       bool
}

// keep keeps an email as a whole, if there is room.
func (s *Service) keep(ctx context.Context, q *db.Queries, id uuid.UUID, in arrived, k kept) error {
	room, err := q.SupportEmailRoom(ctx)
	if err != nil {
		return err
	}
	raw := in.raw
	if room+int64(len(raw)) > mostRoom {
		raw = nil
	}
	return q.AddSupportEmailText(ctx, db.AddSupportEmailTextParams{
		EmailID: id, TicketID: k.ticket, MessageID: k.message, Sender: in.Address, Name: in.Name, Subject: in.Subject, Begins: cut(in.Text, maxBegins), Sure: in.sure, Size: in.size, Raw: raw,
		Confirmed: k.confirmed, Now: s.cfg.Now(),
	})
}

func cut(text string, most int) string {
	if r := []rune(text); len(r) > most {
		return strings.TrimSpace(string(r[:most])) + "…"
	}
	return text
}

// personAt returns whose address it is, and nil if it is nobody's. Whoever is with two brands has two
// accounts (ADR-0067): then it is the one that may read the ticket, and without a ticket nobody can say
// which of them writes.
func personAt(ctx context.Context, q *db.Queries, address string, ticket *uuid.UUID) (*db.PeopleAtRow, error) {
	all, err := q.PeopleAt(ctx, db.PeopleAtParams{Email: address, TicketID: ticket})
	if err != nil {
		return nil, err
	}
	for i := range all {
		if all[i].Reads || len(all) == 1 {
			return &all[i], nil
		}
	}
	return nil, nil //nolint:nilnil // nobody, or one of several
}

// file puts an email into its ticket, or makes one.
func (s *Service) file(ctx context.Context, tx pgx.Tx, q *db.Queries, box db.SupportMailbox, in arrived, at place) (kept, error) {
	now := s.cfg.Now()
	// Who it is, if that is sure. Whoever knows the name of the ticket and has the address of somebody
	// who takes part is that one, too, as far as the ticket goes.
	var who *db.PeopleAtRow
	if in.sure || at.named && at.takesPart {
		var of *uuid.UUID
		if at.ticket != nil {
			of = &at.ticket.ID
		}
		var err error
		if who, err = personAt(ctx, q, in.Address, of); err != nil {
			return kept{}, err
		}
	}
	reads := who != nil && who.Reads
	known := at.takesPart && (in.sure || at.named) || reads
	t, isNew := at.ticket, false
	if t == nil || t.State == stateClosed && t.Since.Before(now.Add(-goesOnFor)) {
		var before *db.Ticket
		if known {
			before = t
		}
		made, err := s.fromEmail(ctx, q, box, in, who, before)
		if err != nil {
			return kept{}, err
		}
		t, isNew, known = &made, true, in.sure || before != nil
	}
	p := db.InsertTicketEmailParams{
		TicketID: t.ID, Name: cmp.Or(in.Name, in.Address), Body: cut(in.Text, maxEmailText), Now: now, Sender: in.Address, Sure: in.sure, Hidden: !known, Quoted: cut(in.Quoted, maxEmailText), TooLarge: in.large,
	}
	if who != nil {
		p.UserID, p.Name = &who.ID, who.Name
	}
	message, err := q.InsertTicketEmail(ctx, p)
	if err != nil {
		return kept{}, err
	}
	if err := s.keepAttached(ctx, q, message, in); err != nil {
		return kept{}, err
	}
	if isNew && who != nil {
		// Of several customers, nobody knows for which one they ask: then they read it in no panel yet.
		var err error
		if reads, err = q.MayReadTicket(ctx, db.MayReadTicketParams{TicketID: t.ID, UserID: who.ID}); err != nil {
			return kept{}, err
		}
	}
	switch {
	case reads:
		err = q.AddTicketPerson(ctx, db.AddTicketPersonParams{TicketID: t.ID, UserID: who.ID})
	case isNew:
		err = q.AddTicketWriter(ctx, db.AddTicketWriterParams{TicketID: t.ID, Email: in.Address, Name: in.Name, Now: now})
	}
	if err != nil {
		return kept{}, err
	}
	if !isNew {
		if err := arrives(ctx, q, t); err != nil {
			return kept{}, err
		}
		if err := q.SetTicketState(ctx, db.SetTicketStateParams{ID: t.ID, State: stateOpen, Now: now}); err != nil {
			return kept{}, err
		}
	}
	out := kept{ticket: &t.ID, message: &message}
	customer := ""
	if t.CustomerID != nil {
		c, err := q.GetCustomer(ctx, *t.CustomerID)
		if err != nil {
			return out, err
		}
		customer = c.Name
	}
	n := news{ticket: *t, isNew: isNew, customer: customer, name: p.Name, body: p.Body, sender: in.Address, unsure: !in.sure}
	if err := s.tellStaff(ctx, tx, q, n); err != nil {
		return out, err
	}
	if isNew {
		out.confirmed, err = s.confirm(ctx, tx, q, *t, in)
	}
	return out, err
}

// fromEmail makes a ticket. before is one that was closed for too long to go on.
func (s *Service) fromEmail(ctx context.Context, q *db.Queries, box db.SupportMailbox, in arrived, who *db.PeopleAtRow, before *db.Ticket) (db.Ticket, error) {
	row := db.InsertTicketParams{Topic: box.Topic, State: stateOpen, Now: s.cfg.Now(), MailboxID: &box.ID}
	switch {
	case before != nil:
		row.CustomerID, row.Topic, row.ProjectID, row.DomainID, row.InvoiceID, row.About, row.Follows = before.CustomerID, before.Topic, before.ProjectID, before.DomainID, before.InvoiceID, before.About, &before.ID
	case who != nil:
		places, err := placesOf(ctx, q, who.ID)
		if err != nil {
			return db.Ticket{}, err
		}
		// With several, the staff say for which one it is.
		if len(places) == 1 {
			if err := askedAt(ctx, q, &row, places[0]); err != nil {
				return db.Ticket{}, err
			}
		}
	}
	if who != nil {
		row.AskedBy = &who.ID
	}
	h, err := s.host(ctx, q, row.CustomerID)
	if err != nil {
		return db.Ticket{}, err
	}
	row.Language = h.Language
	row.Subject = cmp.Or(cut(in.Subject, maxSubject-1), wordsOf(h.Language).noSubject)
	row.Number, row.Thread = newTicket()
	return q.InsertTicket(ctx, row)
}

// askedAt says whose a ticket is of somebody who has only one place to ask from.
func askedAt(ctx context.Context, q *db.Queries, row *db.InsertTicketParams, p *supportv1.HelpPlace) error {
	if p.GetCustomerId() != "" {
		id, err := uuid.Parse(p.GetCustomerId())
		row.CustomerID = &id
		return err
	}
	id, err := uuid.Parse(p.GetProjects()[0].GetId()) // a guest
	if err != nil {
		return err
	}
	project, err := q.GetHostingAccount(ctx, id)
	row.ProjectID, row.CustomerID, row.About = &id, project.CustomerID, project.Name
	return err
}

// confirm has whoever wrote get the number of their ticket: once a day, and only if it is sure who they
// are. Otherwise Innkeeper would write to whomever somebody puts into the line From.
func (s *Service) confirm(ctx context.Context, tx pgx.Tx, q *db.Queries, t db.Ticket, in arrived) (bool, error) {
	if !in.sure || in.Automatic {
		return false, nil
	}
	if ok, err := s.cfg.Emails(ctx, q); err != nil || !ok {
		return false, err
	}
	if got, err := q.GotTheirNumber(ctx, db.GotTheirNumberParams{Sender: in.Address, Since: s.cfg.Now().Add(-24 * time.Hour)}); err != nil || got {
		return false, err
	}
	return true, s.cfg.Publish(ctx, tx, jobs.Event{Type: eventReceived, Subject: t.ID.String(), Data: map[string]string{dataAddress: in.Address}})
}

// bouncedRemark tells the staff that an answer did not arrive.
func bouncedRemark(in arrived) string {
	return fmt.Sprintf("An email about this ticket did not arrive. The mail server writes:\n\n%s", cut(cmp.Or(in.Text, in.Subject), quoted))
}
