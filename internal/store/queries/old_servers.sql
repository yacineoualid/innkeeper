-- SPDX-License-Identifier: AGPL-3.0-only
-- Running servers whose accounts come here (ADR-0063).

-- name: InsertOldServer :one
INSERT INTO old_servers (node_id, host, port, created_by, created_at) VALUES (@node_id, @host, @port, @created_by, @now) RETURNING *;

-- name: ListOldServers :many
SELECT sqlc.embed(o), n.name AS node_name FROM old_servers o JOIN nodes n ON n.id = o.node_id
WHERE @id::uuid = '00000000-0000-0000-0000-000000000000' OR o.id = @id
ORDER BY lower(o.host), o.port, o.id;

-- name: LockOldServer :one
SELECT * FROM old_servers WHERE id = @id FOR UPDATE;

-- name: MetOldServer :exec
-- What answered there. Another key has to be compared anew.
UPDATE old_servers SET public_key = @public_key, from_address = CASE WHEN @from_address::text <> '' THEN @from_address ELSE from_address END,
    host_key = CASE WHEN @host_key::text <> '' THEN @host_key ELSE host_key END,
    confirmed_at = CASE WHEN @host_key::text = '' OR @host_key = host_key THEN confirmed_at END,
    software = CASE WHEN @software::text <> '' THEN @software ELSE software END,
    problem = @problem, trouble = @trouble, wait_until = NULL
WHERE id = @id;

-- name: ConfirmOldServer :exec
UPDATE old_servers SET confirmed_at = @now WHERE id = @id;

-- name: BeginOldServerLook :exec
UPDATE old_servers SET look = gen_random_uuid(), look_asked_at = NULL, problem = '', trouble = '' WHERE id = @id AND look IS NULL;

-- name: AskedOldServerLook :exec
UPDATE old_servers SET look_asked_at = @now WHERE id = @id AND look = @look;

-- name: FinishOldServerLook :exec
-- A look that went wrong leaves the list as it was.
UPDATE old_servers SET look = NULL, look_asked_at = NULL, problem = @problem, trouble = @trouble,
    list = COALESCE(sqlc.narg('list')::bytea, list), looked_at = CASE WHEN sqlc.narg('list')::bytea IS NOT NULL THEN @now::timestamptz ELSE looked_at END
WHERE id = @id AND look = @look;

-- name: OldServerTrouble :exec
-- Something is wrong with the way there: nothing begins until wait_until, or if paused is
-- set, until somebody says so.
UPDATE old_servers SET problem = @problem, trouble = @trouble, wait_until = sqlc.narg('wait_until'), paused = paused OR @paused::boolean WHERE id = @id;

-- name: ChangeOldServer :one
UPDATE old_servers SET at_once = @at_once, megabytes_per_second = @megabytes_per_second, paused = @paused, nightly = @nightly,
    -- Whoever lets it go on has done something about it.
    problem = CASE WHEN paused AND NOT @paused THEN '' ELSE problem END, trouble = CASE WHEN paused AND NOT @paused THEN '' ELSE trouble END,
    wait_until = CASE WHEN paused AND NOT @paused THEN NULL ELSE wait_until END
WHERE id = @id RETURNING *;

-- name: DeleteOldServer :execrows
DELETE FROM old_servers WHERE id = @id;

-- name: ListOldServerPackages :many
SELECT p.name, p.plan_id, COALESCE(l.name, '') AS plan_name FROM old_server_packages p LEFT JOIN plans l ON l.id = p.plan_id WHERE p.old_server_id = @id;

-- name: SaveOldServerPackage :exec
INSERT INTO old_server_packages (old_server_id, name, plan_id) VALUES (@old_server_id, @name, sqlc.narg('plan_id'))
ON CONFLICT (old_server_id, name) DO UPDATE SET plan_id = EXCLUDED.plan_id;

-- name: PlanOfName :one
SELECT id FROM plans WHERE lower(name) = lower(@name);

-- name: CountOldServerMoves :many
-- One that was looked into, and goes on by itself, waits for nobody.
SELECT m.old_server_id, (CASE WHEN m.state = 'looked' AND m.by_itself THEN 'looking' ELSE m.state END)::text AS state, count(*) AS n
FROM moves m WHERE m.old_server_id IS NOT NULL AND m.state <> 'given_up' GROUP BY 1, 2;

-- name: CountOldServerStands :many
-- Everything that says where an account stands, with how many accounts have the same.
SELECT m.old_server_id, m.state, m.by_itself, m.again, COALESCE(c.state, '')::text AS comparison, COALESCE(c.word, '')::text AS word, (c.accepted_at IS NOT NULL)::boolean AS accepted,
    COALESCE(w.job, '')::text AS job, COALESCE(w.state, '')::text AS switch, count(*) AS n
FROM moves m LEFT JOIN move_comparisons c ON c.move_id = m.id LEFT JOIN switches w ON w.move_id = m.id
WHERE m.old_server_id IS NOT NULL AND m.state <> 'given_up' GROUP BY 1, 2, 3, 4, 5, 6, 7, 8, 9;

