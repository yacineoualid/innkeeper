-- SPDX-License-Identifier: AGPL-3.0-only
-- What is wrong with servers and sites (ADR-0029).

-- name: RecordSiteCheck :exec
-- A check of a site that is on the node which says so. An older one than the
-- last is left out.
INSERT INTO site_checks (site_id, checked_at, good, bad, problem, took_ms)
SELECT s.id, @at, CASE WHEN @problem::text = '' THEN 1 ELSE 0 END, CASE WHEN @problem = '' THEN 0 ELSE 1 END, @problem, @took_ms
FROM sites s
JOIN hosting_accounts a ON a.id = s.account_id
WHERE s.id = @site_id AND a.node_id = @node_id AND s.removed_at IS NULL
ON CONFLICT (site_id) DO UPDATE SET
    checked_at = EXCLUDED.checked_at, problem = EXCLUDED.problem, took_ms = EXCLUDED.took_ms,
    good = CASE WHEN EXCLUDED.bad = 0 THEN site_checks.good + 1 ELSE 0 END,
    bad = CASE WHEN EXCLUDED.bad = 0 THEN 0 ELSE site_checks.bad + 1 END
WHERE site_checks.checked_at < EXCLUDED.checked_at;

-- name: RecordSiteFace :exec
-- How a site that is on the node which says so can be shown small.
INSERT INTO site_faces (site_id, looked_at, page, framed, image, icon, color, wordpress)
SELECT s.id, @at, @page, @framed, @image, @icon, @color, @wordpress FROM sites s JOIN hosting_accounts a ON a.id = s.account_id
WHERE s.id = @site_id AND a.node_id = @node_id AND s.removed_at IS NULL
ON CONFLICT (site_id) DO UPDATE SET looked_at = EXCLUDED.looked_at, page = EXCLUDED.page, framed = EXCLUDED.framed, image = EXCLUDED.image, icon = EXCLUDED.icon, color = EXCLUDED.color,
    wordpress = EXCLUDED.wordpress;

-- name: SiteFaces :many
-- How some sites can be shown small, with what is wrong with them now. Until its server has looked, one into which
-- WordPress was installed from the catalogue has it.
SELECT s.id, s.name, s.account_id, s.updated_at, s.watched, (s.lock_sha256 IS NOT NULL)::boolean AS locked, a.suspended_at,
    f.looked_at, coalesce(f.page, '')::text AS page, coalesce(f.framed, false)::boolean AS framed, coalesce(f.image, '')::text AS image,
    coalesce(f.icon, '')::text AS icon, coalesce(f.color, '')::text AS color,
    (s.kind = 'php' AND coalesce(f.wordpress, EXISTS (SELECT 1 FROM app_installations i WHERE i.site_id = s.id AND i.catalog_app = 'wordpress')))::boolean AS wordpress,
    coalesce(c.problem, '')::text AS problem
FROM sites s JOIN hosting_accounts a ON a.id = s.account_id
LEFT JOIN site_faces f ON f.site_id = s.id LEFT JOIN site_checks c ON c.site_id = s.id
WHERE s.id = ANY (@site_ids::uuid[]) AND s.removed_at IS NULL;

-- name: TroubleOfSite :one
-- What is wrong with a site now, and since when.
SELECT s.id, s.name, s.kind, a.name AS account_name, a.node_id, coalesce(c.problem, '')::text AS problem, c.checked_at, l.began_at
FROM sites s JOIN hosting_accounts a ON a.id = s.account_id
LEFT JOIN site_checks c ON c.site_id = s.id LEFT JOIN alerts l ON l.site_id = s.id AND l.kind = 'site' AND l.ended_at IS NULL
WHERE s.id = @id AND s.removed_at IS NULL;

-- name: ListSiteChecks :many
-- The sites that are watched and open to visitors, and how their checks went.
SELECT s.id, s.name, a.node_id, d.name AS domain, c.checked_at, c.good, c.bad, c.problem
FROM sites s
JOIN hosting_accounts a ON a.id = s.account_id
JOIN site_domains d ON d.site_id = s.id AND d.is_primary
JOIN site_checks c ON c.site_id = s.id
WHERE s.removed_at IS NULL AND a.removed_at IS NULL AND s.watched AND s.lock_sha256 IS NULL;

-- name: ListDomainsOfSites :many
SELECT d.name, d.site_id, a.node_id
FROM site_domains d
JOIN sites s ON s.id = d.site_id
JOIN hosting_accounts a ON a.id = s.account_id
WHERE s.removed_at IS NULL AND a.removed_at IS NULL;

-- name: RecentServerStates :many
-- The disks and services of each server in the last minutes, the newest first.
SELECT node_id, at, disks, services
FROM server_samples
WHERE minutes = 1 AND at >= @since
ORDER BY node_id, at DESC;

-- name: ListProjectDisks :many
-- What the projects with a limit on disk space have on their servers' disks,
-- as of the last minute that was measured since some time.
SELECT a.id, a.name, a.node_id, a.disk_bytes, m.disk_used::bigint AS disk_used, m.files::bigint AS files
FROM hosting_accounts a
JOIN LATERAL (
    SELECT s.disk_used, s.files FROM project_samples s
    WHERE s.account_id = a.id AND s.minutes = 1 AND s.at >= @since ORDER BY s.at DESC LIMIT 1
) m ON m.disk_used IS NOT NULL
WHERE a.removed_at IS NULL AND a.disk_bytes > 0;

