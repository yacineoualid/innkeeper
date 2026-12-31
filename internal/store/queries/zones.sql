-- SPDX-License-Identifier: AGPL-3.0-only
-- Domains whose DNS is here (ADR-0036).

-- name: ListZones :many
-- A project's, or a single one, with how the name servers got on with each.
SELECT sqlc.embed(z), COALESCE((SELECT k.dnskey FROM zone_keys k WHERE k.zone_id = z.id), '')::text AS dnskey, jsonb_array_length(v.records)::integer AS records,
    (SELECT count(*) FROM nodes n WHERE n.removed_at IS NULL AND 'dns' = ANY (n.roles))::integer AS servers,
    (SELECT count(*) FROM node_objects o JOIN nodes n ON n.id = o.node_id AND n.removed_at IS NULL
        WHERE o.kind = 'zone' AND o.object_id = z.id AND NOT o.deleted AND o.generation >= z.generation
            AND o.observed_generation >= o.generation AND o.state = 'ready')::integer AS ready,
    COALESCE((SELECT min(n.name || ': ' || o.message) FROM node_objects o JOIN nodes n ON n.id = o.node_id AND n.removed_at IS NULL
        WHERE o.kind = 'zone' AND o.object_id = z.id AND NOT o.deleted AND o.state IN ('failed', 'degraded')), '')::text AS problem
FROM zones z JOIN zone_versions v ON v.zone_id = z.id AND v.number = z.version
WHERE z.removed_at IS NULL AND (z.account_id = @account_id::uuid OR z.id = @id::uuid)
ORDER BY z.name;

-- name: ZonesOfProjects :many
-- With the records of the newest version, by name.
SELECT sqlc.embed(z), v.records FROM zones z JOIN zone_versions v ON v.zone_id = z.id AND v.number = z.version
WHERE z.removed_at IS NULL AND z.account_id = ANY (@account_ids::uuid[]) ORDER BY z.name;

-- name: GetZone :one
SELECT * FROM zones WHERE id = @id;

-- name: ZoneNamed :one
SELECT * FROM zones WHERE name = @name AND removed_at IS NULL;

-- name: LockZone :one
SELECT * FROM zones WHERE id = @id FOR UPDATE;

-- name: InsertZone :one
INSERT INTO zones (account_id, name, serial, created_by, created_at, updated_at, names_of) VALUES (@account_id, @name, @serial, @created_by, @now, @now,
    coalesce((SELECT b.id FROM hosting_accounts a JOIN organizations o ON o.id = a.customer_id JOIN brands b ON b.id = o.brand_id WHERE a.id = @account_id AND b.name_servers <> '{}'),
        '00000000-0000-4000-8000-000000000001'))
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

-- name: BrandOfProject :one
SELECT coalesce(o.brand_id, '00000000-0000-4000-8000-000000000001')::uuid FROM hosting_accounts a LEFT JOIN organizations o ON o.id = a.customer_id WHERE a.id = @id;

-- name: RenameServersOfZones :many
-- Those whose customers know the name servers by other names than when the zone got its version: they
-- are with another brand, or their project is another's.
UPDATE zones SET names_of = w.brand, serial = GREATEST(serial + 1, @serial), generation = generation + 1, updated_at = @now
FROM (SELECT z.id, coalesce(b.id, '00000000-0000-4000-8000-000000000001') AS brand FROM zones z JOIN hosting_accounts a ON a.id = z.account_id
    LEFT JOIN organizations o ON o.id = a.customer_id LEFT JOIN brands b ON b.id = o.brand_id AND b.name_servers <> '{}' WHERE z.removed_at IS NULL) w
WHERE w.id = zones.id AND zones.names_of <> w.brand
RETURNING zones.id;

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

