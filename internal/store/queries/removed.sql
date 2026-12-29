-- SPDX-License-Identifier: AGPL-3.0-only
-- Projects that leave, are gone, and come back (ADR-0028, decision 12).

-- name: LeaveHostingAccount :one
-- It is removed once its last backup is made.
UPDATE hosting_accounts SET leaving_since = @now::timestamptz, leaving_by = @leaving_by, removal_problem = '', updated_at = @now
WHERE id = @id AND removed_at IS NULL
RETURNING *;

-- name: StayHostingAccount :execrows
-- It is not removed after all.
UPDATE hosting_accounts SET leaving_since = NULL, leaving_by = NULL, removal_problem = @problem, updated_at = @now
WHERE id = @id AND leaving_since IS NOT NULL;

-- name: LeavingAccounts :many
-- The projects that wait for their last backup, and how that is; its state is
-- empty while there is none.
SELECT a.id, a.name, a.leaving_since::timestamptz AS leaving_since, a.leaving_by, n.removed_at AS node_removed_at,
    COALESCE(b.state, '')::text AS last_state, COALESCE(b.problem, '')::text AS last_problem
FROM hosting_accounts a
JOIN nodes n ON n.id = a.node_id
LEFT JOIN LATERAL (
    SELECT l.state, l.problem FROM backups l
    WHERE l.account_id = a.id AND l.kind = 'last' AND l.created_at >= a.leaving_since
    ORDER BY l.created_at DESC LIMIT 1
) b ON true
WHERE a.leaving_since IS NOT NULL
ORDER BY a.leaving_since, a.id;

-- name: HasBackups :one
-- Whether a project has a backup that can be used, in whatever place.
SELECT EXISTS (SELECT 1 FROM backups WHERE account_id = @account_id::uuid AND snapshot <> '' AND gone_at IS NULL);

-- name: NewestBackup :one
-- The one that brings a removed project back.
SELECT * FROM backups WHERE account_id = @account_id::uuid AND snapshot <> '' AND gone_at IS NULL ORDER BY created_at DESC, id LIMIT 1;

-- name: HasOpenRestore :one
SELECT EXISTS (SELECT 1 FROM restores WHERE account_id = @account_id AND state IN ('waiting', 'running'));

-- name: HasOpenBackup :one
SELECT EXISTS (SELECT 1 FROM backups WHERE account_id = @account_id::uuid AND state IN ('waiting', 'running'));

-- name: HasBackupRepositories :one
SELECT EXISTS (SELECT 1 FROM backup_repositories WHERE account_id = @account_id::uuid);

-- name: KeepSiteDomains :exec
-- The domains of a project that is removed and can come back.
INSERT INTO removed_site_domains (site_id, name, is_primary, redirect_to, created_at)
SELECT d.site_id, d.name, d.is_primary, d.redirect_to, d.created_at
FROM site_domains d JOIN sites s ON s.id = d.site_id
WHERE s.account_id = @account_id AND s.removed_at IS NULL
ON CONFLICT DO NOTHING;

-- name: RemovedProjects :many
-- The removed projects whose backups are kept, with the newest that can be
-- used, made in 1970 if there is none, and why the project may not come back
-- now.
SELECT a.id, a.name, a.node_id, n.name AS server, a.removed_at::timestamptz AS removed_at, a.kept_until::timestamptz AS kept_until,
    a.delete_problem, n.removed_at AS node_removed_at,
    COALESCE(b.created_at, 'epoch')::timestamptz AS backup_at, COALESCE(b.problem, '')::text AS backup_problem,
    COALESCE(b.kind, '')::text AS place_kind, COALESCE(b.directory, '')::text AS directory,
    COALESCE(b.endpoint, '')::text AS endpoint, COALESCE(b.bucket, '')::text AS bucket,
    EXISTS (SELECT 1 FROM hosting_accounts o WHERE o.name = a.name AND o.deleted_at IS NULL AND o.id <> a.id) AS name_taken,
    (a.deleted_at IS NULL
        OR EXISTS (SELECT 1 FROM databases d WHERE d.account_id = a.id AND d.removed_at IS NOT NULL AND d.deleted_at IS NULL)
        OR EXISTS (SELECT 1 FROM database_users u WHERE u.account_id = a.id AND u.removed_at IS NOT NULL AND u.deleted_at IS NULL)
        OR EXISTS (SELECT 1 FROM processes p WHERE p.account_id = a.id AND p.removed_at IS NOT NULL AND p.deleted_at IS NULL)
        OR EXISTS (SELECT 1 FROM container_apps c WHERE c.account_id = a.id AND c.removed_at IS NOT NULL AND c.deleted_at IS NULL)
        OR EXISTS (SELECT 1 FROM app_installations i WHERE i.account_id = a.id AND i.deleted_at IS NULL)
        OR EXISTS (SELECT 1 FROM sites s JOIN node_objects o ON o.object_id = s.id AND o.kind = 'site' WHERE s.account_id = a.id)
    )::boolean AS on_server
