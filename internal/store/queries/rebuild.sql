-- SPDX-License-Identifier: AGPL-3.0-only
-- What follows once the database was put back from a backup (ADR-0028, decision
-- 11).

-- name: NodesRestored :exec
-- Has every server start over with its desired state. The time makes the
-- revision higher than any that a server has, also from an earlier restore.
UPDATE nodes SET restored_at = @now::timestamptz, restored_revision = r.revision, desired_revision = r.revision, compacted_revision = r.revision
FROM (SELECT id, GREATEST(desired_revision + 1, @revision::bigint) AS revision FROM nodes WHERE removed_at IS NULL) r
WHERE nodes.id = r.id;

-- name: SetNodeCertificate :execrows
-- The one certificate that a server has from now on.
UPDATE nodes SET cert_serial = @cert_serial, prev_cert_serial = NULL, cert_expires_at = @cert_expires_at
WHERE id = @id AND removed_at IS NULL;

-- name: AdoptNodeCertificate :execrows
-- A certificate that was signed after the backup and before the restore.
UPDATE nodes SET prev_cert_serial = cert_serial, cert_serial = @cert_serial, cert_expires_at = @cert_expires_at
WHERE id = @id AND removed_at IS NULL AND cert_expires_at < @cert_expires_at;

-- name: AllTombstones :many
-- What the servers were still to remove.
SELECT node_id, kind, object_id FROM node_objects WHERE deleted ORDER BY node_id, revision;

-- name: ForgetNodeReports :exec
-- What a server said that is gone.
UPDATE node_objects SET observed_generation = 0, state = '', reason = '', message = '', report = NULL, status_at = NULL
WHERE node_id = @node_id;

-- name: ForgetProjectReports :exec
-- What a server said of a project that is no longer on it, such as that its
-- databases are ready.
UPDATE node_objects o SET observed_generation = 0, state = '', reason = '', message = '', report = NULL, status_at = NULL
WHERE o.node_id = @node_id AND o.object_id IN (
    SELECT @account_id::uuid
    UNION ALL SELECT x.id FROM sites x WHERE x.account_id = @account_id
    UNION ALL SELECT x.id FROM databases x WHERE x.account_id = @account_id
    UNION ALL SELECT x.id FROM database_users x WHERE x.account_id = @account_id
    UNION ALL SELECT x.id FROM processes x WHERE x.account_id = @account_id
    UNION ALL SELECT x.id FROM container_apps x WHERE x.account_id = @account_id
    UNION ALL SELECT x.id FROM app_installations x WHERE x.account_id = @account_id
);

-- name: ProjectsOnNode :many
SELECT id, name FROM hosting_accounts WHERE node_id = @node_id AND removed_at IS NULL ORDER BY name;

-- name: LiveProjects :many
-- For the backup of Innkeeper itself: what a restore must know of the projects
-- before it changes anything.
SELECT id, name, uid, node_id FROM hosting_accounts WHERE removed_at IS NULL ORDER BY name;

-- name: HoldHostingAccount :one
-- The project's data is still to come back; whoever wanted to remove it does
-- not get that done unseen.
UPDATE hosting_accounts
SET held = true, leaving_since = NULL, leaving_by = NULL, generation = generation + 1, updated_at = @now
WHERE id = @id AND removed_at IS NULL
RETURNING *;

-- name: EndOpenBackups :execrows
UPDATE backups SET state = 'failed', problem = @problem, ended_at = @now::timestamptz WHERE state IN ('waiting', 'running');

-- name: EndOpenRestores :execrows
UPDATE restores SET state = 'failed', problem = @problem, ended_at = @now::timestamptz WHERE state IN ('waiting', 'running');

-- name: PutFoundBackup :execrows
-- A backup that its repository has. One that the database knows only gets what
-- it lacks.
INSERT INTO backups (id, account_id, repository_id, kind, state, snapshot, files, bytes, added_bytes, created_at, started_at, ended_at)
VALUES (@id, sqlc.narg('account_id'), @repository_id::uuid, @kind, 'succeeded', @snapshot, @files, @bytes, @added_bytes, @made_at::timestamptz, @made_at::timestamptz, @ended_at::timestamptz)
ON CONFLICT (id) DO UPDATE
SET state = 'succeeded', repository_id = EXCLUDED.repository_id, snapshot = EXCLUDED.snapshot, files = EXCLUDED.files, bytes = EXCLUDED.bytes,
    added_bytes = EXCLUDED.added_bytes, problem = '', started_at = COALESCE(backups.started_at, EXCLUDED.started_at), ended_at = EXCLUDED.ended_at
WHERE backups.snapshot = '';

-- name: PlaceOfRepository :one
SELECT p.* FROM backup_places p JOIN backup_repositories r ON r.place_id = p.id WHERE r.id = @repository_id;

-- name: MoveBackupPlace :exec
-- The same backups, which are found elsewhere now, or with another key.
UPDATE backup_places
SET kind = @kind, directory = @directory, endpoint = @endpoint, bucket = @bucket, region = @region, access_key_id = @access_key_id,
    secret_sealed = @secret_sealed, tried_at = NULL, updated_at = @now
WHERE id = @id;

-- name: ListBackupPlaces :many
SELECT id, kind, directory FROM backup_places ORDER BY created_at, id;

-- name: NewestBackupIn :one
-- The one of a project that is the newest in some places.
SELECT b.* FROM backups b JOIN backup_repositories r ON r.id = b.repository_id
WHERE b.account_id = @account_id::uuid AND b.snapshot <> '' AND b.gone_at IS NULL AND r.place_id = ANY (@places::uuid[])
ORDER BY b.created_at DESC, b.id LIMIT 1;

-- name: RepositoryInPlace :one
-- A project's repository, or Innkeeper's own.
SELECT * FROM backup_repositories WHERE account_id IS NOT DISTINCT FROM sqlc.narg('account_id') AND place_id = @place_id;

-- name: EndAllSessions :execrows
-- Some may have been ended since the backup.
DELETE FROM sessions;

-- name: HeldProjects :many
-- The projects of a server whose data is still to come back, and how that is.
SELECT a.id, a.name, COALESCE(r.state, '')::text AS state, COALESCE(r.problem, '')::text AS problem
FROM hosting_accounts a
LEFT JOIN LATERAL (
    SELECT w.state, w.problem FROM restores w WHERE w.account_id = a.id AND w.whole ORDER BY w.created_at DESC LIMIT 1
) r ON true
WHERE a.held AND a.removed_at IS NULL
ORDER BY a.name;
