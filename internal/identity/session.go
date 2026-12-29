// SPDX-License-Identifier: AGPL-3.0-only

package identity

import (
	"context"
	"net/http"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"

	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/brands"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// Cookie names. Over HTTPS the __Host- prefix makes browsers refuse the
// cookie unless it is Secure, has Path=/ and no Domain, so a subdomain
// cannot set or overwrite it.
const (
	CookieNameSecure   = "__Host-ik_session"
	CookieNameInsecure = "ik_session"
)

type cookieConfig struct {
	name   string
	secure bool
}

func newCookieConfig(secure bool) cookieConfig {
	if secure {
		return cookieConfig{name: CookieNameSecure, secure: true}
	}
	return cookieConfig{name: CookieNameInsecure}
}

func (c cookieConfig) build(value string, maxAge int) *http.Cookie {
	// Secure is off only for plain-HTTP localhost, where some browsers drop a
	// Secure cookie; New refuses plain HTTP anywhere else.
	return &http.Cookie{ //nolint:gosec // see above
		Name:     c.name,
		Value:    value,
		Path:     "/",
		MaxAge:   maxAge,
		Secure:   c.secure,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	}
}

// startSession creates a session for userID through q and returns the
// cookie that carries its token.
func (s *Service) startSession(ctx context.Context, q *db.Queries, userID uuid.UUID, now time.Time, from caller) (*http.Cookie, error) {
	token, hash := NewToken()
	if _, err := q.InsertSession(ctx, db.InsertSessionParams{
		TokenHash: hash,
		UserID:    userID,
		Now:       now,
		ExpiresAt: now.Add(SessionLifetime),
		UserAgent: from.userAgent,
		IpAddress: from.ip,
	}); err != nil {
		return nil, err
	}
	return s.cookie.build(token, int(SessionLifetime/time.Second)), nil
}

// setCookie adds c to the response of the current call.
func setCookie(ctx context.Context, c *http.Cookie) {
	if info, ok := connect.CallInfoForServerContext(ctx); ok {
		info.ResponseHeader().Add("Set-Cookie", c.String())
	}
}

// sessionToken returns the session token from the request's cookies.
func (s *Service) sessionToken(header *connect.Header) (string, bool) {
	for _, line := range header.Values("Cookie") {
		cookies, err := http.ParseCookie(line)
		if err != nil {
			continue
		}
		for _, c := range cookies {
			if c.Name == s.cookie.name && c.Value != "" {
				return c.Value, true
			}
		}
	}
	return "", false
}

// Authenticate implements auth.Authenticator: it finds the session that the
// request's cookie names and returns its user, or nil if there is no valid
// session.
func (s *Service) Authenticate(ctx context.Context, header *connect.Header) (*auth.Principal, error) {
	token, ok := s.sessionToken(header)
	if !ok {
		return nil, nil
	}
	hash, ok := hashToken(token)
	if !ok {
		return nil, nil
	}
	now := s.now()
	q := s.store.Queries()
	row, err := q.GetActiveSession(ctx, db.GetActiveSessionParams{
		TokenHash:  hash,
		BrandID:    brands.Here(ctx).ID,
		Now:        now,
		IdleCutoff: now.Add(-SessionIdleTimeout),
	})
	if store.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if now.Sub(row.LastSeenAt) >= touchInterval {
		if err := q.TouchSession(ctx, db.TouchSessionParams{Now: now, ID: row.ID}); err != nil {
			s.log.WarnContext(ctx, "could not record session use", "error", err)
		}
	}
	return &auth.Principal{
		UserID:           row.UserID,
		SessionID:        row.ID,
		Email:            row.Email,
		Name:             row.Name,
		Role:             row.HostRole,
		CameFrom:         row.CameFrom,
		RecentlyVerified: row.VerifiedAt != nil && now.Sub(*row.VerifiedAt) <= StepUpWindow,
	}, nil
}

// signOut revokes the caller's session, if any, and clears the cookie.
func (s *Service) signOut(ctx context.Context) error {
	if p, ok := auth.PrincipalFrom(ctx); ok {
		now := s.now()
		from := callerOf(ctx)
		err := s.store.Tx(ctx, func(q *db.Queries) error {
			if err := q.RevokeSession(ctx, db.RevokeSessionParams{Now: now, ID: p.SessionID}); err != nil {
				return err
			}
			_, err := audit.Append(ctx, q, now, audit.Event{
				Action:      audit.ActionSignOut,
				ActorUserID: &p.UserID,
				ActorIP:     from.ip,
				TargetType:  "session",
				TargetID:    p.SessionID.String(),
			})
			return err
		})
		if err != nil {
			return s.internal(ctx, "sign out", err)
		}
	}
	setCookie(ctx, s.cookie.build("", -1))
	return nil
}
