-- SPDX-License-Identifier: AGPL-3.0-only
-- Domains whose DNS is here (ADR-0036).

-- name: ListZones :many
-- A project's, or a single one, with how the name servers got on with each.
SELECT sqlc.embed(z), jsonb_array_length(v.records)::integer AS records,
    (SELECT count(*) FROM nodes n WHERE n.removed_at IS NULL AND 'dns' = ANY (n.roles))::integer AS servers,
    (SELECT count(*) FROM node_objects o JOIN nodes n ON n.id = o.node_id AND n.removed_at IS NULL
        WHERE o.kind = 'zone' AND o.object_id = z.id AND NOT o.deleted AND o.generation >= z.generation
            AND o.observed_generation >= o.generation AND o.state = 'ready')::integer AS ready,
    COALESCE((SELECT min(n.name || ': ' || o.message) FROM node_objects o JOIN nodes n ON n.id = o.node_id AND n.removed_at IS NULL
        WHERE o.kind = 'zone' AND o.object_id = z.id AND NOT o.deleted AND o.state IN ('failed', 'degraded')), '')::text AS problem
FROM zones z JOIN zone_versions v ON v.zone_id = z.id AND v.number = z.version
WHERE z.removed_at IS NULL AND (z.account_id = @account_id::uuid OR z.id = @id::uuid)
ORDER BY z.name;

-- name: GetZone :one
SELECT * FROM zones WHERE id = @id;

-- name: LockZone :one
SELECT * FROM zones WHERE id = @id FOR UPDATE;

-- name: InsertZone :one
INSERT INTO zones (account_id, name, serial, created_by, created_at, updated_at) VALUES (@account_id, @name, @serial, @created_by, @now, @now)
RETURNING *;

-- name: InsertZoneVersion :exec
INSERT INTO zone_versions (zone_id, number, records, added, removed, brought_back, created_by, created_at)
VALUES (@zone_id, @number, @records, @added, @removed, sqlc.narg('brought_back'), @created_by, @now);

-- name: DeleteOldZoneVersions :exec
DELETE FROM zone_versions WHERE zone_id = @zone_id AND number <= @up_to;

-- name: GetZoneVersion :one
SELECT records FROM zone_versions WHERE zone_id = @zone_id AND number = @number;

-- name: ListZoneVersions :many
SELECT v.number, jsonb_array_length(v.records)::integer AS records, v.added, v.removed, v.brought_back, v.created_at, COALESCE(u.name, '')::text AS by
FROM zone_versions v LEFT JOIN users u ON u.id = v.created_by
WHERE v.zone_id = @zone_id
ORDER BY v.number DESC;

-- name: ChangeZone :one
-- A new version of a zone.
UPDATE zones SET version = @version, serial = GREATEST(serial + 1, @serial), generation = generation + 1, updated_at = @now
WHERE id = @id AND removed_at IS NULL
RETURNING *;

-- name: TouchZones :many
-- Something changed that all zones say, such as the names of the name servers.
UPDATE zones SET serial = GREATEST(serial + 1, @serial), generation = generation + 1, updated_at = @now
WHERE removed_at IS NULL
RETURNING id;

-- name: RemoveZone :one
UPDATE zones SET removed_at = @now::timestamptz, updated_at = @now, generation = generation + 1
WHERE id = @id AND removed_at IS NULL
RETURNING *;

-- name: RemoveAccountZones :many
UPDATE zones SET removed_at = @now::timestamptz, updated_at = @now, generation = generation + 1
WHERE account_id = @account_id AND removed_at IS NULL
RETURNING id;

-- name: ReviveZones :many
-- What was removed with the project comes back, unless somebody else has the
-- domain by now.
UPDATE zones z SET removed_at = NULL, deleted_at = NULL, serial = GREATEST(z.serial + 1, @serial), generation = z.generation + 1, updated_at = @now
WHERE z.account_id = @account_id AND z.removed_at = @removed_at::timestamptz
    AND NOT EXISTS (SELECT 1 FROM zones o WHERE o.name = z.name AND o.removed_at IS NULL)
RETURNING z.id;

-- name: ZonesLeftOut :many
-- Those that did not come back.
SELECT name FROM zones WHERE account_id = @account_id AND removed_at = @removed_at::timestamptz ORDER BY name;

-- name: MarkZoneDeleted :exec
-- No name server has a removed zone any more.
UPDATE zones z SET deleted_at = @now::timestamptz
WHERE z.id = @id AND z.removed_at IS NOT NULL AND z.deleted_at IS NULL
    AND NOT EXISTS (SELECT 1 FROM node_objects o JOIN nodes n ON n.id = o.node_id AND n.removed_at IS NULL
        WHERE o.kind = 'zone' AND o.object_id = z.id);

-- name: LastOwnerOfZone :one
-- The customer whose zone a domain was until lately; none for the host.
SELECT a.customer_id, z.removed_at::timestamptz AS removed_at FROM zones z JOIN hosting_accounts a ON a.id = z.account_id
WHERE z.name = @name AND z.removed_at > @since::timestamptz
ORDER BY z.removed_at DESC LIMIT 1;

-- name: ZoneIDs :many
SELECT id FROM zones WHERE removed_at IS NULL ORDER BY id;

-- name: ZonesOnNode :many
-- The zones that a server has or is to give up.
SELECT object_id FROM node_objects WHERE node_id = @node_id AND kind = 'zone' ORDER BY object_id;

-- name: NameServerNodes :many
-- The servers that answer for zones, oldest first.
SELECT id FROM nodes WHERE removed_at IS NULL AND 'dns' = ANY (roles) ORDER BY enrolled_at, id;

-- name: NodesWithZone :many
SELECT o.node_id FROM node_objects o JOIN nodes n ON n.id = o.node_id
WHERE o.kind = 'zone' AND o.object_id = @zone_id AND NOT o.deleted AND n.removed_at IS NULL;

-- name: CountZones :one
SELECT count(*) FROM zones WHERE removed_at IS NULL;

-- name: ZonesToLookAt :many
-- Those that nobody asked the registry about since before, or since soon if they
-- are new and not used yet.
SELECT z.id, z.name, z.leads FROM zones z
WHERE z.removed_at IS NULL AND (z.looked_at IS NULL OR z.looked_at < @before::timestamptz
    OR (z.leads = 'not_yet' AND z.created_at > @new_since::timestamptz AND z.looked_at < @soon::timestamptz))
ORDER BY z.looked_at NULLS FIRST, z.id
LIMIT 200;

-- name: ZoneLookedAt :execrows
-- What the registry says of a zone.
UPDATE zones SET leads = @leads, found_servers = @found_servers, found_signers = @found_signers, looked_at = @now::timestamptz
WHERE id = @id AND removed_at IS NULL;

-- name: ZoneLookFailed :exec
-- The registry did not answer: what is known stays.
UPDATE zones SET looked_at = @now::timestamptz WHERE id = @id;

-- name: SiteNamesIn :many
-- The names below a domain that a project has sites at.
SELECT d.name FROM site_domains d JOIN sites s ON s.id = d.site_id
WHERE s.account_id = @account_id AND right(d.name, length(@domain::text) + 1) = '.' || @domain::text;