-- name: OldServerMoves :many
-- What became of the accounts of an old server, without what archives hold.
SELECT m.id, m.node_id, m.arrival, m.state, m.problem, m.at, m.bytes_read, m.bytes, m.account_name, m.domain, m.account_id, m.old_user, m.again, m.fetched_at, m.by_itself,
    m.created_at, m.started_at, m.ended_at, m.live_at, COALESCE(a.name, '') AS project_name, (a.removed_at IS NOT NULL)::boolean AS project_removed
FROM moves m
LEFT JOIN hosting_accounts a ON a.id = m.account_id
WHERE m.old_server_id = @old_server_id AND m.state <> 'given_up';

-- name: InsertOldMove :one
INSERT INTO moves (node_id, arrival, state, old_server_id, old_user, by_itself, choices, account_name, domain, created_by, created_at)
VALUES (@node_id, @old_user::text, 'waiting', @old_server_id, @old_user::text, true, @choices, @old_user::text, @domain, @created_by, @now)
RETURNING *;

-- name: ForgetOldLooks :exec
-- Accounts that nobody began to move make room for another try.
DELETE FROM moves WHERE old_server_id = @old_server_id AND old_user = ANY (@users::text[]) AND state IN ('looked', 'unusable') AND account_id IS NULL;

-- name: QueueChanges :many
-- Projects that are here, and not live, get what has changed.
UPDATE moves m SET state = 'waiting', again = true, by_itself = true, at = '', bytes_read = 0, bytes = 0
FROM hosting_accounts a
WHERE a.id = m.account_id AND a.arriving AND a.removed_at IS NULL AND m.old_server_id = @old_server_id AND m.state = 'moved'
    AND (@everyone::boolean OR m.old_user = ANY (@users::text[])) AND (m.fetched_at IS NULL OR m.fetched_at < @before::timestamptz)
    -- A switch fetches by itself. And what was written here, before somebody went back, is not
    -- overwritten by itself.
    AND NOT EXISTS (SELECT 1 FROM switches w WHERE w.move_id = m.id AND (w.state = 'running' OR w.back_at IS NOT NULL AND NOT @overwrite::boolean))
RETURNING m.old_user;

-- name: OldServersOfNight :many
-- Those whose changes come at night, and have not come in this one.
UPDATE old_servers SET night_at = @now WHERE nightly AND NOT paused AND confirmed_at IS NOT NULL AND (night_at IS NULL OR night_at < @since) RETURNING id;

-- name: QueueMoveAgain :exec
-- One that failed waits for its turn: its account is packed anew.
UPDATE moves SET state = 'waiting', by_itself = true, problem = '', at = '', bytes_read = 0, bytes = 0, ended_at = NULL WHERE id = @id AND state = 'failed';

-- name: OldServersWithWork :many
-- Those that have something to do now, with how much is under way.
SELECT sqlc.embed(o),
    (SELECT count(*) FROM moves m WHERE m.old_server_id = o.id AND (m.state IN ('looking', 'moving') OR m.state = 'looked' AND m.by_itself))::integer AS going,
    (SELECT count(*) FROM moves m WHERE m.old_server_id = o.id AND m.state = 'waiting')::integer AS waiting
FROM old_servers o
WHERE o.confirmed_at IS NOT NULL
    AND (o.look IS NOT NULL OR EXISTS (SELECT 1 FROM moves m WHERE m.old_server_id = o.id AND m.state = 'waiting'))
ORDER BY o.id;

-- name: NextOldMove :one
-- First those that have never been here, then the ones that wait longest.
SELECT * FROM moves WHERE old_server_id = @old_server_id AND state = 'waiting' ORDER BY again, created_at, old_user LIMIT 1 FOR UPDATE;

-- name: BeginOldLook :exec
UPDATE moves SET state = 'looking', attempt = gen_random_uuid(), asked_at = NULL, at = '', bytes_read = 0, bytes = 0, problem = '', turn_at = @now::timestamptz, started_at = COALESCE(started_at, @now)
WHERE id = @id AND state = 'waiting';

-- name: WaitAgain :exec
-- The old server could not be reached. The account keeps its place.
UPDATE moves SET state = 'waiting', attempt = gen_random_uuid(), asked_at = NULL, at = '', bytes_read = 0, bytes = 0 WHERE id = @id AND attempt = @attempt AND state IN ('looking', 'moving');

-- name: WaitForPerson :exec
UPDATE moves SET by_itself = false, problem = @problem WHERE id = @id AND state = 'looked';

-- name: FillAgain :exec
-- The archive is here. The project is there already, and has by now what is new in its account.
UPDATE moves SET state = 'moving', attempt = gen_random_uuid(), asked_at = NULL, at = '', bytes_read = 0, bytes = 0, contents_sealed = NULL, order_sealed = @order_sealed,
    had_sealed = @had_sealed, changes = @changes, sites = @sites, jobs = @jobs