-- name: RemovedZones :many
-- A project's that can come back: the last one of each name, if nobody has it now.
SELECT * FROM (
    SELECT DISTINCT ON (z.name) z.id, z.name, z.removed_at::timestamptz AS removed_at, jsonb_array_length(v.records)::integer AS records
    FROM zones z JOIN zone_versions v ON v.zone_id = z.id AND v.number = z.version
    WHERE z.account_id = @account_id AND z.removed_at > @since::timestamptz
        AND NOT EXISTS (SELECT 1 FROM zones o WHERE o.name = z.name AND o.removed_at IS NULL)
    ORDER BY z.name, z.removed_at DESC
) r ORDER BY r.removed_at DESC LIMIT 50;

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
UPDATE zones SET leads = @leads, found_servers = @found_servers, found_signers = @found_signers, looked_at = @now::timestamptz,
    signers_seen_at = CASE WHEN cardinality(@found_signers::text[]) > 0 THEN @now::timestamptz ELSE signers_seen_at END
WHERE id = @id AND removed_at IS NULL;

-- name: ZoneLookFailed :exec
-- The registry did not answer: what is known stays.
UPDATE zones SET looked_at = @now::timestamptz WHERE id = @id;

-- name: SiteNamesIn :many
-- The names below a domain that a project has sites at.
SELECT d.name FROM site_domains d JOIN sites s ON s.id = d.site_id
WHERE s.account_id = @account_id AND right(d.name, length(@domain::text) + 1) = '.' || @domain::text;

-- name: SitesInZone :many
-- The domains of sites whose records belong in a zone: those of the zone's
-- customer, or of anybody if the zone is the host's, and none that has a nearer
-- zone.
SELECT d.name, d.site_id, s.name AS site, sa.name AS project, (za.customer_id IS NOT DISTINCT FROM sa.customer_id)::boolean AS same_owner
FROM zones z
JOIN hosting_accounts za ON za.id = z.account_id
JOIN site_domains d ON d.name = z.name OR right(d.name, length(z.name) + 1) = '.' || z.name
JOIN sites s ON s.id = d.site_id AND s.removed_at IS NULL
JOIN hosting_accounts sa ON sa.id = s.account_id AND sa.removed_at IS NULL
WHERE z.id = @zone_id AND z.removed_at IS NULL AND (za.customer_id IS NULL OR za.customer_id = sa.customer_id)
    AND NOT EXISTS (SELECT 1 FROM zones o WHERE o.removed_at IS NULL AND length(o.name) > length(z.name)
        AND (d.name = o.name OR right(d.name, length(o.name) + 1) = '.' || o.name))
ORDER BY d.name;

-- name: ZoneSites :many
SELECT name, site_id FROM zone_sites WHERE zone_id = @zone_id ORDER BY name;

-- name: DeleteZoneSites :exec
DELETE FROM zone_sites WHERE zone_id = @zone_id;

-- name: InsertZoneSite :exec
INSERT INTO zone_sites (zone_id, name, site_id) VALUES (@zone_id, @name, @site_id);

-- name: ZonesOfSites :many
-- The zones that have, or may have to have, records for some sites, those of the
-- sites of a project among them.
SELECT z.id FROM zones z WHERE z.removed_at IS NULL AND (
    z.account_id = sqlc.narg('account_id')::uuid
    OR EXISTS (SELECT 1 FROM zone_sites zs JOIN sites s ON s.id = zs.site_id
        WHERE zs.zone_id = z.id AND (s.id = sqlc.narg('site_id')::uuid OR s.account_id = sqlc.narg('account_id')::uuid))
    OR EXISTS (SELECT 1 FROM site_domains d JOIN sites s ON s.id = d.site_id
        WHERE (s.id = sqlc.narg('site_id')::uuid OR s.account_id = sqlc.narg('account_id')::uuid)
            AND (d.name = z.name OR right(d.name, length(z.name) + 1) = '.' || z.name)))
ORDER BY z.id;

