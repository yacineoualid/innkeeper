// SPDX-License-Identifier: AGPL-3.0-only

package oldbilling

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	billingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/billing/v1"
	oldbillingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/oldbilling/v1"
	salesv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/sales/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/billing"
	"github.com/yacineoualid/innkeeper/internal/billing/paper"
	"github.com/yacineoualid/innkeeper/internal/identity"
	"github.com/yacineoualid/innkeeper/internal/mailer"
	"github.com/yacineoualid/innkeeper/internal/sales"
	"github.com/yacineoualid/innkeeper/internal/sales/form"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// The letter that says to a customer where everything is now (ADR-0071, decisions 19 to 21). The host sends it once it has looked, to one,
// to some or to all.

const (
	letterWaiting = "waiting"
	letterSent    = "sent"
	letterFailed  = "failed"

	// invitedFor is how long an invitation holds that comes with it: people are away for a week.
	invitedFor = 14 * 24 * time.Hour
	// silentAfter is after how long somebody can be written to again.
	silentAfter = 3 * 24 * time.Hour
	longestNote = 2000
	// anExample stands where the link would be, for whoever looks at a letter.
	anExample = "/invite#token=…"
)

var letterStates = map[string]oldbillingv1.OldLetterState{
	letterWaiting: oldbillingv1.OldLetterState_OLD_LETTER_STATE_WAITING, letterSent: oldbillingv1.OldLetterState_OLD_LETTER_STATE_SENT, letterFailed: oldbillingv1.OldLetterState_OLD_LETTER_STATE_FAILED,
}

var errNobodyToWrite = connect.NewError(connect.CodeFailedPrecondition, "nobody knows an email address of theirs: enter one in their billing details")

// letter is one that is about to be written.
type letter struct {
	org   db.Organization
	to    []string
	knows bool // they get in by themselves
	paper.MovedLetter
}

// letterFor works out what a client is written.
func (s *Service) letterFor(ctx context.Context, q *db.Queries, seller db.Seller, row db.OldClient, note string) (*letter, error) {
	out := &letter{}
	var err error
	if out.org, err = q.GetCustomer(ctx, *row.CustomerID); err != nil {
		return nil, err
	}
	brand, err := s.cfg.Brands.Get(ctx, q, out.org.BrandID)
	if err != nil {
		return nil, err
	}
	out.Host, out.Link, out.Note = cmp.Or(brand.Name, seller.TradeName, seller.LegalName), brand.URL, note
	if out.Language, err = sales.LanguageOf(ctx, q, out.org.ID); err != nil {
		return nil, err
	}
	if out.to, out.knows, err = s.addresses(ctx, q, seller.ID, row); err != nil {
		return nil, err
	}
	if row.WayID != nil {
		w, err := q.WayByID(ctx, *row.WayID)
		if err != nil && !store.IsNotFound(err) {
			return nil, err
		}
		if err == nil && w.RemovedAt == nil {
			out.Card = &billingv1.Way{Kind: w.Kind, Brand: w.Brand, Last4: w.Last4}
		}
	}
	switch row.Card {
	case cardElsewhere, string(billing.WayGone), string(billing.WayTaken):
		keeps, err := q.KeepsWay(ctx, out.org.ID)
		if err != nil {
			return nil, err
		}
		out.AskCard = !keeps
	}
	return out, s.owing(ctx, q, seller.ID, out)
}

// owing puts in what is to be paid, and what they have.
func (s *Service) owing(ctx context.Context, q *db.Queries, seller uuid.UUID, l *letter) error {
	owed, err := q.OwedByCustomer(ctx, db.OwedByCustomerParams{CustomerID: l.org.ID, SellerID: &seller, Now: s.now()})
	if err != nil {
		return err
	}
	for _, o := range owed {
		if o.Owed <= 0 {
			continue
		}
		open, err := q.OpenInvoices(ctx, db.OpenInvoicesParams{SellerID: seller, CustomerID: l.org.ID, Currency: o.Currency})
		if err != nil {
			return err
		}
		l.Open, l.Bills = &salesv1.Money{Units: o.Owed, Currency: o.Currency}, len(open)
	}
	credit, err := q.CreditOfCustomer(ctx, db.CreditOfCustomerParams{SellerID: seller, CustomerID: l.org.ID})
	for _, c := range credit {
		if c.Credit > 0 {
			l.Credit = &salesv1.Money{Units: c.Credit, Currency: c.Currency}
		}
	}
	return err
}

