// SPDX-License-Identifier: AGPL-3.0-only

package identity

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	identityv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/identity/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/brands"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

var (
	errPasskeyRejected = connect.NewError(connect.CodeUnauthenticated,
		"this passkey was not accepted; use a passkey registered with this panel")
	errClonedPasskey = connect.NewError(connect.CodePermissionDenied,
		"this passkey may have been copied, so it was refused; ask an administrator for help")
)

// authHandler implements innkeeper.identity.v1.AuthService.
type authHandler struct{ s *Service }

func (h authHandler) BeginSignIn(ctx context.Context, _ *identityv1.BeginSignInRequest) (*identityv1.BeginSignInResponse, error) {
	s := h.s
	wa, err := s.webauthn(ctx)
	if err != nil {
		return nil, s.internal(ctx, "begin passkey sign-in", err)
	}
	assertion, session, err := wa.BeginDiscoverableLogin(webauthn.WithUserVerification(protocol.VerificationRequired))
	if err != nil {
		return nil, s.internal(ctx, "begin passkey sign-in", err)
	}
	id, err := s.openCeremony(ctx, db.InsertCeremonyParams{Kind: kindSignIn}, session)
	if err != nil {
		return nil, s.internal(ctx, "store ceremony", err)
	}
	options, err := credentialOptions(assertion.Response)
	if err != nil {
		return nil, s.internal(ctx, "encode options", err)
	}
	return &identityv1.BeginSignInResponse{CeremonyId: id.String(), RequestOptionsJson: options}, nil
}

func (h authHandler) FinishSignIn(ctx context.Context, req *identityv1.FinishSignInRequest) (*identityv1.FinishSignInResponse, error) {
	s := h.s
	if err := checkCredentialJSON(req.GetCredentialJson()); err != nil {
		return nil, err
	}
	parsed, err := protocol.ParseCredentialRequestResponseBytes([]byte(req.GetCredentialJson()))
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, "the passkey answer could not be read")
	}
	_, session, err := s.takeCeremony(ctx, req.GetCeremonyId(), kindSignIn)
	if err != nil {
		return nil, err
	}

	// The handler finds the user from the passkey's user handle. found keeps
	// that user so a failure can be recorded against it; lookupErr tells a
	// database failure apart from an unknown passkey.
	q := s.store.Queries()
	var (
		found     *db.User
		lookupErr error
	)
	handler := func(_, userHandle []byte) (webauthn.User, error) {
		u, err := q.GetUserByWebAuthnHandle(ctx, userHandle)
		if err != nil {
			if !store.IsNotFound(err) {
				lookupErr = err
			}
			return nil, err
		}
		if u.BrandID != brands.Here(ctx).ID {
			return nil, errors.New("their account is another brand's")
		}
		found = &u
		creds, err := s.credentials(ctx, q, u)
		if err != nil {
			lookupErr = err
			return nil, err
		}
		return &webauthnUser{id: u.ID, handle: u.WebauthnHandle, email: u.Email, name: u.Name, credentials: creds}, nil
	}
	wa, err := s.webauthn(ctx)
	if err != nil {
		return nil, s.internal(ctx, "check a passkey", err)
	}
	_, credential, err := wa.ValidatePasskeyLogin(handler, session, parsed)
	from := callerOf(ctx)
	switch {
	case lookupErr != nil:
		return nil, s.internal(ctx, "look up passkey", lookupErr)
	case err != nil:
		s.log.InfoContext(ctx, "passkey sign-in rejected", "error", describe(err))
		s.recordFailure(ctx, found, from, "invalid passkey answer")
		return nil, errPasskeyRejected
	case found.DisabledAt != nil:
		s.recordFailure(ctx, found, from, "account disabled")
		return nil, errPasskeyRejected
	case credential.Authenticator.CloneWarning:
		s.log.WarnContext(ctx, "passkey signature counter went backwards: possible clone", "user_id", found.ID)
		s.recordEvent(ctx, audit.Event{
			Action:      audit.ActionCloneWarning,
			ActorUserID: &found.ID,
			ActorIP:     from.ip,
			TargetType:  "user",
			TargetID:    found.ID.String(),
		})
		return nil, errClonedPasskey
	}

	stored, err := json.Marshal(credential)
	if err != nil {
		return nil, s.internal(ctx, "encode credential", err)
	}
	now := s.now()
	var cookie *http.Cookie
	err = s.store.Tx(ctx, func(q *db.Queries) error {
		if err := q.UpdatePasskeyAfterUse(ctx, db.UpdatePasskeyAfterUseParams{Credential: stored, Now: now, ID: credential.ID}); err != nil {
			return err
		}
		var err error
		if cookie, err = s.startSession(ctx, q, found.ID, now, from); err != nil {
			return err
		}
		_, err = audit.Append(ctx, q, now, audit.Event{
			Action:      audit.ActionSignIn,
			ActorUserID: &found.ID,
			ActorIP:     from.ip,
			TargetType:  "user",
			TargetID:    found.ID.String(),
			Details:     map[string]string{"method": "passkey"},
		})
		return err
	})
	if err != nil {
		return nil, s.internal(ctx, "start session", err)
	}
	setCookie(ctx, cookie)
	return &identityv1.FinishSignInResponse{User: userMessage(found.ID.String(), found.Email, found.Name)}, nil
}

