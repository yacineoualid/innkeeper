// SPDX-License-Identifier: AGPL-3.0-only

package identity

import (
	"context"
	"encoding/base64"
	"strconv"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	identityv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/identity/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

var (
	errTooManyPasskeys = connect.NewError(connect.CodeResourceExhausted,
		"you have the most passkeys allowed (20); remove one before adding another")
	errLastPasskey = connect.NewError(connect.CodeFailedPrecondition,
		"you cannot remove your only passkey; add another one first")
	errNoFirstPasskey = connect.NewError(connect.CodeFailedPrecondition,
		"you can make your first passkey within an hour after you came here: open the panel once more from where you came")
	errPasskeyNotFound = connect.NewError(connect.CodeNotFound, "no such passkey")
	errSessionNotFound = connect.NewError(connect.CodeNotFound, "no such session, or it has already ended")
	errCurrentSession  = connect.NewError(connect.CodeFailedPrecondition, "to end this session, sign out")
)

// accountHandler implements innkeeper.identity.v1.AccountService.
type accountHandler struct{ s *Service }

func passkeyID(id []byte) string { return base64.RawURLEncoding.EncodeToString(id) }

func parsePasskeyID(raw string) ([]byte, error) {
	id, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil || len(id) == 0 || len(id) > 1023 {
		return nil, errPasskeyNotFound
	}
	return id, nil
}

func passkeyMessage(p db.Passkey) *identityv1.Passkey {
	m := &identityv1.Passkey{Id: passkeyID(p.ID), Name: p.Name, CreatedAt: timestamppb.New(p.CreatedAt)}
	if p.LastUsedAt != nil {
		m.LastUsedAt = timestamppb.New(*p.LastUsedAt)
	}
	return m
}

func (h accountHandler) ListPasskeys(ctx context.Context, _ *identityv1.ListPasskeysRequest) (*identityv1.ListPasskeysResponse, error) {
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := h.s.store.Queries().ListPasskeysForUser(ctx, p.UserID)
	if err != nil {
		return nil, h.s.internal(ctx, "list passkeys", err)
	}
	res := &identityv1.ListPasskeysResponse{Passkeys: make([]*identityv1.Passkey, 0, len(rows))}
	for _, r := range rows {
		res.Passkeys = append(res.Passkeys, passkeyMessage(r))
	}
	return res, nil
}

func (h accountHandler) BeginAddPasskey(ctx context.Context, _ *identityv1.BeginAddPasskeyRequest) (*identityv1.BeginAddPasskeyResponse, error) {
	s := h.s
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	user, _, err := s.loadUser(ctx, s.store.Queries(), p.UserID)
	if err != nil {
		return nil, s.internal(ctx, "load user", err)
	}
	if len(user.credentials) >= MaxPasskeys {
		return nil, errTooManyPasskeys
	}
	id, options, err := s.beginRegistration(ctx, user, db.InsertCeremonyParams{Kind: kindAddPasskey, UserID: &p.UserID})
	if err != nil {
		return nil, err
	}
	return &identityv1.BeginAddPasskeyResponse{CeremonyId: id, CreationOptionsJson: options}, nil
}

// BeginFirstPasskey implements the AccountService: whoever sent them here vouches for them, as an
// invitation does.
func (h accountHandler) BeginFirstPasskey(ctx context.Context, _ *identityv1.BeginFirstPasskeyRequest) (*identityv1.BeginFirstPasskeyResponse, error) {
	s := h.s
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	q := s.store.Queries()
	session, err := q.GetSession(ctx, p.SessionID)
	if store.IsNotFound(err) || err == nil && (session.CameFrom == "" || s.now().Sub(session.CreatedAt) > firstPasskeyWithin) {
		return nil, errNoFirstPasskey
	}
	if err != nil {
		return nil, s.internal(ctx, "read a session", err)
	}
	user, _, err := s.loadUser(ctx, q, p.UserID)
	if err != nil {
		return nil, s.internal(ctx, "load user", err)
	}
	if len(user.credentials) > 0 {
		return nil, errNoFirstPasskey
	}
	id, options, err := s.beginRegistration(ctx, user, db.InsertCeremonyParams{Kind: kindAddPasskey, UserID: &p.UserID})
	if err != nil {
		return nil, err
	}
	return &identityv1.BeginFirstPasskeyResponse{CeremonyId: id, CreationOptionsJson: options}, nil
}

func (h accountHandler) FinishAddPasskey(ctx context.Context, req *identityv1.FinishAddPasskeyRequest) (*identityv1.FinishAddPasskeyResponse, error) {
	s := h.s
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	name, err := checkPasskeyName(req.GetName())
	if err != nil {
		return nil, err
	}
	if err := checkCredentialJSON(req.GetCredentialJson()); err != nil {
		return nil, err
	}
	parsed, err := parseCreation(req.GetCredentialJson())
	if err != nil {
		return nil, err
	}
	c, session, err := s.takeCeremony(ctx, req.GetCeremonyId(), kindAddPasskey)
	if err != nil {
		return nil, err
	}
	if err := ceremonyBelongsTo(c, p.UserID); err != nil {
		return nil, err
	}
	user, _, err := s.loadUser(ctx, s.store.Queries(), p.UserID)
	if err != nil {
		return nil, s.internal(ctx, "load user", err)
	}
	credential, stored, err := s.finishRegistration(ctx, user, session, parsed)
	if err != nil {
		return nil, err
	}

	now := s.now()
	from := callerOf(ctx)
	var added db.Passkey
	err = s.store.Tx(ctx, func(q *db.Queries) error {
		if err := q.LockUser(ctx, p.UserID); err != nil {
			return err
		}
		n, err := q.CountPasskeysForUser(ctx, p.UserID)
		if err != nil {
			return err
		}
		if n >= MaxPasskeys {
			return errTooManyPasskeys
		}
		if n == 0 {
			// It is the first one, and they have just used it.
			if err := q.VerifySession(ctx, db.VerifySessionParams{Now: now, ID: p.SessionID}); err != nil {
				return err
			}
		}
		added, err = q.InsertPasskey(ctx, db.InsertPasskeyParams{
			ID: credential.ID, UserID: p.UserID, Name: name, Credential: stored, Now: now,
		})
		if store.IsUniqueViolation(err) {
			return connect.NewError(connect.CodeAlreadyExists, "this passkey is already registered")
		}
		if err != nil {
			return err
		}
		_, err = audit.Append(ctx, q, now, audit.Event{
			Action:      audit.ActionPasskeyAdded,
			ActorUserID: &p.UserID,
			ActorIP:     from.ip,
			TargetType:  "passkey",
			TargetID:    passkeyID(credential.ID),
			Details:     map[string]string{"name": name},
		})
		return err
	})
	if err != nil {
		return nil, s.internal(ctx, "add passkey", err)
	}
	return &identityv1.FinishAddPasskeyResponse{Passkey: passkeyMessage(added)}, nil
}

func (h accountHandler) RenamePasskey(ctx context.Context, req *identityv1.RenamePasskeyRequest) (*identityv1.RenamePasskeyResponse, error) {
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	id, err := parsePasskeyID(req.GetId())
	if err != nil {
		return nil, err
	}
	name, err := checkPasskeyName(req.GetName())
	if err != nil {
		return nil, err
	}
	n, err := h.s.store.Queries().RenamePasskey(ctx, db.RenamePasskeyParams{Name: name, ID: id, UserID: p.UserID})
	if err != nil {
		return nil, h.s.internal(ctx, "rename passkey", err)
	}
	if n == 0 {
		return nil, errPasskeyNotFound
	}
	return &identityv1.RenamePasskeyResponse{}, nil
}

func (h accountHandler) DeletePasskey(ctx context.Context, req *identityv1.DeletePasskeyRequest) (*identityv1.DeletePasskeyResponse, error) {
	s := h.s
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	id, err := parsePasskeyID(req.GetId())
	if err != nil {
		return nil, err
	}
	now := s.now()
	from := callerOf(ctx)
	err = s.store.Tx(ctx, func(q *db.Queries) error {
		if err := q.LockUser(ctx, p.UserID); err != nil {
			return err
		}
		n, err := q.DeletePasskey(ctx, db.DeletePasskeyParams{ID: id, UserID: p.UserID})
		if err != nil {
			return err
		}
		if n == 0 {
			return errPasskeyNotFound
		}
		left, err := q.CountPasskeysForUser(ctx, p.UserID)
		if err != nil {
			return err
		}
		if left == 0 {
			return errLastPasskey
		}
		_, err = audit.Append(ctx, q, now, audit.Event{
			Action:      audit.ActionPasskeyRemoved,
			ActorUserID: &p.UserID,
			ActorIP:     from.ip,
			TargetType:  "passkey",
			TargetID:    passkeyID(id),
		})
		return err
	})
	if err != nil {
		return nil, s.internal(ctx, "remove passkey", err)
	}
	return &identityv1.DeletePasskeyResponse{}, nil
}

func (h accountHandler) ListSessions(ctx context.Context, _ *identityv1.ListSessionsRequest) (*identityv1.ListSessionsResponse, error) {
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	now := h.s.now()
	rows, err := h.s.store.Queries().ListActiveSessionsForUser(ctx, db.ListActiveSessionsForUserParams{
		UserID: p.UserID, Now: now, IdleCutoff: now.Add(-SessionIdleTimeout),
	})
	if err != nil {
		return nil, h.s.internal(ctx, "list sessions", err)
	}
	res := &identityv1.ListSessionsResponse{Sessions: make([]*identityv1.Session, 0, len(rows))}
	for _, r := range rows {
		m := &identityv1.Session{
			Id:         r.ID.String(),
			CreatedAt:  timestamppb.New(r.CreatedAt),
			LastSeenAt: timestamppb.New(r.LastSeenAt),
			ExpiresAt:  timestamppb.New(r.ExpiresAt),
			UserAgent:  r.UserAgent,
			Current:    r.ID == p.SessionID,
			CameFrom:   r.CameFrom,
		}
		if r.IpAddress != nil {
			m.IpAddress = r.IpAddress.String()
		}
		res.Sessions = append(res.Sessions, m)
	}
	return res, nil
}

func (h accountHandler) RevokeSession(ctx context.Context, req *identityv1.RevokeSessionRequest) (*identityv1.RevokeSessionResponse, error) {
	s := h.s
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	id, err := uuid.Parse(req.GetId())
	if err != nil {
		return nil, errSessionNotFound
	}
	if id == p.SessionID {
		return nil, errCurrentSession
	}
	now := s.now()
	from := callerOf(ctx)
	err = s.store.Tx(ctx, func(q *db.Queries) error {
		n, err := q.RevokeUserSession(ctx, db.RevokeUserSessionParams{Now: now, ID: id, UserID: p.UserID})
		if err != nil {
			return err
		}
		if n == 0 {
			return errSessionNotFound
		}
		_, err = audit.Append(ctx, q, now, audit.Event{
			Action:      audit.ActionSessionRevoked,
			ActorUserID: &p.UserID,
			ActorIP:     from.ip,
			TargetType:  "session",
			TargetID:    id.String(),
		})
		return err
	})
	if err != nil {
		return nil, s.internal(ctx, "end session", err)
	}
	return &identityv1.RevokeSessionResponse{}, nil
}

func (h accountHandler) RevokeOtherSessions(ctx context.Context, _ *identityv1.RevokeOtherSessionsRequest) (*identityv1.RevokeOtherSessionsResponse, error) {
	s := h.s
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	now := s.now()
	from := callerOf(ctx)
	var revoked int64
	err = s.store.Tx(ctx, func(q *db.Queries) error {
		var err error
		revoked, err = q.RevokeOtherSessions(ctx, db.RevokeOtherSessionsParams{Now: now, UserID: p.UserID, KeepID: p.SessionID})
		if err != nil || revoked == 0 {
			return err
		}
		_, err = audit.Append(ctx, q, now, audit.Event{
			Action:      audit.ActionOtherSessionsRevoked,
			ActorUserID: &p.UserID,
			ActorIP:     from.ip,
			TargetType:  "user",
			TargetID:    p.UserID.String(),
			Details:     map[string]string{"sessions_ended": strconv.FormatInt(revoked, 10)},
		})
		return err
	})
	if err != nil {
		return nil, s.internal(ctx, "end other sessions", err)
	}
	return &identityv1.RevokeOtherSessionsResponse{Revoked: revoked}, nil
}
