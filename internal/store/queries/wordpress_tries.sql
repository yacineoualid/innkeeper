-- SPDX-License-Identifier: AGPL-3.0-only
-- Updates of WordPress that are tried on a copy first (ADR-0088).

-- name: InsertWordPressTry :exec
INSERT INTO wordpress_tries (id, site_id, copy_id, asked_by, at_night, for_a_hole, wanted, started_at, since)
VALUES (@id, @site_id, @copy_id, sqlc.narg(asked_by), @at_night, @for_a_hole, @wanted, @now, @now);

-- name: LastWordPressTry :one
-- The last one of a site.
SELECT t.*, coalesce(u.name, '')::text AS asked_by_name, c.name AS copy_name
FROM wordpress_tries t LEFT JOIN users u ON u.id = t.asked_by LEFT JOIN sites c ON c.id = t.copy_id
WHERE t.site_id = @site_id ORDER BY t.started_at DESC LIMIT 1;

-- name: OpenWordPressTries :many
-- Those that go on, with their sites and what became of the copy.
SELECT t.*, s.name AS site_name, s.removed_at AS site_removed_at, s.account_id, a.name AS account_name, a.node_id, (a.removed_at IS NOT NULL OR a.suspended_at IS NOT NULL)::boolean AS project_rests,
    c.name AS copy_name, c.copied_at, c.removed_at AS copy_removed_at, coalesce(o.state, '')::text AS copy_state, coalesce(o.message, '')::text AS copy_message
FROM wordpress_tries t
JOIN sites s ON s.id = t.site_id
JOIN hosting_accounts a ON a.id = s.account_id
LEFT JOIN sites c ON c.id = t.copy_id
LEFT JOIN app_installations i ON i.site_id = c.id
LEFT JOIN node_objects o ON o.node_id = a.node_id AND o.kind = 'app_installation' AND o.object_id = i.id AND o.observed_generation = i.generation
WHERE t.ended_at IS NULL
ORDER BY t.started_at;

-- name: LockWordPressTry :one
SELECT * FROM wordpress_tries WHERE id = @id AND ended_at IS NULL FOR UPDATE;

-- name: SetWordPressTry :exec
-- How far it is.
UPDATE wordpress_tries SET state = @state, message = @message, tried = coalesce(sqlc.narg(tried), tried),
    since = CASE WHEN state = @state THEN since ELSE @now END
WHERE id = @id AND ended_at IS NULL;

-- name: EndWordPressTry :one
UPDATE wordpress_tries SET state = 'ended', outcome = @outcome, message = @message, ended_at = @now::timestamptz, since = @now
WHERE id = @id AND ended_at IS NULL
RETURNING *;

-- name: MarkSiteForTrying :exec
UPDATE sites SET for_trying = true WHERE id = @id AND copy_of IS NOT NULL;

-- name: CopiesLeftFromTrying :many
-- Copies whose try has ended, or never began.
SELECT s.id FROM sites s
WHERE s.for_trying AND s.removed_at IS NULL AND NOT EXISTS (SELECT 1 FROM wordpress_tries t WHERE t.copy_id = s.id AND t.state IN ('copying', 'trying'));

-- name: SetWordPressCare :one
UPDATE sites SET updates_at_night = @at_night, pages_to_look_at = @pages, closes_holes = @closes_holes
WHERE id = @id AND removed_at IS NULL
RETURNING *;

-- name: SitesToTryAtNight :many
-- One site for each server on which nothing is being tried now: that which has waited longest. A site has one turn in a night.
SELECT DISTINCT ON (a.node_id) s.id, s.account_id, a.node_id
FROM sites s JOIN hosting_accounts a ON a.id = s.account_id
WHERE s.updates_at_night AND s.kind = 'php' AND s.removed_at IS NULL AND a.removed_at IS NULL AND a.suspended_at IS NULL
    AND (s.night_looked_at IS NULL OR s.night_looked_at < @since::timestamptz)
    AND NOT EXISTS (SELECT 1 FROM wordpress_tries t JOIN sites o ON o.id = t.site_id JOIN hosting_accounts p ON p.id = o.account_id WHERE t.ended_at IS NULL AND p.node_id = a.node_id)
ORDER BY a.node_id, s.night_looked_at NULLS FIRST, s.id;

-- name: SetNightLookedAt :exec
UPDATE sites SET night_looked_at = @now::timestamptz WHERE id = @id;

-- name: WantWordPressTries :execrows
-- Sites that are to have all updates tried once it is their turn.
UPDATE sites SET try_wanted_at = @now::timestamptz, try_wanted_by = sqlc.narg(wanted_by)
WHERE id = ANY (@ids::uuid[]) AND kind = 'php' AND removed_at IS NULL AND copy_of IS NULL AND try_wanted_at IS NULL;