// addresses are where somebody of a client reads what is written to them: the owners who get in by themselves, or else the address that
// they had there.
func (s *Service) addresses(ctx context.Context, q *db.Queries, seller uuid.UUID, row db.OldClient) (to []string, knows bool, err error) {
	owners, err := q.OwnersOf(ctx, *row.CustomerID)
	if err != nil {
		return nil, false, err
	}
	for _, o := range owners {
		if o.GetsIn {
			to = append(to, o.Email)
		}
	}
	if len(to) > 0 {
		return to, true, nil
	}
	if kept, _, _, err := s.kept(ctx, q, seller); err == nil {
		if c := kept.Book.Clients[row.Client]; c != nil {
			if email, err := identity.CheckEmail(strings.ToLower(c.Email)); err == nil {
				return []string{email}, false, nil
			}
		}
	} else if !errors.Is(err, errNone) {
		return nil, false, err
	}
	b, err := q.GetBuyer(ctx, *row.CustomerID)
	if err != nil && !store.IsNotFound(err) {
		return nil, false, err
	}
	if b.Buyer.Email != "" {
		return []string{b.Buyer.Email}, false, nil
	}
	if len(owners) > 0 {
		return []string{owners[0].Email}, false, nil
	}
	return nil, false, errNobodyToWrite
}

// ReadOldLetter implements the OldBillingService.
func (s *Service) ReadOldLetter(ctx context.Context, req *oldbillingv1.ReadOldLetterRequest) (*oldbillingv1.ReadOldLetterResponse, error) {
	note, err := form.Paragraphs("what you have to say", req.GetNote(), longestNote)
	if err != nil {
		return nil, err
	}
	q := s.store.Queries()
	seller, err := asked(ctx, q)
	if err != nil {
		return nil, s.fail(ctx, "read a letter", err)
	}
	row, err := q.GetOldClient(ctx, db.GetOldClientParams{SellerID: seller.ID, Client: int64(min(req.GetNumber(), 1<<62))}) //nolint:gosec // cut off
	if store.IsNotFound(err) || err == nil && (row.State != stateHere || row.CustomerID == nil) {
		return nil, connect.NewError(connect.CodeNotFound, "this client is not here")
	}
	if err != nil {
		return nil, s.fail(ctx, "read a letter", err)
	}
	l, err := s.letterFor(ctx, q, seller, row, note)
	if err != nil {
		return nil, s.fail(ctx, "read a letter", err)
	}
	if !l.knows {
		until := s.now().Add(invitedFor)
		l.Link, l.Until = l.Link+anExample, &until
	}
	out := &oldbillingv1.ReadOldLetterResponse{To: l.to}
	out.Subject, out.Text = l.Letter()
	return out, nil
}

