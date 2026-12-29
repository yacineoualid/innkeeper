-- SPDX-License-Identifier: AGPL-3.0-only
-- Failed sign-ins and bans (ADR-0029).

-- name: LockGuard :one
-- Whoever changes bans holds this.
SELECT enabled FROM guard_settings FOR UPDATE;

-- name: GuardEnabled :one
SELECT enabled FROM guard_settings;

-- name: SetGuardEnabled :exec
UPDATE guard_settings SET enabled = @enabled;

-- name: ListNeverBanned :many
SELECT * FROM guard_never ORDER BY network;

-- name: ClearNeverBanned :exec
DELETE FROM guard_never;

-- name: AddNeverBanned :exec
INSERT INTO guard_never (network, note) VALUES (@network, @note);

-- name: AddSignInFailures :exec
INSERT INTO sign_in_failures (network, service, at, failures) VALUES (@network, @service, @at, @failures);

-- name: CountSignInFailures :exec
INSERT INTO sign_in_failure_hours (hour, service, failures) VALUES (date_trunc('hour', @at::timestamptz, 'UTC'), @service, @failures)
ON CONFLICT (hour, service) DO UPDATE SET failures = sign_in_failure_hours.failures + excluded.failures;

-- name: SignInFailuresSince :one
SELECT coalesce(sum(failures), 0)::bigint AS failures FROM sign_in_failures
WHERE network = @network AND service = @service AND at > @since;

-- name: ForgetSignInFailures :exec
DELETE FROM sign_in_failures WHERE network = @network;

-- name: SignInFailuresByService :many
SELECT service, sum(failures)::bigint AS failures FROM sign_in_failure_hours WHERE hour > @since GROUP BY service ORDER BY service;

-- name: IsBanned :one
SELECT EXISTS (SELECT 1 FROM bans WHERE network && @network::cidr AND ends_at > @now AND lifted_at IS NULL);

-- name: CountBansSince :one
-- Those that somebody lifted were a mistake, and do not count.
SELECT count(*) FROM bans WHERE network = @network AND began_at > @since AND lifted_at IS NULL;

-- name: InsertBan :exec
INSERT INTO bans (network, service, node_id, failures, began_at, ends_at)
VALUES (@network, @service, sqlc.narg('node_id')::uuid, @failures, @began_at, @ends_at);

-- name: LiftBan :one
UPDATE bans SET lifted_at = @now::timestamptz WHERE id = @id AND lifted_at IS NULL AND ends_at > @now::timestamptz
RETURNING network;

-- name: LiftBansOf :many
-- Lifts all bans that have to do with a network.
UPDATE bans SET lifted_at = @now::timestamptz WHERE network && @network::cidr AND lifted_at IS NULL AND ends_at > @now::timestamptz
RETURNING network;

-- name: LiftAllBans :exec
UPDATE bans SET lifted_at = @now::timestamptz WHERE lifted_at IS NULL AND ends_at > @now::timestamptz;

-- name: ListActiveBans :many
SELECT b.*, coalesce(n.name, '')::text AS server FROM bans b LEFT JOIN nodes n ON n.id = b.node_id
WHERE b.lifted_at IS NULL AND b.ends_at > @now ORDER BY b.began_at DESC, b.id LIMIT @max_rows;

-- name: CountActiveBans :one
SELECT count(*) FROM bans WHERE lifted_at IS NULL AND ends_at > @now;

-- name: ListEndedBans :many
SELECT b.*, coalesce(n.name, '')::text AS server FROM bans b LEFT JOIN nodes n ON n.id = b.node_id
WHERE b.lifted_at IS NOT NULL OR b.ends_at <= @now ORDER BY coalesce(b.lifted_at, b.ends_at) DESC, b.id LIMIT @max_rows;

-- name: Spare :exec
INSERT INTO spared_addresses (network, reason, service, node_id, failures, at)
VALUES (@network, @reason, @service, sqlc.narg('node_id')::uuid, @failures, @at)
ON CONFLICT (network) DO UPDATE SET reason = excluded.reason, service = excluded.service, node_id = excluded.node_id,
    failures = spared_addresses.failures + excluded.failures, at = excluded.at;

-- name: ListSpared :many
SELECT s.*, coalesce(n.name, '')::text AS server FROM spared_addresses s LEFT JOIN nodes n ON n.id = s.node_id
WHERE s.at > @since ORDER BY s.at DESC, s.network LIMIT @max_rows;

-- name: RecordSSHSignIn :exec
INSERT INTO ssh_sign_ins (network, at) VALUES (@network, @at)
ON CONFLICT (network) DO UPDATE SET at = greatest(ssh_sign_ins.at, excluded.at);

-- name: WhyNeverBanned :one
-- The reason why an address is never banned, or empty.
SELECT CASE
    WHEN EXISTS (SELECT 1 FROM nodes n WHERE n.removed_at IS NULL AND n.last_address <<= @network::cidr) THEN 'server'
    WHEN EXISTS (SELECT 1 FROM guard_never g WHERE g.network && @network::cidr) THEN 'listed'
    WHEN EXISTS (SELECT 1 FROM hosting_accounts h, unnest(h.led_from) AS f (address) WHERE h.removed_at IS NULL AND f.address <<= @network::cidr) THEN 'old_server'
    WHEN EXISTS (
        SELECT 1 FROM sessions s JOIN memberships m ON m.user_id = s.user_id JOIN users u ON u.id = s.user_id
        WHERE s.ip_address <<= @network::cidr AND s.created_at > @since AND m.role = ANY(@roles::text[]) AND u.disabled_at IS NULL
    ) THEN 'panel'
    WHEN EXISTS (SELECT 1 FROM ssh_sign_ins i WHERE i.network && @network::cidr AND i.at > @since) THEN 'ssh'
    ELSE ''
END::text AS reason;

-- name: DeleteOldSignInFailures :exec
DELETE FROM sign_in_failures WHERE at < @before;

-- name: DeleteOldGuardRecords :exec
WITH hours AS (DELETE FROM sign_in_failure_hours h WHERE h.hour < @before),
    ended AS (DELETE FROM bans b WHERE b.ends_at < @before),
    signed_in AS (DELETE FROM ssh_sign_ins i WHERE i.at < @before)
DELETE FROM spared_addresses s WHERE s.at < @before;

-- name: DeleteSurplusBans :exec
-- Strangers with many addresses must not fill the disk.
DELETE FROM bans WHERE id IN (SELECT b.id FROM bans b ORDER BY b.began_at DESC, b.id OFFSET sqlc.arg('kept')::integer);

-- name: GetSiteSignIns :one
SELECT sign_ins_limited, kind FROM sites WHERE id = @id AND removed_at IS NULL;

-- name: SetSiteSignIns :one
UPDATE sites SET sign_ins_limited = @limited, generation = generation + 1, updated_at = @now
WHERE id = @id AND removed_at IS NULL AND sign_ins_limited <> @limited
RETURNING name;
