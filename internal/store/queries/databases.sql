-- SPDX-License-Identifier: AGPL-3.0-only
-- Databases, their users and grants (ADR-0023).

-- name: LockHostingAccount :one
-- An account, locked until the transaction ends.
SELECT * FROM hosting_accounts WHERE id = @id FOR UPDATE;

-- name: InsertDatabase :one
INSERT INTO databases (account_id, engine, name, created_by, created_at, updated_at)
VALUES (@account_id, @engine, @name, @created_by, @now, @now)
RETURNING *;

-- name: ListDatabases :many
-- A project's databases that are not removed, with what their server
-- reported, by engine and name.
SELECT d.*, a.name AS account_name,
    (o.object_id IS NOT NULL)::boolean AS placed,
    COALESCE(o.observed_generation, 0)::bigint AS observed_generation,
    COALESCE(o.state, '')::text AS state,
    COALESCE(o.reason, '')::text AS reason,
    COALESCE(o.message, '')::text AS message
FROM databases d
JOIN hosting_accounts a ON a.id = d.account_id
LEFT JOIN node_objects o ON o.node_id = a.node_id AND o.kind = 'database' AND o.object_id = d.id
WHERE d.account_id = @account_id AND d.removed_at IS NULL
    AND NOT EXISTS (SELECT 1 FROM app_installations i JOIN sites s ON s.id = i.site_id WHERE i.database_id = d.id AND s.for_trying)
ORDER BY d.engine, d.name;

-- name: GetDatabase :one
-- A database, removed or not, with its project's name and server.
SELECT d.*, a.name AS account_name, a.node_id
FROM databases d
JOIN hosting_accounts a ON a.id = d.account_id
WHERE d.id = @id;

-- name: RemoveDatabase :one
UPDATE databases SET removed_at = @now::timestamptz, updated_at = @now, generation = generation + 1
WHERE id = @id AND removed_at IS NULL
RETURNING *;

-- name: MarkDatabaseDeleted :execrows
UPDATE databases SET deleted_at = @now::timestamptz
WHERE id = @id AND removed_at IS NOT NULL AND deleted_at IS NULL;

-- name: DeleteDatabaseGrants :many
-- Takes a database out of its users' grants; returns the users.
DELETE FROM database_grants WHERE database_id = @database_id RETURNING user_id;

-- name: InsertDatabaseUser :one
INSERT INTO database_users (account_id, engine, name, verifier, connection_limit, password_set_at,
    created_by, created_at, updated_at)
VALUES (@account_id, @engine, @name, @verifier, @connection_limit, @now, @created_by, @now, @now)
RETURNING *;

-- name: ListDatabaseUsers :many
-- A project's users that are not removed, with what their server
-- reported, by engine and name.
SELECT u.id, u.account_id, u.engine, u.name, u.connection_limit, u.password_set_at, u.generation,
    u.created_at,
    (o.object_id IS NOT NULL)::boolean AS placed,
    COALESCE(o.observed_generation, 0)::bigint AS observed_generation,
    COALESCE(o.state, '')::text AS state,
    COALESCE(o.reason, '')::text AS reason,
    COALESCE(o.message, '')::text AS message
FROM database_users u
JOIN hosting_accounts a ON a.id = u.account_id
LEFT JOIN node_objects o ON o.node_id = a.node_id AND o.kind = 'database_user' AND o.object_id = u.id
WHERE u.account_id = @account_id AND u.removed_at IS NULL
    AND NOT EXISTS (SELECT 1 FROM app_installations i JOIN sites s ON s.id = i.site_id WHERE i.database_user_id = u.id AND s.for_trying)
ORDER BY u.engine, u.name;

-- name: GetDatabaseUser :one
-- A user, removed or not, with its project's name and server.
SELECT u.*, a.name AS account_name, a.node_id
FROM database_users u
JOIN hosting_accounts a ON a.id = u.account_id
WHERE u.id = @id;

-- name: ListDatabaseGrants :many
-- Some users' grants, with their databases' names.
SELECT g.user_id, g.database_id, g.preset, d.name AS database_name
FROM database_grants g
JOIN databases d ON d.id = g.database_id
WHERE g.user_id = ANY (@user_ids::uuid[])
ORDER BY g.user_id, d.name;

-- name: DeleteUserGrants :exec
DELETE FROM database_grants WHERE user_id = @user_id;

-- name: InsertDatabaseGrant :exec
INSERT INTO database_grants (user_id, database_id, preset) VALUES (@user_id, @database_id, @preset);

-- name: SetDatabaseUserVerifier :one
UPDATE database_users
SET verifier = @verifier, password_set_at = @now, generation = generation + 1, updated_at = @now
WHERE id = @id AND removed_at IS NULL
RETURNING *;

-- name: TouchDatabaseUsers :exec
-- Users whose grants changed.
UPDATE database_users SET generation = generation + 1, updated_at = @now
WHERE id = ANY (@ids::uuid[]) AND removed_at IS NULL;

-- name: RemoveDatabaseUser :one
UPDATE database_users SET removed_at = @now::timestamptz, updated_at = @now, generation = generation + 1
WHERE id = @id AND removed_at IS NULL
RETURNING *;

-- name: MarkDatabaseUserDeleted :execrows
UPDATE database_users SET deleted_at = @now::timestamptz
WHERE id = @id AND removed_at IS NOT NULL AND deleted_at IS NULL;

-- name: PostgresNameTaken :one
-- Whether a PostgreSQL database or user has the name: a database's owner
-- role takes its name, so the two share one set of names.
SELECT EXISTS (
    SELECT 1 FROM databases d WHERE d.engine = 'postgresql' AND d.name = sqlc.arg(name)::text AND d.deleted_at IS NULL
    UNION ALL
    SELECT 1 FROM database_users u WHERE u.engine = 'postgresql' AND u.name = sqlc.arg(name)::text AND u.deleted_at IS NULL
);

-- name: RemoveAccountDatabases :many
-- Removes the databases of an account that is being removed.
UPDATE databases SET removed_at = @now::timestamptz, updated_at = @now, generation = generation + 1
WHERE account_id = @account_id AND removed_at IS NULL
RETURNING id;

-- name: RemoveAccountDatabaseUsers :many
UPDATE database_users SET removed_at = @now::timestamptz, updated_at = @now, generation = generation + 1
WHERE account_id = @account_id AND removed_at IS NULL
RETURNING id;

-- name: CountNodeDatabases :one
-- How many databases that are not removed a server holds.
SELECT COUNT(*)::integer FROM databases d
JOIN hosting_accounts a ON a.id = d.account_id
WHERE a.node_id = @node_id AND d.removed_at IS NULL;
