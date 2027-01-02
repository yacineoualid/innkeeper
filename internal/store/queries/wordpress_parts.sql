-- SPDX-License-Identifier: AGPL-3.0-only
-- What each WordPress is made of, and the known holes in it (ADR-0089).

-- name: WordPressReports :many
-- What servers have reported of projects since a time, the oldest first.
SELECT a.id AS account_id, o.report, o.status_at::timestamptz AS reported_at FROM hosting_accounts a
JOIN node_objects o ON o.node_id = a.node_id AND o.kind = 'account' AND o.object_id = a.id AND NOT o.deleted
WHERE a.removed_at IS NULL AND o.report IS NOT NULL AND o.status_at > @since::timestamptz
ORDER BY o.status_at;

-- name: SitesWithWordPress :many
-- The sites of a project that can have one, with when it was last read. Copies are closed, and nobody is told of them.
SELECT s.id, s.name, w.read_at FROM sites s LEFT JOIN wordpress_sites w ON w.site_id = s.id
WHERE s.account_id = @account_id AND s.kind = 'php' AND s.removed_at IS NULL AND s.copy_of IS NULL;

-- name: LockWordPressSite :one
SELECT * FROM wordpress_sites WHERE site_id = @site_id FOR UPDATE;

-- name: SetWordPressSite :execrows
-- Nothing for a site that was read later than that.
INSERT INTO wordpress_sites (site_id, read_at, compared_with) VALUES (@site_id, @read_at, sqlc.narg(compared_with))
ON CONFLICT (site_id) DO UPDATE SET read_at = EXCLUDED.read_at, compared_with = EXCLUDED.compared_with
WHERE wordpress_sites.read_at <= EXCLUDED.read_at;

-- name: DropWordPressSite :exec
-- There is none any more.
DELETE FROM wordpress_sites WHERE site_id = @site_id AND read_at <= @read_at::timestamptz;

-- name: WordPressParts :many
SELECT * FROM wordpress_parts WHERE site_id = @site_id ORDER BY kind, folder;

-- name: SetWordPressPart :exec
INSERT INTO wordpress_parts (site_id, kind, folder, title, version, newest, unlisted, gone, active, grade, holes, update_closes, open_since)
VALUES (@site_id, @kind, @folder, @title, @version, @newest, @unlisted, @gone, sqlc.narg(active), @grade, @holes, @update_closes, sqlc.narg(open_since))
ON CONFLICT (site_id, kind, folder) DO UPDATE SET title = EXCLUDED.title, version = EXCLUDED.version, newest = EXCLUDED.newest, unlisted = EXCLUDED.unlisted,
    gone = EXCLUDED.gone, active = EXCLUDED.active, grade = EXCLUDED.grade, holes = EXCLUDED.holes, update_closes = EXCLUDED.update_closes, open_since = EXCLUDED.open_since;

-- name: DeleteWordPressPart :exec
DELETE FROM wordpress_parts WHERE site_id = @site_id AND kind = @kind AND folder = @folder;

-- name: WordPressesToCompare :many
-- Those that were compared with another list, or with none.
SELECT site_id FROM wordpress_sites WHERE compared_with IS DISTINCT FROM sqlc.narg(made)::timestamptz ORDER BY site_id LIMIT 500;

-- name: HolesToTell :many
-- What those who look after the sites have to hear: of holes that anybody can use at once, and of others that have been open since a day,
-- but not again within a week.
SELECT p.*, s.name AS site_name, a.id AS project_id, a.name AS project_name, pa.customer_id, (s.closes_holes OR (SELECT closes_everywhere FROM known_holes))::boolean AS closes_itself
FROM wordpress_parts p
JOIN sites s ON s.id = p.site_id
JOIN hosting_accounts a ON a.id = s.account_id
JOIN project_audiences pa ON pa.account_id = a.id
WHERE p.grade > 1 AND s.removed_at IS NULL AND a.removed_at IS NULL AND a.suspended_at IS NULL
    AND (p.grade = 3 OR p.open_since < @open_before::timestamptz AND (p.told_at IS NULL OR p.told_at < @told_before::timestamptz))
