// SPDX-License-Identifier: AGPL-3.0-only

package identity

import (
	"context"
	"crypto/rand"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/timestamppb"

	identityv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/identity/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/brands"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

var (
	errBadInvitation = errBadLink("invitation")
	errAccountExists = connect.NewError(connect.CodeFailedPrecondition,
		"an account with this email address already exists; sign in to accept the invitation")
	errInvitationForOther = connect.NewError(connect.CodePermissionDenied,
		"this invitation is for another email address; sign in with the invited account")
	errAlreadyIn = connect.NewError(connect.CodeAlreadyExists, "you have this already: there is nothing to accept")
)

// invitationHandler implements innkeeper.identity.v1.InvitationService.
type invitationHandler struct{ s *Service }

// openInvitation returns the open invitation that token belongs to.
func (s *Service) openInvitation(ctx context.Context, q *db.Queries, token string) (db.GetOpenInvitationByTokenRow, []byte, error) {
	hash, ok := hashToken(token)
	if !ok {
		return db.GetOpenInvitationByTokenRow{}, nil, errBadInvitation
	}
	inv, err := q.GetOpenInvitationByToken(ctx, db.GetOpenInvitationByTokenParams{TokenHash: hash, BrandID: brands.Here(ctx).ID, Now: s.now()})
	if store.IsNotFound(err) {
		return inv, nil, errBadInvitation
	}
	return inv, hash, err
}

// accountExists reports whether the email address is somebody's who has shown it. Whoever only
// said so may be anybody.
func accountExists(ctx context.Context, q *db.Queries, email string) (bool, error) {
	_, err := q.GetUserByEmail(ctx, db.GetUserByEmailParams{BrandID: brands.Here(ctx).ID, Email: email})
	if store.IsNotFound(err) {
		return false, nil
	}
	return err == nil, err
}

// letIn gives a person what an invitation is for: a role on the staff, in a
// customer, or in one project.
func letIn(ctx context.Context, q *db.Queries, inv db.Invitation, user uuid.UUID, now time.Time) error {
	var err error
	if inv.AccountID != nil {
		// A project that is being removed takes its invitations along later.
		a, gone := q.GetHostingAccount(ctx, *inv.AccountID)
		if store.IsNotFound(gone) || gone == nil && a.RemovedAt != nil {
			return errBadInvitation
		}
		err = errors.Join(gone, q.InsertGuest(ctx, db.InsertGuestParams{AccountID: a.ID, UserID: user, Role: inv.Role, Now: now}))
	} else {
		err = q.InsertMembership(ctx, db.InsertMembershipParams{UserID: user, OrganizationID: inv.OrganizationID, Role: inv.Role, Now: now})
	}
	if store.IsUniqueViolation(err) {
		return errAlreadyIn
	}
	return err
}

func (h invitationHandler) GetInvitation(ctx context.Context, req *identityv1.GetInvitationRequest) (*identityv1.GetInvitationResponse, error) {
	s := h.s
	q := s.store.Queries()
	inv, _, err := s.openInvitation(ctx, q, req.GetToken())
	if errors.Is(err, errBadInvitation) {
		// Whoever ordered may have been faster, on the page of the order.
		res, err := s.toConfirm(ctx, q, req.GetToken())
		if err != nil {
			return nil, s.internal(ctx, "read an invitation that somebody accepted", err)
		}
		if res != nil {
			return res, nil
		}
	}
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
		Kind:             identityv1.InvitationKind_INVITATION_KIND_STAFF,
		ExpiresAt:        timestamppb.New(inv.ExpiresAt),
		AccountExists:    exists,
	}
	if inv.OrderNumber != "" {
		res.Order = &identityv1.InvitedByOrder{Number: inv.OrderNumber, Language: inv.OrderLanguage, Host: inv.Host, Name: inv.OrderName}
	}
	roles := auth.Roles()
	switch {
	case inv.AccountID != nil:
		res.Kind, res.ProjectName, roles = identityv1.InvitationKind_INVITATION_KIND_PROJECT, *inv.AccountName, auth.GuestRoles()
		if inv.OrganizationKind == "host" {
			res.OrganizationName = ""
		}
	case inv.OrganizationKind == "customer":
		res.Kind, roles = identityv1.InvitationKind_INVITATION_KIND_CUSTOMER, auth.CustomerRoles()
	}
	for _, r := range roles {
		if r.ID == inv.Role {
			res.RoleName, res.Permissions = r.Name, r.Permissions
		}
	}
	if inv.InviterName != nil {
		res.InviterName = *inv.InviterName
	}
	return res, nil
}

// toConfirm is an invitation that somebody accepted on the page of their order, whose link now
// shows that the address is theirs; nil if there is none.
func (s *Service) toConfirm(ctx context.Context, q *db.Queries, token string) (*identityv1.GetInvitationResponse, error) {
	hash, ok := hashToken(token)
	if !ok {
		return nil, nil
	}
	inv, err := q.InvitationToConfirm(ctx, db.InvitationToConfirmParams{TokenHash: hash, BrandID: brands.Here(ctx).ID, Now: s.now()})
	if store.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &identityv1.GetInvitationResponse{
		Email: inv.Email, Kind: identityv1.InvitationKind_INVITATION_KIND_CUSTOMER, ExpiresAt: timestamppb.New(inv.ExpiresAt), Confirms: true,
		Order: &identityv1.InvitedByOrder{Number: inv.OrderNumber, Language: inv.OrderLanguage, Host: inv.Host},
	}, nil
}

func (h invitationHandler) BeginAcceptInvitation(ctx context.Context, req *identityv1.BeginAcceptInvitationRequest) (*identityv1.BeginAcceptInvitationResponse, error) {
	s := h.s
	name, err := CheckName(req.GetName())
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
		open, err := q.GetOpenInvitationByToken(ctx, db.GetOpenInvitationByTokenParams{TokenHash: c.TokenHash, BrandID: brands.Here(ctx).ID, Now: now})
		if store.IsNotFound(err) {
			return errBadInvitation
		}
		if err != nil {
			return err
		}
		var confirmed *time.Time
		if open.Proves {
			confirmed = &now
		}
		created, err = q.InsertUser(ctx, db.InsertUserParams{
			BrandID: open.BrandID, Email: c.UserEmail, ConfirmedAt: confirmed, Name: c.UserName, WebauthnHandle: c.UserHandle, Now: now,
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
		if err := letIn(ctx, q, inv, created.ID, now); err != nil {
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
			Details:     map[string]string{"email": created.Email, "role": inv.Role, "new_account": "true", "address_confirmed": strconv.FormatBool(open.Proves)},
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
	err = s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		open, hash, err := s.openInvitation(ctx, q, req.GetToken())
		if err != nil {
			return err
		}
		if !strings.EqualFold(open.Email, p.Email) {
			return errInvitationForOther
		}
		// Whoever is signed in and has the email shows two things at once.
		if u, err := q.GetUser(ctx, p.UserID); err != nil {
			return err
		} else if open.Proves && u.EmailConfirmedAt == nil {
			if err := s.confirmAddress(ctx, tx, q, p.UserID, u.Email); err != nil {
				return err
			}
		}
		inv, err := q.UseInvitation(ctx, db.UseInvitationParams{Now: now, UserID: &p.UserID, TokenHash: hash})
		if store.IsNotFound(err) {
			return errBadInvitation
		}
		if err != nil {
			return err
		}
		if err := letIn(ctx, q, inv, p.UserID, now); err != nil {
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
