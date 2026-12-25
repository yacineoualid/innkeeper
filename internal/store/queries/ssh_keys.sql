-- SPDX-License-Identifier: AGPL-3.0-only
-- Projects' SSH keys (ADR-0024).

-- name: InsertSshKey :one
INSERT INTO ssh_keys (account_id, name, type, public_key, fingerprint, created_by, created_at)
VALUES (@account_id, @name, @type, @public_key, @fingerprint, @created_by, @now)
RETURNING *;

-- name: CountSshKeys :one
SELECT count(*)::integer FROM ssh_keys WHERE account_id = @account_id;

-- name: ListSshKeys :many
-- A project's keys, or with created_by a person's keys on every project
-- that is not removed, oldest first.
SELECT k.id, k.account_id, a.name AS account_name, k.name, k.type, k.fingerprint, k.created_at,
    COALESCE(NULLIF(u.name, ''), u.email, '')::text AS created_by_name
FROM ssh_keys k
JOIN hosting_accounts a ON a.id = k.account_id
LEFT JOIN users u ON u.id = k.created_by
WHERE a.removed_at IS NULL
    AND (sqlc.narg('account_id')::uuid IS NULL OR k.account_id = sqlc.narg('account_id'))
    AND (sqlc.narg('created_by')::uuid IS NULL OR k.created_by = sqlc.narg('created_by'))
ORDER BY a.name, k.created_at, k.id;

-- name: ListAccountSshKeys :many
-- What the account's server needs, in the order the panel lists them.
SELECT type, public_key, name FROM ssh_keys
WHERE account_id = @account_id
ORDER BY created_at, id;

-- name: DeleteSshKey :one
DELETE FROM ssh_keys WHERE id = @id RETURNING *;

-- name: GetSshKey :one
SELECT * FROM ssh_keys WHERE id = @id;
