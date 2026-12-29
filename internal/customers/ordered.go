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
	"github.com/yacineoualid/innkeeper/internal/hosting/suspend"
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
// it, and invites whoever ordered as its owner. It has the brand at whose address they ordered.
func (s *Service) Ordered(ctx context.Context, tx pgx.Tx, q *db.Queries, id, brand uuid.UUID, name, city, email, number string, now time.Time) (db.Organization, error) {
	org, err := insertOrdered(ctx, q, id, brand, name, city, now.Add(suspend.NewFor), now)
	if err != nil {
		return org, err
	}
	if _, err := audit.Append(ctx, q, now, audit.Event{Action: audit.ActionCustomerCreated, TargetType: "customer", TargetID: id.String(), Details: map[string]string{"name": org.Name, "order": number}}); err != nil {
		return org, err
	}
	_, hash := identity.NewToken() // the link is made when the email is sent
	row, err := q.InsertPersonInvitation(ctx, db.InsertPersonInvitationParams{
		OrganizationID: id, Email: email, Role: auth.CustomerOwner, TokenHash: hash, Proves: true, Now: now, ExpiresAt: now.Add(identity.InvitationTTL),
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

// OrderedAccount is how it is with the account of whoever ordered.
type OrderedAccount int

// NoAccount says that there is none, and that the page of the order can make none. AccountOffered
// says that it can, and AccountThere that somebody has made it.
const (
	NoAccount OrderedAccount = iota
	AccountOffered
	AccountThere
)

// AccountOf says how it is with the account of whoever ordered.
func (s *Service) AccountOf(ctx context.Context, q *db.Queries, customer uuid.UUID) (OrderedAccount, error) {
	inv, err := q.OwnerOfOrder(ctx, db.OwnerOfOrderParams{CustomerID: customer, Now: s.cfg.Now()})
	switch {
	case store.IsNotFound(err):
		return NoAccount, nil
	case err != nil:
		return NoAccount, err
	case inv.AcceptedAt != nil:
		return AccountThere, nil
	case inv.Holds:
		return AccountOffered, nil
	}
	return NoAccount, nil
}

// Paid has whoever ordered with a transfer come in with the link that they got with the order,
// now that the money is here. If it was too old already, they get another one.
func (s *Service) Paid(ctx context.Context, tx pgx.Tx, q *db.Queries, customer uuid.UUID) error {
	now := s.cfg.Now()
	until := now.Add(suspend.NewFor)
	if err := q.SetCustomerNew(ctx, db.SetCustomerNewParams{ID: customer, Until: &until}); err != nil {
		return err
	}
	inv, err := q.RenewOwnerInvitation(ctx, db.RenewOwnerInvitationParams{CustomerID: customer, Now: now, ExpiresAt: now.Add(identity.InvitationTTL)})
	if store.IsNotFound(err) {
		return nil // they are in, or the staff took it back
	}
	if err != nil || !inv.WasOver {
		return err
	}
	return s.cfg.Events.Publish(ctx, tx, jobs.Event{Type: eventInvitation, Subject: inv.ID.String()})
}

// PageLink returns a link with which whoever ordered makes their account now, on the page of the
// order (ADR-0051, decision 19). It says nothing about whose the address is. The link in the
// email stays as it is. Empty if there is nothing to accept.
func (s *Service) PageLink(ctx context.Context, q *db.Queries, customer uuid.UUID) (string, error) {
	now := s.cfg.Now()
	inv, err := q.OwnerOfOrder(ctx, db.OwnerOfOrderParams{CustomerID: customer, Now: now})
	if store.IsNotFound(err) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	token, hash := identity.NewToken()
	if n, err := q.SetPageToken(ctx, db.SetPageTokenParams{ID: inv.ID, TokenHash: hash, Now: now}); err != nil || n == 0 {
		return "", err
	}
	org, err := q.GetCustomer(ctx, customer)
	if err != nil {
		return "", err
	}
	return s.cfg.InvitationURL(ctx, q, org.BrandID, token)
}

// insertOrdered finds a name that no other customer has: there is more than one Anna Müller.
func insertOrdered(ctx context.Context, q *db.Queries, id, brand uuid.UUID, name, city string, newUntil, now time.Time) (db.Organization, error) {
	for n := range sameNames {
		add := ""
		switch {
		case n == 1:
			add = ", " + city
		case n > 1:
			add = fmt.Sprintf(", %s (%d)", city, n)
		}
		org, err := q.InsertOrderedCustomer(ctx, db.InsertOrderedCustomerParams{ID: id, BrandID: brand, Name: short(name, maxCustomerName-utf8.RuneCountInString(add)) + add, Now: now, NewUntil: newUntil})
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
