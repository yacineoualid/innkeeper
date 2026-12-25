-- SPDX-License-Identifier: AGPL-3.0-only
-- Projects' processes and their environment (ADR-0025).

-- name: InsertProcess :one
INSERT INTO processes (account_id, node_id, name, kind, command, folder, runtime_kind, runtime_version,
    memory_max_bytes, port, health_path, schedule, time_zone, time_limit_seconds, build_command,
    created_by, created_at, updated_at)
VALUES (@account_id, @node_id, @name, @kind, @command, @folder, @runtime_kind, @runtime_version,
    @memory_max_bytes, sqlc.narg(port), @health_path, @schedule, @time_zone, @time_limit_seconds,
    @build_command, @created_by, @now, @now)
RETURNING *;

-- name: ListProcesses :many
-- A project's processes that are not removed, with what their server
-- reported, by name.
SELECT p.*,
    (o.object_id IS NOT NULL)::boolean AS placed,
    COALESCE(o.observed_generation, 0)::bigint AS observed_generation,
    COALESCE(o.state, '')::text AS state,
    COALESCE(o.reason, '')::text AS reason,
    COALESCE(o.message, '')::text AS message
FROM processes p
LEFT JOIN node_objects o ON o.node_id = p.node_id AND o.kind = 'process' AND o.object_id = p.id
WHERE p.account_id = @account_id AND p.removed_at IS NULL
ORDER BY p.name;

-- name: GetProcess :one
-- A process, removed or not, with its project's name and UID.
SELECT p.*, a.name AS account_name, a.uid AS account_uid
FROM processes p
JOIN hosting_accounts a ON a.id = p.account_id
WHERE p.id = @id;

-- name: CountProcesses :one
-- The processes of a project that are not removed.
SELECT count(*) FROM processes WHERE account_id = @account_id AND removed_at IS NULL;

-- name: ProcessNameTaken :one
-- Whether a project has a process of that name, or its server still removes
-- one.
SELECT EXISTS (SELECT 1 FROM processes WHERE account_id = @account_id AND name = @name AND deleted_at IS NULL);

-- name: UsedPorts :many
-- The ports taken on a server, by web apps and by container apps, in order:
-- a removed one's ports are taken until its server confirms the removal.
SELECT p.port::integer AS port FROM processes p WHERE p.node_id = @node_id AND p.deleted_at IS NULL AND p.port IS NOT NULL
UNION
SELECT c.port FROM container_app_ports c WHERE c.node_id = @node_id
ORDER BY port;

-- name: UpdateProcess :one
UPDATE processes SET command = @command, folder = @folder, runtime_kind = @runtime_kind,
    runtime_version = @runtime_version, memory_max_bytes = @memory_max_bytes, health_path = @health_path,
    schedule = @schedule, time_zone = @time_zone, time_limit_seconds = @time_limit_seconds,
    build_command = @build_command, generation = generation + 1, updated_at = @now
WHERE id = @id AND removed_at IS NULL
RETURNING *;

-- name: BumpProcesses :many
-- Raises the generation of a project's processes, or of one of them, after
-- their environment changed; returns them.
UPDATE processes SET generation = generation + 1, updated_at = @now
WHERE account_id = @account_id AND removed_at IS NULL
    AND (sqlc.narg(process_id)::uuid IS NULL OR id = sqlc.narg(process_id)::uuid)
RETURNING id;

-- name: RemoveProcess :one
UPDATE processes SET removed_at = @now::timestamptz, updated_at = @now, generation = generation + 1
WHERE id = @id AND removed_at IS NULL
RETURNING *;

-- name: MarkProcessDeleted :execrows
UPDATE processes SET deleted_at = @now::timestamptz
WHERE id = @id AND removed_at IS NOT NULL AND deleted_at IS NULL;

-- name: RemoveAccountProcesses :many
-- Removes the processes of an account that is being removed.
UPDATE processes SET removed_at = @now::timestamptz, updated_at = @now, generation = generation + 1
WHERE account_id = @account_id AND removed_at IS NULL
RETURNING id;

-- name: ListEnvironment :many
-- A project's environment and its processes' own, by name.
SELECT * FROM environment_variables WHERE account_id = @account_id ORDER BY name;

-- name: CountEnvironment :one
-- The variables of the project's environment, or of one process's own.
SELECT count(*) FROM environment_variables
WHERE account_id = @account_id AND process_id IS NOT DISTINCT FROM sqlc.narg(process_id)::uuid;

-- name: SetEnvironmentVariable :one
INSERT INTO environment_variables (account_id, process_id, name, value, sealed, updated_by, updated_at)
VALUES (@account_id, sqlc.narg(process_id), @name, sqlc.narg(value), sqlc.narg(sealed), @updated_by, @now)
ON CONFLICT (account_id, process_id, name) DO UPDATE
SET value = EXCLUDED.value, sealed = EXCLUDED.sealed, updated_by = EXCLUDED.updated_by, updated_at = EXCLUDED.updated_at
RETURNING *;

-- name: DeleteEnvironmentVariable :execrows
DELETE FROM environment_variables
WHERE account_id = @account_id AND process_id IS NOT DISTINCT FROM sqlc.narg(process_id)::uuid AND name = @name;

-- name: SetProcessStopped :one
-- Stops a process until it is started again, or starts it.
UPDATE processes SET stopped = @stopped, generation = generation + 1, updated_at = @now
WHERE id = @id AND removed_at IS NULL
RETURNING *;
