// SPDX-License-Identifier: AGPL-3.0-only

package support

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net/mail"
	"regexp"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/timestamppb"

	supportv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/support/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/brands"
	"github.com/yacineoualid/innkeeper/internal/jobs"
	"github.com/yacineoualid/innkeeper/internal/mailer"
	"github.com/yacineoualid/innkeeper/internal/sales/form"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
	"github.com/yacineoualid/innkeeper/internal/support/mailbox"
)

// maxAddress is how long an email address can be (RFC 5321).
const maxAddress = 254

var (
	errNoMailbox = connect.NewError(connect.CodeNotFound, "this mailbox is not connected, or was disconnected")
	errNoEmail   = connect.NewError(connect.CodeNotFound, "there is no such email here any more: they are kept for 30 days")

	hostName = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
)

var errNoBrand = connect.NewError(connect.CodeInvalidArgument, "no brand has this ID")

// readAddress reads an email address without a name.
func readAddress(raw string) (string, error) {
	raw = strings.ToLower(strings.TrimSpace(raw))
	a, err := mail.ParseAddress(raw)
	if err != nil || a.Address != raw || len(raw) > maxAddress {
		return "", form.Invalid("this is no email address")
	}
	return raw, nil
}

func (s *Service) mailboxMessage(m db.SupportMailbox) *supportv1.SupportMailbox {
	out := &supportv1.SupportMailbox{
		Id: m.ID.String(), Address: m.Address, Topic: keyOf(topics, m.Topic), Host: m.Host, Port: uint32(m.Port), Username: m.Username, VisitedAt: timestamppb.New(m.VisitedAt), Problem: m.Problem, //nolint:gosec // a port
	}
	if m.BrandID != nil {
		out.BrandId = m.BrandID.String()
	}
	for to, t := range map[**timestamppb.Timestamp]*time.Time{&out.ProblemSince: m.ProblemSince, &out.TrialSentAt: m.TrialSentAt, &out.TrialCameAt: m.TrialCameAt} {
		if t != nil {
			*to = timestamppb.New(*t)
		}
	}
	return out
}

// ListSupportMailboxes implements the MailboxService.
func (s *Service) ListSupportMailboxes(ctx context.Context, _ *supportv1.ListSupportMailboxesRequest) (*supportv1.ListSupportMailboxesResponse, error) {
	q := s.store.Queries()
	all, err := q.ListSupportMailboxes(ctx)
	if err != nil {
		return nil, s.fail(ctx, "list the mailboxes of the support", err)
	}
	out := &supportv1.ListSupportMailboxesResponse{}
	for _, m := range all {
		out.Mailboxes = append(out.Mailboxes, s.mailboxMessage(m))
	}
	if out.Emails, err = s.cfg.Emails(ctx, q); err != nil {
		return nil, s.fail(ctx, "see whether there is a relay for emails", err)
	}
	return out, nil
}