ORDER BY pa.customer_id, a.name, s.name, p.grade DESC, p.kind, p.folder
FOR UPDATE OF p;

-- name: SetHolesTold :exec
UPDATE wordpress_parts SET told = @told, told_at = @now::timestamptz WHERE site_id = @site_id AND kind = @kind AND folder = @folder;

-- name: HolesThatNeed :many
-- The parts with holes that wait for somebody: those that anybody can use, and, for the people of some projects, others that an update
-- closes. Without projects, it is all of a reseller's customers, or of everybody.
SELECT p.kind, p.folder, p.title, p.version, p.newest, p.grade, p.holes, p.update_closes, p.gone, p.open_since, s.id AS site_id, s.name AS site, s.account_id, a.name AS project
FROM wordpress_parts p JOIN sites s ON s.id = p.site_id JOIN hosting_accounts a ON a.id = s.account_id LEFT JOIN organizations c ON c.id = a.customer_id
WHERE s.removed_at IS NULL AND a.removed_at IS NULL AND a.suspended_at IS NULL
    AND (sqlc.narg(projects)::uuid[] IS NULL OR a.id = ANY (sqlc.narg(projects)::uuid[]))
    AND (sqlc.narg(reseller_id)::uuid IS NULL OR c.reseller_id = sqlc.narg(reseller_id))
    AND (p.grade = 3 OR p.grade = 2 AND p.update_closes AND sqlc.narg(projects)::uuid[] IS NOT NULL)
ORDER BY a.name, s.name, p.grade DESC, p.open_since, p.folder;

-- name: ListHoles :many
-- All parts with holes, for advice.
SELECT p.kind, p.folder, p.title, p.version, p.newest, p.grade, p.holes, p.update_closes, p.gone, p.active, s.id AS site_id, s.name AS site, s.account_id, a.name AS project
FROM wordpress_parts p JOIN sites s ON s.id = p.site_id JOIN hosting_accounts a ON a.id = s.account_id
WHERE p.grade > 0 AND s.removed_at IS NULL AND a.removed_at IS NULL AND (sqlc.narg(project)::uuid IS NULL OR a.id = sqlc.narg(project))
ORDER BY a.name, s.name, p.grade DESC, p.folder;

-- name: WordPressesOf :many
-- The WordPress sites of some projects, those with the worst holes first. Who searches gets those that have it in their own or their
-- project's name, or in the name of a part.
SELECT s.id, s.name, s.account_id, w.read_at, s.try_wanted_at, coalesce(c.version, '')::text AS version,
    (SELECT count(*) FROM wordpress_parts p WHERE p.site_id = s.id AND p.newest <> '') AS updates,
    coalesce((SELECT max(p.grade) FROM wordpress_parts p WHERE p.site_id = s.id), 0)::smallint AS grade,
    EXISTS (SELECT 1 FROM wordpress_tries t WHERE t.site_id = s.id AND t.ended_at IS NULL) AS updating,
    count(*) OVER () AS total
FROM wordpress_sites w
JOIN sites s ON s.id = w.site_id
JOIN hosting_accounts a ON a.id = s.account_id
LEFT JOIN wordpress_parts c ON c.site_id = s.id AND c.kind = 'core'
WHERE s.account_id = ANY (@projects::uuid[]) AND s.removed_at IS NULL
    AND (@search::text = '' OR position(@search IN lower(s.name)) > 0 OR position(@search IN lower(a.name)) > 0
        OR EXISTS (SELECT 1 FROM wordpress_parts p WHERE p.site_id = s.id AND (position(@search IN lower(p.title)) > 0 OR position(@search IN lower(p.folder)) > 0)))
ORDER BY grade DESC, updates DESC, a.name, s.name
LIMIT 500;

-- name: PartsOfWordPresses :many
-- Of some sites: what has holes, and what was searched for.
SELECT * FROM wordpress_parts p
WHERE p.site_id = ANY (@sites::uuid[])
    AND (p.grade > 0 OR @search::text <> '' AND (position(@search IN lower(p.title)) > 0 OR position(@search IN lower(p.folder)) > 0))
ORDER BY p.site_id, p.grade DESC, p.kind, p.folder;