-- name: SitesWhoseTurnItIs :many
-- One of those for each server on which nothing is being tried now: that which has waited longest.
SELECT DISTINCT ON (a.node_id) s.id, s.try_wanted_by
FROM sites s JOIN hosting_accounts a ON a.id = s.account_id
WHERE s.try_wanted_at IS NOT NULL AND s.removed_at IS NULL AND a.removed_at IS NULL AND a.suspended_at IS NULL
    AND NOT EXISTS (SELECT 1 FROM wordpress_tries t JOIN sites o ON o.id = t.site_id JOIN hosting_accounts p ON p.id = o.account_id WHERE t.ended_at IS NULL AND p.node_id = a.node_id)
ORDER BY a.node_id, s.try_wanted_at, s.id;

-- name: TakeTurn :execrows
UPDATE sites SET try_wanted_at = NULL, try_wanted_by = NULL WHERE id = @id AND try_wanted_at IS NOT NULL;

-- name: WaitsForTurn :one
SELECT (try_wanted_at IS NOT NULL)::boolean FROM sites WHERE id = @id;

-- name: SitesWithHolesToClose :many
-- One site for each server on which nothing is being tried now, with a hole that anybody can use, where somebody wants these closed.
SELECT DISTINCT ON (a.node_id) s.id
FROM sites s JOIN hosting_accounts a ON a.id = s.account_id
WHERE (s.closes_holes OR (SELECT closes_everywhere FROM known_holes)) AND s.kind = 'php' AND s.removed_at IS NULL AND a.removed_at IS NULL AND a.suspended_at IS NULL
    AND EXISTS (SELECT 1 FROM wordpress_parts p WHERE p.site_id = s.id AND p.grade = 3)
    AND (s.holes_looked_at IS NULL OR s.holes_looked_at < @before::timestamptz)
    AND NOT EXISTS (SELECT 1 FROM wordpress_tries t JOIN sites o ON o.id = t.site_id JOIN hosting_accounts p ON p.id = o.account_id WHERE t.ended_at IS NULL AND p.node_id = a.node_id)
ORDER BY a.node_id, s.holes_looked_at NULLS FIRST, s.id;

-- name: SetHolesLookedAt :exec
UPDATE sites SET holes_looked_at = @now::timestamptz WHERE id = @id;

-- name: SettleWordPressTries :exec
UPDATE wordpress_tries SET settled = true WHERE site_id = @site_id AND ended_at IS NOT NULL AND NOT settled;

-- name: TriesToTell :many
-- What came of the night, for those who look after the sites: customers, or the staff for the host's own projects.
SELECT t.*, s.name AS site_name, a.id AS project_id, a.name AS project_name, pa.customer_id
FROM wordpress_tries t
JOIN sites s ON s.id = t.site_id
JOIN hosting_accounts a ON a.id = s.account_id
JOIN project_audiences pa ON pa.account_id = a.id
WHERE (t.at_night AND NOT @for_a_hole::boolean OR t.for_a_hole AND @for_a_hole) AND t.ended_at IS NOT NULL AND t.told_at IS NULL AND s.removed_at IS NULL AND a.removed_at IS NULL
ORDER BY pa.customer_id, a.name, s.name
FOR UPDATE OF t;

-- name: SetTriesTold :exec
UPDATE wordpress_tries SET told_at = @now::timestamptz WHERE id = ANY (@ids::uuid[]);

-- name: DeleteOldWordPressTries :exec
-- The last one of each site stays.
DELETE FROM wordpress_tries t WHERE t.ended_at < @before::timestamptz
    AND EXISTS (SELECT 1 FROM wordpress_tries n WHERE n.site_id = t.site_id AND n.started_at > t.started_at);

-- name: PagesToLookAt :one
SELECT pages_to_look_at FROM sites WHERE id = @id;

-- name: TriesThatNeed :many
-- The last try of each site of some projects, if it has ended and nobody has seen to it.
SELECT t.id, t.tried, t.ended_at, s.name AS site, s.account_id
FROM wordpress_tries t JOIN sites s ON s.id = t.site_id
WHERE s.account_id = ANY (@projects::uuid[]) AND s.removed_at IS NULL AND t.ended_at IS NOT NULL AND NOT t.settled AND t.outcome IN ('held', 'updated')
    AND NOT EXISTS (SELECT 1 FROM wordpress_tries n WHERE n.site_id = t.site_id AND n.started_at > t.started_at)
ORDER BY t.ended_at;