-- name: LockAlerts :many
-- What is wrong as far as is known.
SELECT * FROM alerts WHERE ended_at IS NULL ORDER BY began_at, id FOR UPDATE;

-- name: BeginAlert :exec
INSERT INTO alerts (kind, subject, node_id, site_id, account_id, grave, summary, began_at, staff)
VALUES (@kind, @subject, @node_id, sqlc.narg('site_id'), sqlc.narg('account_id'), @grave, @summary, @now, @staff)
ON CONFLICT DO NOTHING;

-- name: ChangeAlert :exec
UPDATE alerts SET grave = @grave, summary = @summary, staff = @staff WHERE id = @id;

-- name: EndAlert :exec
-- One that nobody was told of needs no email that it is over.
UPDATE alerts SET ended_at = @now::timestamptz, end_told = (told_at IS NULL) WHERE id = @id;

-- name: DeleteOldAlerts :exec
DELETE FROM alerts WHERE ended_at < @before::timestamptz;

-- name: AlertAudiences :many
-- Who is to hear about alerts: customers, and the staff if it is NULL.
SELECT DISTINCT c.id AS customer_id
FROM alerts a
LEFT JOIN sites s ON s.id = a.site_id
LEFT JOIN project_audiences pa ON pa.account_id = COALESCE(a.account_id, s.account_id)
LEFT JOIN organizations c ON c.id = pa.customer_id AND a.staff <> 'only'
WHERE a.ended_at IS NULL OR NOT a.end_told;

-- name: AlertsToTell :many
-- What is wrong, and what is over and was told, with how often people were told
-- of the same thing lately. That is about a customer's projects, or without
-- customer_id about the servers and the host's own.
SELECT a.*, n.name AS server, s.name AS site, p.id AS project_id, p.name AS project, (
        SELECT count(*) FROM alerts o
        WHERE o.kind = a.kind AND o.subject = a.subject AND o.node_id = a.node_id AND o.id <> a.id
            AND o.told_at > @since::timestamptz
    ) AS lately
FROM alerts a
JOIN nodes n ON n.id = a.node_id
LEFT JOIN sites s ON s.id = a.site_id
LEFT JOIN hosting_accounts p ON p.id = COALESCE(a.account_id, s.account_id)
LEFT JOIN project_audiences pa ON pa.account_id = p.id
WHERE (a.ended_at IS NULL OR NOT a.end_told) AND CASE WHEN a.staff <> 'only' THEN pa.customer_id END IS NOT DISTINCT FROM sqlc.narg('customer_id')::uuid
ORDER BY a.grave DESC, a.began_at, a.id;

-- name: SetAlertsTold :exec
UPDATE alerts
SET told_at = @now::timestamptz, told_grave = grave, end_told = (ended_at IS NOT NULL)
WHERE id = ANY (@ids::uuid[]);

-- name: ListAlerts :many
-- What is wrong, and what was since some time, about one project if account_id
-- is set.
SELECT a.id, a.kind, a.subject, a.grave, a.summary, a.began_at, a.ended_at, a.node_id, n.name AS server,
    a.site_id, s.name AS site, p.id AS account_id, p.name AS project
FROM alerts a
JOIN nodes n ON n.id = a.node_id
LEFT JOIN sites s ON s.id = a.site_id
LEFT JOIN hosting_accounts p ON p.id = COALESCE(a.account_id, s.account_id)
WHERE (a.ended_at IS NULL OR a.ended_at >= @since::timestamptz)
    AND (sqlc.narg('account_id')::uuid IS NULL OR p.id = sqlc.narg('account_id'))
    AND (@servers::boolean OR p.id IS NOT NULL AND a.staff <> 'only')
ORDER BY a.ended_at DESC NULLS FIRST, a.grave DESC, a.began_at DESC, a.id
LIMIT 500;

-- name: SetSiteWatched :one
UPDATE sites SET watched = @watched, generation = generation + 1, updated_at = @now
WHERE id = @id AND removed_at IS NULL AND watched <> @watched
RETURNING name;

-- name: ForgetSiteCheck :exec
DELETE FROM site_checks WHERE site_id = @site_id;

-- name: GetWatchdogStatus :one
SELECT called_at, problem FROM watchdog_status;

-- name: SetWatchdogCalled :exec
UPDATE watchdog_status SET called_at = @now::timestamptz, problem = '';

-- name: SetWatchdogFailed :exec
UPDATE watchdog_status SET problem = @problem;

-- name: ForgetWatchdog :exec
-- It is another one now.
UPDATE watchdog_status SET called_at = NULL, problem = '';

-- name: BusyNewcomers :many
-- The projects of new customers, with how much of their share of the processor they used since a
-- time, in milliseconds of what they may, and for how many minutes that is known.
SELECT a.id, a.name, a.node_id, a.cpu_percent, sum(m.cpu)::bigint AS used, sum(m.seconds)::bigint AS seconds, count(*)::integer AS minutes
FROM hosting_accounts a JOIN organizations o ON o.id = a.customer_id AND o.new_until IS NOT NULL
JOIN project_samples m ON m.account_id = a.id AND m.minutes = 1 AND m.at >= @since::timestamptz
WHERE a.removed_at IS NULL AND a.suspended_at IS NULL
GROUP BY a.id;
