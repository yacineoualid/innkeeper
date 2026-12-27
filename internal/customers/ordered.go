// SPDX-License-Identifier: AGPL-3.0-only

package customers

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/identity"
	"github.com/yacineoualid/innkeeper/internal/jobs"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

const (
	maxCustomerName = 100
	// sameNames is how many customers can have the same name and city.
	sameNames = 1000
)

// Ordered adds the customer that comes of an order (ADR-0051), with the ID that was made up for
// it, and invites whoever ordered as its owner.
func (s *Service) Ordered(ctx context.Context, tx pgx.Tx, q *db.Queries, id uuid.UUID, name, city, email, number string, now time.Time) (db.Organization, error) {
	org, err := insertOrdered(ctx, q, id, name, city, now)
	if err != nil {
		return org, err
	}
	if _, err := audit.Append(ctx, q, now, audit.Event{Action: audit.ActionCustomerCreated, TargetType: "customer", TargetID: id.String(), Details: map[string]string{"name": org.Name, "order": number}}); err != nil {
		return org, err
	}
	_, hash := identity.NewToken() // the link is made when the email is sent
	row, err := q.InsertPersonInvitation(ctx, db.InsertPersonInvitationParams{
		OrganizationID: id, Email: email, Role: auth.CustomerOwner, TokenHash: hash, Now: now, ExpiresAt: now.Add(identity.InvitationTTL),
	})
	if err != nil {
		return org, err
	}
	if _, err := audit.Append(ctx, q, now, audit.Event{
		Action: audit.ActionPersonInvited, TargetType: "invitation", TargetID: row.ID.String(), Details: map[string]string{"email": email, "role": auth.CustomerOwner, "to": org.Name, "kind": "customer", "order": number},
	}); err != nil {
		return org, err
	}
	return org, s.cfg.Events.Publish(ctx, tx, jobs.Event{Type: eventInvitation, Subject: row.ID.String()})
}

// insertOrdered finds a name that no other customer has: there is more than one Anna Müller.
func insertOrdered(ctx context.Context, q *db.Queries, id uuid.UUID, name, city string, now time.Time) (db.Organization, error) {
	for n := range sameNames {
		add := ""
		switch {
		case n == 1:
			add = ", " + city
		case n > 1:
			add = fmt.Sprintf(", %s (%d)", city, n)
		}
		org, err := q.InsertOrderedCustomer(ctx, db.InsertOrderedCustomerParams{ID: id, Name: short(name, maxCustomerName-utf8.RuneCountInString(add)) + add, Now: now})
		if !store.IsNotFound(err) {
			return org, err
		}
	}
	return db.Organization{}, fmt.Errorf("there are %d customers with this name", sameNames)
}

func short(s string, most int) string {
	r := []rune(s)
	if len(r) > max(most, 1) {
		r = r[:max(most, 1)]
	}
	return strings.TrimSpace(string(r))
}
