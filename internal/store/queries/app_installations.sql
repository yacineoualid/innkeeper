-- SPDX-License-Identifier: AGPL-3.0-only
-- Apps of the catalogue that are installed into a site (ADR-0027).

-- name: InsertAppInstallation :exec
INSERT INTO app_installations (id, account_id, site_id, database_id, database_user_id, catalog_app,
    title, language, admin_user, admin_email, queue_worker, scheduler, shop, password_sealed, created_by, created_at, updated_at)
VALUES (@id, @account_id, @site_id, @database_id, @database_user_id, @catalog_app,
    @title, @language, @admin_user, @admin_email, @queue_worker, @scheduler, @shop, @password_sealed, @created_by, @now, @now);

-- name: GetAppInstallation :one
-- An installation, whatever became of it, with what its server needs.
SELECT i.*, a.name AS account_name, a.uid, a.node_id, s.name AS site_name, s.php_version,
    d.name AS database_name, u.name AS database_user_name, o.name AS copy_of_name
FROM app_installations i
JOIN hosting_accounts a ON a.id = i.account_id
JOIN sites s ON s.id = i.site_id
JOIN databases d ON d.id = i.database_id
JOIN database_users u ON u.id = i.database_user_id
LEFT JOIN sites o ON o.id = s.copy_of
WHERE i.id = @id;

-- name: AppInstallationOfSite :one
-- What was installed into a site, whatever became of it.
SELECT * FROM app_installations WHERE site_id = @site_id;

-- name: OpenAppInstallationOfSite :one
-- The installation of a site that goes on or failed.
SELECT * FROM app_installations WHERE site_id = @site_id AND finished_at IS NULL AND removed_at IS NULL FOR UPDATE;

-- name: ListOpenAppInstallations :many
-- The installations of some sites that go on or failed, with what their
-- server reported.
SELECT i.id, i.site_id, i.catalog_app, i.shop, i.generation, i.created_at,
    COALESCE(o.observed_generation, 0)::bigint AS observed_generation,
    COALESCE(o.state, '')::text AS state,
    COALESCE(o.reason, '')::text AS reason,
    COALESCE(o.message, '')::text AS message
FROM app_installations i
JOIN hosting_accounts a ON a.id = i.account_id
LEFT JOIN node_objects o ON o.node_id = a.node_id AND o.kind = 'app_installation' AND o.object_id = i.id
WHERE i.site_id = ANY (@site_ids::uuid[]) AND i.finished_at IS NULL AND i.removed_at IS NULL;

-- name: AppInstallationOnServer :one
-- Whether something of an installation into a site of that name may still be
-- on the project's server.
SELECT EXISTS (
    SELECT 1 FROM app_installations i JOIN sites s ON s.id = i.site_id
    WHERE i.account_id = @account_id AND s.name = @site_name AND i.deleted_at IS NULL
);

-- name: RetryAppInstallation :exec
UPDATE app_installations SET generation = generation + 1, updated_at = @now
WHERE id = @id AND finished_at IS NULL AND removed_at IS NULL;

-- name: FinishAppInstallation :one
-- The app is in the site: its database's password is forgotten.
UPDATE app_installations SET finished_at = @now::timestamptz, updated_at = @now, generation = generation + 1, password_sealed = NULL
WHERE id = @id AND finished_at IS NULL AND removed_at IS NULL
RETURNING *;

-- name: ForgetLaravelProcesses :exec
-- A new Laravel app's processes were made.
UPDATE app_installations SET queue_worker = false, scheduler = false WHERE id = @id;

-- name: RemoveAppInstallation :exec
UPDATE app_installations SET removed_at = @now::timestamptz, updated_at = @now, generation = generation + 1, password_sealed = NULL
WHERE id = @id AND finished_at IS NULL AND removed_at IS NULL;

-- name: RemoveAccountAppInstallations :many
-- Removes the open installations of an account that is being removed.
UPDATE app_installations SET removed_at = @now::timestamptz, updated_at = @now, generation = generation + 1, password_sealed = NULL
WHERE account_id = @account_id AND finished_at IS NULL AND removed_at IS NULL
RETURNING id;

-- name: MarkAppInstallationDeleted :exec
UPDATE app_installations SET deleted_at = @now::timestamptz
WHERE id = @id AND (finished_at IS NOT NULL OR removed_at IS NOT NULL) AND deleted_at IS NULL;

-- name: DatabaseNameTaken :one
-- Whether an engine has a database or a user of that name, or still drops
-- one.
SELECT (EXISTS (SELECT 1 FROM databases d WHERE d.engine = @engine AND d.name = @name AND d.deleted_at IS NULL)
    OR EXISTS (SELECT 1 FROM database_users u WHERE u.engine = @engine AND u.name = @name AND u.deleted_at IS NULL))::boolean;
