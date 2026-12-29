-- SPDX-License-Identifier: AGPL-3.0-only

-- Housekeeping (ADR-0011): rows that stopped mattering before @before.
-- The audit log keeps the record of what happened to them.

-- name: CleanupCeremonies :execrows
DELETE FROM webauthn_ceremonies WHERE expires_at <= @now;

-- name: CleanupSessions :execrows
-- A session that has not been seen since @before ended long ago: the idle
-- timeout is much shorter than the retention period.
DELETE FROM sessions
WHERE revoked_at < @before::timestamptz OR expires_at < @before OR last_seen_at < @before;

-- name: CleanupSetupTokens :execrows
DELETE FROM setup_tokens WHERE used_at < @before::timestamptz OR expires_at < @before;

-- name: CleanupInvitations :execrows
DELETE FROM invitations
WHERE accepted_at < @before::timestamptz OR revoked_at < @before OR expires_at < @before;

-- name: CleanupRecoveryTokens :execrows
DELETE FROM recovery_tokens WHERE used_at < @before::timestamptz OR expires_at < @before;

-- name: CleanupSignInLinks :execrows
DELETE FROM sign_in_links WHERE expires_at < @before::timestamptz;

-- name: CleanupZones :execrows
-- Zones that were removed long ago and are on no server any more. Those of a
-- removed project stay for as long as it can come back.
DELETE FROM zones z USING hosting_accounts a
WHERE a.id = z.account_id AND z.deleted_at IS NOT NULL AND z.removed_at < @before::timestamptz AND a.kept_until IS NULL;

-- name: CleanupJoinTokens :execrows
DELETE FROM join_tokens
WHERE used_at < @before::timestamptz OR cancelled_at < @before OR expires_at < @before;
