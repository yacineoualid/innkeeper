-- SPDX-License-Identifier: AGPL-3.0-only
-- Backups of Innkeeper itself (ADR-0028, decision 11): those without an account.

-- name: FindOwnBackupRepository :one
SELECT * FROM backup_repositories WHERE account_id IS NULL AND place_id = @place_id;

-- name: ListOwnBackups :many
SELECT b.*, COALESCE(p.kind, '')::text AS place_kind, COALESCE(p.directory, '')::text AS directory,
    COALESCE(p.endpoint, '')::text AS endpoint, COALESCE(p.bucket, '')::text AS bucket
FROM backups b
LEFT JOIN backup_repositories r ON r.id = b.repository_id
LEFT JOIN backup_places p ON p.id = r.place_id
WHERE b.account_id IS NULL
ORDER BY b.created_at DESC, b.id
LIMIT 50;

-- name: OpenOwnBackup :one
-- The one that waits or runs.
SELECT * FROM backups WHERE account_id IS NULL AND state IN ('waiting', 'running');

-- name: OwnBackupsSince :many
SELECT state, created_at, ended_at FROM backups WHERE account_id IS NULL AND created_at >= @since;

-- name: NewestProjectRepository :one
-- When the last project got a repository: only a later backup of Innkeeper
-- itself has its password. 1970 if there is none.
SELECT COALESCE(max(created_at), 'epoch')::timestamptz FROM backup_repositories WHERE account_id IS NOT NULL;

-- name: OwnBackupStanding :one
-- As BackupStandings has it for projects.
SELECT '00000000-0000-0000-0000-000000000000'::uuid AS id, ''::text AS name, @since::timestamptz AS created_at, true::boolean AS nightly_backups,
    COALESCE(l.state, '')::text AS last_state,
    COALESCE(l.problem, '')::text AS last_problem,
    COALESCE(l.ended_at, 'epoch')::timestamptz AS last_at,
    COALESCE(g.ended_at, 'epoch')::timestamptz AS good_at,
    COALESCE((
        SELECT min(t.created_at) FROM backups t WHERE t.account_id IS NULL AND t.created_at > COALESCE(g.ended_at, 'epoch')
    ), 'epoch')::timestamptz AS tried_at,
    COALESCE(r.damage, '')::text AS damage,
    COALESCE(r.checked_at, 'epoch')::timestamptz AS checked_at,
    x.gone, x.gone_at,
    COALESCE(n.name, '')::text AS server, COALESCE(n.last_seen_at, 'epoch')::timestamptz AS seen_at, NULL::uuid AS customer_id
FROM (SELECT 1) one
LEFT JOIN LATERAL (
    SELECT b.state, b.problem, b.ended_at FROM backups b
    WHERE b.account_id IS NULL AND b.ended_at IS NOT NULL
    ORDER BY b.ended_at DESC LIMIT 1
) l ON true
LEFT JOIN LATERAL (
    SELECT max(b.ended_at) AS ended_at FROM backups b WHERE b.account_id IS NULL AND b.state = 'succeeded' AND b.gone_at IS NULL
) g ON true
CROSS JOIN LATERAL (
    SELECT count(*) AS gone, COALESCE(max(b.gone_at), 'epoch')::timestamptz AS gone_at FROM backups b
    WHERE b.account_id IS NULL AND b.gone_at >= @gone_since::timestamptz
) x
LEFT JOIN backup_repositories r ON r.account_id IS NULL AND r.place_id = @place_id
LEFT JOIN LATERAL (
    SELECT nodes.name, nodes.last_seen_at FROM nodes
    WHERE nodes.removed_at IS NULL AND 'control' = ANY (nodes.roles) ORDER BY nodes.enrolled_at, nodes.id LIMIT 1
) n ON true;

-- name: AllBackupRepositories :many
-- As ProjectBackupRepositories has them, of all projects there are or were.
SELECT r.id, a.id AS account_id, r.password_sealed, r.created_at, a.name AS project, a.removed_at,
    p.kind, p.directory, p.endpoint, p.bucket, p.access_key_id
FROM backup_repositories r
JOIN hosting_accounts a ON a.id = r.account_id
JOIN backup_places p ON p.id = r.place_id
ORDER BY a.name, a.created_at DESC, r.created_at DESC;

-- name: GetRecoveryKey :one
SELECT k.*, COALESCE(u.name, '')::text AS kit_by_name
FROM recovery_key k
LEFT JOIN users u ON u.id = k.kit_by;

-- name: InsertRecoveryKey :exec
INSERT INTO recovery_key (sealed, created_at) VALUES (@sealed, @now) ON CONFLICT DO NOTHING;

-- name: SetRecoveryKitTaken :exec
UPDATE recovery_key SET kit_at = @now::timestamptz, kit_by = sqlc.narg('user_id'), kit_repository_id = @repository_id;