-- name: ZonesAbove :many
-- The zones that a name is in.
SELECT id FROM zones WHERE removed_at IS NULL AND right(@name::text, length(name) + 1) = '.' || name ORDER BY id;

-- name: ZoneOtherwise :one
-- Something else than its records changed.
UPDATE zones SET serial = GREATEST(serial + 1, @serial), generation = generation + 1, updated_at = @now
WHERE id = @id AND removed_at IS NULL
RETURNING *;

-- name: DomainsWithZone :many
-- Which domains of sites have their DNS here, and whether they lead here.
SELECT d.name, z.id AS zone_id, z.name AS zone, z.leads, EXISTS (SELECT 1 FROM zone_sites zs WHERE zs.zone_id = z.id AND zs.name = d.name) AS by_itself
FROM site_domains d
JOIN sites s ON s.id = d.site_id
JOIN hosting_accounts sa ON sa.id = s.account_id
JOIN LATERAL (
    SELECT o.id, o.name, o.leads FROM zones o JOIN hosting_accounts oa ON oa.id = o.account_id
    WHERE o.removed_at IS NULL AND (d.name = o.name OR right(d.name, length(o.name) + 1) = '.' || o.name)
        AND (oa.customer_id IS NULL OR oa.customer_id = sa.customer_id)
    ORDER BY length(o.name) DESC LIMIT 1
) z ON true
WHERE d.site_id = ANY (@sites::uuid[]);

-- name: WildcardsOnNode :many
-- The names for all below a domain that a server's sites have, whose DNS is here
-- and leads here: the edge gets certificates for them. The domain for new sites is one
-- of them, if its DNS is the host's.
SELECT DISTINCT ON (w.name COLLATE "C") w.name::text AS name, w.zone_id::uuid AS zone_id FROM (
    SELECT d.name, z.id AS zone_id
    FROM site_domains d
    JOIN sites s ON s.id = d.site_id AND s.removed_at IS NULL
    JOIN hosting_accounts sa ON sa.id = s.account_id AND sa.removed_at IS NULL
    JOIN LATERAL (
        SELECT o.id, o.leads FROM zones o JOIN hosting_accounts oa ON oa.id = o.account_id
        WHERE o.removed_at IS NULL AND right(d.name, length(o.name) + 1) = '.' || o.name
            AND (oa.customer_id IS NULL OR oa.customer_id = sa.customer_id)
        ORDER BY length(o.name) DESC LIMIT 1
    ) z ON z.leads = 'used'
    WHERE sa.node_id = @node_id AND left(d.name, 2) = '*.'
    UNION ALL
    SELECT '*.' || n.domain, z.id
    FROM new_sites n
    JOIN nodes o ON o.id = @node_id AND 'web' = ANY (o.roles)
    JOIN LATERAL (
        SELECT o.id, o.leads, oa.customer_id FROM zones o JOIN hosting_accounts oa ON oa.id = o.account_id
        WHERE o.removed_at IS NULL AND right('.' || n.domain, length(o.name) + 1) = '.' || o.name
        ORDER BY length(o.name) DESC LIMIT 1
    ) z ON z.leads = 'used' AND z.customer_id IS NOT DISTINCT FROM (SELECT s.reseller_id FROM sellers s WHERE s.id = n.seller_id)
    WHERE n.leads_here
) w
ORDER BY w.name COLLATE "C", w.zone_id;

-- name: NodeChallenges :many
SELECT zone_id, name, value FROM zone_challenges WHERE node_id = @node_id ORDER BY zone_id, name, value;

-- name: ZoneChallenges :many
SELECT DISTINCT name, value FROM zone_challenges WHERE zone_id = @zone_id ORDER BY name, value;

-- name: InsertZoneChallenge :exec
INSERT INTO zone_challenges (node_id, zone_id, name, value, created_at) VALUES (@node_id, @zone_id, @name, @value, @now)
ON CONFLICT DO NOTHING;

