-- SPDX-License-Identifier: AGPL-3.0-only

-- name: InsertMove :one
INSERT INTO moves (node_id, arrival, state, created_by, created_at)
VALUES (@node_id, @arrival, 'looking', @created_by, @now)
RETURNING *;

-- name: GetMove :one
SELECT sqlc.embed(m), n.name AS node_name, COALESCE(a.name, '') AS project_name, (a.removed_at IS NOT NULL)::boolean AS project_removed, COALESCE(o.host, '') AS old_server_host,
    COALESCE(b.name, '')::text AS brought_name
FROM moves m
JOIN nodes n ON n.id = m.node_id
LEFT JOIN hosting_accounts a ON a.id = COALESCE(m.account_id, m.into_id)
LEFT JOIN old_servers o ON o.id = m.old_server_id
LEFT JOIN brought_archives b ON b.id = m.brought_id
WHERE m.id = @id;

-- name: LockMove :one
SELECT * FROM moves WHERE id = @id FOR UPDATE;

-- name: ListMoves :many
-- Without what archives hold, which may be large. The latest first.
SELECT m.id, m.node_id, m.arrival, m.state, m.problem, m.at, m.bytes_read, m.bytes, m.account_name, m.domain, m.account_id,
    m.created_at, m.started_at, m.ended_at, m.live_at, COALESCE(a.name, '') AS project_name, (a.removed_at IS NOT NULL)::boolean AS project_removed,
    m.old_server_id, m.again, m.by_itself, m.fetched_at, COALESCE(o.host, '') AS old_server_host, m.into_id, m.giving_up, COALESCE(b.name, '')::text AS brought_name
FROM moves m
LEFT JOIN hosting_accounts a ON a.id = COALESCE(m.account_id, m.into_id)
LEFT JOIN old_servers o ON o.id = m.old_server_id
LEFT JOIN brought_archives b ON b.id = m.brought_id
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

-- name: SetMoveChanges :exec
UPDATE moves SET changes = @changes WHERE id = @id;

-- name: MoveOfProject :one
SELECT id, state FROM moves WHERE account_id = @account_id AND state <> 'given_up';

-- name: ZonesTaken :many
SELECT name FROM zones WHERE name = ANY (@names::text[]) AND removed_at IS NULL;

-- name: SetHomeBefore :one
UPDATE hosting_accounts SET old_home = @old_home, updated_at = @now WHERE id = @id RETURNING *;

-- name: StopNewProcess :exec
-- One that is to wait, before its server heard of it.
UPDATE processes SET stopped = true WHERE id = @id;

-- name: QueueComparisons :many
-- Projects that are here are compared, once their turn comes. What came of the last time
-- stays until then.
INSERT INTO move_comparisons (move_id, created_at)
SELECT m.id, @now::timestamptz FROM moves m JOIN hosting_accounts a ON a.id = m.account_id
WHERE m.id = ANY (@ids::uuid[]) AND a.removed_at IS NULL AND (m.state IN ('moved', 'live') OR m.state = 'waiting' AND m.again)
    -- Once the old server leads here, its sites are ours.
    AND NOT EXISTS (SELECT FROM switches w WHERE w.move_id = m.id AND (w.here OR w.state = 'running' AND w.job IN ('switch', 'back')))
ON CONFLICT (move_id) DO UPDATE SET state = 'waiting', problem = '', attempt = gen_random_uuid(), tries = 0, asked_at = NULL, sites_done = 0, created_at = @now::timestamptz
    WHERE move_comparisons.state IN ('compared', 'failed')
RETURNING move_id;

-- name: CompareWhatWasFetched :exec
-- What has changed on the old server is here now. Where the two were not the same before that, or were just being
-- compared, they are compared anew. What somebody has looked at and accepted stays so.
UPDATE move_comparisons c SET state = 'waiting', problem = '', attempt = gen_random_uuid(), tries = 0, asked_at = NULL, sites_done = 0, created_at = @now::timestamptz
WHERE c.move_id = @move_id AND c.accepted_at IS NULL AND (c.state = 'comparing' OR c.state = 'compared' AND c.word IN ('different', 'worse'))
    AND NOT EXISTS (SELECT FROM switches w WHERE w.move_id = c.move_id AND (w.here OR w.state = 'running' AND w.job IN ('switch', 'back')));