WHERE id = @id AND state = 'looked';

-- name: FinishAgain :execrows
-- Whatever came of it, the project is there as before.
UPDATE moves SET state = 'moved', again = false, by_itself = false, problem = @problem, again_result = @result, at = '', contents_sealed = NULL,
    fetched_at = CASE WHEN @problem::text = '' THEN @now::timestamptz ELSE fetched_at END, order_sealed = @order_sealed
WHERE id = @id AND attempt = @attempt AND state IN ('looking', 'looked', 'moving') AND again;

-- name: StopWaiting :exec
-- What was to be fetched again is not, as the project goes live.
UPDATE moves SET state = 'moved', again = false WHERE id = @id AND state = 'waiting' AND again;

-- name: SetArriving :execrows
UPDATE hosting_accounts SET arriving = @arriving, generation = generation + 1, updated_at = @now WHERE id = @id AND arriving <> @arriving AND removed_at IS NULL;

-- name: ArrivingFrom :many
SELECT a.id FROM hosting_accounts a JOIN moves m ON m.account_id = a.id WHERE m.old_server_id = @old_server_id AND a.arriving ORDER BY a.id;

-- name: ProjectNamesTaken :many
SELECT name FROM hosting_accounts WHERE name = ANY (@names::text[]) AND deleted_at IS NULL;

-- name: DomainsTaken :many
-- Which of these names a site, a zone or a domain with mail has here.
SELECT d.name FROM site_domains d WHERE d.name = ANY (@names::text[])
UNION SELECT z.name FROM zones z WHERE z.name = ANY (@names) AND z.removed_at IS NULL
UNION SELECT m.name FROM mail_domains m WHERE m.name = ANY (@names) AND m.removed_at IS NULL;

-- name: EndOldMoves :exec
-- Its server is forgotten: what waited does not wait any more, and what nobody began is gone.
WITH gone AS (DELETE FROM moves d WHERE d.old_server_id = @old_server_id AND d.account_id IS NULL AND d.state IN ('waiting', 'looked', 'unusable'))
UPDATE moves m SET state = CASE WHEN m.state = 'waiting' AND m.again THEN 'moved' WHEN m.state = 'waiting' THEN 'failed' ELSE m.state END, again = false,
    problem = CASE WHEN m.state = 'waiting' AND NOT m.again THEN 'The server that it comes from was forgotten.' ELSE m.problem END,
    order_sealed = NULL
WHERE m.old_server_id = @old_server_id AND m.account_id IS NOT NULL AND m.state <> 'given_up';

-- name: WereLive :many
-- Those of an old server's accounts whose project was live here before somebody went back.
SELECT m.old_user FROM moves m JOIN switches w ON w.move_id = m.id
WHERE m.old_server_id = @old_server_id AND m.old_user = ANY (@users::text[]) AND w.back_at IS NOT NULL AND m.state <> 'given_up' ORDER BY m.old_user;

-- name: HoldMoves :exec
-- This database was put back from a copy. A project that it takes for one that is still to go
-- live may have been live since: nothing of it is overwritten any more. And nothing comes from
-- old servers until somebody says so.
WITH projects AS (UPDATE hosting_accounts SET arriving = false WHERE arriving),
    changes AS (UPDATE moves SET state = 'moved', again = false, by_itself = false, contents_sealed = NULL WHERE again),
    switched AS (UPDATE switches SET state = 'failed', step = '', not_before = NULL,
        problem = 'Innkeeper was put back from a backup meanwhile, and does not know how far this had come. Look at the sites on both servers.' WHERE state IN ('waiting', 'running'))
UPDATE old_servers SET paused = true, nightly = false, wait_until = NULL, look = NULL, look_asked_at = NULL, trouble = '',
    problem = 'Innkeeper was put back from a backup. What has changed on the old server is no longer fetched for the projects that were here by then: they may have gone live since.';

-- name: OldServerReport :many
-- What became of all accounts of an old server, without who they are: for a report that has no names. One that was looked
-- into, and goes on by itself, waits for no decision.
SELECT (CASE WHEN m.state = 'looked' AND m.by_itself THEN 'looking' ELSE m.state END)::text AS state, m.problem, m.lines, m.result, m.again_result, m.started_at, m.ended_at, m.live_at, m.bytes,
    COALESCE(c.state, '')::text AS compared, COALESCE(c.word, '')::text AS word, c.result AS found, (c.accepted_at IS NOT NULL)::boolean AS accepted,
    COALESCE(w.state, '')::text AS switched, COALESCE(w.here, false)::boolean AS here, COALESCE(w.problem, '')::text AS switch_problem, COALESCE(w.notes, '{}')::text[] AS notes,
    w.paused_at, w.unpaused_at, w.switched_at, w.back_at
FROM moves m LEFT JOIN move_comparisons c ON c.move_id = m.id LEFT JOIN switches w ON w.move_id = m.id
WHERE m.old_server_id = @id AND m.state <> 'given_up'
ORDER BY m.id;
