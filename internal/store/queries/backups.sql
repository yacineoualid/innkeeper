-- SPDX-License-Identifier: AGPL-3.0-only
-- Backups of projects (ADR-0028).

-- name: FindBackupPlace :one
SELECT * FROM backup_places
WHERE kind = @kind AND directory = @directory AND endpoint = @endpoint AND bucket = @bucket;

-- name: InsertBackupPlace :one
INSERT INTO backup_places (id, kind, directory, endpoint, bucket, region, access_key_id, secret_sealed, created_at, updated_at)
VALUES (@id, @kind, @directory, @endpoint, @bucket, @region, @access_key_id, @secret_sealed, @now, @now)
RETURNING *;

-- name: UpdateBackupPlaceKey :one
-- The same bucket, with another key or region: it is to be tried again.
UPDATE backup_places
SET region = @region, access_key_id = @access_key_id, secret_sealed = @secret_sealed, tried_at = NULL, updated_at = @now
WHERE id = @id
RETURNING *;

-- name: SetBackupPlaceTried :exec
UPDATE backup_places
SET same_disk = @same_disk, old_versions = @old_versions, tried_at = @now::timestamptz, updated_at = @now
WHERE id = @id;

-- name: FindBackupRepository :one
SELECT * FROM backup_repositories WHERE account_id = @account_id::uuid AND place_id = @place_id;

-- name: InsertBackupRepository :one
INSERT INTO backup_repositories (id, account_id, place_id, password_sealed, created_at)
VALUES (@id, sqlc.narg('account_id'), @place_id, @password_sealed, @now)
RETURNING *;

-- name: ProjectBackupRepositories :many
-- The repositories of the projects that have or had a name, the newest first.
SELECT r.id, a.id AS account_id, r.password_sealed, r.created_at, a.name AS project, a.removed_at,
    p.kind, p.directory, p.endpoint, p.bucket, p.access_key_id
FROM backup_repositories r
JOIN hosting_accounts a ON a.id = r.account_id
JOIN backup_places p ON p.id = r.place_id
WHERE a.name = @name
ORDER BY a.created_at DESC, r.created_at DESC;

-- name: SetBackupRepositoryPruned :exec
UPDATE backup_repositories SET pruned_at = @now::timestamptz WHERE id = @id;

-- name: SetBackupRepositoryStored :exec
UPDATE backup_repositories SET stored_bytes = @stored_bytes WHERE id = @id;

-- name: SetBackupRepositoryChecked :exec
UPDATE backup_repositories SET checked_at = @now::timestamptz, checked_part = checked_part % 10 + 1, damage = @damage WHERE id = @id;

-- name: InsertBackup :one
INSERT INTO backups (account_id, kind, state, created_by, created_at)
VALUES (sqlc.narg('account_id'), @kind, 'waiting', sqlc.narg('created_by'), @now)
RETURNING *;

-- name: GetBackup :one
SELECT * FROM backups WHERE id = @id;

-- name: ListBackups :many
SELECT b.*, COALESCE(p.kind, '')::text AS place_kind, COALESCE(p.directory, '')::text AS directory,
    COALESCE(p.endpoint, '')::text AS endpoint, COALESCE(p.bucket, '')::text AS bucket
FROM backups b
LEFT JOIN backup_repositories r ON r.id = b.repository_id
LEFT JOIN backup_places p ON p.id = r.place_id
WHERE b.account_id = @account_id::uuid AND (@id::uuid = '00000000-0000-0000-0000-000000000000' OR b.id = @id)
ORDER BY b.created_at DESC, b.id
LIMIT 200;

-- name: OpenBackups :many
-- Backups that wait or run, those that wait longest first.
SELECT b.id, a.id AS account_id, b.repository_id, b.kind, b.state, b.created_at, b.started_at,
    a.name AS account_name, a.node_id, a.nightly_backups, a.removed_at, n.removed_at AS node_removed_at
FROM backups b
JOIN hosting_accounts a ON a.id = b.account_id
JOIN nodes n ON n.id = a.node_id
WHERE b.state IN ('waiting', 'running')
ORDER BY b.created_at, b.id;

-- name: ClaimBackup :execrows
UPDATE backups SET state = 'running', repository_id = @repository_id, started_at = @now::timestamptz
WHERE id = @id AND state = 'waiting';

-- name: ReleaseBackup :execrows
-- Its server did not take it on: it waits again.
UPDATE backups SET state = 'waiting', repository_id = NULL, started_at = NULL
WHERE id = @id AND state = 'running';

