-- SPDX-License-Identifier: AGPL-3.0-only
-- Addresses for new sites (ADR-0051, decision 22).

-- name: GetNewSites :one
SELECT * FROM new_sites WHERE seller_id = @seller_id;

-- name: AllNewSites :many
-- Those of all sellers, with the reseller who is one: nobody else can have a name below one of them.
SELECT sqlc.embed(n), s.reseller_id FROM new_sites n JOIN sellers s ON s.id = n.seller_id ORDER BY n.domain;

-- name: SetNewSites :exec
INSERT INTO new_sites (seller_id, domain, updated_at) VALUES (@seller_id, @domain, @now)
ON CONFLICT (seller_id) DO UPDATE SET domain = excluded.domain, leads_here = false, found = '{}', problem = '', looked_at = NULL, updated_at = excluded.updated_at;

-- name: DeleteNewSites :execrows
DELETE FROM new_sites WHERE seller_id = @seller_id;

-- name: NewSitesLookedAt :execrows
-- Nothing if the domain is another one by now.
UPDATE new_sites SET leads_here = @leads_here, found = @found, problem = @problem, looked_at = @now::timestamptz WHERE seller_id = @seller_id AND domain = @domain;

-- name: CountPreviews :one
-- The sites that have an address below a domain.
SELECT count(*) FROM sites WHERE removed_at IS NULL AND right(preview, length(@domain::text) + 1) = '.' || @domain;

-- name: HostTaken :one
-- Whether a site has this name, or had it as the address that it got from Innkeeper.
SELECT (EXISTS (SELECT 1 FROM sites WHERE preview = @name) OR EXISTS (SELECT 1 FROM site_domains WHERE name = @name)
    OR EXISTS (SELECT 1 FROM removed_site_domains WHERE name = @name))::boolean;

-- name: PreviewTaken :one
SELECT EXISTS (SELECT 1 FROM sites WHERE preview = @name);

-- name: NewSitesHaveZone :one
-- Whether the DNS of the domain for new sites is here, and that of whoever sells: the host, or a reseller.
SELECT coalesce((SELECT o.leads = 'used' AND oa.customer_id IS NOT DISTINCT FROM (SELECT s.reseller_id FROM sellers s WHERE s.id = n.seller_id) FROM new_sites n
    JOIN zones o ON o.removed_at IS NULL AND right('.' || n.domain, length(o.name) + 1) = '.' || o.name
    JOIN hosting_accounts oa ON oa.id = o.account_id
    WHERE n.seller_id = @seller_id ORDER BY length(o.name) DESC LIMIT 1), false)::boolean;

-- name: ProjectNameTaken :one
SELECT EXISTS (SELECT 1 FROM hosting_accounts WHERE name = @name AND deleted_at IS NULL);

-- name: OrderedSite :one
-- How far a site is that an order made, as its server says.
SELECT s.id, s.name, s.preview, s.account_id, a.name AS project, a.node_id, a.customer_id, (s.removed_at IS NOT NULL OR a.removed_at IS NOT NULL)::boolean AS gone,
    coalesce(ao.observed_generation >= a.generation, false)::boolean AS project_seen, coalesce(ao.state, '')::text AS project_state, coalesce(ao.message, '')::text AS project_message,
    coalesce(so.observed_generation >= s.generation, false)::boolean AS site_seen, coalesce(so.state, '')::text AS site_state, coalesce(so.message, '')::text AS site_message,
    i.id AS installation_id, coalesce(io.observed_generation >= i.generation, false)::boolean AS installation_seen, coalesce(io.state, '')::text AS installation_state, coalesce(io.message, '')::text AS installation_message
FROM sites s JOIN hosting_accounts a ON a.id = s.account_id
LEFT JOIN node_objects ao ON ao.node_id = a.node_id AND ao.kind = 'account' AND ao.object_id = a.id AND NOT ao.deleted
LEFT JOIN node_objects so ON so.node_id = a.node_id AND so.kind = 'site' AND so.object_id = s.id AND NOT so.deleted
LEFT JOIN app_installations i ON i.site_id = s.id AND i.finished_at IS NULL AND i.removed_at IS NULL
LEFT JOIN node_objects io ON io.node_id = a.node_id AND io.kind = 'app_installation' AND io.object_id = i.id AND NOT io.deleted
WHERE s.id = @id;
