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
INSERT INTO project_samples (account_id, minutes, at, seconds, cpu, memory, processes, disk_read, disk_written)
SELECT a.id, 1, @at, @seconds, s.cpu, s.memory, s.processes, s.disk_read, s.disk_written
FROM (
    SELECT unnest(@account_ids::uuid[]) AS account_id, unnest(@cpu::bigint[]) AS cpu, unnest(@memory::bigint[]) AS memory,
        unnest(@processes::integer[]) AS processes, unnest(@disk_read::bigint[]) AS disk_read,
        unnest(@disk_written::bigint[]) AS disk_written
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
INSERT INTO project_samples (account_id, minutes, at, seconds, cpu, memory, processes, disk_read, disk_written)
SELECT account_id, 60, date_bin('1 hour', m.at, 'epoch'), sum(seconds), sum(cpu), avg(memory), avg(processes),
    sum(disk_read), sum(disk_written)
FROM project_samples m
WHERE m.minutes = 1 AND m.at >= @since
GROUP BY 1, 3
ON CONFLICT (account_id, minutes, at) DO UPDATE SET
    seconds = EXCLUDED.seconds, cpu = EXCLUDED.cpu, memory = EXCLUDED.memory, processes = EXCLUDED.processes,
    disk_read = EXCLUDED.disk_read, disk_written = EXCLUDED.disk_written;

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

-- name: ProjectPoints :many
SELECT date_bin(make_interval(secs => @step), at, 'epoch')::timestamptz AS step_at,
    (sum(cpu) / 1000.0 / sum(seconds))::float8 AS cpus,
    avg(memory)::bigint AS memory,
    avg(processes)::integer AS processes,
    (sum(disk_read) / sum(seconds))::bigint AS disk_read,
    (sum(disk_written) / sum(seconds))::bigint AS disk_written
FROM project_samples
WHERE account_id = @account_id AND minutes = @minutes AND at >= @since AND at < @until
GROUP BY 1
ORDER BY 1;
