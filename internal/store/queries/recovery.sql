-- SPDX-License-Identifier: AGPL-3.0-only

-- name: DeleteUnusedRecoveryTokens :exec
DELETE FROM recovery_tokens WHERE user_id = @user_id AND used_at IS NULL;

-- name: InsertRecoveryToken :exec
INSERT INTO recovery_tokens (token_hash, user_id, created_at, expires_at, emailed)
VALUES (@token_hash, @user_id, @now, @expires_at, @emailed);

-- name: GetValidRecoveryToken :one
-- One that came by email is worth nothing to somebody who is on the staff now. A link is for the
-- address of the brand that the account belongs to.
SELECT r.user_id, r.expires_at, u.email, u.name
FROM recovery_tokens r
JOIN users u ON u.id = r.user_id
WHERE r.token_hash = @token_hash
    AND u.brand_id = @brand_id
    AND r.used_at IS NULL AND r.expires_at > @now
    AND u.disabled_at IS NULL
    AND NOT (r.emailed AND EXISTS (
        SELECT 1 FROM memberships m JOIN organizations o ON o.id = m.organization_id AND o.kind = 'host' WHERE m.user_id = r.user_id));

-- name: UseRecoveryToken :one
-- Marks the token used, if it is still valid, and returns its user.
UPDATE recovery_tokens r SET used_at = @now::timestamptz
WHERE r.token_hash = @token_hash AND r.used_at IS NULL AND r.expires_at > @now
    AND NOT (r.emailed AND EXISTS (
        SELECT 1 FROM memberships m JOIN organizations o ON o.id = m.organization_id AND o.kind = 'host' WHERE m.user_id = r.user_id))
RETURNING r.user_id, r.emailed;

-- name: CountRecoveryRequests :one
SELECT count(*) FROM recovery_requests WHERE user_id = @user_id AND created_at > @since::timestamptz;

-- name: InsertRecoveryRequest :one
INSERT INTO recovery_requests (user_id, asked_by, created_at) VALUES (@user_id, sqlc.narg('asked_by'), @now) RETURNING id;

-- name: GetRecoveryRequest :one
SELECT r.user_id, r.created_at, u.email, u.email_confirmed_at, u.brand_id, a.name AS asked_by_name
FROM recovery_requests r
JOIN users u ON u.id = r.user_id AND u.disabled_at IS NULL
LEFT JOIN users a ON a.id = r.asked_by
WHERE r.id = @id;

-- name: DeleteOldRecoveryRequests :exec
DELETE FROM recovery_requests WHERE created_at < @before::timestamptz;

-- name: IsStaff :one
SELECT EXISTS (SELECT 1 FROM memberships m JOIN organizations o ON o.id = m.organization_id AND o.kind = 'host' WHERE m.user_id = @user_id);

-- name: CustomersWithoutEmailRecovery :many
-- The customers with whom somebody has to do, as one of their people or as a
-- guest in a project of theirs, that let nobody back in by email alone. The
-- role is empty for a guest.
SELECT o.id, o.name, COALESCE(m.role, '')::text AS role
FROM organizations o
LEFT JOIN memberships m ON m.organization_id = o.id AND m.user_id = @user_id
WHERE o.kind = 'customer' AND NOT o.email_recovery AND (m.user_id IS NOT NULL OR EXISTS (
    SELECT 1 FROM project_members p JOIN hosting_accounts a ON a.id = p.account_id
    WHERE p.user_id = @user_id AND a.customer_id = o.id AND a.removed_at IS NULL))
ORDER BY lower(o.name);

-- name: SetEmailRecovery :execrows
UPDATE organizations SET email_recovery = @allowed::boolean WHERE id = @id AND kind = 'customer' AND email_recovery <> @allowed;