func (h authHandler) SignOut(ctx context.Context, _ *identityv1.SignOutRequest) (*identityv1.SignOutResponse, error) {
	if err := h.s.signOut(ctx); err != nil {
		return nil, err
	}
	return &identityv1.SignOutResponse{}, nil
}

func (h authHandler) GetCurrentUser(ctx context.Context, _ *identityv1.GetCurrentUserRequest) (*identityv1.GetCurrentUserResponse, error) {
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	out := &identityv1.GetCurrentUserResponse{
		User:        userMessage(p.UserID.String(), p.Email, p.Name),
		Role:        p.Role,
		Permissions: p.Permissions(),
	}
	if p.Look != nil {
		out.Look = &identityv1.CurrentLook{
			Id: p.Look.ID.String(), CustomerId: p.Look.Customer.String(), CustomerName: p.Look.CustomerName, EndsAt: timestamppb.New(p.Look.EndsAt),
		}
		out.EmailConfirmed = true // it is about whoever looks, and not of the panel that they see
		out.Customers = []*identityv1.CustomerRole{customerRole(p.Look.Customer, p.Look.CustomerName, auth.CustomerReadOnly)}
		return out, nil
	}
	q := h.s.store.Queries()
	u, err := q.GetUser(ctx, p.UserID)
	if err != nil {
		return nil, h.s.internal(ctx, "read an account", err)
	}
	out.EmailConfirmed = u.EmailConfirmedAt != nil
	n, err := q.CountPasskeysForUser(ctx, p.UserID)
	if err != nil {
		return nil, h.s.internal(ctx, "count somebody's passkeys", err)
	}
	out.HasPasskey, out.CameFrom = n > 0, p.CameFrom
	in, err := q.CustomersOf(ctx, p.UserID)
	if err != nil {
		return nil, h.s.internal(ctx, "read somebody's customers", err)
	}
	for _, c := range in {
		m := customerRole(c.ID, c.Name, c.Role)
		if !c.Buys {
			m.Permissions = slices.DeleteFunc(m.Permissions, auth.ForBuyers)
		}
		if c.Reseller {
			m.Reseller, m.ResellerPermissions, m.ResellerStopped = true, auth.ResellerPermissions(c.Role, c.Stopped), c.Stopped
		}
		// What is about money is so only for one who sells here, or did. The books outlive the reseller.
		if c.FirmID == uuid.Nil {
			m.ResellerPermissions = slices.DeleteFunc(m.ResellerPermissions, auth.AboutMoney)
		} else if m.FirmId = c.FirmID.String(); !c.Reseller {
			m.ResellerPermissions = slices.DeleteFunc(auth.ResellerPermissions(c.Role, false), func(p string) bool { return !auth.AboutMoney(p) })
		}
		out.Customers = append(out.Customers, m)
	}
	if out.Guest, err = q.IsGuest(ctx, p.UserID); err != nil {
		return nil, h.s.internal(ctx, "read whether somebody is a guest", err)
	}
	return out, nil
}

// errSomebodyElse ends the transaction of EnterByLink, so that the link is still good.
var errSomebodyElse = errors.New("somebody else is signed in")

