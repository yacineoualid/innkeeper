// SPDX-License-Identifier: AGPL-3.0-only

package identity

import (
	"context"
	"errors"
	"net/http"
	"strconv"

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
	// ErrUnknownAccount means that no account has the given email address.
	ErrUnknownAccount = errors.New("no account has this email address")
	// ErrAccountDisabled means that the account cannot sign in.
	ErrAccountDisabled = errors.New("this account is disabled")
	// ErrSeveralAccounts means that nobody knows which account is meant.
	ErrSeveralAccounts = errors.New("several accounts say that this is their address, and none has shown it")

	// ErrNoOwner means that nobody has set the installation up yet.
	ErrNoOwner = errors.New("there is no owner yet")

	errBadRecovery = errBadLink("recovery")
)

// IssueOwnerRecoveryURL is IssueRecoveryURL for the one who has been an owner
// the longest: after the panel got another address, where nobody has a passkey
// (ADR-0030, decision 5).
func (s *Service) IssueOwnerRecoveryURL(ctx context.Context) (string, error) {
	email, err := s.store.Queries().FirstMemberWithRole(ctx, auth.RoleOwner)
	if store.IsNotFound(err) {
		return "", ErrNoOwner
	}
	if err != nil {
		return "", err
	}
	return s.IssueRecoveryURL(ctx, email)
}

// IssueRecoveryURL creates a recovery link for the account with the given
// email address, replacing any unused one (ADR-0010). Only the server's
// administrator can call it, through `innkeeper-core recovery-url`.
func (s *Service) IssueRecoveryURL(ctx context.Context, email string) (string, error) {
	q := s.store.Queries()
	var (
		all []db.User
		url string
	)
	// Whoever runs the server comes before the customers of other brands.
	known, err := s.brands.All(ctx, q)
	if err != nil {
		return "", err
	}
	for _, b := range known {
		if all, err = q.PeopleWithEmail(ctx, db.PeopleWithEmailParams{BrandID: b.ID, Email: email}); err != nil || len(all) > 0 {
			url = b.URL
			break
		}
	}
	switch {
	case err != nil:
		return "", err
	case len(all) == 0:
		return "", ErrUnknownAccount
	case len(all) > 1 && all[0].EmailConfirmedAt == nil:
		return "", ErrSeveralAccounts
	}
	u := all[0]
	if u.DisabledAt != nil {
		return "", ErrAccountDisabled
	}
	token, hash := NewToken()
	now := s.now()
	expires := now.Add(RecoveryTokenTTL)
	err = s.store.Tx(ctx, func(q *db.Queries) error {
		if err := q.DeleteUnusedRecoveryTokens(ctx, u.ID); err != nil {
			return err
		}
		if err := q.InsertRecoveryToken(ctx, db.InsertRecoveryTokenParams{
			TokenHash: hash, UserID: u.ID, Now: now, ExpiresAt: expires, Emailed: false,
		}); err != nil {
			return err
		}
		_, err := audit.Append(ctx, q, now, audit.Event{
			Action:     audit.ActionRecoveryLinkIssued,
			TargetType: "user",
			TargetID:   u.ID.String(),
			Details: map[string]string{
				"by":         "server command",
				"expires_at": expires.UTC().Format("2006-01-02T15:04:05Z"),
			},
		})
		return err
	})
	if err != nil {
		return "", err
	}
	return url + recoverPath + token, nil
}

// recoverPath is where a recovery link leads. The token is behind the #, which
// browsers send to nobody.
const recoverPath = "/recover#token="

// recoveryHandler implements innkeeper.identity.v1.RecoveryService.
type recoveryHandler struct{ s *Service }

// validRecovery returns the account that a valid, unused token belongs to.
func (s *Service) validRecovery(ctx context.Context, token string) (db.GetValidRecoveryTokenRow, []byte, error) {
	hash, ok := hashToken(token)
	if !ok {
		return db.GetValidRecoveryTokenRow{}, nil, errBadRecovery
	}
	r, err := s.store.Queries().GetValidRecoveryToken(ctx, db.GetValidRecoveryTokenParams{TokenHash: hash, BrandID: brands.Here(ctx).ID, Now: s.now()})
	if store.IsNotFound(err) {
		return r, nil, errBadRecovery
	}
	return r, hash, err
}

// linkFrom says where a recovery link came from, for the audit log.
func linkFrom(emailed bool) string {
	if emailed {
		return "email"
	}
	return "server command"
}

