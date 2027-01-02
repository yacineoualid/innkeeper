-- SPDX-License-Identifier: AGPL-3.0-only
-- Sites and their domains (ADR-0020).

-- name: InsertSite :one
INSERT INTO sites (account_id, name, kind, php_version, app_process_id, container_app_id, container_service, container_port,
    preview, folder, created_by, created_at, updated_at)
VALUES (@account_id, @name, @kind, @php_version, sqlc.narg(app_process_id), sqlc.narg(container_app_id), sqlc.narg(container_service),
    sqlc.narg(container_port), @preview, @folder, @created_by, @now, @now)
RETURNING *;

-- name: UpdateSiteStack :one
-- What a site runs: its kind, PHP version and settings, and app.
UPDATE sites SET kind = @kind, php_version = @php_version, app_process_id = sqlc.narg(app_process_id),
    container_app_id = sqlc.narg(container_app_id), container_service = sqlc.narg(container_service),
    container_port = sqlc.narg(container_port),
    php_memory_limit_mib = @php_memory_limit_mib, php_upload_max_mib = @php_upload_max_mib,
    php_max_execution_seconds = @php_max_execution_seconds, php_display_errors = @php_display_errors,
    generation = generation + 1, updated_at = @now
WHERE id = @id AND removed_at IS NULL
RETURNING *;

-- name: MakeSiteCopy :exec
-- A new site becomes a copy of another one, with the settings of PHP that one has. Nobody gets an
-- email if it does not work: that is what it is for.
UPDATE sites s SET copy_of = o.id, copy_address = @address, watched = false, php_memory_limit_mib = o.php_memory_limit_mib,
    php_upload_max_mib = o.php_upload_max_mib, php_max_execution_seconds = o.php_max_execution_seconds,
    php_display_errors = o.php_display_errors
FROM sites o
WHERE s.id = @id AND o.id = @of AND s.account_id = o.account_id;

-- name: SetSiteCopied :exec
-- The copy is there.
UPDATE sites SET copied_at = @now::timestamptz, generation = generation + 1, updated_at = @now
WHERE id = @id AND copy_of IS NOT NULL AND removed_at IS NULL;

-- name: SetSiteFolder :exec
UPDATE sites SET folder = @folder, generation = generation + 1, updated_at = @now
WHERE id = @id AND removed_at IS NULL;

-- name: SetSiteLock :exec
-- Closes a site to visitors, or without a key opens it to everyone.
UPDATE sites SET lock_key_sealed = sqlc.narg(lock_key_sealed), lock_sha256 = sqlc.narg(lock_sha256),
    generation = generation + 1, updated_at = @now
WHERE id = @id AND removed_at IS NULL;

-- name: SetSiteCache :exec
UPDATE sites SET cache_seconds = @seconds, generation = generation + 1, updated_at = @now
WHERE id = @id AND removed_at IS NULL;

-- name: SetSiteRules :exec
UPDATE sites SET rules = @rules, rules_version = rules_version + 1, generation = generation + 1, updated_at = @now
WHERE id = @id AND removed_at IS NULL;

-- name: ListSites :many
-- Sites not removed, with their project, by project and name; one project's
-- if account_id is set. Copies in which updates are tried come and go by themselves, and are left out.
SELECT s.*, a.name AS account_name, a.node_id, a.customer_id, ap.name AS app_name, ca.name AS container_app_name,
    o.name AS copy_of_name, (o.removed_at IS NOT NULL)::boolean AS copy_of_gone
FROM sites s
JOIN hosting_accounts a ON a.id = s.account_id
LEFT JOIN processes ap ON ap.id = s.app_process_id
LEFT JOIN container_apps ca ON ca.id = s.container_app_id
LEFT JOIN sites o ON o.id = s.copy_of
WHERE s.removed_at IS NULL AND NOT s.for_trying
  AND (sqlc.narg(account_id)::uuid IS NULL OR s.account_id = sqlc.narg(account_id))
ORDER BY a.name, s.name;

-- name: SiteNames :many
-- The names that a project's sites have, those that nobody sees included.
SELECT name FROM sites WHERE account_id = @account_id AND removed_at IS NULL;

-- name: LockSite :one
-- A site not removed, locked until the transaction ends.
SELECT * FROM sites WHERE id = @id AND removed_at IS NULL FOR UPDATE;

-- name: ListSiteDomains :many
-- The domains of some sites, primary first.
SELECT * FROM site_domains WHERE site_id = ANY (@site_ids::uuid[]) ORDER BY site_id, is_primary DESC, name;

