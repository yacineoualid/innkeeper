-- SPDX-License-Identifier: AGPL-3.0-only
-- What servers and projects do (ADR-0029).

-- name: InsertServerSample :exec
INSERT INTO server_samples (node_id, minutes, at, seconds, cpu, cpu_waiting, cpu_stolen, load, memory_used, memory_total,
    swap_used, swap_total, disk_read, disk_written, network_received, network_sent, memory_kills, disks, services)
VALUES (@node_id, 1, @at, @seconds, @cpu, @cpu_waiting, @cpu_stolen, @load, @memory_used, @memory_total,
    @swap_used, @swap_total, @disk_read, @disk_written, @network_received, @network_sent, @memory_kills, @disks, @services)
ON CONFLICT DO NOTHING;

-- name: InsertProjectSamples :exec
-- Only for projects that are on the node that says so.
INSERT INTO project_samples (account_id, minutes, at, seconds, cpu, memory, processes, disk_read, disk_written,
    slowed, programs_ended, programs_refused, visitors_refused, connections_full, connections_refused, network_sent, disk_used, disk_limit, files, files_limit, recipients_refused)
SELECT a.id, 1, @at, @seconds, s.cpu, s.memory, s.processes, s.disk_read, s.disk_written,
    s.slowed, s.programs_ended, s.programs_refused, s.visitors_refused, s.connections_full, s.connections_refused, s.network_sent,
    -- -1 is what was not measured.
    NULLIF(s.disk_used, -1), CASE WHEN s.disk_used >= 0 THEN s.disk_limit END,
    CASE WHEN s.disk_used >= 0 THEN s.files END, CASE WHEN s.disk_used >= 0 THEN s.files_limit END, s.recipients_refused
FROM (
    SELECT unnest(@account_ids::uuid[]) AS account_id, unnest(@cpu::bigint[]) AS cpu, unnest(@memory::bigint[]) AS memory,
        unnest(@processes::integer[]) AS processes, unnest(@disk_read::bigint[]) AS disk_read,
        unnest(@disk_written::bigint[]) AS disk_written, unnest(@slowed::bigint[]) AS slowed,
        unnest(@programs_ended::integer[]) AS programs_ended, unnest(@programs_refused::integer[]) AS programs_refused,
        unnest(@visitors_refused::bigint[]) AS visitors_refused, unnest(@connections_full::bigint[]) AS connections_full,
        unnest(@connections_refused::bigint[]) AS connections_refused,
        unnest(@network_sent::bigint[]) AS network_sent, unnest(@disk_used::bigint[]) AS disk_used,
        unnest(@disk_limit::bigint[]) AS disk_limit, unnest(@files::bigint[]) AS files, unnest(@files_limit::bigint[]) AS files_limit,
        unnest(@recipients_refused::bigint[]) AS recipients_refused
) s
JOIN hosting_accounts a ON a.id = s.account_id
WHERE a.node_id = @node_id AND a.deleted_at IS NULL
ON CONFLICT DO NOTHING;

-- name: RollUpServerSamples :exec
-- Makes the hours since a full hour from their minutes, again if they are there.
INSERT INTO server_samples (node_id, minutes, at, seconds, cpu, cpu_waiting, cpu_stolen, load, memory_used, memory_total,
    swap_used, swap_total, disk_read, disk_written, network_received, network_sent, memory_kills, disks, services)
SELECT node_id, 60, date_bin('1 hour', m.at, 'epoch'), sum(seconds),
    sum(cpu * seconds) / sum(seconds), sum(cpu_waiting * seconds) / sum(seconds), sum(cpu_stolen * seconds) / sum(seconds),
    sum(load * seconds) / sum(seconds), avg(memory_used), max(memory_total), avg(swap_used), max(swap_total),
    sum(disk_read), sum(disk_written), sum(network_received), sum(network_sent), sum(memory_kills),
    (array_agg(disks ORDER BY m.at DESC))[1], (array_agg(services ORDER BY m.at DESC))[1]
