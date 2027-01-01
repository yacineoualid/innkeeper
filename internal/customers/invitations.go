// SPDX-License-Identifier: AGPL-3.0-only

package customers

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"

	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/identity"
	"github.com/yacineoualid/innkeeper/internal/jobs"
	"github.com/yacineoualid/innkeeper/internal/mailer"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// eventInvitation is an invitation that is to go out by email. Its subject is
// the invitation's ID, and it has no data: the link in the email lets somebody
// in, so it is made only when the email is sent, and is kept nowhere.
const eventInvitation = "customers.invitation"

// Subscribers returns the job that sends invitations.
func (s *Service) Subscribers() []jobs.Subscriber {
	return []jobs.Subscriber{{Name: "invitations", Types: []string{eventInvitation}, Handle: s.email}}
}

// email sends an invitation. It makes a new link each time that it is tried.
func (s *Service) email(ctx context.Context, e jobs.Event) error {
	id, err := uuid.Parse(e.Subject)
	if err != nil {
		return jobs.GiveUp(err)
	}
	q := s.store.Queries()
	inv, err := q.InvitationToEmail(ctx, db.InvitationToEmailParams{ID: id, Now: s.cfg.Now()})
	if store.IsNotFound(err) {
		return nil // it was cancelled, or replaced, meanwhile
	}
	if err != nil {
		return err
	}
	token, hash := identity.NewToken()
	url, err := s.cfg.InvitationURL(ctx, q, inv.BrandID, token)
	if err != nil {
		return err
	}
	if err := q.RenewInvitationToken(ctx, db.RenewInvitationTokenParams{ID: id, TokenHash: hash}); err != nil {
		return err
	}
	err = s.cfg.Send(ctx, inv.BrandID, letter(inv, url))
	params := db.SetInvitationEmailedParams{ID: id}
	var why *mailer.Error
	switch {
	case err == nil:
		now := s.cfg.Now()
		params.EmailedAt = &now
	case errors.As(err, &why):
		params.Problem = why.Reason
	default:
		return err
	}
	// It is on its way whatever happens here.
	return errors.Join(err, q.SetInvitationEmailed(context.WithoutCancel(ctx), params))
}

// ordered is the email for whoever ordered in the shop, by language: the subject has the host,
// and the text the order, the host, the last moment and the link. The last one is the button.
var ordered = map[string][3]string{
	"en": {
		"Your panel at %s", "With your order %[1]s at %[2]s comes a panel. There you find your site, your bills, and how to end what you have.\n\nOpen this link to get in. It works once, until %[3]s:\n\n%[4]s\n\nIf you have made your account on the page of your order already, the link shows us that this address is yours. It lets you back in if you lose your passkeys.\n\n" +
			"Whoever has the link can use it: do not pass it on. If you ordered nothing, somebody mistyped their address. Then ignore this email, please.\n",
		"Open my panel",
	},
	"de": {
		"Ihr Kundenbereich bei %s", "Zu Ihrer Bestellung %[1]s bei %[2]s gehört ein Kundenbereich. Dort finden Sie Ihre Website, Ihre Rechnungen und die Kündigung.\n\nMit diesem Link kommen Sie hinein. Er funktioniert einmal, bis %[3]s:\n\n%[4]s\n\nFalls Sie Ihren Zugang schon auf der Seite Ihrer Bestellung eingerichtet haben, zeigt uns der Link, dass diese Adresse Ihnen gehört. Mit ihr kommen Sie wieder hinein, falls Sie Ihre Passkeys verlieren.\n\n" +
			"Wer den Link hat, kann ihn benutzen: Geben Sie ihn nicht weiter. Falls Sie nichts bestellt haben, hat sich jemand bei der Adresse vertippt. Dann beachten Sie diese E-Mail bitte nicht.\n",
		"Kundenbereich öffnen",
	},
}

// letter is the email with an invitation.
func letter(inv db.InvitationToEmailRow, link string) mailer.Email {
	m := mailer.Email{To: inv.Email, Language: "en", Button: mailer.Button{Label: "Come in", URL: link}}
	if inv.OrderNumber != "" {
		w, ok := ordered[inv.OrderLanguage]
		if !ok {
			w = ordered["en"]
		} else {
			m.Language = inv.OrderLanguage
		}
		until := inv.ExpiresAt.UTC().Format("2006-01-02, 15:04 UTC")
		m.Subject, m.Text, m.Button.Label = fmt.Sprintf(w[0], inv.Host), fmt.Sprintf(w[1], inv.OrderNumber, inv.Host, until, link), w[2]
		return m
	}
	to, role := inv.OrganizationName, ""
	roles := auth.CustomerRoles()
	if inv.AccountID != nil {
		to, roles = "the project "+*inv.AccountName, auth.GuestRoles()
		if inv.Kind == "customer" {
			to += " of " + inv.OrganizationName
		}
	}
	for _, r := range roles {
		if r.ID == inv.Role {
			role = r.Name
		}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s invites you to %s, as %s.\n\n", identity.PlainName(inv.InviterName), to, strings.ToLower(role))
	fmt.Fprintf(&b, "Open this link to accept. It works once, until %s:\n\n%s\n\n", inv.ExpiresAt.UTC().Format("2 January 2006, 15:04 UTC"), link)
	b.WriteString("Whoever has the link can use it: do not pass it on. If you do not know what this is about, ignore this email, and nothing happens.\n")
	m.Subject, m.Text = "You are invited to "+to, b.String()
	return m
}