-- name: SiteWithDomain :one
-- The site that has a domain, whoever it belongs to.
SELECT s.name, s.account_id FROM site_domains d JOIN sites s ON s.id = d.site_id WHERE d.name = @name;

-- name: InsertSiteDomain :exec
INSERT INTO site_domains (name, site_id, is_primary, redirect_to, created_at)
VALUES (@name, @site_id, @is_primary, sqlc.narg(redirect_to), @now::timestamptz);

-- name: LockDomains :exec
-- Lets one change at a time look at the domains of others and add its own.
SELECT pg_advisory_xact_lock(7307779136271869250);

-- name: DomainsBeside :many
-- The names that stand beside a domain, whoever has them: the same, those
-- above it, the nearest first, and those below it. Removed projects that can
-- come back count too.
-- A zone's name is as good as a site's domain (ADR-0036, decision 11), and so is
-- one with mail (ADR-0037, decision 5).
WITH held AS (
    SELECT d.name, s.account_id, false AS removed, 'site' AS kind FROM site_domains d JOIN sites s ON s.id = d.site_id
    UNION ALL
    SELECT d.name, s.account_id, true, 'site' FROM removed_site_domains d JOIN sites s ON s.id = d.site_id
    UNION ALL
    SELECT z.name, z.account_id, false, 'zone' FROM zones z WHERE z.removed_at IS NULL
    UNION ALL
    SELECT z.name, z.account_id, true, 'zone' FROM zones z JOIN hosting_accounts a ON a.id = z.account_id
    WHERE z.removed_at IS NOT NULL AND a.kept_until IS NOT NULL AND z.removed_at = a.removed_at
    UNION ALL
    SELECT m.name, m.account_id, false, 'mail' FROM mail_domains m WHERE m.removed_at IS NULL
    UNION ALL
    SELECT m.name, m.account_id, true, 'mail' FROM mail_domains m JOIN hosting_accounts a ON a.id = m.account_id
    WHERE m.removed_at IS NOT NULL AND a.kept_until IS NOT NULL AND m.removed_at = a.removed_at
)
SELECT h.name, h.removed, h.kind, a.name AS project, a.customer_id, c.name AS customer,
    (h.name = ANY (@above::text[]))::boolean AS above
FROM held h
JOIN hosting_accounts a ON a.id = h.account_id
LEFT JOIN organizations c ON c.id = a.customer_id
WHERE h.name = @domain::text OR h.name = ANY (@above::text[])
   OR right(h.name, length(@domain::text) + 1) = '.' || @domain::text
ORDER BY (h.name = @domain::text) DESC, h.removed AND h.name = @domain::text, above DESC, length(h.name) DESC, h.name;

-- name: DeleteSiteDomain :execrows
-- A domain, and the aliases that redirect to it.
DELETE FROM site_domains WHERE site_id = @site_id AND (name = @name OR redirect_to = @name);

-- name: DeleteSiteDomains :exec
DELETE FROM site_domains WHERE site_id = @site_id;

-- name: TouchSite :exec
UPDATE sites SET generation = generation + 1, updated_at = @now WHERE id = @id;

-- name: RemoveSite :one
UPDATE sites SET removed_at = @now::timestamptz, updated_at = @now, generation = generation + 1,
    lock_key_sealed = NULL, lock_sha256 = NULL, had = sqlc.narg(had)
WHERE id = @id AND removed_at IS NULL
RETURNING *;

-- name: RemovedSites :many
-- A project's that can be put back: the last one of each name, if there is none of that
-- name now, and if the app that it shows is still there.
SELECT * FROM (
    SELECT DISTINCT ON (s.name) s.id, s.name, s.removed_at::timestamptz AS removed_at, s.had
    FROM sites s
    WHERE s.account_id = @account_id AND s.removed_at > @since::timestamptz AND s.had IS NOT NULL
        AND NOT EXISTS (SELECT 1 FROM sites o WHERE o.account_id = s.account_id AND o.name = s.name AND o.removed_at IS NULL)
        AND NOT EXISTS (SELECT 1 FROM processes p WHERE p.id = s.app_process_id AND p.removed_at IS NOT NULL)
        AND NOT EXISTS (SELECT 1 FROM container_apps c WHERE c.id = s.container_app_id AND c.removed_at IS NOT NULL)
    ORDER BY s.name, s.removed_at DESC
) r ORDER BY r.removed_at DESC LIMIT 50;

-- name: LockRemovedSite :one
-- A site that was removed on its own since then.
SELECT * FROM sites WHERE id = @id AND removed_at > @since::timestamptz AND had IS NOT NULL FOR UPDATE;

