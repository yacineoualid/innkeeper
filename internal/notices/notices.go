// SPDX-License-Identifier: AGPL-3.0-only

// Package notices writes to the people who run the installation when something
// needs them (ADR-0028, decision 10). An email is a job, added in the same
// transaction as what it is about, and is tried again for some hours if the
// relay does not take it.
package notices

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/jobs"
	"github.com/yacineoualid/innkeeper/internal/mailer"
	"github.com/yacineoualid/innkeeper/internal/secrets"
	"github.com/yacineoualid/innkeeper/internal/setup"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// eventEmail is an email to one person. Its subject is the user's ID; its data
// has the email's subject and text, which the Jobs page shows to
// administrators.
const eventEmail = "notice.email"

// recipients are the roles that are written to.
var recipients = []string{auth.RoleOwner, auth.RoleSysadmin}

// Publisher adds events to a transaction; *jobs.Runner is one.
type Publisher interface {
	Publish(ctx context.Context, tx pgx.Tx, e jobs.Event) error
}

// Config configures the service.
type Config struct {
	// Keyring opens the relay's password.
	Keyring *secrets.Keyring
	Events  Publisher
	// PublicURL is the panel's address, for links and the test email.
	PublicURL string
	// Now is the clock.
	Now func() time.Time
	// Roots are the certificate authorities that a relay's may be from; nil
	// means the system's.
	Roots *x509.CertPool
}

// Service sends emails.
type Service struct {
	store *store.Store
	cfg   Config
	log   *slog.Logger
}

// New returns the service. Subscribe its Subscribers to the job runner.
func New(st *store.Store, cfg Config, log *slog.Logger) *Service {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	return &Service{store: st, cfg: cfg, log: log}
}

// Notice is something to tell the people who run the installation.
type Notice struct{ Subject, Text string }

// Send has a notice sent once tx commits, to each of them apart. It reports
// false if there is no relay to send it through.
func (s *Service) Send(ctx context.Context, tx pgx.Tx, q *db.Queries, n Notice) (bool, error) {
	if _, ok, err := setup.Relay(ctx, q, s.cfg.Keyring); err != nil || !ok {
		return false, err
	}
	to, err := q.NoticeRecipients(ctx, db.NoticeRecipientsParams{Roles: recipients})
	if err != nil || len(to) == 0 {
		return false, err
	}
	for _, u := range to {
		if err := s.cfg.Events.Publish(ctx, tx, jobs.Event{
			Type: eventEmail, Subject: u.ID.String(), Data: map[string]string{"subject": n.Subject, "text": n.Text},
		}); err != nil {
			return false, err
		}
	}
	return true, nil
}

// Subscribers returns the job that sends the emails.
func (s *Service) Subscribers() []jobs.Subscriber {
	return []jobs.Subscriber{{Name: "notices", Types: []string{eventEmail}, Handle: s.deliver}}
}

// deliver sends an email to a person who still runs the installation.
func (s *Service) deliver(ctx context.Context, e jobs.Event) error {
	id, err := uuid.Parse(e.Subject)
	if err != nil {
		return jobs.GiveUp(err)
	}
	q := s.store.Queries()
	to, err := q.NoticeRecipients(ctx, db.NoticeRecipientsParams{Roles: recipients, ID: id})
	if err != nil || len(to) == 0 {
		return err // they do not any longer
	}
	r, ok, err := setup.Relay(ctx, q, s.cfg.Keyring)
	if err != nil || !ok {
		return err // it was taken out of the settings
	}
	err = s.send(ctx, r, mailer.Email{To: to[0].Email, Subject: e.Data["subject"], Text: e.Data["text"], At: e.At})
	var why *mailer.Error
	if errors.As(err, &why) && why.Final {
		return jobs.GiveUp(err)
	}
	return err
}

// send sends an email, and writes down what came of it.
func (s *Service) send(ctx context.Context, r mailer.Relay, m mailer.Email) error {
	r.Roots = s.cfg.Roots
	err := r.Send(ctx, m)
	q, now := s.store.Queries(), s.cfg.Now()
	if err == nil {
		s.log.InfoContext(ctx, "an email was sent", "to", m.To, "subject", m.Subject, "relay", r.Host)
		// It is on its way whatever happens here: trying again would send it
		// twice.
		if err := q.SetEmailSent(context.WithoutCancel(ctx), db.SetEmailSentParams{Address: m.To, Now: now}); err != nil {
			s.log.ErrorContext(ctx, "write down that an email was sent", "error", err)
		}
		return nil
	}
	var why *mailer.Error
	if !errors.As(err, &why) {
		return err
	}
	s.log.WarnContext(ctx, "an email could not be sent", "to", m.To, "subject", m.Subject, "relay", r.Host, "problem", why.Reason)
	return errors.Join(err, q.SetEmailFailed(ctx, db.SetEmailFailedParams{Problem: why.Reason, RefusedAddress: why.Address, Now: now}))
}

// Emails reports whether there is a relay to send emails through.
func (s *Service) Emails(ctx context.Context, q *db.Queries) (bool, error) {
	_, ok, err := setup.Relay(ctx, q, s.cfg.Keyring)
	return ok, err
}

// SendTo sends an email to an address, now, for a job: its error ends the job
// if trying again cannot help. If there is no relay any longer, it fails.
func (s *Service) SendTo(ctx context.Context, to, subject, text string) error {
	r, ok, err := setup.Relay(ctx, s.store.Queries(), s.cfg.Keyring)
	if err != nil {
		return err
	}
	if !ok {
		return jobs.GiveUp(&mailer.Error{Reason: "there is no email relay in the settings any longer", Final: true})
	}
	err = s.send(ctx, r, mailer.Email{To: to, Subject: subject, Text: text, At: s.cfg.Now()})
	var why *mailer.Error
	if errors.As(err, &why) && why.Final {
		return jobs.GiveUp(err)
	}
	return err
}

// SendTest sends a test email to an address, now. Its error is for people.
func (s *Service) SendTest(ctx context.Context, address string) error {
	r, ok, err := setup.Relay(ctx, s.store.Queries(), s.cfg.Keyring)
	if err != nil {
		return err
	}
	if !ok {
		return connect.NewError(connect.CodeFailedPrecondition, "there is no email relay in the settings yet: add one, and save it")
	}
	err = s.send(ctx, r, mailer.Email{
		To: address, Subject: "Innkeeper: a test email", At: s.cfg.Now(),
		Text: fmt.Sprintf("This email shows that Innkeeper at %s can write to you.\n\nIt writes to owners and system administrators when something is wrong, such as a failed backup, a full disk or a site that is down.\n", s.cfg.PublicURL),
	})
	var why *mailer.Error
	if errors.As(err, &why) {
		return connect.NewError(connect.CodeFailedPrecondition, why.Reason)
	}
	return err
}