// WriteToOldClients implements the OldBillingService.
func (s *Service) WriteToOldClients(ctx context.Context, req *oldbillingv1.WriteToOldClientsRequest) (*oldbillingv1.WriteToOldClientsResponse, error) {
	by, err := form.CallerOf(ctx)
	if err != nil {
		return nil, err
	}
	note, err := form.Paragraphs("what you have to say", req.GetNote(), longestNote)
	if err != nil {
		return nil, err
	}
	if (len(req.GetNumbers()) > 0) == (req.GetTo() != oldbillingv1.OldLetterTo_OLD_LETTER_TO_UNSPECIFIED) {
		return nil, form.Invalid("say to whom you write")
	}
	out := &oldbillingv1.WriteToOldClientsResponse{}
	err = s.tx(ctx, func(q *db.Queries) error {
		if err := form.KeepOpen(ctx, q); err != nil {
			return err
		}
		seller, err := asked(ctx, q)
		if err != nil {
			return err
		}
		if ok, err := s.cfg.Emails(ctx, q); err != nil {
			return err
		} else if !ok {
			return connect.NewError(connect.CodeFailedPrecondition, "set up an email relay first, under Settings: without one, no letter goes out")
		}
		if _, err := q.LockOldMove(ctx, seller.ID); err != nil {
			return err
		}
		now := s.now()
		p := db.AskOldLettersParams{SellerID: seller.ID, Now: now, By: by.User, Clients: []int64{}}
		for _, n := range req.GetNumbers() {
			p.Clients = append(p.Clients, int64(min(n, 1<<62))) //nolint:gosec // cut off
		}
		if req.GetTo() == oldbillingv1.OldLetterTo_OLD_LETTER_TO_SILENT {
			since := now.Add(-silentAfter)
			p.SilentSince = &since
		}
		n, err := q.AskOldLetters(ctx, p)
		if err != nil {
			return err
		}
		if n == 0 {
			return connect.NewError(connect.CodeFailedPrecondition, "there is nobody to write to: they are not here yet, or have got their letter")
		}
		if err := q.SetOldLetterNote(ctx, db.SetOldLetterNoteParams{SellerID: seller.ID, Note: note}); err != nil {
			return err
		}
		out.Letters = count(int(n))
		return by.Record(ctx, q, audit.ActionOldClientsWritten, "seller", seller.ID, now, map[string]string{"letters": number(n)})
	})
	if err != nil {
		return nil, s.fail(ctx, "write to clients", err)
	}
	select {
	case s.wakeWriting <- struct{}{}:
	default:
	}
	return out, nil
}

// StopWritingToOldClients implements the OldBillingService.
func (s *Service) StopWritingToOldClients(ctx context.Context, _ *oldbillingv1.StopWritingToOldClientsRequest) (*oldbillingv1.StopWritingToOldClientsResponse, error) {
	err := s.tx(ctx, func(q *db.Queries) error {
		seller, err := asked(ctx, q)
		if err != nil {
			return err
		}
		_, err = q.StopOldLetters(ctx, seller.ID)
		return err
	})
	if err != nil {
		return nil, s.fail(ctx, "stop writing to clients", err)
	}
	return &oldbillingv1.StopWritingToOldClientsResponse{}, nil
}

// RunWriting sends the letters that wait, slowly, until ctx ends. A provider who sees thousands at once takes them for spam.
func (s *Service) RunWriting(ctx context.Context) {
	for {
		wait := s.cfg.LetterPause
		wrote, err := s.WriteOne(ctx)
		switch {
		case err != nil && ctx.Err() == nil:
			s.log.ErrorContext(ctx, "write to clients who came from another billing program", "error", err)
			wait = restAfter
		case !wrote:
			wait = lookEvery
		}
		var wake <-chan struct{}
		if !wrote {
			wake = s.wakeWriting
		}
		select {
		case <-ctx.Done():
			return
		case <-wake:
		case <-time.After(wait):
		}
	}
}

// WriteOne sends the next letter, and reports whether there was one.
func (s *Service) WriteOne(ctx context.Context) (bool, error) {
	q := s.store.Queries()
	row, err := q.NextOldLetter(ctx)
	if store.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	err = s.writeTo(ctx, row)
	if ctx.Err() != nil {
		return false, ctx.Err() // it is written when the control plane starts again
	}
	if err == nil {
		return true, nil
	}
	why := ""
	var said *connect.Error
	var mail *mailer.Error
	switch {
	case errors.As(err, &said):
		why = said.Message()
	case errors.As(err, &mail):
		why = mail.Reason
	default:
		s.log.ErrorContext(ctx, "write to a client who came from another billing program", "client", row.Client, "error", err)
		why = "something went wrong. The control plane's log says what"
	}
	return true, q.OldLetterFailed(ctx, db.OldLetterFailedParams{SellerID: row.SellerID, Client: row.Client, Problem: shorter(sentence(why), mostProblem)})
}

