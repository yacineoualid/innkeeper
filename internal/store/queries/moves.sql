-- SPDX-License-Identifier: AGPL-3.0-only

-- name: InsertMove :one
INSERT INTO moves (node_id, arrival, state, created_by, created_at)
VALUES (@node_id, @arrival, 'looking', @created_by, @now)
RETURNING *;

-- name: GetMove :one
SELECT sqlc.embed(m), n.name AS node_name, COALESCE(a.name, '') AS project_name, (a.removed_at IS NOT NULL)::boolean AS project_removed, COALESCE(o.host, '') AS old_server_host
FROM moves m
JOIN nodes n ON n.id = m.node_id
LEFT JOIN hosting_accounts a ON a.id = m.account_id
LEFT JOIN old_servers o ON o.id = m.old_server_id
WHERE m.id = @id;

-- name: LockMove :one
SELECT * FROM moves WHERE id = @id FOR UPDATE;

-- name: ListMoves :many
-- Without what archives hold, which may be large. The latest first.
SELECT m.id, m.node_id, m.arrival, m.state, m.problem, m.at, m.bytes_read, m.bytes, m.account_name, m.domain, m.account_id,
    m.created_at, m.started_at, m.ended_at, m.live_at, COALESCE(a.name, '') AS project_name, (a.removed_at IS NOT NULL)::boolean AS project_removed,
    m.old_server_id, m.again, m.fetched_at, COALESCE(o.host, '') AS old_server_host
FROM moves m
LEFT JOIN hosting_accounts a ON a.id = m.account_id
LEFT JOIN old_servers o ON o.id = m.old_server_id
ORDER BY m.created_at DESC, m.id
LIMIT @most;

-- name: OpenMoves :many
-- What a server is at, or is to begin with.
SELECT sqlc.embed(m), COALESCE(a.name, '') AS project_name
FROM moves m
LEFT JOIN hosting_accounts a ON a.id = m.account_id
WHERE m.state IN ('looking', 'moving') OR m.state = 'looked' AND m.by_itself
ORDER BY COALESCE(m.started_at, m.created_at), m.old_user, m.id;

-- name: ForgetLook :exec
-- What nobody began to move makes room for another look.
DELETE FROM moves WHERE node_id = @node_id AND arrival = @arrival AND old_user = '' AND state IN ('looking', 'looked', 'unusable');

-- name: DeleteLook :execrows
DELETE FROM moves WHERE id = @id AND state IN ('waiting', 'looking', 'looked', 'unusable') AND account_id IS NULL;

-- name: AskedMove :exec
UPDATE moves SET asked_at = @now WHERE id = @id AND state IN ('looking', 'moving');

-- name: SetMoveProgress :exec
UPDATE moves SET at = @at, bytes_read = @bytes_read, bytes = @bytes WHERE id = @id AND attempt = @attempt AND state IN ('looking', 'moving');

-- name: FinishLook :execrows
UPDATE moves SET state = @state, problem = @problem, manifest = @manifest, contents_sealed = @contents_sealed,
    account_name = COALESCE(NULLIF(@account_name::text, ''), account_name), domain = COALESCE(NULLIF(@domain::text, ''), domain),
    bytes = @bytes, bytes_read = @bytes, at = ''
WHERE id = @id AND attempt = @attempt AND state = 'looking';

-- name: BeginMove :exec
UPDATE moves SET state = 'moving', problem = '', attempt = gen_random_uuid(), asked_at = NULL, at = '', bytes_read = 0, bytes = 0, choices = @choices, lines = @lines, result = NULL,
    contents_sealed = NULL, order_sealed = @order_sealed, had_sealed = @had_sealed,
    account_id = @account_id, sites = @sites, jobs = @jobs, started_at = @now, ended_at = NULL
WHERE id = @id;

-- name: MoveAgain :exec
UPDATE moves SET state = 'moving', problem = '', attempt = gen_random_uuid(), asked_at = NULL, at = '', bytes_read = 0, bytes = 0, result = NULL, started_at = @now, ended_at = NULL
WHERE id = @id AND state = 'failed';

-- name: FinishMove :execrows
-- An archive has given all that it has. Of a running server's account, the order is needed
-- again.
UPDATE moves SET state = @state::text, problem = @problem, result = @result, at = '', ended_at = @now::timestamptz, by_itself = false,
    fetched_at = CASE WHEN @state::text = 'moved' THEN @now::timestamptz END, order_sealed = @order_sealed
WHERE id = @id AND attempt = @attempt AND (state IN ('looking', 'moving') OR state = 'looked' AND account_id IS NOT NULL);

-- name: MoveLive :exec
UPDATE moves SET state = 'live', live_at = @now, again = false, by_itself = false, order_sealed = NULL, had_sealed = NULL WHERE id = @id;

-- name: GiveUpMove :exec
UPDATE moves SET state = 'given_up', again = false, order_sealed = NULL, contents_sealed = NULL, had_sealed = NULL, ended_at = COALESCE(ended_at, @now) WHERE id = @id;

-- name: MoveOfProject :one
SELECT id, state FROM moves WHERE account_id = @account_id AND state <> 'given_up';

-- name: ZonesTaken :many
SELECT name FROM zones WHERE name = ANY (@names::text[]) AND removed_at IS NULL;

-- name: SetHomeBefore :one
UPDATE hosting_accounts SET old_home = @old_home, updated_at = @now WHERE id = @id RETURNING *;

-- name: StopNewProcess :exec
-- One that is to wait, before its server heard of it.
UPDATE processes SET stopped = true WHERE id = @id;