// ConnectSupportMailbox implements the MailboxService.
func (s *Service) ConnectSupportMailbox(ctx context.Context, req *supportv1.ConnectSupportMailboxRequest) (*supportv1.ConnectSupportMailboxResponse, error) {
	by, err := form.CallerOf(ctx)
	if err != nil {
		return nil, err
	}
	topic, err := topicOf(req.GetTopic())
	if err != nil {
		return nil, err
	}
	address, err := readAddress(req.GetAddress())
	if err != nil {
		return nil, err
	}
	a := mailbox.Account{Host: strings.ToLower(strings.TrimSpace(req.GetHost())), Port: mailbox.DefaultPort, Password: req.GetPassword(), Roots: s.cfg.Roots}
	if !hostName.MatchString(a.Host) || len(a.Host) > 253 {
		return nil, form.Invalid("write the name of the server for POP3, such as pop.example.com")
	}
	if p := req.GetPort(); p > 65535 {
		return nil, form.Invalid("the port is a number up to 65535")
	} else if p != 0 {
		a.Port = int(p)
	}
	if a.User, err = form.Line("the user name", req.GetUsername(), 0, maxAddress); err != nil {
		return nil, err
	}
	a.User = cmp.Or(a.User, address)
	if a.Password == "" || len(a.Password) > 500 {
		return nil, form.Invalid("enter the password of the mailbox")
	}
	var brand *uuid.UUID
	if !req.GetEveryBrand() {
		of, err := uuid.Parse(cmp.Or(req.GetBrandId(), brands.First.String()))
		if err != nil {
			return nil, errNoBrand
		}
		brand = &of
	}
	before, err := lookInto(ctx, a)
	if err != nil {
		return nil, s.fail(ctx, "look into a mailbox", err)
	}
	now, id := s.cfg.Now(), uuid.New()
	out := &supportv1.ConnectSupportMailboxResponse{}
	err = s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		if err := q.LockSupportEmails(ctx); err != nil {
			return err
		}
		if brand != nil {
			if _, err := q.LockBrand(ctx, *brand); store.IsNotFound(err) {
				return errNoBrand
			} else if err != nil {
				return err
			}
		}
		old, err := q.SupportMailboxAt(ctx, address)
		if err != nil && !store.IsNotFound(err) {
			return err
		}
		isNew := err != nil
		if !isNew {
			if old.Host != a.Host || old.Username != a.User {
				// Another server names its emails in another way, so all of them would be new.
				return connect.NewError(connect.CodeFailedPrecondition, "this address is connected at another server. Disconnect it first")
			}
			id = old.ID
		}
		sealed, err := s.cfg.Keyring.Seal([]byte(a.Password), mailboxAAD(id))
		if err != nil {
			return err
		}
		if isNew {
			if err := q.AddSupportMailbox(ctx, db.AddSupportMailboxParams{ID: id, BrandID: brand, Address: address, Topic: topic, Host: a.Host, Port: int32(a.Port), Username: a.User, PasswordSealed: sealed, Now: now}); err != nil { //nolint:gosec // a port
				return err
			}
			if err := q.AddSupportEmailsBefore(ctx, db.AddSupportEmailsBeforeParams{MailboxID: id, Uids: before, Now: now}); err != nil {
				return err
			}
			out.Before = uint32(len(before)) //nolint:gosec // far below that
		} else if err := q.ChangeSupportMailbox(ctx, db.ChangeSupportMailboxParams{ID: id, BrandID: brand, Topic: topic, Port: int32(a.Port), PasswordSealed: sealed, Now: now}); err != nil { //nolint:gosec // a port
			return err
		}
		if err := s.try(ctx, tx, q, id); err != nil {
			return err
		}
		return by.Record(ctx, q, audit.ActionSupportMailboxConnected, "support_mailbox", id, now, map[string]string{"address": address, "host": a.Host, "username": a.User})
	})
	if err != nil {
		return nil, s.fail(ctx, "connect a mailbox", err)
	}
	out.Id = id.String()
	s.Wake()
	return out, nil
}

// lookInto returns what is in a mailbox already.
func lookInto(ctx context.Context, a mailbox.Account) ([]string, error) {
	forPeople := func(err error) error {
		var why *mailbox.Error
		if errors.As(err, &why) {
			return connect.NewError(connect.CodeFailedPrecondition, strings.TrimSuffix(why.Reason, "."))
		}
		return err
	}
	v, err := mailbox.Open(ctx, a)
	if err != nil {
		return nil, forPeople(err)
	}
	defer v.Close()
	all, err := v.List()
	if err != nil {
		return nil, forPeople(err)
	}
	out := make([]string, 0, len(all))
	for _, e := range all {
		out = append(out, e.UID)
	}
	return out, nil
}

// Wake has the mailboxes looked into now.
func (s *Service) Wake() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// try has an email sent to a mailbox, to see whether both ways work. Without a relay, there is none.
func (s *Service) try(ctx context.Context, tx pgx.Tx, q *db.Queries, id uuid.UUID) error {
	if ok, err := s.cfg.Emails(ctx, q); err != nil || !ok {
		return err
	}
	word := make([]byte, 16)
	_, _ = rand.Read(word) // never fails (crypto/rand)
	trial := hex.EncodeToString(word)
	n, err := q.SetMailboxTried(ctx, db.SetMailboxTriedParams{ID: id, Trial: trial, Now: s.cfg.Now()})
	if err == nil && n == 0 {
		err = errNoMailbox
	}
	if err != nil {
		return err
	}
	return s.cfg.Publish(ctx, tx, jobs.Event{Type: eventTrial, Subject: id.String(), Data: map[string]string{dataTrial: trial}})
}

// sendTrial sends that email.
func (s *Service) sendTrial(ctx context.Context, e jobs.Event) error {
	id, err := uuid.Parse(e.Subject)
	if err != nil {
		return jobs.GiveUp(err)
	}
	box, err := s.store.Queries().GetSupportMailbox(ctx, id)
	if store.IsNotFound(err) || err == nil && box.Trial != e.Data[dataTrial] {
		return nil // disconnected, or there is a later one
	}
	if err != nil {
		return err
	}
	return s.cfg.Send(ctx, brands.First, mailer.Email{
		To: box.Address, Subject: "Innkeeper tries out this address: " + box.Trial,
		Text: "This email shows whether emails to your support arrive in Innkeeper at " + s.cfg.PublicURL + ".\n\nInnkeeper deletes it as soon as it has seen it. If you still find it here after some minutes, Innkeeper does not look into this mailbox.\n",
	})
}