-- name: OpenComparisons :many
-- Those that go on, and those that wait. Of a server that does not say that all sites are
-- there, nothing is compared for a while. One whose data was still to come when the server
-- looked at it last ("Restoring", internal/agent/held.go) may not even have its PHP yet, nor one that was
-- suspended then, and is not any more.
SELECT sqlc.embed(c), sqlc.embed(m), a.name AS project_name, (a.suspended_at IS NOT NULL)::boolean AS suspended,
    (SELECT count(*) FROM sites s LEFT JOIN node_objects o ON o.node_id = m.node_id AND o.kind = 'site' AND o.object_id = s.id AND NOT o.deleted
        WHERE s.id = ANY (m.sites) AND s.removed_at IS NULL AND COALESCE(o.observed_generation < s.generation OR o.reason = 'Restoring' OR o.reason = 'Suspended' AND a.suspended_at IS NULL, true))::integer AS sites_to_come
FROM move_comparisons c
JOIN moves m ON m.id = c.move_id
JOIN hosting_accounts a ON a.id = m.account_id
WHERE c.state IN ('waiting', 'comparing')
ORDER BY c.state, c.created_at, c.move_id;

-- name: BeginComparison :exec
UPDATE move_comparisons SET state = 'comparing', attempt = @attempt, tries = tries + 1, asked_at = @now, sites = @sites, sites_done = 0 WHERE move_id = @move_id AND state = 'waiting';

-- name: SetComparisonProgress :exec
UPDATE move_comparisons SET sites_done = @sites_done WHERE move_id = @move_id AND attempt = @attempt;

-- name: ComparisonAgain :exec
UPDATE move_comparisons SET state = 'waiting' WHERE move_id = @move_id AND attempt = @attempt AND state = 'comparing';

-- name: FinishComparison :exec
UPDATE move_comparisons SET state = 'compared', problem = '', word = @word, result = @result, ended_at = @now, accepted_at = NULL, accepted_by = NULL, sites_done = sites
WHERE move_id = @move_id AND attempt = @attempt AND state = 'comparing';

-- name: FailComparison :exec
UPDATE move_comparisons SET state = 'failed', problem = @problem WHERE move_id = @move_id AND attempt = @attempt AND state IN ('waiting', 'comparing');

-- name: AcceptComparison :execrows
UPDATE move_comparisons SET accepted_at = @now, accepted_by = @accepted_by WHERE move_id = @move_id AND word = 'worse' AND accepted_at IS NULL;

-- name: ListComparisons :many
-- Without what they found, which may be large.
SELECT c.move_id, c.state, c.problem, c.sites, c.sites_done, c.created_at, c.word, c.ended_at, c.accepted_at, COALESCE(u.name, '')::text AS accepted_by
FROM move_comparisons c LEFT JOIN users u ON u.id = c.accepted_by
WHERE c.move_id = ANY (@ids::uuid[]);

-- name: ComparisonResult :one
SELECT result FROM move_comparisons WHERE move_id = @move_id;

-- name: ComparedSites :many
-- The sites that came with an account, with all their names, the main one first.
SELECT s.id, d.name AS domain FROM sites s JOIN site_domains d ON d.site_id = s.id
WHERE s.id = ANY (@ids::uuid[]) AND s.removed_at IS NULL
ORDER BY s.name, s.id, d.is_primary DESC, d.name;

-- name: SetLedFrom :execrows
-- An old server leads visitors and mail on to a project, or no longer does.
UPDATE hosting_accounts SET led_from = @led_from::inet[], updated_at = @now WHERE id = @id AND removed_at IS NULL AND led_from <> @led_from::inet[];

-- name: PlaceSitesAgain :many
UPDATE sites SET generation = generation + 1, updated_at = @now WHERE account_id = @account_id AND removed_at IS NULL RETURNING id;

-- name: PlaceMailDomainsAgain :many
-- Those that are named are led on.
UPDATE mail_domains SET led = name = ANY (@led::text[]), generation = generation + 1, updated_at = @now WHERE account_id = @account_id AND removed_at IS NULL RETURNING id;