FROM server_samples m
WHERE m.minutes = 1 AND m.at >= @since
GROUP BY 1, 3
ON CONFLICT (node_id, minutes, at) DO UPDATE SET
    seconds = EXCLUDED.seconds, cpu = EXCLUDED.cpu, cpu_waiting = EXCLUDED.cpu_waiting, cpu_stolen = EXCLUDED.cpu_stolen,
    load = EXCLUDED.load, memory_used = EXCLUDED.memory_used, memory_total = EXCLUDED.memory_total,
    swap_used = EXCLUDED.swap_used, swap_total = EXCLUDED.swap_total, disk_read = EXCLUDED.disk_read,
    disk_written = EXCLUDED.disk_written, network_received = EXCLUDED.network_received, network_sent = EXCLUDED.network_sent,
    memory_kills = EXCLUDED.memory_kills, disks = EXCLUDED.disks, services = EXCLUDED.services;

-- name: RollUpProjectSamples :exec
INSERT INTO project_samples (account_id, minutes, at, seconds, cpu, memory, processes, disk_read, disk_written,
    slowed, programs_ended, programs_refused, visitors_refused, connections_full, connections_refused, network_sent, disk_used, disk_limit, files, files_limit, recipients_refused)
SELECT account_id, 60, date_bin('1 hour', m.at, 'epoch'), sum(seconds), sum(cpu), avg(memory), avg(processes),
    sum(disk_read), sum(disk_written), sum(slowed), sum(programs_ended), sum(programs_refused), sum(visitors_refused),
    sum(connections_full), sum(connections_refused), sum(network_sent), avg(disk_used), avg(disk_limit), avg(files), avg(files_limit), sum(recipients_refused)
FROM project_samples m
WHERE m.minutes = 1 AND m.at >= @since
GROUP BY 1, 3
ON CONFLICT (account_id, minutes, at) DO UPDATE SET
    seconds = EXCLUDED.seconds, cpu = EXCLUDED.cpu, memory = EXCLUDED.memory, processes = EXCLUDED.processes,
    disk_read = EXCLUDED.disk_read, disk_written = EXCLUDED.disk_written, slowed = EXCLUDED.slowed,
    programs_ended = EXCLUDED.programs_ended, programs_refused = EXCLUDED.programs_refused,
    visitors_refused = EXCLUDED.visitors_refused, connections_full = EXCLUDED.connections_full,
    connections_refused = EXCLUDED.connections_refused,
    network_sent = EXCLUDED.network_sent, disk_used = EXCLUDED.disk_used,
    disk_limit = EXCLUDED.disk_limit, files = EXCLUDED.files, files_limit = EXCLUDED.files_limit,
    recipients_refused = EXCLUDED.recipients_refused;

-- name: DeleteOldServerSamples :execrows
DELETE FROM server_samples WHERE (minutes = 1 AND at < @minutes_before) OR at < @hours_before;

-- name: DeleteOldProjectSamples :execrows
DELETE FROM project_samples WHERE (minutes = 1 AND at < @minutes_before) OR at < @hours_before;

-- name: ServerPoints :many
-- What a server did in each step of some time, on average.
SELECT date_bin(make_interval(secs => @step), at, 'epoch')::timestamptz AS step_at,
    (sum(cpu * seconds) / sum(seconds))::float8 AS cpu,
    (sum(cpu_waiting * seconds) / sum(seconds))::float8 AS cpu_waiting,
    (sum(cpu_stolen * seconds) / sum(seconds))::float8 AS cpu_stolen,
    (sum(load * seconds) / sum(seconds))::float8 AS load,
    avg(memory_used)::bigint AS memory_used,
    avg(swap_used)::bigint AS swap_used,
    (sum(disk_read) / sum(seconds))::bigint AS disk_read,
    (sum(disk_written) / sum(seconds))::bigint AS disk_written,
    (sum(network_received) / sum(seconds))::bigint AS network_received,
    (sum(network_sent) / sum(seconds))::bigint AS network_sent,
    sum(memory_kills)::integer AS memory_kills,
    sum(seconds)::bigint AS seconds,
    (array_agg(disks ORDER BY at DESC))[1]::jsonb AS disks
