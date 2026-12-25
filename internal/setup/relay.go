// SPDX-License-Identifier: AGPL-3.0-only

package setup

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"strings"
	"unicode"

	"connectrpc.com/connect/v2"
	"google.golang.org/protobuf/proto"

	setupv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/setup/v1"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/mailer"
	"github.com/yacineoualid/innkeeper/internal/secrets"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// The relay for the installation's own emails (ADR-0028, decision 10).

// cleanEmail checks the relay; nil is none.
func cleanEmail(in *setupv1.EmailRelay) (*setupv1.EmailRelay, error) {
	e := &setupv1.EmailRelay{}
	if in != nil {
		e = proto.CloneOf(in)
	}
	var err error
	if e.Host, err = hostOrAddress("email.host", e.GetHost()); err != nil {
		return nil, err
	}
	if e.GetPort() > 65535 {
		return nil, fieldError("email.port", "enter a port from 1 to 65535")
	}
	if e.Sender, err = emailAddress("email.sender", e.GetSender()); err != nil {
		return nil, err
	}
	e.User = strings.TrimSpace(e.GetUser())
	if len(e.GetUser()) > maxEmail || strings.ContainsFunc(e.GetUser(), unicode.IsControl) {
		return nil, fieldError("email.user", "enter the user name that the relay's provider gave you")
	}
	switch {
	case e.GetHost() == "" && e.GetSender() == "" && e.GetUser() == "":
		return nil, nil
	case e.GetHost() == "":
		return nil, fieldError("email.host", "enter the relay's host name, or leave the sender and the user name empty too")
	case e.GetSender() == "":
		return nil, fieldError("email.sender", "enter the address that the emails are from")
	}
	return e, nil
}

// checkPassword makes sure that a relay with a user name has a password, and
// that a stored one goes only to the relay that it was entered for: whoever may
// change the settings cannot read it, nor have it sent to a server of theirs.
// forget says that it is no longer needed.
func checkPassword(old, now *setupv1.EmailRelay, sec *setupv1.SetupSecrets, set *setupv1.SecretsSet) (forget bool, err error) {
	if now.GetUser() == "" {
		return set.GetSmtpPassword() || sec != nil && sec.SmtpPassword != nil, nil
	}
	switch {
	case sec.GetSmtpPassword() != "":
		return false, nil
	case !set.GetSmtpPassword() || sec != nil && sec.SmtpPassword != nil:
		return false, fieldError("smtp_password", "enter the password that goes with the user name")
	case old.GetHost() != now.GetHost() || old.GetUser() != now.GetUser() || relayPort(old) != relayPort(now):
		return false, fieldError("smtp_password", "enter the password again, as the relay or the user name is another one")
	}
	return false, nil
}

func relayPort(e *setupv1.EmailRelay) int {
	return int(cmp.Or(e.GetPort(), mailer.DefaultPort))
}

// Relay returns the relay in the settings, ready to send with, or false if
// there is none.
func Relay(ctx context.Context, q *db.Queries, keyring *secrets.Keyring) (mailer.Relay, bool, error) {
	row, err := q.GetInstallation(ctx)
	if err != nil {
		return mailer.Relay{}, false, fmt.Errorf("read the setup answers: %w", err)
	}
	a, err := readAnswers(row.Answers)
	if err != nil {
		return mailer.Relay{}, false, fmt.Errorf("read the setup answers: %w", err)
	}
	e := a.GetEmail()
	if e.GetHost() == "" {
		return mailer.Relay{}, false, nil
	}
	r := mailer.Relay{Host: e.GetHost(), Port: relayPort(e), Sender: e.GetSender(), User: e.GetUser(), Name: a.GetIdentity().GetHostname()}
	if r.Name == "" {
		if name, err := os.Hostname(); err == nil && hostLabel.MatchString(strings.ToLower(strings.Split(name, ".")[0])) {
			r.Name = name
		} else {
			r.Name = "localhost"
		}
	}
	if r.User == "" {
		return r, true, nil
	}
	sealed, err := q.GetSettingsSecret(ctx, SecretSMTP)
	if store.IsNotFound(err) {
		return r, true, nil // the relay says what it thinks of that
	}
	if err != nil {
		return r, false, fmt.Errorf("read the relay's password: %w", err)
	}
	if keyring == nil {
		return r, false, fmt.Errorf("no key-encryption key to open the relay's password with")
	}
	b, err := keyring.Open(sealed, secretAAD(SecretSMTP))
	if err != nil {
		return r, false, fmt.Errorf("open the relay's password: %w", err)
	}
	r.Password = string(b)
	return r, true, nil
}

// SendTestEmail sends an email to whoever asks for it.
func (s *Service) SendTestEmail(ctx context.Context, _ *setupv1.SendTestEmailRequest) (*setupv1.SendTestEmailResponse, error) {
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	if s.cfg.SendTestEmail == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, "this control plane sends no emails")
	}
	if !s.sending.CompareAndSwap(false, true) {
		return nil, connect.NewError(connect.CodeAborted, "a test email is on its way already; try again in a moment")
	}
	defer s.sending.Store(false)
	if err := s.cfg.SendTestEmail(ctx, p.Email); err != nil {
		return nil, s.fail(ctx, "send a test email", err)
	}
	return &setupv1.SendTestEmailResponse{Address: p.Email}, nil
}
