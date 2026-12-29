-- SPDX-License-Identifier: AGPL-3.0-only
-- FTP accounts (ADR-0062).

-- name: InsertFtpAccount :one
INSERT INTO ftp_accounts (account_id, login, folder, read_only, hash, created_by, created_at)
VALUES (@account_id, @login, @folder, @read_only, @hash, @created_by, @now)
RETURNING *;

-- name: ListFtpAccounts :many
-- A project's, with who made them. A login that an older account of another project has does
-- not let in here: that can be when a removed project comes back.
SELECT sqlc.embed(f), COALESCE(NULLIF(u.name, ''), u.email::text, '')::text AS created_by_name,
    EXISTS (
        SELECT 1 FROM ftp_accounts o JOIN hosting_accounts a ON a.id = o.account_id AND a.removed_at IS NULL
        WHERE lower(o.login) = lower(f.login) AND o.account_id <> f.account_id AND (o.created_at, o.id) < (f.created_at, f.id)
    )::boolean AS taken
FROM ftp_accounts f
LEFT JOIN users u ON u.id = f.created_by
WHERE f.account_id = @account_id
ORDER BY lower(f.login);

-- name: GetFtpAccount :one
SELECT * FROM ftp_accounts WHERE id = @id;

-- name: CountFtpAccounts :one
SELECT count(*)::integer FROM ftp_accounts WHERE account_id = @account_id;

-- name: CountFtpAccountsOnNode :one
SELECT count(*)::integer FROM ftp_accounts f JOIN hosting_accounts a ON a.id = f.account_id
WHERE a.node_id = @node_id AND a.removed_at IS NULL;

-- name: UpdateFtpAccount :exec
UPDATE ftp_accounts SET folder = @folder, read_only = @read_only WHERE id = @id;

-- name: SetFtpPassword :exec
UPDATE ftp_accounts SET hash = @hash WHERE id = @id;

-- name: DeleteFtpAccount :exec
DELETE FROM ftp_accounts WHERE id = @id;

-- name: FtpOnNode :one
-- Whether somebody turned FTP on for a server.
SELECT EXISTS (SELECT 1 FROM node_objects WHERE node_id = @node_id AND kind = 'ftp_server' AND NOT deleted)::boolean;
