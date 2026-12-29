-- SPDX-License-Identifier: AGPL-3.0-only

-- name: InsertSession :one
INSERT INTO sessions (token_hash, user_id, created_at, last_seen_at, verified_at, expires_at, user_agent, ip_address)
VALUES (@token_hash, @user_id, @now, @now, @now, @expires_at, @user_agent, @ip_address)
RETURNING id;

-- name: InsertLinkSession :exec
-- One that began with a link of a program: nobody has shown a passkey.
INSERT INTO sessions (token_hash, user_id, created_at, last_seen_at, expires_at, user_agent, ip_address, program_id, came_from)
VALUES (@token_hash, @user_id, @now::timestamptz, @now, @expires_at, @user_agent, @ip_address, @program_id::uuid, @came_from);

-- name: GetSession :one
SELECT * FROM sessions WHERE id = @id;

-- name: GetActiveSession :one
-- Also returns the user's role in the host organisation, or '' if none. One of another brand is
-- worth nothing at this address.
SELECT
    s.id, s.user_id, s.created_at, s.last_seen_at, s.verified_at, s.expires_at, s.came_from,
    u.email, u.name,
    coalesce((
        SELECT m.role FROM memberships m
        JOIN organizations o ON o.id = m.organization_id AND o.kind = 'host'
        WHERE m.user_id = u.id
    ), '')::text AS host_role
FROM sessions s
JOIN users u ON u.id = s.user_id
WHERE s.token_hash = @token_hash
    AND u.brand_id = @brand_id
    AND s.revoked_at IS NULL
    AND s.expires_at > @now
    AND s.last_seen_at > @idle_cutoff
    AND u.disabled_at IS NULL;

-- name: TouchSession :exec
UPDATE sessions SET last_seen_at = @now WHERE id = @id;

-- name: RevokeSession :exec
UPDATE sessions SET revoked_at = @now::timestamptz WHERE id = @id AND revoked_at IS NULL;

-- name: VerifySession :exec
UPDATE sessions SET verified_at = @now::timestamptz WHERE id = @id;

-- name: ListActiveSessionsForUser :many
SELECT * FROM sessions
WHERE user_id = @user_id
    AND revoked_at IS NULL
    AND expires_at > @now
    AND last_seen_at > @idle_cutoff
ORDER BY last_seen_at DESC, created_at DESC;

-- name: RevokeUserSession :execrows
UPDATE sessions SET revoked_at = @now::timestamptz
WHERE id = @id AND user_id = @user_id AND revoked_at IS NULL AND expires_at > @now;

-- name: RevokeOtherSessions :execrows
UPDATE sessions SET revoked_at = @now::timestamptz
WHERE user_id = @user_id AND id <> @keep_id AND revoked_at IS NULL AND expires_at > @now;

-- name: RevokeAllSessions :execrows
UPDATE sessions SET revoked_at = @now::timestamptz
WHERE user_id = @user_id AND revoked_at IS NULL AND expires_at > @now;
