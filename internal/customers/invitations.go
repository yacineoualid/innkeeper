// SPDX-License-Identifier: AGPL-3.0-only

package customers

import (
	"context"
	"errors"
	"fmt"
	"regexp"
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

// linkLike finds what a mail program may make a link of.
var linkLike = regexp.MustCompile(`(?i)://|www\.|[a-z0-9]\.[a-z]{2,}`)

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
	if err := q.RenewInvitationToken(ctx, db.RenewInvitationTokenParams{ID: id, TokenHash: hash}); err != nil {
		return err
	}
	subject, text := letter(inv, s.cfg.InvitationURL(token))
	err = s.cfg.Send(ctx, inv.Email, subject, text)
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

// letter is the email with an invitation.
func letter(inv db.InvitationToEmailRow, link string) (subject, text string) {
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
	// Anybody can choose their name: one that a mail program makes a link of
	// would send people elsewhere, with the host's word for it.
	who := "Somebody"
	if inv.InviterName != nil && !linkLike.MatchString(*inv.InviterName) {
		who = *inv.InviterName
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s invites you to %s, as %s.\n\n", who, to, strings.ToLower(role))
	fmt.Fprintf(&b, "Open this link to accept. It works once, until %s:\n\n%s\n\n", inv.ExpiresAt.UTC().Format("2 January 2006, 15:04 UTC"), link)
	b.WriteString("Whoever has the link can use it: do not pass it on. If you do not know what this is about, ignore this email, and nothing happens.\n")
	return "You are invited to " + to, b.String()
}