// TrySupportMailbox implements the MailboxService.
func (s *Service) TrySupportMailbox(ctx context.Context, req *supportv1.TrySupportMailboxRequest) (*supportv1.TrySupportMailboxResponse, error) {
	id, err := uuid.Parse(req.GetId())
	if err != nil {
		return nil, errNoMailbox
	}
	err = s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		if ok, err := s.cfg.Emails(ctx, q); err != nil {
			return err
		} else if !ok {
			return connect.NewError(connect.CodeFailedPrecondition, "there is no relay for emails yet: add one in the settings")
		}
		return s.try(ctx, tx, q, id)
	})
	if err != nil {
		return nil, s.fail(ctx, "try out a mailbox", err)
	}
	return &supportv1.TrySupportMailboxResponse{}, nil
}

// DisconnectSupportMailbox implements the MailboxService.
func (s *Service) DisconnectSupportMailbox(ctx context.Context, req *supportv1.DisconnectSupportMailboxRequest) (*supportv1.DisconnectSupportMailboxResponse, error) {
	by, err := form.CallerOf(ctx)
	if err != nil {
		return nil, err
	}
	id, err := uuid.Parse(req.GetId())
	if err != nil {
		return nil, errNoMailbox
	}
	err = s.store.Tx(ctx, func(q *db.Queries) error {
		address, err := q.DeleteSupportMailbox(ctx, id)
		if store.IsNotFound(err) {
			return errNoMailbox
		}
		if err != nil {
			return err
		}
		return by.Record(ctx, q, audit.ActionSupportMailboxDisconnected, "support_mailbox", id, s.cfg.Now(), map[string]string{"address": address})
	})
	if err != nil {
		return nil, s.fail(ctx, "disconnect a mailbox", err)
	}
	return &supportv1.DisconnectSupportMailboxResponse{}, nil
}

var asideReasons = map[supportv1.SetAsideReason]string{
	supportv1.SetAsideReason_SET_ASIDE_REASON_SPAM: outcomeSpam, supportv1.SetAsideReason_SET_ASIDE_REASON_MANY: outcomeHeld, supportv1.SetAsideReason_SET_ASIDE_REASON_BROKEN: outcomeBroken,
}

// ListSetAside implements the MailboxService.
func (s *Service) ListSetAside(ctx context.Context, req *supportv1.ListSetAsideRequest) (*supportv1.ListSetAsideResponse, error) {
	page := min(req.GetPage(), mostPages)
	rows, err := s.store.Queries().ListSetAside(ctx, db.ListSetAsideParams{Most: aPage + 1, Skip: int32(page * aPage)}) //nolint:gosec // at most 10,000
	if err != nil {
		return nil, s.fail(ctx, "list the emails that were set aside", err)
	}
	out := &supportv1.ListSetAsideResponse{More: len(rows) > aPage && page < mostPages}
	for _, r := range rows[:min(len(rows), aPage)] {
		out.Emails = append(out.Emails, &supportv1.SetAside{Id: r.ID.String(), Reason: keyOf(asideReasons, r.Outcome), Sender: r.Sender, Name: r.Name, Sure: r.Sure, Subject: r.Subject, Text: r.Begins, CameAt: timestamppb.New(r.CameAt), Here: r.Here})
	}
	return out, nil
}

// TakeInEmail implements the MailboxService.
func (s *Service) TakeInEmail(ctx context.Context, req *supportv1.TakeInEmailRequest) (*supportv1.TakeInEmailResponse, error) {
	id, err := uuid.Parse(req.GetId())
	if err != nil {
		return nil, errNoEmail
	}
	out := &supportv1.TakeInEmailResponse{}
	err = s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		if err := q.LockSupportEmails(ctx); err != nil {
			return err
		}
		r, err := q.GetSetAside(ctx, id)
		if store.IsNotFound(err) {
			return errNoEmail
		}
		if err != nil {
			return err
		}
		if r.SupportEmailText.Raw == nil {
			return connect.NewError(connect.CodeFailedPrecondition, "there was no room for this email here. It is only in the mailbox")
		}
		if r.SupportEmailText.Sender == "" {
			return connect.NewError(connect.CodeFailedPrecondition, "this email does not say who wrote it, so nobody would get an answer")
		}
		in := arrived{raw: r.SupportEmailText.Raw, size: r.SupportEmailText.Size, sure: r.SupportEmailText.Sure, large: r.SupportEmailText.Size > mailbox.Largest}
		if in.Email, err = mailbox.Read(in.raw); err != nil {
			return err
		}
		box, err := q.GetSupportMailbox(ctx, r.SupportEmail.MailboxID)
		if err != nil {
			return err
		}
		where, err := belongs(ctx, q, in)
		if err != nil {
			return err
		}
		k, err := s.file(ctx, tx, q, box, in, where)
		if err != nil {
			return err
		}
		out.TicketId = k.ticket.String()
		if err := q.SetSupportEmailTicket(ctx, db.SetSupportEmailTicketParams{EmailID: id, TicketID: *k.ticket, MessageID: *k.message, Confirmed: k.confirmed}); err != nil {
			return err
		}
		return q.SetSupportEmailOutcome(ctx, db.SetSupportEmailOutcomeParams{ID: id, Outcome: outcomeTaken})
	})
	if err != nil {
		return nil, s.fail(ctx, "take in an email that was set aside", err)
	}
	s.wakeScanner()
	return out, nil
}