-- name: FinishBackup :execrows
UPDATE backups
SET state = @state, snapshot = @snapshot, files = @files, bytes = @bytes, added_bytes = @added_bytes, problem = @problem,
    while_running = @while_running, ended_at = @now::timestamptz
WHERE id = @id AND state IN ('waiting', 'running');

-- name: DeleteGoneBackups :execrows
-- Backups whose snapshots are no longer in their repository.
DELETE FROM backups
WHERE repository_id = @repository_id AND snapshot <> '' AND snapshot <> ALL (@snapshots::text[]);

-- name: DeleteRemovedBackups :execrows
-- Backups that the server removed from their repository as they were old, and
-- those that somebody else did long ago.
DELETE FROM backups
WHERE repository_id = @repository_id AND snapshot <> '' AND (snapshot = ANY (@removed::text[]) OR gone_at < @before::timestamptz);

-- name: MarkGoneBackups :execrows
-- Of the backups that should be in a repository, those that are not are gone,
-- and those that are again are not any longer.
UPDATE backups SET gone_at = CASE WHEN gone_at IS NULL THEN @now::timestamptz END
WHERE repository_id = @repository_id AND snapshot <> '' AND (gone_at IS NOT NULL) = (snapshot = ANY (@snapshots::text[]));

-- name: DeleteOldFailedBackups :execrows
DELETE FROM backups WHERE account_id IS NOT DISTINCT FROM sqlc.narg('account_id') AND state = 'failed' AND created_at < @before;

-- name: NightlyBackupAccounts :many
-- Projects that are backed up every night, but for those that are being
-- backed up, that leave, whose data is not back yet, or that are suspended: what
-- was wrong with them would push out the good backups.
SELECT a.id, a.created_at
FROM hosting_accounts a
JOIN nodes n ON n.id = a.node_id
WHERE a.removed_at IS NULL AND a.leaving_since IS NULL AND NOT a.held AND a.suspended_at IS NULL AND a.nightly_backups AND n.removed_at IS NULL
    AND NOT EXISTS (SELECT 1 FROM backups b WHERE b.account_id = a.id AND b.state IN ('waiting', 'running'))
ORDER BY a.created_at, a.id;

-- name: NightlyBackupsSince :many
SELECT account_id::uuid AS account_id, state, created_at, ended_at FROM backups WHERE kind = 'nightly' AND account_id IS NOT NULL AND created_at >= @since;

-- name: SetNightlyBackups :execrows
UPDATE hosting_accounts SET nightly_backups = @nightly, updated_at = @now
WHERE id = @id AND removed_at IS NULL AND nightly_backups <> @nightly;

-- name: IsBackedUpNow :one
SELECT EXISTS (SELECT 1 FROM backups WHERE account_id = @account_id::uuid AND state IN ('waiting', 'running'))::boolean;

-- name: ProjectConfiguration :many
-- Every row that makes up a project, as JSON, for its backups. Secrets in them
-- are sealed. TestProjectConfigurationHasEveryTable finds a table that is
-- missing here.
SELECT 'hosting_accounts'::text AS table_name, to_jsonb(t) AS content FROM hosting_accounts t WHERE t.id = @account_id
UNION ALL SELECT 'project_members', to_jsonb(t) FROM project_members t WHERE t.account_id = @account_id
UNION ALL SELECT 'suspensions', to_jsonb(t) FROM suspensions t WHERE t.account_id = @account_id
UNION ALL SELECT 'project_limits', to_jsonb(t) FROM project_limits t WHERE t.account_id = @account_id
UNION ALL SELECT 'plans', to_jsonb(t) FROM plans t JOIN hosting_accounts a ON a.plan_id = t.id WHERE a.id = @account_id
UNION ALL SELECT 'plan_limits', to_jsonb(t) FROM plan_limits t JOIN hosting_accounts a ON a.plan_id = t.plan_id WHERE a.id = @account_id
UNION ALL SELECT 'ssh_keys', to_jsonb(t) FROM ssh_keys t WHERE t.account_id = @account_id
UNION ALL SELECT 'ftp_accounts', to_jsonb(t) FROM ftp_accounts t WHERE t.account_id = @account_id
UNION ALL SELECT 'advice_put_away', to_jsonb(t) FROM advice_put_away t WHERE t.account_id = @account_id
UNION ALL SELECT 'accepted_files', to_jsonb(t) FROM accepted_files t WHERE t.account_id = @account_id
UNION ALL SELECT 'zones', to_jsonb(t) FROM zones t WHERE t.account_id = @account_id AND t.removed_at IS NULL
UNION ALL SELECT 'zone_versions', to_jsonb(t) FROM zone_versions t JOIN zones z ON z.id = t.zone_id AND z.version = t.number
    WHERE z.account_id = @account_id AND z.removed_at IS NULL
