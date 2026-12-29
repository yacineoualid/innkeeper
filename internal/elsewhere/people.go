// SPDX-License-Identifier: AGPL-3.0-only

package elsewhere

import (
	"context"
	"crypto/rand"
	"errors"
	"strings"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/timestamppb"

	elsewherev1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/elsewhere/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/identity"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// Whom a program lets in (ADR-0065, decision 11). It says who somebody is, and whoever has its key
// says that as well. So the person is the client's own, who has nothing else here: nobody of the
// staff, and nobody with a customer or a project that the program does not look after.

var (
	errHasAccount = connect.NewError(connect.CodePermissionDenied,
		"somebody with this email address has an account here already, and it is not this customer's. They sign in here with their passkey. If they are to see this as well, invite them to the customer in the console")
	errHasMore = connect.NewError(connect.CodePermissionDenied,
		"whoever has this has more here than what is sold in the program, so the program cannot let them in: they sign in here with their passkey")
	errDisabled = connect.NewError(connect.CodePermissionDenied, "their account here was closed")
)

// meet is person for a customer whom nobody wants to let in at this moment: that somebody cannot
// be, is said when they come.
func (s *Service) meet(ctx context.Context, q *db.Queries, by caller, who client, org db.Organization) error {
	_, err := s.person(ctx, q, by, who, org)
	var refused *connect.Error
	if errors.As(err, &refused) {
		return nil
	}
	return err
}

// person returns the person of a client, as one of a customer's people. Whoever is new gets an
// account without a passkey: they come with a link, and can make one then. All that can be
// refused is refused before anybody is let into something.
func (s *Service) person(ctx context.Context, q *db.Queries, by caller, who client, org db.Organization) (uuid.UUID, error) {
	c, err := q.ElsewhereClient(ctx, db.ElsewhereClientParams{ProgramID: by.UserID, Number: who.number})
	if err != nil {
		return uuid.Nil, err
	}
	var id uuid.UUID
	if c.UserID != nil {
		id = *c.UserID
	} else if id, err = q.OwnerOfCustomer(ctx, db.OwnerOfCustomerParams{CustomerID: org.ID, Email: who.email}); ignoreNotFound(err) != nil {
		return uuid.Nil, err
	} else if id == uuid.Nil {
		// Whoever only said that an address is theirs does not stand in the way of its owner.
		if taken, err := s.confirmed(ctx, q, org.BrandID, who.email, uuid.Nil); err != nil {
			return uuid.Nil, err
		} else if taken {
			if err := q.SetElsewherePerson(ctx, db.SetElsewherePersonParams{ProgramID: by.UserID, Number: who.number, Email: who.email}); err != nil {
				return uuid.Nil, err
			}
			return uuid.Nil, errHasAccount
		}
	}
	if only, err := q.OnlyElsewhere(ctx, db.OnlyElsewhereParams{UserID: id, CustomerID: org.ID, ProgramID: by.UserID}); err != nil {
		return uuid.Nil, err
	} else if !only {
		return uuid.Nil, errHasMore
	}
	if id == uuid.Nil {
		if id, err = s.add(ctx, q, by, who, org); err != nil {
			return uuid.Nil, err
		}
	} else if err := s.reach(ctx, q, by, who, c, id); err != nil {
		return uuid.Nil, err
	}
	if c.UserID == nil || c.Email != who.email {
		if err := q.SetElsewherePerson(ctx, db.SetElsewherePersonParams{ProgramID: by.UserID, Number: who.number, UserID: &id, Email: who.email}); err != nil {
			return uuid.Nil, err
		}
	}
	if in, err := q.IsMember(ctx, db.IsMemberParams{OrganizationID: org.ID, UserID: id}); err != nil || in {
		return id, err
	}
	if err := q.InsertMembership(ctx, db.InsertMembershipParams{UserID: id, OrganizationID: org.ID, Role: auth.CustomerOwner, Now: s.cfg.Now()}); err != nil {
		return uuid.Nil, err
	}
	return id, s.record(ctx, q, by, audit.ActionPersonByProgram, "customer", org.ID, map[string]string{"customer": org.Name, "email": who.email, "role": auth.CustomerOwner})
}

// confirmed reports whether an address is somebody else's in a brand, who has shown that.
func (s *Service) confirmed(ctx context.Context, q *db.Queries, brand uuid.UUID, email string, but uuid.UUID) (bool, error) {
	all, err := q.PeopleWithEmail(ctx, db.PeopleWithEmailParams{BrandID: brand, Email: email})
	if err != nil {
		return false, err
	}
	for _, u := range all {
		if u.EmailConfirmedAt != nil && u.ID != but {
			return true, nil
		}
	}
	return false, nil
}

func (s *Service) add(ctx context.Context, q *db.Queries, by caller, who client, org db.Organization) (uuid.UUID, error) {
	handle := make([]byte, 32)
	_, _ = rand.Read(handle) // never fails
	name := who.name
	if name == "" {
		name = org.Name
	}
	u, err := q.InsertUser(ctx, db.InsertUserParams{BrandID: org.BrandID, Email: who.email, Name: name, WebauthnHandle: handle, Now: s.cfg.Now()})
	return u.ID, err
}

// reach takes over a new address of a client's. Whoever has a passkey here, or changed the address
// here, looks after it themselves.
func (s *Service) reach(ctx context.Context, q *db.Queries, by caller, who client, was db.ElsewhereClient, id uuid.UUID) error {
	if was.UserID == nil || strings.EqualFold(was.Email, who.email) {
		return nil
	}
	u, err := q.GetUser(ctx, id)
	if err != nil || !strings.EqualFold(u.Email, was.Email) {
		return err
	}
	if taken, err := s.confirmed(ctx, q, u.BrandID, who.email, id); err != nil || taken {
		return err
	}
	if n, err := q.ReplaceEmail(ctx, db.ReplaceEmailParams{ID: id, Email: who.email}); err != nil || n == 0 {
		return err
	}
	return s.record(ctx, q, by, audit.ActionAddressByProgram, "user", id, map[string]string{"from": u.Email, "to": who.email})
}

// LetIn implements the ElsewhereService.
func (s *Service) LetIn(ctx context.Context, req *elsewherev1.LetInRequest) (*elsewherev1.LetInResponse, error) {
	who, err := checked(req.GetClient())
	if err != nil {
		return nil, err
	}
	out := &elsewherev1.LetInResponse{}
	err = s.change(ctx, "let somebody in from a program", req.GetNumber(), req.GetKnown(), func(tx pgx.Tx, q *db.Queries, by caller, p project) error {
		org, err := s.settle(ctx, tx, q, by, p, who)
		if err != nil {
			return err
		}
		id, err := s.person(ctx, q, by, who, org)
		if err != nil {
			return err
		}
		if u, err := q.GetUser(ctx, id); err != nil {
			return err
		} else if u.DisabledAt != nil {
			return errDisabled
		}
		now := s.cfg.Now()
		token, hash := identity.NewToken()
		ends := now.Add(identity.SignInLinkTTL)
		if err := q.InsertSignInLink(ctx, db.InsertSignInLinkParams{TokenHash: hash, UserID: id, ProgramID: by.UserID, ProjectID: p.ID, Now: now, ExpiresAt: ends}); err != nil {
			return err
		}
		at, err := s.cfg.Brands.Get(ctx, q, org.BrandID)
		if err != nil {
			return err
		}
		out.Url, out.EndsAt = at.URL+"/enter#token="+token, timestamppb.New(ends)
		return s.record(ctx, q, by, audit.ActionSignInLink, "user", id, map[string]string{"project": p.Name, "customer": org.Name})
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}