// writeTo sends one letter. The link lets somebody in, so it is made now, and is kept nowhere.
func (s *Service) writeTo(ctx context.Context, row db.OldClient) error {
	var l *letter
	err := s.tx(ctx, func(q *db.Queries) error {
		seller, err := q.GetSellerByID(ctx, row.SellerID)
		if err != nil {
			return err
		}
		day, err := q.GetOldMove(ctx, row.SellerID)
		if err != nil {
			return err
		}
		if l, err = s.letterFor(ctx, q, seller, row, day.OldMove.LetterNote); err != nil || l.knows {
			return err
		}
		if row.LetterAskedBy == nil {
			return connect.NewError(connect.CodeFailedPrecondition, "whoever asked for this letter is gone: ask again")
		}
		if _, err := q.LockCustomer(ctx, l.org.ID); err != nil {
			return err
		}
		// Whom the module has made comes with the invitation, too: they never had a passkey.
		if _, err := q.DropMadeOwners(ctx, l.org.ID); err != nil {
			return err
		}
		now := s.now()
		if err := q.RevokeOpenInvitationsTo(ctx, db.RevokeOpenInvitationsToParams{OrganizationID: l.org.ID, Email: l.to[0], Now: now}); err != nil {
			return err
		}
		token, hash := identity.NewToken()
		until := now.Add(invitedFor)
		inv, err := q.InsertPersonInvitation(ctx, db.InsertPersonInvitationParams{
			OrganizationID: l.org.ID, Email: l.to[0], Role: auth.CustomerOwner, TokenHash: hash, InvitedBy: row.LetterAskedBy, Proves: true, Now: now, ExpiresAt: until,
		})
		if err != nil {
			return err
		}
		if l.Link, err = s.cfg.InvitationURL(ctx, q, l.org.BrandID, token); err != nil {
			return err
		}
		l.Until = &until
		return form.Caller{User: *row.LetterAskedBy}.Record(ctx, q, audit.ActionPersonInvited, "invitation", inv.ID, now, map[string]string{"email": l.to[0], "role": auth.CustomerOwner, "to": l.org.Name, "kind": "customer", "from": itsName})
	})
	if err != nil {
		return err
	}
	subject, text := l.Letter()
	for _, to := range l.to {
		if err := s.cfg.Send(ctx, l.org.BrandID, mailer.Email{To: to, Subject: subject, Text: text, Language: l.Language, Button: mailer.Button{Label: l.ToIt(), URL: l.Link}}); err != nil {
			return err
		}
	}
	// It is on its way whatever happens here.
	return s.store.Queries().OldLetterSent(context.WithoutCancel(ctx), db.OldLetterSentParams{SellerID: row.SellerID, Client: row.Client, Now: s.now(), Addresses: l.to})
}

// lettersMessage is how far it is.
func (s *Service) lettersMessage(ctx context.Context, q *db.Queries, seller uuid.UUID, note string) (*oldbillingv1.OldLetters, error) {
	c, err := q.CountOldLetters(ctx, seller)
	if err != nil {
		return nil, err
	}
	out := &oldbillingv1.OldLetters{Unwritten: count(int(c.Unwritten)), Waiting: count(int(c.Waiting)), Sent: count(int(c.Sent)), Failed: count(int(c.Failed)), Silent: count(int(c.Silent)), Note: note}
	out.CanSend, err = s.cfg.Emails(ctx, q)
	return out, err
}

// withLetter says what became of the letter to one of them.
func withLetter(m *oldbillingv1.OldMover, r db.ListOldMoversRow) {
	m.Letter, m.LetterTo, m.LetterProblem, m.GetsIn = letterStates[r.OldClient.Letter], slices.Clone(r.OldClient.LetterTo), r.OldClient.LetterProblem, r.GetsIn
	if r.OldClient.LetterAt != nil {
		m.LetterAt = timestamppb.New(*r.OldClient.LetterAt)
	}
}