FROM server_samples
WHERE node_id = @node_id AND minutes = @minutes AND at >= @since AND at < @until
GROUP BY 1
ORDER BY 1;

-- name: LatestServerSample :one
SELECT * FROM server_samples
WHERE node_id = @node_id AND minutes = @minutes
ORDER BY at DESC
LIMIT 1;

-- name: LatestServerSamples :many
-- The last minute that each server told, and how busy it was in the ten up to then.
SELECT DISTINCT ON (s.node_id) sqlc.embed(s),
    (SELECT sum(c.cpu * c.seconds) / sum(c.seconds) FROM server_samples c WHERE c.node_id = s.node_id AND c.minutes = 1 AND c.at > s.at - interval '10 minutes' AND c.at <= s.at)::float8 AS lately
FROM server_samples s WHERE s.minutes = 1 AND s.at >= @since ORDER BY s.node_id, s.at DESC;

-- name: ProjectsOfServers :many
SELECT n.id, n.name, (SELECT count(*) FROM hosting_accounts a WHERE a.node_id = n.id AND a.removed_at IS NULL)::integer AS projects,
    (SELECT count(*) FROM sites s JOIN hosting_accounts a ON a.id = s.account_id WHERE a.node_id = n.id AND a.removed_at IS NULL AND s.removed_at IS NULL)::integer AS sites
FROM nodes n ORDER BY n.name, n.id;

-- name: ProjectPoints :many
SELECT date_bin(make_interval(secs => @step), at, 'epoch')::timestamptz AS step_at,
    (sum(cpu) / 1000.0 / sum(seconds))::float8 AS cpus,
    avg(memory)::bigint AS memory,
    avg(processes)::integer AS processes,
    (sum(disk_read) / sum(seconds))::bigint AS disk_read,
    (sum(disk_written) / sum(seconds))::bigint AS disk_written,
    -- -1 where it was not measured.
    COALESCE(avg(disk_used), -1)::bigint AS disk_used
FROM project_samples
WHERE account_id = @account_id AND minutes = @minutes AND at >= @since AND at < @until
GROUP BY 1
ORDER BY 1;

-- name: InsertSiteSamples :exec
-- Only for sites that are on the node that says so. Those without visitors have
-- no row. What is new is added to the pages of its day: a sample that comes twice
-- counts once.
WITH new AS (
INSERT INTO site_samples (site_id, minutes, at, seconds, answered, redirected, refused, failed, sent, kept, views,
    time1, time2, time3, time4, time5, time6, time7, time8)
SELECT s.id, 1, @at, @seconds, x.answered, x.redirected, x.refused, x.failed, x.sent, x.kept, x.views,
    x.time1, x.time2, x.time3, x.time4, x.time5, x.time6, x.time7, x.time8
FROM (
    SELECT unnest(@site_ids::uuid[]) AS site_id, unnest(@answered::bigint[]) AS answered, unnest(@redirected::bigint[]) AS redirected,
        unnest(@refused::bigint[]) AS refused, unnest(@failed::bigint[]) AS failed, unnest(@sent::bigint[]) AS sent,
        unnest(@kept::bigint[]) AS kept, unnest(@views::bigint[]) AS views,
        unnest(@time1::bigint[]) AS time1, unnest(@time2::bigint[]) AS time2, unnest(@time3::bigint[]) AS time3, unnest(@time4::bigint[]) AS time4,
        unnest(@time5::bigint[]) AS time5, unnest(@time6::bigint[]) AS time6, unnest(@time7::bigint[]) AS time7, unnest(@time8::bigint[]) AS time8
) x
JOIN sites s ON s.id = x.site_id
JOIN hosting_accounts a ON a.id = s.account_id
WHERE a.node_id = @node_id
ON CONFLICT DO NOTHING
RETURNING site_id, views
)
INSERT INTO page_views (site_id, day, views)
SELECT site_id, @day::date, views FROM new WHERE views > 0
ON CONFLICT (site_id, day) DO UPDATE SET views = page_views.views + EXCLUDED.views;