-- name: PutSiteBack :one
UPDATE sites SET removed_at = NULL, had = NULL, updated_at = @now, generation = generation + 1
WHERE id = @id AND removed_at IS NOT NULL
RETURNING *;

-- name: DomainsInUse :many
SELECT name FROM site_domains WHERE name = ANY (@names::text[]);

-- name: GetSiteForSync :one
-- A site, removed or not, with its project's user and server, and the
-- server's port of its web app or of its container app's service.
SELECT s.*, a.name AS account_name, a.uid, a.node_id, ap.port AS app_port, cp.port AS container_app_port, o.name AS copy_of_name
FROM sites s
JOIN hosting_accounts a ON a.id = s.account_id
LEFT JOIN sites o ON o.id = s.copy_of
LEFT JOIN processes ap ON ap.id = s.app_process_id
LEFT JOIN container_app_ports cp ON cp.app_id = s.container_app_id AND cp.service = s.container_service
    AND cp.container_port = s.container_port
WHERE s.id = @id;

-- name: RemoveAccountSites :many
-- Removes the sites of an account that is being removed. If it can come back,
-- those that are closed to visitors are closed then, too.
UPDATE sites SET removed_at = @now::timestamptz, updated_at = @now, generation = generation + 1,
    lock_key_sealed = CASE WHEN @keep::boolean THEN lock_key_sealed END, lock_sha256 = CASE WHEN @keep THEN lock_sha256 END
WHERE account_id = @account_id AND removed_at IS NULL
RETURNING id;

-- name: DeleteAccountSiteDomains :exec
DELETE FROM site_domains WHERE site_id IN (SELECT id FROM sites WHERE account_id = @account_id);

-- name: ListSitePathRoutes :many
-- The path routes of some sites, with their apps' names and the server's
-- ports that lead to them.
SELECT r.site_id, r.prefix, r.process_id, p.name AS process_name, p.port,
    r.container_app_id, r.container_service, r.container_port, ca.name AS container_app_name, cp.port AS container_app_port
FROM site_path_routes r
LEFT JOIN processes p ON p.id = r.process_id
LEFT JOIN container_apps ca ON ca.id = r.container_app_id
LEFT JOIN container_app_ports cp ON cp.app_id = r.container_app_id AND cp.service = r.container_service
    AND cp.container_port = r.container_port
WHERE r.site_id = ANY (@site_ids::uuid[])
ORDER BY r.site_id, r.prefix;

-- name: InsertSitePathRoute :exec
INSERT INTO site_path_routes (site_id, prefix, process_id, container_app_id, container_service, container_port, created_at)
VALUES (@site_id, @prefix, sqlc.narg(process_id), sqlc.narg(container_app_id), sqlc.narg(container_service),
    sqlc.narg(container_port), @now::timestamptz);

-- name: DeleteSitePathRoute :execrows
DELETE FROM site_path_routes WHERE site_id = @site_id AND prefix = @prefix;

-- name: DeleteSitePathRoutes :exec
DELETE FROM site_path_routes WHERE site_id = @site_id;

-- name: CountSitePathRoutes :one
SELECT count(*) FROM site_path_routes WHERE site_id = @site_id;

-- name: SitesUsingProcess :many
-- The sites, not removed, that send requests to a process: as their App
-- or through a path route.
SELECT DISTINCT s.name
FROM sites s
LEFT JOIN site_path_routes r ON r.site_id = s.id
WHERE s.removed_at IS NULL AND (s.app_process_id = @process_id OR r.process_id = @process_id)
ORDER BY s.name;

-- name: AppSitesOfContainerApp :many
-- The App sites, not removed, that a container app serves.
SELECT id FROM sites WHERE removed_at IS NULL AND container_app_id = sqlc.arg(app_id)::uuid ORDER BY name;

-- name: SitesUsingContainerApp :many
-- The sites, not removed, that send requests to a container app, as their
-- App or through a path route, with the services and ports they use.
SELECT s.name AS site, s.container_service::text AS service, s.container_port::integer AS container_port
FROM sites s
WHERE s.removed_at IS NULL AND s.container_app_id = sqlc.arg(app_id)::uuid
UNION
SELECT s.name, r.container_service::text, r.container_port::integer
FROM site_path_routes r
JOIN sites s ON s.id = r.site_id
WHERE s.removed_at IS NULL AND r.container_app_id = sqlc.arg(app_id)::uuid
ORDER BY site, service, container_port;
