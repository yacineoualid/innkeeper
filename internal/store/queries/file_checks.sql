-- SPDX-License-Identifier: AGPL-3.0-only
-- Files that somebody accepted (ADR-0041).

-- name: ListAcceptedFiles :many
SELECT f.path, f.sha256, f.at, COALESCE(NULLIF(u.name, ''), u.email, '')::text AS by_name
FROM accepted_files f
LEFT JOIN users u ON u.id = f.user_id
WHERE f.account_id = @account_id
ORDER BY f.path;

-- name: CountAcceptedFiles :one
SELECT count(*) FROM accepted_files WHERE account_id = @account_id;

-- name: AcceptFile :exec
INSERT INTO accepted_files (account_id, path, sha256, at, user_id)
VALUES (@account_id, @path, @sha256, @at, @user_id)
ON CONFLICT (account_id, path) DO UPDATE SET sha256 = EXCLUDED.sha256, at = EXCLUDED.at, user_id = EXCLUDED.user_id;

-- name: UnacceptFile :execrows
DELETE FROM accepted_files WHERE account_id = @account_id AND path = @path;

-- name: GetFileCheck :one
-- What the project's node reported about its files.
SELECT o.report FROM hosting_accounts a
JOIN node_objects o ON o.node_id = a.node_id AND o.kind = 'account' AND o.object_id = a.id AND NOT o.deleted
WHERE a.id = @account_id AND a.removed_at IS NULL;

-- name: LockFileCheck :one
-- GetFileCheck, for whoever changes it.
SELECT o.report FROM hosting_accounts a
JOIN node_objects o ON o.node_id = a.node_id AND o.kind = 'account' AND o.object_id = a.id AND NOT o.deleted
WHERE a.id = @account_id AND a.removed_at IS NULL FOR UPDATE OF o;

-- name: SetFileCheck :exec
UPDATE node_objects o SET report = @report FROM hosting_accounts a
WHERE a.id = @account_id AND o.node_id = a.node_id AND o.kind = 'account' AND o.object_id = a.id;

-- name: ListFileChecks :many
-- Those of all projects.
SELECT a.id, a.name, a.node_id, o.report, o.status_at, (c.new_until IS NOT NULL)::boolean AS is_new FROM hosting_accounts a
LEFT JOIN organizations c ON c.id = a.customer_id
JOIN node_objects o ON o.node_id = a.node_id AND o.kind = 'account' AND o.object_id = a.id AND NOT o.deleted
WHERE a.removed_at IS NULL AND o.report IS NOT NULL;

-- name: ListAllAcceptedFiles :many
SELECT account_id, path, sha256 FROM accepted_files;