-- name: DeleteZoneChallenge :exec
DELETE FROM zone_challenges WHERE node_id = @node_id AND zone_id = @zone_id AND name = @name AND value = @value;

-- name: ZoneForNames :one
-- The nearest zone that a project may use for a name of its sites.
SELECT z.id, z.name, z.leads FROM zones z JOIN hosting_accounts za ON za.id = z.account_id
WHERE z.removed_at IS NULL AND right(@name::text, length(z.name) + 1) = '.' || z.name
    AND (za.customer_id IS NULL OR za.customer_id = sqlc.narg('customer_id')::uuid)
ORDER BY length(z.name) DESC LIMIT 1;

-- name: ZoneIsServed :one
-- Whether each of our name servers has a zone as it is now.
SELECT coalesce(bool_and(o.observed_generation >= o.generation AND o.state = 'ready'), false)::boolean
FROM node_objects o JOIN nodes n ON n.id = o.node_id AND n.removed_at IS NULL
WHERE o.kind = 'zone' AND o.object_id = @id AND NOT o.deleted;

-- name: SetZoneSigning :one
UPDATE zones SET signing = @signing, serial = GREATEST(serial + 1, @serial), generation = generation + 1, updated_at = @now
WHERE id = @id AND removed_at IS NULL
RETURNING *;

-- name: GetZoneKey :one
SELECT * FROM zone_keys WHERE zone_id = @zone_id;

-- name: InsertZoneKey :exec
INSERT INTO zone_keys (zone_id, dnskey, private, created_by, created_at) VALUES (@zone_id, @dnskey, @private, @created_by, @now);

-- name: DeleteZoneKey :exec
DELETE FROM zone_keys WHERE zone_id = @zone_id;

-- name: SignedZonesInUse :many
-- Zones that lead here while the registry has DS records for them, for the look
-- whether one fits.
SELECT z.id, z.name, z.account_id, z.signing, z.found_signers, a.node_id, COALESCE((SELECT k.dnskey FROM zone_keys k WHERE k.zone_id = z.id), '')::text AS dnskey
FROM zones z JOIN hosting_accounts a ON a.id = z.account_id
WHERE z.removed_at IS NULL AND z.leads IN ('used', 'partly') AND cardinality(z.found_signers) > 0;

-- name: DNSServers :many
-- The servers that answer for zones, the main one first.
SELECT id, name, roles, last_seen_at, facts, public_ipv4, public_ipv6 FROM nodes
WHERE removed_at IS NULL AND 'dns' = ANY (roles)
ORDER BY ('control' = ANY (roles)) DESC, enrolled_at, id;

-- name: SetNodeAddresses :one
UPDATE nodes SET public_ipv4 = @public_ipv4, public_ipv6 = @public_ipv6 WHERE id = @id AND removed_at IS NULL AND 'dns' = ANY (roles)
RETURNING name;

-- name: NameServerCopies :many
SELECT * FROM name_server_copies ORDER BY created_at, id;

-- name: GetNameServerCopy :one
SELECT * FROM name_server_copies WHERE id = @id;

-- name: InsertNameServerCopy :one
INSERT INTO name_server_copies (name, addresses, key_name, secret, created_by, created_at) VALUES (@name, @addresses, @key_name, @secret, @created_by, @now)
RETURNING *;

-- name: DeleteNameServerCopy :one
DELETE FROM name_server_copies WHERE id = @id RETURNING *;

-- name: TellNameServers :execrows
UPDATE installation SET name_servers_told = @told WHERE name_servers_told <> @told;

-- name: NameServersTold :one
SELECT name_servers_told FROM installation;

-- name: ZoneLeavesSigning :exec
-- Its key is taken from the registry at this moment, and some may still have it.
UPDATE zones SET signing = 'leaving', signers_seen_at = @now::timestamptz, generation = generation + 1, updated_at = @now WHERE id = @id AND signing = 'on' AND removed_at IS NULL;