UNION ALL SELECT 'zone_keys', to_jsonb(t) FROM zone_keys t JOIN zones z ON z.id = t.zone_id
    WHERE z.account_id = @account_id AND z.removed_at IS NULL
UNION ALL SELECT 'mail_domains', to_jsonb(t) FROM mail_domains t WHERE t.account_id = @account_id AND t.removed_at IS NULL
UNION ALL SELECT 'mailboxes', to_jsonb(t) FROM mailboxes t JOIN mail_domains m ON m.id = t.domain_id
    WHERE m.account_id = @account_id AND m.removed_at IS NULL
UNION ALL SELECT 'mail_passwords', to_jsonb(t) FROM mail_passwords t JOIN mailboxes b ON b.id = t.mailbox_id JOIN mail_domains m ON m.id = b.domain_id
    WHERE m.account_id = @account_id AND m.removed_at IS NULL
UNION ALL SELECT 'mail_addresses', to_jsonb(t) FROM mail_addresses t JOIN mail_domains m ON m.id = t.domain_id
    WHERE m.account_id = @account_id AND m.removed_at IS NULL
UNION ALL SELECT 'databases', to_jsonb(t) FROM databases t WHERE t.account_id = @account_id AND t.removed_at IS NULL
UNION ALL SELECT 'database_users', to_jsonb(t) FROM database_users t WHERE t.account_id = @account_id AND t.removed_at IS NULL
UNION ALL SELECT 'database_grants', to_jsonb(t) FROM database_grants t
    JOIN database_users u ON u.id = t.user_id JOIN databases d ON d.id = t.database_id
    WHERE u.account_id = @account_id AND u.removed_at IS NULL AND d.removed_at IS NULL
UNION ALL SELECT 'processes', to_jsonb(t) FROM processes t WHERE t.account_id = @account_id AND t.removed_at IS NULL
UNION ALL SELECT 'environment_variables', to_jsonb(t) FROM environment_variables t
    LEFT JOIN processes p ON p.id = t.process_id
    WHERE t.account_id = @account_id AND p.removed_at IS NULL
UNION ALL SELECT 'container_apps', to_jsonb(t) FROM container_apps t WHERE t.account_id = @account_id AND t.removed_at IS NULL
UNION ALL SELECT 'container_app_ports', to_jsonb(t) FROM container_app_ports t
    JOIN container_apps c ON c.id = t.app_id WHERE c.account_id = @account_id AND c.removed_at IS NULL
UNION ALL SELECT 'container_app_variables', to_jsonb(t) FROM container_app_variables t
    JOIN container_apps c ON c.id = t.app_id WHERE c.account_id = @account_id AND c.removed_at IS NULL
UNION ALL SELECT 'registry_logins', to_jsonb(t) FROM registry_logins t WHERE t.account_id = @account_id
UNION ALL SELECT 'sites', to_jsonb(t) FROM sites t WHERE t.account_id = @account_id AND t.removed_at IS NULL
UNION ALL SELECT 'site_domains', to_jsonb(t) FROM site_domains t
    JOIN sites s ON s.id = t.site_id WHERE s.account_id = @account_id AND s.removed_at IS NULL
UNION ALL SELECT 'site_path_routes', to_jsonb(t) FROM site_path_routes t
    JOIN sites s ON s.id = t.site_id WHERE s.account_id = @account_id AND s.removed_at IS NULL
UNION ALL SELECT 'app_installations', to_jsonb(t) FROM app_installations t WHERE t.account_id = @account_id AND t.removed_at IS NULL;

-- name: BackupToRead :one
-- A backup with what it takes to read it.
SELECT sqlc.embed(b), sqlc.embed(r), sqlc.embed(p), a.id AS account_id, a.name AS account_name, a.node_id, a.removed_at
FROM backups b
JOIN backup_repositories r ON r.id = b.repository_id
JOIN backup_places p ON p.id = r.place_id
JOIN hosting_accounts a ON a.id = b.account_id
WHERE b.id = @id AND b.snapshot <> '' AND b.gone_at IS NULL;

-- name: OldBackupsBeforeRestores :many
-- The snapshots of states before restores that were kept long enough.
SELECT snapshot FROM backups
WHERE repository_id = @repository_id AND kind = 'before_restore' AND snapshot <> '' AND created_at < @before
ORDER BY created_at LIMIT 100;