FROM hosting_accounts a
JOIN nodes n ON n.id = a.node_id
LEFT JOIN LATERAL (
    SELECT l.created_at, l.problem, p.kind, p.directory, p.endpoint, p.bucket
    FROM backups l
    JOIN backup_repositories r ON r.id = l.repository_id
    JOIN backup_places p ON p.id = r.place_id
    WHERE l.account_id = a.id AND l.snapshot <> '' AND l.gone_at IS NULL
    ORDER BY l.created_at DESC, l.id LIMIT 1
) b ON true
WHERE (sqlc.narg('reseller_id')::uuid IS NULL OR EXISTS (SELECT 1 FROM organizations c WHERE c.id = a.customer_id AND c.reseller_id = sqlc.narg('reseller_id')))
    AND a.kept_until IS NOT NULL AND (@id::uuid = '00000000-0000-0000-0000-000000000000' OR a.id = @id)
ORDER BY a.removed_at DESC, a.id;

-- name: ReviveHostingAccount :one
-- A removed project comes back, held until its data is there.
UPDATE hosting_accounts
SET removed_at = NULL, deleted_at = NULL, kept_until = NULL, delete_tried_at = NULL, delete_problem = '', removal_problem = '',
    held = true, generation = generation + 1, updated_at = @now
WHERE id = @id AND kept_until IS NOT NULL
RETURNING *;

-- name: ReviveDatabases :many
-- What was removed with the project comes back; what was removed before does
-- not. The same goes for the queries below.
UPDATE databases SET removed_at = NULL, deleted_at = NULL, generation = generation + 1, updated_at = @now
WHERE account_id = @account_id AND removed_at = @removed_at::timestamptz
RETURNING id;

-- name: ReviveDatabaseUsers :many
UPDATE database_users SET removed_at = NULL, deleted_at = NULL, generation = generation + 1, updated_at = @now
WHERE account_id = @account_id AND removed_at = @removed_at::timestamptz
RETURNING id;

-- name: ReviveProcesses :many
UPDATE processes SET removed_at = NULL, deleted_at = NULL, generation = generation + 1, updated_at = @now
WHERE account_id = @account_id AND removed_at = @removed_at::timestamptz
RETURNING id;

-- name: ReviveContainerApps :many
UPDATE container_apps
SET removed_at = NULL, deleted_at = NULL, delete_volumes = false, kept_volumes = false, generation = generation + 1, updated_at = @now
WHERE account_id = @account_id AND removed_at = @removed_at::timestamptz
RETURNING *;

-- name: SetContainerAppServices :exec
UPDATE container_apps SET services = @services WHERE id = @id;

-- name: ReviveSites :many
UPDATE sites SET removed_at = NULL, generation = generation + 1, updated_at = @now
WHERE account_id = @account_id AND removed_at = @removed_at::timestamptz
RETURNING id, name;

-- name: RemovedProcessPorts :many
-- The ports that the processes had that go or went with a project.
SELECT id, port::integer AS port FROM processes
WHERE account_id = @account_id AND removed_at = @removed_at::timestamptz AND port IS NOT NULL
ORDER BY port;

-- name: SetProcessPort :exec
UPDATE processes SET port = @port::integer WHERE id = @id;

-- name: RemovedSiteDomains :many
SELECT d.site_id, d.name, d.is_primary, d.redirect_to, d.created_at,
    EXISTS (SELECT 1 FROM site_domains t WHERE t.name = d.name) AS taken
FROM removed_site_domains d
JOIN sites s ON s.id = d.site_id
WHERE s.account_id = @account_id
ORDER BY d.site_id, d.is_primary DESC, d.created_at, d.name;

-- name: DeleteRemovedSiteDomains :exec
DELETE FROM removed_site_domains WHERE site_id IN (SELECT id FROM sites WHERE account_id = @account_id);

-- name: ReleaseHostingAccount :execrows
-- A held project may run.
UPDATE hosting_accounts SET held = false, generation = generation + 1, updated_at = @now
WHERE id = @id AND held;

