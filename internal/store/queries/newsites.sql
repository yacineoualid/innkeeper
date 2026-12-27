-- SPDX-License-Identifier: AGPL-3.0-only
-- Addresses for new sites (ADR-0051, decision 22).

-- name: GetNewSites :one
SELECT * FROM new_sites;

-- name: SetNewSites :exec
INSERT INTO new_sites (domain, updated_at) VALUES (@domain, @now)
ON CONFLICT (id) DO UPDATE SET domain = excluded.domain, leads_here = false, found = '{}', problem = '', looked_at = NULL, updated_at = excluded.updated_at;

-- name: DeleteNewSites :execrows
DELETE FROM new_sites;

-- name: NewSitesLookedAt :execrows
-- Nothing if the domain is another one by now.
UPDATE new_sites SET leads_here = @leads_here, found = @found, problem = @problem, looked_at = @now::timestamptz WHERE domain = @domain;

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
-- Whether the DNS of the domain for new sites is here, and the host's.
SELECT coalesce((SELECT o.leads = 'used' AND oa.customer_id IS NULL FROM new_sites n
    JOIN zones o ON o.removed_at IS NULL AND right('.' || n.domain, length(o.name) + 1) = '.' || o.name
    JOIN hosting_accounts oa ON oa.id = o.account_id
    ORDER BY length(o.name) DESC LIMIT 1), false)::boolean;
