-- SPDX-License-Identifier: AGPL-3.0-only

-- name: InsertSession :one
INSERT INTO sessions (token_hash, user_id, created_at, last_seen_at, expires_at, user_agent, ip_address)
VALUES (@token_hash, @user_id, @now, @now, @expires_at, @user_agent, @ip_address)
RETURNING id;

-- name: GetActiveSession :one
SELECT
    s.id, s.user_id, s.created_at, s.last_seen_at, s.expires_at,
    u.email, u.name
FROM sessions s
JOIN users u ON u.id = s.user_id
WHERE s.token_hash = @token_hash
    AND s.revoked_at IS NULL
    AND s.expires_at > @now
    AND s.last_seen_at > @idle_cutoff
    AND u.disabled_at IS NULL;

-- name: TouchSession :exec
UPDATE sessions SET last_seen_at = @now WHERE id = @id;

-- name: RevokeSession :exec
UPDATE sessions SET revoked_at = @now::timestamptz WHERE id = @id AND revoked_at IS NULL;
