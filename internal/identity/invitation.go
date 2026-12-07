// SPDX-License-Identifier: AGPL-3.0-only

package identity

import (
	"context"
	"crypto/rand"
	"net/http"
	"strings"

	"connectrpc.com/connect/v2"
	"google.golang.org/protobuf/types/known/timestamppb"

	identityv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/identity/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

var (
	errBadInvitation = errBadLink("invitation")
	errAccountExists = connect.NewError(connect.CodeFailedPrecondition,
		"an account with this email address already exists; sign in to accept the invitation")
	errInvitationForOther = connect.NewError(connect.CodePermissionDenied,
		"this invitation is for another email address; sign in with the invited account")
	errAlreadyStaff = connect.NewError(connect.CodeAlreadyExists, "you are already on the staff")
)

// invitationHandler implements innkeeper.identity.v1.InvitationService.
type invitationHandler struct{ s *Service }

// openInvitation returns the open invitation that token belongs to.
func (s *Service) openInvitation(ctx context.Context, q *db.Queries, token string) (db.GetOpenInvitationByTokenRow, []byte, error) {
	hash, ok := hashToken(token)
	if !ok {
		return db.GetOpenInvitationByTokenRow{}, nil, errBadInvitation
	}
	inv, err := q.GetOpenInvitationByToken(ctx, db.GetOpenInvitationByTokenParams{TokenHash: hash, Now: s.now()})
	if store.IsNotFound(err) {
		return inv, nil, errBadInvitation
	}
	return inv, hash, err
}

// accountExists reports whether a user has the email address.
func accountExists(ctx context.Context, q *db.Queries, email string) (bool, error) {
	_, err := q.GetUserByEmail(ctx, email)
	if store.IsNotFound(err) {
		return false, nil
	}
	return err == nil, err
}

func (h invitationHandler) GetInvitation(ctx context.Context, req *identityv1.GetInvitationRequest) (*identityv1.GetInvitationResponse, error) {
	s := h.s
	q := s.store.Queries()
	inv, _, err := s.openInvitation(ctx, q, req.GetToken())
	if err != nil {
		return nil, s.internal(ctx, "read invitation", err)
	}
	exists, err := accountExists(ctx, q, inv.Email)
	if err != nil {
		return nil, s.internal(ctx, "look up account", err)
	}
	res := &identityv1.GetInvitationResponse{
		OrganizationName: inv.OrganizationName,
		Email:            inv.Email,
		RoleName:         inv.Role,
		ExpiresAt:        timestamppb.New(inv.ExpiresAt),
		AccountExists:    exists,
	}
	if r, ok := auth.RoleByID(inv.Role); ok {
		res.RoleName = r.Name
	}
	if inv.InviterName != nil {
		res.InviterName = *inv.InviterName
	}
	return res, nil
}

func (h invitationHandler) BeginAcceptInvitation(ctx context.Context, req *identityv1.BeginAcceptInvitationRequest) (*identityv1.BeginAcceptInvitationResponse, error) {
	s := h.s
	name, err := checkName(req.GetName())
	if err != nil {
		return nil, err
	}
	q := s.store.Queries()
	inv, hash, err := s.openInvitation(ctx, q, req.GetToken())
	if err != nil {
		return nil, s.internal(ctx, "read invitation", err)
	}
	exists, err := accountExists(ctx, q, inv.Email)
	if err != nil {
		return nil, s.internal(ctx, "look up account", err)
	}
	if exists {
		return nil, errAccountExists
	}
	user := &webauthnUser{handle: make([]byte, 32), email: inv.Email, name: name}
	_, _ = rand.Read(user.handle)
	id, options, err := s.beginRegistration(ctx, user, db.InsertCeremonyParams{
		Kind:       kindInvitation,
		UserName:   name,
		UserEmail:  inv.Email,
		UserHandle: user.handle,
		TokenHash:  hash,
	})
	if err != nil {
		return nil, err
	}
	return &identityv1.BeginAcceptInvitationResponse{CeremonyId: id, CreationOptionsJson: options}, nil
}

func (h invitationHandler) FinishAcceptInvitation(ctx context.Context, req *identityv1.FinishAcceptInvitationRequest) (*identityv1.FinishAcceptInvitationResponse, error) {
	s := h.s
	if err := checkCredentialJSON(req.GetCredentialJson()); err != nil {
		return nil, err
	}
	parsed, err := parseCreation(req.GetCredentialJson())
	if err != nil {
		return nil, err
	}
	c, session, err := s.takeCeremony(ctx, req.GetCeremonyId(), kindInvitation)
	if err != nil {
		return nil, err
	}
	user := &webauthnUser{handle: c.UserHandle, email: c.UserEmail, name: c.UserName}
	credential, stored, err := s.finishRegistration(ctx, user, session, parsed)
	if err != nil {
		return nil, err
	}

	now := s.now()
	from := callerOf(ctx)
	var (
		created db.User
		cookie  *http.Cookie
	)
	err = s.store.Tx(ctx, func(q *db.Queries) error {
		var err error
		created, err = q.InsertUser(ctx, db.InsertUserParams{
			Email: c.UserEmail, Name: c.UserName, WebauthnHandle: c.UserHandle, Now: now,
		})
		if store.IsUniqueViolation(err) {
			return errAccountExists
		}
		if err != nil {
			return err
		}
		inv, err := q.UseInvitation(ctx, db.UseInvitationParams{Now: now, UserID: &created.ID, TokenHash: c.TokenHash})
		if store.IsNotFound(err) {
			return errBadInvitation
		}
		if err != nil {
			return err
		}
		if !strings.EqualFold(inv.Email, created.Email) {
			return errBadInvitation
		}
		if err := q.InsertMembership(ctx, db.InsertMembershipParams{
			UserID: created.ID, OrganizationID: inv.OrganizationID, Role: inv.Role, Now: now,
		}); err != nil {
			return err
		}
		if _, err := q.InsertPasskey(ctx, db.InsertPasskeyParams{
			ID: credential.ID, UserID: created.ID, Credential: stored, Now: now,
		}); err != nil {
			return err
		}
		if _, err := audit.Append(ctx, q, now, audit.Event{
			Action:      audit.ActionInvitationAccepted,
			ActorUserID: &created.ID,
			ActorIP:     from.ip,
			TargetType:  "invitation",
			TargetID:    inv.ID.String(),
			Details:     map[string]string{"email": created.Email, "role": inv.Role, "new_account": "true"},
		}); err != nil {
			return err
		}
		if cookie, err = s.startSession(ctx, q, created.ID, now, from); err != nil {
			return err
		}
		_, err = audit.Append(ctx, q, now, audit.Event{
			Action:      audit.ActionSignIn,
			ActorUserID: &created.ID,
			ActorIP:     from.ip,
			TargetType:  "user",
			TargetID:    created.ID.String(),
			Details:     map[string]string{"method": "invitation"},
		})
		return err
	})
	if err != nil {
		return nil, s.internal(ctx, "accept invitation", err)
	}
	setCookie(ctx, cookie)
	return &identityv1.FinishAcceptInvitationResponse{User: userMessage(created.ID.String(), created.Email, created.Name)}, nil
}

func (h invitationHandler) AcceptInvitation(ctx context.Context, req *identityv1.AcceptInvitationRequest) (*identityv1.AcceptInvitationResponse, error) {
	s := h.s
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	now := s.now()
	from := callerOf(ctx)
	err = s.store.Tx(ctx, func(q *db.Queries) error {
		open, hash, err := s.openInvitation(ctx, q, req.GetToken())
		if err != nil {
			return err
		}
		if !strings.EqualFold(open.Email, p.Email) {
			return errInvitationForOther
		}
		if _, err := q.GetMember(ctx, db.GetMemberParams{OrganizationID: open.OrganizationID, UserID: p.UserID}); err == nil {
			return errAlreadyStaff
		} else if !store.IsNotFound(err) {
			return err
		}
		inv, err := q.UseInvitation(ctx, db.UseInvitationParams{Now: now, UserID: &p.UserID, TokenHash: hash})
		if store.IsNotFound(err) {
			return errBadInvitation
		}
		if err != nil {
			return err
		}
		if err := q.InsertMembership(ctx, db.InsertMembershipParams{
			UserID: p.UserID, OrganizationID: inv.OrganizationID, Role: inv.Role, Now: now,
		}); err != nil {
			return err
		}
		_, err = audit.Append(ctx, q, now, audit.Event{
			Action:      audit.ActionInvitationAccepted,
			ActorUserID: &p.UserID,
			ActorIP:     from.ip,
			TargetType:  "invitation",
			TargetID:    inv.ID.String(),
			Details:     map[string]string{"email": p.Email, "role": inv.Role, "new_account": "false"},
		})
		return err
	})
	if err != nil {
		return nil, s.internal(ctx, "accept invitation", err)
	}
	return &identityv1.AcceptInvitationResponse{}, nil
}