// EnterByLink implements the AuthService. The link is a program's, which vouches for whoever
// comes with it (ADR-0065).
func (h authHandler) EnterByLink(ctx context.Context, req *identityv1.EnterByLinkRequest) (*identityv1.EnterByLinkResponse, error) {
	s := h.s
	hash, ok := hashToken(req.GetToken())
	if !ok {
		return nil, errBadLink("sign-in")
	}
	now, from := s.now(), callerOf(ctx)
	there, _ := auth.PrincipalFrom(ctx)
	out := &identityv1.EnterByLinkResponse{}
	var cookie *http.Cookie
	err := s.store.Tx(ctx, func(q *db.Queries) error {
		l, err := q.UseSignInLink(ctx, db.UseSignInLinkParams{TokenHash: hash, Now: now})
		if store.IsNotFound(err) {
			return errBadLink("sign-in")
		}
		if err != nil {
			return err
		}
		if there != nil && there.UserID != l.UserID && !req.GetInstead() {
			out.SignedInAs = there.Name
			return errSomebodyElse
		}
		// They may have got a role somewhere else since the link was made.
		if ok, err := q.OnlyElsewhere(ctx, db.OnlyElsewhereParams{UserID: l.UserID, CustomerID: l.CustomerID, ProgramID: l.ProgramID}); err != nil {
			return err
		} else if !ok {
			return errBadLink("sign-in")
		}
		u, err := q.GetUser(ctx, l.UserID)
		if err != nil {
			return err
		}
		if u.BrandID != brands.Here(ctx).ID {
			return errBadLink("sign-in")
		}
		out.User, out.ProjectId = userMessage(u.ID.String(), u.Email, u.Name), l.ProjectID.String()
		if there != nil && there.UserID == l.UserID {
			return nil // they may even have shown a passkey
		}
		if there != nil {
			if err := q.RevokeSession(ctx, db.RevokeSessionParams{Now: now, ID: there.SessionID}); err != nil {
				return err
			}
		}
		token, tokenHash := NewToken()
		if err := q.InsertLinkSession(ctx, db.InsertLinkSessionParams{
			TokenHash: tokenHash, UserID: u.ID, Now: now, ExpiresAt: now.Add(LinkSessionLifetime), UserAgent: from.userAgent, IpAddress: from.ip,
			ProgramID: l.ProgramID, CameFrom: l.ProgramName,
		}); err != nil {
			return err
		}
		cookie = s.cookie.build(token, int(LinkSessionLifetime/time.Second))
		_, err = audit.Append(ctx, q, now, audit.Event{
			Action: audit.ActionSignIn, ActorUserID: &u.ID, ActorIP: from.ip, TargetType: "user", TargetID: u.ID.String(),
			Details: map[string]string{"method": "link", "program": l.ProgramName},
		})
		return err
	})
	if errors.Is(err, errSomebodyElse) {
		return out, nil
	}
	if err != nil {
		return nil, s.internal(ctx, "let somebody in with a link", err)
	}
	if cookie != nil {
		setCookie(ctx, cookie)
	}
	return out, nil
}

// customerRole is a role in a customer, with what it grants.
func customerRole(id uuid.UUID, name, role string) *identityv1.CustomerRole {
	m := &identityv1.CustomerRole{CustomerId: id.String(), Name: name, Role: role}
	for _, r := range auth.CustomerRoles() {
		if r.ID == role {
			m.Permissions = r.Permissions
		}
	}
	return m
}

// credentials loads the passkeys of u.
func (s *Service) credentials(ctx context.Context, q *db.Queries, u db.User) ([]webauthn.Credential, error) {
	rows, err := q.ListPasskeysForUser(ctx, u.ID)
	if err != nil {
		return nil, err
	}
	creds := make([]webauthn.Credential, 0, len(rows))
	for _, r := range rows {
		var c webauthn.Credential
		if err := json.Unmarshal(r.Credential, &c); err != nil {
			return nil, fmt.Errorf("decode passkey of user %s: %w", u.ID, err)
		}
		creds = append(creds, c)
	}
	return creds, nil
}

// recordFailure audits a failed sign-in for a known user. Failures that
// match no user are only logged, so anonymous callers cannot grow the audit
// log.
func (s *Service) recordFailure(ctx context.Context, u *db.User, from caller, reason string) {
	if u == nil {
		return
	}
	s.recordEvent(ctx, audit.Event{
		Action:      audit.ActionSignInFailed,
		ActorUserID: &u.ID,
		ActorIP:     from.ip,
		TargetType:  "user",
		TargetID:    u.ID.String(),
		Details:     map[string]string{"reason": reason},
	})
}

// recordEvent appends e to the audit log in its own transaction. Failures
// are logged: the call fails anyway.
func (s *Service) recordEvent(ctx context.Context, e audit.Event) {
	err := s.store.Tx(ctx, func(q *db.Queries) error {
		_, err := audit.Append(ctx, q, s.now(), e)
		return err
	})
	if err != nil {
		s.log.ErrorContext(ctx, "could not write audit event", "action", e.Action, "error", err)
	}
}

// parseCreation reads a RegistrationResponseJSON.
func parseCreation(raw string) (*protocol.ParsedCredentialCreationData, error) {
	parsed, err := protocol.ParseCredentialCreationResponseBytes([]byte(raw))
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, "the passkey answer could not be read")
	}
	return parsed, nil
}

// describe returns the details of a WebAuthn error for the log.
func describe(err error) string {
	var pe *protocol.Error
	if errors.As(err, &pe) {
		return fmt.Sprintf("%s: %s %s", pe.Type, pe.Details, pe.DevInfo)
	}
	return err.Error()
}