-- name: SetSitesLed :exec
-- Visitors came by way of an old server (ADR-0064), only to sites on the node that says so.
UPDATE sites s SET led_at = @at::timestamptz FROM hosting_accounts a
WHERE s.id = ANY(@site_ids::uuid[]) AND a.id = s.account_id AND a.node_id = @node_id AND (s.led_at IS NULL OR s.led_at < @at);

-- name: RollUpSiteSamples :exec
INSERT INTO site_samples (site_id, minutes, at, seconds, answered, redirected, refused, failed, sent, kept, views,
    time1, time2, time3, time4, time5, time6, time7, time8)
SELECT site_id, 60, date_bin('1 hour', m.at, 'epoch'), sum(seconds), sum(answered), sum(redirected), sum(refused), sum(failed), sum(sent), sum(kept), sum(views),
    sum(time1), sum(time2), sum(time3), sum(time4), sum(time5), sum(time6), sum(time7), sum(time8)
FROM site_samples m
WHERE m.minutes = 1 AND m.at >= @since
GROUP BY 1, 3
ON CONFLICT (site_id, minutes, at) DO UPDATE SET
    seconds = EXCLUDED.seconds, answered = EXCLUDED.answered, redirected = EXCLUDED.redirected, refused = EXCLUDED.refused,
    failed = EXCLUDED.failed, sent = EXCLUDED.sent, kept = EXCLUDED.kept, views = EXCLUDED.views, time1 = EXCLUDED.time1, time2 = EXCLUDED.time2, time3 = EXCLUDED.time3,
    time4 = EXCLUDED.time4, time5 = EXCLUDED.time5, time6 = EXCLUDED.time6, time7 = EXCLUDED.time7, time8 = EXCLUDED.time8;

-- name: DeleteOldSiteSamples :execrows
DELETE FROM site_samples WHERE (minutes = 1 AND at < @minutes_before) OR at < @hours_before;

-- name: ProjectPageViews :many
-- How often somebody opened a page of each of a project's sites, in steps of 24
-- hours from since on.
SELECT s.site_id, date_bin('24 hours', s.at, @since::timestamptz)::timestamptz AS step_at, sum(s.views)::bigint AS views
FROM site_samples s
JOIN sites i ON i.id = s.site_id
WHERE i.account_id = @account_id AND i.removed_at IS NULL AND s.minutes = 60 AND s.at >= @since AND s.at < @until AND s.views > 0
GROUP BY 1, 2;

-- name: PageViewDays :many
SELECT day, views FROM page_views WHERE site_id = @site_id AND day >= @since::date ORDER BY day;

-- name: PageViewsBegan :one
-- When a site was made, and the first day on which a page of any site was counted; the
-- year 1 if none was.
SELECT s.created_at, coalesce((SELECT min(day) FROM page_views), '0001-01-01')::date AS first_day
FROM sites s WHERE s.id = @site_id AND s.removed_at IS NULL;

-- name: DeleteOldPageViews :execrows
DELETE FROM page_views WHERE day < @before::date;

-- name: SitePoints :many
-- What a site's visitors got in each step in which its server was measured.
SELECT date_bin(make_interval(secs => @step), n.at, 'epoch')::timestamptz AS step_at,
    sum(n.seconds)::bigint AS seconds,
    coalesce(sum(s.answered), 0)::bigint AS answered, coalesce(sum(s.redirected), 0)::bigint AS redirected,
    coalesce(sum(s.refused), 0)::bigint AS refused, coalesce(sum(s.failed), 0)::bigint AS failed, coalesce(sum(s.sent), 0)::bigint AS sent,
    coalesce(sum(s.kept), 0)::bigint AS kept,
    coalesce(sum(s.time1), 0)::bigint AS time1, coalesce(sum(s.time2), 0)::bigint AS time2,
    coalesce(sum(s.time3), 0)::bigint AS time3, coalesce(sum(s.time4), 0)::bigint AS time4,
    coalesce(sum(s.time5), 0)::bigint AS time5, coalesce(sum(s.time6), 0)::bigint AS time6,
    coalesce(sum(s.time7), 0)::bigint AS time7, coalesce(sum(s.time8), 0)::bigint AS time8
