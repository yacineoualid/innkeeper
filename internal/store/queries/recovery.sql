-- SPDX-License-Identifier: AGPL-3.0-only

-- name: DeleteUnusedRecoveryTokens :exec
DELETE FROM recovery_tokens WHERE user_id = @user_id AND used_at IS NULL;

-- name: InsertRecoveryToken :exec
INSERT INTO recovery_tokens (token_hash, user_id, created_at, expires_at)
VALUES (@token_hash, @user_id, @now, @expires_at);

-- name: GetValidRecoveryToken :one
SELECT r.user_id, r.expires_at, u.email, u.name
FROM recovery_tokens r
JOIN users u ON u.id = r.user_id
WHERE r.token_hash = @token_hash
    AND r.used_at IS NULL AND r.expires_at > @now
    AND u.disabled_at IS NULL;

-- name: UseRecoveryToken :one
-- Marks the token used, if it is still valid, and returns its user.
UPDATE recovery_tokens SET used_at = @now::timestamptz
WHERE token_hash = @token_hash AND used_at IS NULL AND expires_at > @now
RETURNING user_id;