func (h recoveryHandler) GetRecovery(ctx context.Context, req *identityv1.GetRecoveryRequest) (*identityv1.GetRecoveryResponse, error) {
	r, _, err := h.s.validRecovery(ctx, req.GetToken())
	if err != nil {
		return nil, h.s.internal(ctx, "read recovery token", err)
	}
	return &identityv1.GetRecoveryResponse{Email: r.Email, Name: r.Name, ExpiresAt: timestamppb.New(r.ExpiresAt)}, nil
}

func (h recoveryHandler) BeginRecovery(ctx context.Context, req *identityv1.BeginRecoveryRequest) (*identityv1.BeginRecoveryResponse, error) {
	s := h.s
	r, hash, err := s.validRecovery(ctx, req.GetToken())
	if err != nil {
		return nil, s.internal(ctx, "read recovery token", err)
	}
	user, _, err := s.loadUser(ctx, s.store.Queries(), r.UserID)
	if err != nil {
		return nil, s.internal(ctx, "load user", err)
	}
	id, options, err := s.beginRegistration(ctx, user, db.InsertCeremonyParams{
		Kind: kindRecovery, UserID: &r.UserID, TokenHash: hash,
	})
	if err != nil {
		return nil, err
	}
	return &identityv1.BeginRecoveryResponse{CeremonyId: id, CreationOptionsJson: options}, nil
}

func (h recoveryHandler) FinishRecovery(ctx context.Context, req *identityv1.FinishRecoveryRequest) (*identityv1.FinishRecoveryResponse, error) {
	s := h.s
	if err := checkCredentialJSON(req.GetCredentialJson()); err != nil {
		return nil, err
	}
	parsed, err := parseCreation(req.GetCredentialJson())
	if err != nil {
		return nil, err
	}
	c, session, err := s.takeCeremony(ctx, req.GetCeremonyId(), kindRecovery)
	if err != nil {
		return nil, err
	}
	if c.UserID == nil {
		return nil, errBadRecovery
	}
	userID := *c.UserID
	user, _, err := s.loadUser(ctx, s.store.Queries(), userID)
	if err != nil {
		return nil, s.internal(ctx, "load user", err)
	}
	credential, stored, err := s.finishRegistration(ctx, user, session, parsed)
	if err != nil {
		return nil, err
	}

	now := s.now()
	from := callerOf(ctx)
	var (
		recovered db.User
		cookie    *http.Cookie
	)
	err = s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		used, err := q.UseRecoveryToken(ctx, db.UseRecoveryTokenParams{Now: now, TokenHash: c.TokenHash})
		if store.IsNotFound(err) || (err == nil && used.UserID != userID) {
			return errBadRecovery
		}
		if err != nil {
			return err
		}
		// Whoever has another link has it no longer.
		if err := q.DeleteUnusedRecoveryTokens(ctx, userID); err != nil {
			return err
		}
		if err := q.LockUser(ctx, userID); err != nil {
			return err
		}
		if recovered, err = q.GetUser(ctx, userID); err != nil {
			return err
		}
		if recovered.DisabledAt != nil {
			return errBadRecovery
		}
		if _, err := q.InsertPasskey(ctx, db.InsertPasskeyParams{
			ID: credential.ID, UserID: userID, Credential: stored, Now: now,
		}); err != nil {
			return err
		}
		ended, err := q.RevokeAllSessions(ctx, db.RevokeAllSessionsParams{Now: now, UserID: userID})
		if err != nil {
			return err
		}
		if _, err := audit.Append(ctx, q, now, audit.Event{
			Action:      audit.ActionRecoveryCompleted,
			ActorUserID: &userID,
			ActorIP:     from.ip,
			TargetType:  "user",
			TargetID:    userID.String(),
			Details: map[string]string{
				"passkey_id":     passkeyID(credential.ID),
				"sessions_ended": strconv.FormatInt(ended, 10),
				"link":           linkFrom(used.Emailed),
			},
		}); err != nil {
			return err
		}
		if cookie, err = s.startSession(ctx, q, userID, now, from); err != nil {
			return err
		}
		if _, err = audit.Append(ctx, q, now, audit.Event{
			Action:      audit.ActionSignIn,
			ActorUserID: &userID,
			ActorIP:     from.ip,
			TargetType:  "user",
			TargetID:    userID.String(),
			Details:     map[string]string{"method": "recovery"},
		}); err != nil {
			return err
		}
		return s.backIn.tell(ctx, tx, q, userID, from.ip)
	})
	if err != nil {
		return nil, s.internal(ctx, "recover account", err)
	}
	setCookie(ctx, cookie)
	s.log.InfoContext(ctx, "account recovered", "user_id", userID)
	return &identityv1.FinishRecoveryResponse{User: userMessage(recovered.ID.String(), recovered.Email, recovered.Name)}, nil
}