FROM server_samples n
LEFT JOIN site_samples s ON s.site_id = @site_id AND s.minutes = n.minutes AND s.at = n.at
WHERE n.node_id = @node_id AND n.minutes = @minutes AND n.at >= @since AND n.at < @until
GROUP BY 1
ORDER BY 1;

-- name: SiteTotals :many
-- What the visitors of each of a project's sites got in some time.
SELECT i.id, i.name,
    coalesce(sum(s.answered + s.redirected + s.refused + s.failed), 0)::bigint AS requests, coalesce(sum(s.failed), 0)::bigint AS failed,
    coalesce(sum(s.kept), 0)::bigint AS kept,
    coalesce(sum(s.time1), 0)::bigint AS time1, coalesce(sum(s.time2), 0)::bigint AS time2,
    coalesce(sum(s.time3), 0)::bigint AS time3, coalesce(sum(s.time4), 0)::bigint AS time4,
    coalesce(sum(s.time5), 0)::bigint AS time5, coalesce(sum(s.time6), 0)::bigint AS time6,
    coalesce(sum(s.time7), 0)::bigint AS time7, coalesce(sum(s.time8), 0)::bigint AS time8,
    i.watched, c.checked_at, c.problem, c.took_ms
FROM sites i
LEFT JOIN site_checks c ON c.site_id = i.id
LEFT JOIN site_samples s ON s.site_id = i.id AND s.minutes = @minutes AND s.at >= @since AND s.at < @until
WHERE i.account_id = @account_id AND i.removed_at IS NULL
GROUP BY i.id, i.name, i.watched, c.site_id
ORDER BY i.name;

-- name: ServerRequests :many
-- The requests to all sites of a server in each step.
SELECT date_bin(make_interval(secs => @step), s.at, 'epoch')::timestamptz AS step_at,
    sum(s.answered + s.redirected + s.refused + s.failed)::bigint AS requests, sum(s.failed)::bigint AS failed
FROM site_samples s
JOIN sites i ON i.id = s.site_id
JOIN hosting_accounts a ON a.id = i.account_id
WHERE a.node_id = @node_id AND s.minutes = @minutes AND s.at >= @since AND s.at < @until
GROUP BY 1
ORDER BY 1;

-- name: SiteAndServer :one
-- A site that is not removed, and the server that it is on.
SELECT s.id, s.name, s.account_id, a.node_id
FROM sites s
JOIN hosting_accounts a ON a.id = s.account_id
WHERE s.id = @id AND s.removed_at IS NULL AND a.removed_at IS NULL;

-- name: ServerDiskDays :many
-- The disks of each server in some hours, such as this one of each of the last days.
SELECT n.id AS node_id, n.name, m.at, m.disks FROM nodes n CROSS JOIN unnest(@hours::timestamptz[]) h(at)
JOIN server_samples m ON m.node_id = n.id AND m.minutes = 60 AND m.at = h.at
WHERE n.removed_at IS NULL ORDER BY n.id, m.at;

-- name: ProjectDiskDays :many
-- The same for the projects of one server, or of all if node_id is NULL.
SELECT a.id, a.name, a.node_id, a.customer_id, COALESCE(o.name, '')::text AS customer_name, a.disk_bytes, m.at, m.disk_used::bigint AS disk_used
FROM hosting_accounts a CROSS JOIN unnest(@hours::timestamptz[]) h(at)
JOIN project_samples m ON m.account_id = a.id AND m.minutes = 60 AND m.at = h.at AND m.disk_used IS NOT NULL
LEFT JOIN organizations o ON o.id = a.customer_id
WHERE a.removed_at IS NULL AND (sqlc.narg('node_id')::uuid IS NULL OR a.node_id = sqlc.narg('node_id')) ORDER BY a.id, m.at;
