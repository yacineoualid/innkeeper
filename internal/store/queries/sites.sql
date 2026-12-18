-- SPDX-License-Identifier: AGPL-3.0-only
-- Sites and their domains (ADR-0020).

-- name: InsertSite :one
INSERT INTO sites (account_id, name, kind, php_version, created_by, created_at, updated_at)
VALUES (@account_id, @name, @kind, @php_version, @created_by, @now, @now)
RETURNING *;

-- name: UpdateSiteStack :one
-- What a site runs: its kind, PHP version and settings.
UPDATE sites SET kind = @kind, php_version = @php_version,
    php_memory_limit_mib = @php_memory_limit_mib, php_upload_max_mib = @php_upload_max_mib,
    php_max_execution_seconds = @php_max_execution_seconds, php_display_errors = @php_display_errors,
    generation = generation + 1, updated_at = @now
WHERE id = @id AND removed_at IS NULL
RETURNING *;

-- name: ListSites :many
-- Sites not removed, with their project, by project and name; one project's
-- if account_id is set.
SELECT s.*, a.name AS account_name, a.node_id
FROM sites s
JOIN hosting_accounts a ON a.id = s.account_id
WHERE s.removed_at IS NULL
  AND (sqlc.narg(account_id)::uuid IS NULL OR s.account_id = sqlc.narg(account_id))
ORDER BY a.name, s.name;

-- name: LockSite :one
-- A site not removed, locked until the transaction ends.
SELECT * FROM sites WHERE id = @id AND removed_at IS NULL FOR UPDATE;

-- name: ListSiteDomains :many
-- The domains of some sites, primary first.
SELECT * FROM site_domains WHERE site_id = ANY (@site_ids::uuid[]) ORDER BY site_id, is_primary DESC, name;

-- name: InsertSiteDomain :exec
INSERT INTO site_domains (name, site_id, is_primary, redirect_to, created_at)
VALUES (@name, @site_id, @is_primary, sqlc.narg(redirect_to), @now::timestamptz);

-- name: DeleteSiteDomain :execrows
-- A domain, and the aliases that redirect to it.
DELETE FROM site_domains WHERE site_id = @site_id AND (name = @name OR redirect_to = @name);

-- name: DeleteSiteDomains :exec
DELETE FROM site_domains WHERE site_id = @site_id;

-- name: TouchSite :exec
UPDATE sites SET generation = generation + 1, updated_at = @now WHERE id = @id;

-- name: RemoveSite :one
UPDATE sites SET removed_at = @now::timestamptz, updated_at = @now, generation = generation + 1
WHERE id = @id AND removed_at IS NULL
RETURNING *;

-- name: GetSiteForSync :one
-- A site, removed or not, with its project's user and server.
SELECT s.*, a.name AS account_name, a.uid, a.node_id
FROM sites s
JOIN hosting_accounts a ON a.id = s.account_id
WHERE s.id = @id;

-- name: RemoveAccountSites :many
-- Removes the sites of an account that is being removed.
UPDATE sites SET removed_at = @now::timestamptz, updated_at = @now, generation = generation + 1
WHERE account_id = @account_id AND removed_at IS NULL
RETURNING id;

-- name: DeleteAccountSiteDomains :exec
DELETE FROM site_domains WHERE site_id IN (SELECT id FROM sites WHERE account_id = @account_id);