// ReadWholeEmail implements the MailboxService.
func (s *Service) ReadWholeEmail(ctx context.Context, req *supportv1.ReadWholeEmailRequest) (*supportv1.ReadWholeEmailResponse, error) {
	var p db.WholeEmailParams
	for to, raw := range map[**uuid.UUID]string{&p.EmailID: req.GetEmailId(), &p.MessageID: req.GetMessageId()} {
		if raw == "" {
			continue
		}
		id, err := uuid.Parse(raw)
		if err != nil {
			return nil, errNoEmail
		}
		*to = &id
	}
	if (p.EmailID == nil) == (p.MessageID == nil) {
		return nil, form.Invalid("say which email")
	}
	raw, err := s.store.Queries().WholeEmail(ctx, p)
	if store.IsNotFound(err) {
		return nil, errNoEmail
	}
	if err != nil {
		return nil, s.fail(ctx, "read an email", err)
	}
	return &supportv1.ReadWholeEmailResponse{Email: raw}, nil
}

// ListRefusedSenders implements the MailboxService.
func (s *Service) ListRefusedSenders(ctx context.Context, _ *supportv1.ListRefusedSendersRequest) (*supportv1.ListRefusedSendersResponse, error) {
	all, err := s.store.Queries().ListRefusedSenders(ctx)
	if err != nil {
		return nil, s.fail(ctx, "list who is refused", err)
	}
	out := &supportv1.ListRefusedSendersResponse{}
	for _, r := range all {
		out.Senders = append(out.Senders, &supportv1.RefusedSender{Sender: r.Sender, RefusedAt: timestamppb.New(r.RefusedAt)})
	}
	return out, nil
}

// readSender reads an address or a domain.
func readSender(raw string) (string, error) {
	raw = strings.ToLower(strings.TrimSpace(raw))
	if strings.Contains(strings.TrimPrefix(raw, "@"), "@") {
		return readAddress(raw)
	}
	raw = strings.TrimPrefix(raw, "@")
	if !hostName.MatchString(raw) || len(raw) > 253 {
		return "", form.Invalid("write an email address, or a domain such as example.com")
	}
	return raw, nil
}

// RefuseSender implements the MailboxService.
func (s *Service) RefuseSender(ctx context.Context, req *supportv1.RefuseSenderRequest) (*supportv1.RefuseSenderResponse, error) {
	by, err := form.CallerOf(ctx)
	if err != nil {
		return nil, err
	}
	sender, err := readSender(req.GetSender())
	if err != nil {
		return nil, err
	}
	now := s.cfg.Now()
	err = s.store.Tx(ctx, func(q *db.Queries) error {
		n, err := q.RefuseSender(ctx, db.RefuseSenderParams{Sender: sender, Now: now})
		if err != nil || n == 0 {
			return err
		}
		if err := q.DropSetAsideOf(ctx, sender); err != nil {
			return err
		}
		return by.Record(ctx, q, audit.ActionSupportSenderRefused, "support_sender", uuid.Nil, now, map[string]string{"sender": sender})
	})
	if err != nil {
		return nil, s.fail(ctx, "refuse a sender", err)
	}
	return &supportv1.RefuseSenderResponse{}, nil
}

// AcceptSender implements the MailboxService.
func (s *Service) AcceptSender(ctx context.Context, req *supportv1.AcceptSenderRequest) (*supportv1.AcceptSenderResponse, error) {
	by, err := form.CallerOf(ctx)
	if err != nil {
		return nil, err
	}
	sender := strings.ToLower(req.GetSender())
	err = s.store.Tx(ctx, func(q *db.Queries) error {
		n, err := q.AcceptSender(ctx, sender)
		if err != nil || n == 0 {
			return err
		}
		return by.Record(ctx, q, audit.ActionSupportSenderAccepted, "support_sender", uuid.Nil, s.cfg.Now(), map[string]string{"sender": sender})
	})
	if err != nil {
		return nil, s.fail(ctx, "accept a sender again", err)
	}
	return &supportv1.AcceptSenderResponse{}, nil
}