-- name: ProjectWaitsForServer :one
-- Whether a project's server lacks something of what a restore of all of it
-- fills: the account itself, a database, a container app or a domain with mail. A
-- new server says of the last three whether it has them once it has what they need.
SELECT (NOT EXISTS (
        SELECT 1 FROM node_objects o
        WHERE o.node_id = a.node_id AND o.kind = 'account' AND o.object_id = a.id AND NOT o.deleted
            AND o.observed_generation >= a.generation AND o.state IN ('ready', 'degraded')
    ) OR EXISTS (
        SELECT 1 FROM databases d WHERE d.account_id = a.id AND d.removed_at IS NULL AND NOT EXISTS (
            SELECT 1 FROM node_objects o WHERE o.node_id = a.node_id AND o.kind = 'database' AND o.object_id = d.id AND NOT o.deleted
                AND o.observed_generation >= d.generation AND o.state IN ('ready', 'degraded', 'failed'))
    ) OR EXISTS (
        SELECT 1 FROM container_apps c WHERE c.account_id = a.id AND c.removed_at IS NULL AND NOT EXISTS (
            SELECT 1 FROM node_objects o WHERE o.node_id = a.node_id AND o.kind = 'container_app' AND o.object_id = c.id AND NOT o.deleted
                AND o.observed_generation >= c.generation AND o.state IN ('ready', 'degraded', 'failed'))
    ) OR EXISTS (
        SELECT 1 FROM mail_domains m WHERE m.account_id = a.id AND m.removed_at IS NULL AND NOT EXISTS (
            SELECT 1 FROM node_objects o WHERE o.node_id = a.node_id AND o.kind = 'mail_domain' AND o.object_id = m.id AND NOT o.deleted
                AND o.observed_generation >= o.generation AND o.state IN ('ready', 'degraded', 'failed'))
    ))::boolean
FROM hosting_accounts a WHERE a.id = @id;

-- name: KeepUntil :execrows
-- Has a removed project's backups deleted from then on.
UPDATE hosting_accounts SET kept_until = @kept_until::timestamptz, delete_tried_at = NULL, delete_problem = ''
WHERE id = @id AND kept_until IS NOT NULL;

-- name: ProjectsToForget :many
-- The removed projects whose backups are to be deleted now, once nothing on
-- their servers can write to them, or the servers are gone.
SELECT a.id, a.name, a.node_id, a.delete_problem, n.removed_at AS node_removed_at
FROM hosting_accounts a
JOIN nodes n ON n.id = a.node_id
WHERE a.kept_until <= @now::timestamptz AND (a.deleted_at IS NOT NULL OR n.removed_at IS NOT NULL)
    AND (a.delete_tried_at IS NULL OR a.delete_tried_at < @tried_before::timestamptz)
    AND NOT EXISTS (SELECT 1 FROM backups b WHERE b.account_id = a.id AND b.state IN ('waiting', 'running'))
ORDER BY a.kept_until, a.id
LIMIT 20;

-- name: ForgettingSoon :one
-- Whether a project was removed just now with its backups, and its server has
-- not said yet that it is gone.
SELECT EXISTS (SELECT 1 FROM hosting_accounts WHERE kept_until <= @now::timestamptz AND deleted_at IS NULL AND removed_at > @since::timestamptz);

-- name: RepositoriesToDelete :many
SELECT sqlc.embed(r), sqlc.embed(p)
FROM backup_repositories r
JOIN backup_places p ON p.id = r.place_id
WHERE r.account_id = @account_id::uuid
ORDER BY r.created_at, r.id;

-- name: SetDeleteProblem :exec
-- Without a time, it is tried again soon.
UPDATE hosting_accounts SET delete_tried_at = sqlc.narg('tried_at'), delete_problem = @problem WHERE id = @id AND kept_until IS NOT NULL;

-- name: DeleteRepositoryBackups :exec
DELETE FROM backups WHERE repository_id = @repository_id::uuid;

-- name: DeleteBackupRepository :exec
DELETE FROM backup_repositories WHERE id = @id;

-- name: DeleteProjectBackups :exec
-- Those that never got to a place are left.
DELETE FROM backups WHERE account_id = @account_id::uuid;

-- name: DeleteProjectRestores :exec
DELETE FROM restores WHERE account_id = @account_id;

-- name: ForgetHostingAccount :exec
-- Nothing is left that could bring the project back.
UPDATE hosting_accounts SET kept_until = NULL, delete_tried_at = NULL, delete_problem = '' WHERE id = @id AND removed_at IS NOT NULL;

-- name: ForgetEnvironment :exec
DELETE FROM environment_variables WHERE account_id = @account_id;

-- name: ForgetSshKeys :exec
DELETE FROM ssh_keys WHERE account_id = @account_id;

-- name: ForgetFtpAccounts :exec
DELETE FROM ftp_accounts WHERE account_id = @account_id;

-- name: ForgetContainerVariables :exec
DELETE FROM container_app_variables WHERE app_id IN (SELECT id FROM container_apps WHERE account_id = @account_id);

-- name: ForgetContainerFiles :exec
UPDATE container_apps SET file = '', services = '', findings = '' WHERE account_id = @account_id AND removed_at IS NOT NULL;

-- name: ForgetSiteLocks :exec
UPDATE sites SET lock_key_sealed = NULL, lock_sha256 = NULL WHERE account_id = @account_id AND removed_at IS NOT NULL;