-- name: InsertRestore :one
INSERT INTO restores (account_id, backup_id, backup_at, in_place, whole, items, folder, before_id, left_out, state, created_by, created_at)
VALUES (@account_id, @backup_id::uuid, @backup_at, @in_place, @whole, @items, @folder, sqlc.narg('before_id'), @left_out, 'waiting', sqlc.narg('created_by'), @now)
RETURNING *;

-- name: ListRestores :many
SELECT r.*, COALESCE(b.state, '')::text AS before_state
FROM restores r
LEFT JOIN backups b ON b.id = r.before_id
WHERE r.account_id = @account_id
ORDER BY r.created_at DESC, r.id
LIMIT 50;

-- name: OpenRestores :many
-- Restores that wait or run, those that wait longest first.
SELECT r.*, COALESCE(b.state, '')::text AS before_state, COALESCE(b.problem, '')::text AS before_problem,
    a.name AS account_name, a.node_id, a.removed_at, n.removed_at AS node_removed_at
FROM restores r
JOIN hosting_accounts a ON a.id = r.account_id
JOIN nodes n ON n.id = a.node_id
LEFT JOIN backups b ON b.id = r.before_id
WHERE r.state IN ('waiting', 'running')
ORDER BY r.created_at, r.id;

-- name: SetRestoreState :execrows
-- The server took it on, or did not and it waits again.
UPDATE restores SET state = @state, started_at = sqlc.narg('started_at')
WHERE id = @id AND state IN ('waiting', 'running');

-- name: FinishRestore :execrows
UPDATE restores SET state = @state, problem = @problem, folder = @folder, messages = @messages, ended_at = @now::timestamptz
WHERE id = @id AND state IN ('waiting', 'running');

-- name: BackupStandings :many
-- How each project's backups stand, for those that are or were backed up: the
-- last one that ended, the last good one, the first one tried since, and
-- whether those in the present place are damaged; those that somebody else removed
-- lately; and its server. Times that are not there are 1970's. The states before restores do not count: they are kept for days only.
SELECT a.id, a.name, a.created_at, a.nightly_backups,
    COALESCE(l.state, '')::text AS last_state,
    COALESCE(l.problem, '')::text AS last_problem,
    COALESCE(l.ended_at, 'epoch')::timestamptz AS last_at,
    COALESCE(g.ended_at, 'epoch')::timestamptz AS good_at,
    COALESCE((
        SELECT min(t.created_at) FROM backups t
        WHERE t.account_id = a.id AND t.kind <> 'before_restore' AND t.created_at > COALESCE(g.ended_at, 'epoch')
    ), 'epoch')::timestamptz AS tried_at,
    COALESCE(r.damage, '')::text AS damage,
    COALESCE(r.checked_at, 'epoch')::timestamptz AS checked_at,
    x.gone, x.gone_at,
    n.name AS server, COALESCE(n.last_seen_at, 'epoch')::timestamptz AS seen_at, pa.customer_id
FROM hosting_accounts a
JOIN nodes n ON n.id = a.node_id
JOIN project_audiences pa ON pa.account_id = a.id
LEFT JOIN LATERAL (
    SELECT b.state, b.problem, b.ended_at FROM backups b
    WHERE b.account_id = a.id AND b.kind <> 'before_restore' AND b.ended_at IS NOT NULL
    ORDER BY b.ended_at DESC LIMIT 1
) l ON true
LEFT JOIN LATERAL (
    SELECT max(b.ended_at) AS ended_at FROM backups b
    WHERE b.account_id = a.id AND b.kind <> 'before_restore' AND b.state = 'succeeded' AND b.gone_at IS NULL
) g ON true
CROSS JOIN LATERAL (
    SELECT count(*) AS gone, COALESCE(max(b.gone_at), 'epoch')::timestamptz AS gone_at FROM backups b
    WHERE b.account_id = a.id AND b.gone_at >= @gone_since::timestamptz
) x
LEFT JOIN backup_repositories r ON r.account_id = a.id AND r.place_id = @place_id
WHERE a.removed_at IS NULL AND NOT a.held AND a.suspended_at IS NULL AND n.removed_at IS NULL
    AND (@id::uuid = '00000000-0000-0000-0000-000000000000' OR a.id = @id)
ORDER BY a.name;

-- name: StoredOfServer :one
-- What the backups of a server's projects take in a place.
SELECT COALESCE(sum(r.stored_bytes), 0)::bigint FROM backup_repositories r JOIN hosting_accounts a ON a.id = r.account_id WHERE a.node_id = @node_id AND r.place_id = @place_id;
