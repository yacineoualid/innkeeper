-- SPDX-License-Identifier: AGPL-3.0-only
-- Projects' container apps, their variables, and logins for image
-- registries (ADR-0026).

-- name: InsertContainerApp :exec
INSERT INTO container_apps (id, account_id, node_id, name, file, services, findings, network,
    created_by, created_at, updated_at)
VALUES (@id, @account_id, @node_id, @name, @file, @services, @findings, @network, @created_by, @now, @now);

-- name: ListContainerApps :many
-- A project's container apps that are not removed, with what their server
-- reported, by name.
SELECT c.*,
    (o.object_id IS NOT NULL)::boolean AS placed,
    COALESCE(o.observed_generation, 0)::bigint AS observed_generation,
    COALESCE(o.state, '')::text AS state,
    COALESCE(o.reason, '')::text AS reason,
    COALESCE(o.message, '')::text AS message,
    o.report
FROM container_apps c
LEFT JOIN node_objects o ON o.node_id = c.node_id AND o.kind = 'container_app' AND o.object_id = c.id
WHERE c.account_id = @account_id AND c.removed_at IS NULL
ORDER BY c.name;

-- name: GetContainerApp :one
-- A container app, removed or not, with its project's name, UID and range
-- of IDs.
SELECT c.*, a.name AS account_name, a.uid AS account_uid, a.container_ids
FROM container_apps c
JOIN hosting_accounts a ON a.id = c.account_id
WHERE c.id = @id;

-- name: CountContainerApps :one
-- The container apps of a project that are not removed.
SELECT count(*) FROM container_apps WHERE account_id = @account_id AND removed_at IS NULL;

-- name: UsedContainerNetworks :many
-- The numbers of a project's networks: a removed app's is taken until its
-- server confirms the removal.
SELECT network FROM container_apps WHERE account_id = @account_id AND deleted_at IS NULL ORDER BY network;

-- name: UpdateContainerApp :execrows
UPDATE container_apps SET file = @file, services = @services, findings = @findings,
    generation = generation + 1, updated_at = @now
WHERE id = @id AND removed_at IS NULL;

-- name: SetContainerAppCatalog :exec
-- Where in the catalogue an app and its file come from.
UPDATE container_apps SET catalog_app = @catalog_app::text, catalog_revision = @catalog_revision::integer,
    catalog_file_sha256 = @catalog_file_sha256::bytea
WHERE id = @id;

-- name: ContainerAppVolumesKept :one
-- Whether the last app of that name was removed without its volumes.
SELECT COALESCE((SELECT c.kept_volumes FROM container_apps c
    WHERE c.account_id = @account_id AND c.name = @name AND c.removed_at IS NOT NULL
    ORDER BY c.removed_at DESC LIMIT 1), false)::boolean;

-- name: SetContainerAppStopped :execrows
-- Stops an app until it is started again, or starts it.
UPDATE container_apps SET stopped = @stopped, generation = generation + 1, updated_at = @now
WHERE id = @id AND removed_at IS NULL;

-- name: BumpContainerApp :exec
-- What the app's server must apply changed besides the app itself, such as
-- a login for its images' registry.
UPDATE container_apps SET generation = generation + 1, updated_at = @now WHERE id = @id AND removed_at IS NULL;

-- name: RemoveContainerApp :execrows
UPDATE container_apps SET removed_at = @now::timestamptz, updated_at = @now, delete_volumes = @delete_volumes,
    kept_volumes = @kept_volumes, generation = generation + 1
WHERE id = @id AND removed_at IS NULL;

-- name: RemoveAccountContainerApps :many
-- Removes the container apps of an account that is being removed, with
-- their volumes. Those removed before lose theirs too.
UPDATE container_apps SET removed_at = COALESCE(removed_at, @now::timestamptz), updated_at = @now, delete_volumes = true,
    kept_volumes = false, generation = generation + 1
WHERE account_id = @account_id AND deleted_at IS NULL
RETURNING id;

-- name: MarkContainerAppDeleted :one
-- Nothing of a deleted app is kept but its name, unless its project can come
-- back.
UPDATE container_apps c SET deleted_at = @now::timestamptz,
    file = CASE WHEN a.kept_until IS NULL THEN '' ELSE c.file END,
    services = CASE WHEN a.kept_until IS NULL THEN '' ELSE c.services END,
    findings = CASE WHEN a.kept_until IS NULL THEN '' ELSE c.findings END
FROM hosting_accounts a
WHERE a.id = c.account_id AND c.id = @id AND c.removed_at IS NOT NULL AND c.deleted_at IS NULL
RETURNING (a.kept_until IS NOT NULL)::boolean AS kept;

-- name: ListContainerAppPorts :many
SELECT * FROM container_app_ports WHERE app_id = @app_id ORDER BY service, container_port;

-- name: InsertContainerAppPort :exec
INSERT INTO container_app_ports (app_id, node_id, service, container_port, port)
VALUES (@app_id, @node_id, @service, @container_port, @port);

-- name: DeleteContainerAppPort :exec
DELETE FROM container_app_ports WHERE app_id = @app_id AND port = @port;

-- name: DeleteContainerAppPorts :exec
DELETE FROM container_app_ports WHERE app_id = @app_id;

-- name: ListContainerAppVariables :many
SELECT * FROM container_app_variables WHERE app_id = @app_id ORDER BY name;

-- name: ListProjectContainerVariables :many
-- The variables of all the container apps of a project that are not removed.
SELECT v.* FROM container_app_variables v
JOIN container_apps c ON c.id = v.app_id
WHERE c.account_id = @account_id AND c.removed_at IS NULL
ORDER BY v.name;

-- name: SetContainerAppVariable :exec
INSERT INTO container_app_variables (app_id, name, value, sealed, updated_by, updated_at)
VALUES (@app_id, @name, sqlc.narg(value), sqlc.narg(sealed), @updated_by, @now)
ON CONFLICT (app_id, name) DO UPDATE
SET value = EXCLUDED.value, sealed = EXCLUDED.sealed, updated_by = EXCLUDED.updated_by, updated_at = EXCLUDED.updated_at;

-- name: DeleteContainerAppVariable :execrows
DELETE FROM container_app_variables WHERE app_id = @app_id AND name = @name;

-- name: DeleteContainerAppVariables :exec
DELETE FROM container_app_variables WHERE app_id = @app_id;

-- name: ListRegistryLogins :many
SELECT * FROM registry_logins WHERE account_id = @account_id ORDER BY server;

-- name: SetRegistryLogin :exec
INSERT INTO registry_logins (account_id, server, username, sealed_password, updated_by, updated_at)
VALUES (@account_id, @server, @username, @sealed_password, @updated_by, @now)
ON CONFLICT (account_id, server) DO UPDATE
SET username = EXCLUDED.username, sealed_password = EXCLUDED.sealed_password, updated_by = EXCLUDED.updated_by,
    updated_at = EXCLUDED.updated_at;

-- name: DeleteRegistryLogin :execrows
DELETE FROM registry_logins WHERE account_id = @account_id AND server = @server;

-- name: DeleteAccountRegistryLogins :exec
DELETE FROM registry_logins WHERE account_id = @account_id;

-- name: UsedContainerIDs :many
-- The ranges of IDs taken on a server, in order: a removed account's is
-- taken until its server confirms the removal.
SELECT container_ids::integer FROM hosting_accounts
WHERE node_id = @node_id AND deleted_at IS NULL AND container_ids IS NOT NULL
ORDER BY container_ids;

-- name: SetContainerIDs :exec
UPDATE hosting_accounts SET container_ids = @container_ids::integer WHERE id = @id;
