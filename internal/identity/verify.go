// SPDX-License-Identifier: AGPL-3.0-only

package identity

import (
	"context"
	"encoding/base64"
	"encoding/json"

	"connectrpc.com/connect/v2"
	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"
	"github.com/google/uuid"

	identityv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/identity/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

var (
	errOtherUsersCeremony = connect.NewError(connect.CodeFailedPrecondition,
		"this attempt was started by another session; start again")
	// A failed confirmation is not a sign-out, so it is not Unauthenticated.
	errVerificationRejected = connect.NewError(connect.CodePermissionDenied,
		"this passkey was not accepted; use one of your own passkeys")
)

// ceremonyBelongsTo checks that a ceremony was started for user.
func ceremonyBelongsTo(c db.WebauthnCeremony, user uuid.UUID) error {
	if c.UserID == nil || *c.UserID != user {
		return errOtherUsersCeremony
	}
	return nil
}

// BeginVerification asks the signed-in user for one of their own passkeys,
// for step-up methods (ADR-0010).
func (h authHandler) BeginVerification(ctx context.Context, _ *identityv1.BeginVerificationRequest) (*identityv1.BeginVerificationResponse, error) {
	s := h.s
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	user, _, err := s.loadUser(ctx, s.store.Queries(), p.UserID)
	if err != nil {
		return nil, s.internal(ctx, "load user", err)
	}
	wa, err := s.webauthn(ctx)
	if err != nil {
		return nil, s.internal(ctx, "begin passkey verification", err)
	}
	assertion, session, err := wa.BeginLogin(user, webauthn.WithUserVerification(protocol.VerificationRequired))
	if err != nil {
		return nil, s.internal(ctx, "begin passkey verification", err)
	}
	id, err := s.openCeremony(ctx, db.InsertCeremonyParams{Kind: kindVerify, UserID: &p.UserID}, session)
	if err != nil {
		return nil, s.internal(ctx, "store ceremony", err)
	}
	options, err := credentialOptions(assertion.Response)
	if err != nil {
		return nil, s.internal(ctx, "encode options", err)
	}
	return &identityv1.BeginVerificationResponse{CeremonyId: id.String(), RequestOptionsJson: options}, nil
}

// FinishVerification checks the passkey's answer and records on the
// session that the user just used a passkey.
func (h authHandler) FinishVerification(ctx context.Context, req *identityv1.FinishVerificationRequest) (*identityv1.FinishVerificationResponse, error) {
	s := h.s
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	if err := checkCredentialJSON(req.GetCredentialJson()); err != nil {
		return nil, err
	}
	parsed, err := protocol.ParseCredentialRequestResponseBytes([]byte(req.GetCredentialJson()))
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, "the passkey answer could not be read")
	}
	c, session, err := s.takeCeremony(ctx, req.GetCeremonyId(), kindVerify)
	if err != nil {
		return nil, err
	}
	if err := ceremonyBelongsTo(c, p.UserID); err != nil {
		return nil, err
	}
	user, row, err := s.loadUser(ctx, s.store.Queries(), p.UserID)
	if err != nil {
		return nil, s.internal(ctx, "load user", err)
	}
	from := callerOf(ctx)
	wa, err := s.webauthn(ctx)
	if err != nil {
		return nil, s.internal(ctx, "check a passkey", err)
	}
	credential, err := wa.ValidateLogin(user, session, parsed)
	if err != nil {
		s.log.InfoContext(ctx, "passkey verification rejected", "error", describe(err))
		s.recordFailure(ctx, &row, from, "invalid passkey answer to a confirmation")
		return nil, errVerificationRejected
	}
	if credential.Authenticator.CloneWarning {
		s.log.WarnContext(ctx, "passkey signature counter went backwards: possible clone", "user_id", p.UserID)
		s.recordEvent(ctx, audit.Event{
			Action:      audit.ActionCloneWarning,
			ActorUserID: &p.UserID,
			ActorIP:     from.ip,
			TargetType:  "user",
			TargetID:    p.UserID.String(),
		})
		return nil, errClonedPasskey
	}
	stored, err := json.Marshal(credential)
	if err != nil {
		return nil, s.internal(ctx, "encode credential", err)
	}
	now := s.now()
	err = s.store.Tx(ctx, func(q *db.Queries) error {
		if err := q.UpdatePasskeyAfterUse(ctx, db.UpdatePasskeyAfterUseParams{Credential: stored, Now: now, ID: credential.ID}); err != nil {
			return err
		}
		if err := q.VerifySession(ctx, db.VerifySessionParams{Now: now, ID: p.SessionID}); err != nil {
			return err
		}
		_, err := audit.Append(ctx, q, now, audit.Event{
			Action:      audit.ActionVerified,
			ActorUserID: &p.UserID,
			ActorIP:     from.ip,
			TargetType:  "session",
			TargetID:    p.SessionID.String(),
			Details:     map[string]string{"passkey_id": base64.RawURLEncoding.EncodeToString(credential.ID)},
		})
		return err
	})
	if err != nil {
		return nil, s.internal(ctx, "record verification", err)
	}
	return &identityv1.FinishVerificationResponse{}, nil
}
