-- SPDX-License-Identifier: AGPL-3.0-only
-- Domains in the host's account that no customer has here.

-- name: LivingNames :many
-- Which of some names somebody has here, or is about to get.
SELECT name FROM domains WHERE name = ANY(@names::text[]) AND state NOT IN ('back', 'lost', 'ended');

-- name: ForgetUnsold :exec
-- Those that are not among the ones that were found.
DELETE FROM unsold_domains WHERE registrar_id = @registrar_id AND NOT name = ANY(@names::text[]);

-- name: SaveUnsold :exec
INSERT INTO unsold_domains (registrar_id, name, ends_at, locked, found_at)
SELECT @registrar_id, unnest(@names::text[]), unnest(@ends::timestamptz[]), unnest(@locked::boolean[]), @now::timestamptz
ON CONFLICT (registrar_id, name) DO UPDATE SET ends_at = excluded.ends_at, locked = excluded.locked;

-- name: ListUnsold :many
-- With the customer in whose projects the name is already, if there is one and no other.
SELECT sqlc.embed(u), r.kind AS registrar_kind, r.trial, c.id AS customer_id, coalesce(c.name, '')::text AS customer_name
FROM unsold_domains u JOIN registrars r ON r.id = u.registrar_id AND r.disconnected_at IS NULL AND r.seller_id = @seller_id
LEFT JOIN LATERAL (
    SELECT min(a.customer_id::text)::uuid AS id FROM (
        SELECT s.account_id FROM site_domains d JOIN sites s ON s.id = d.site_id WHERE d.name = u.name
        UNION SELECT z.account_id FROM zones z WHERE z.name = u.name AND z.removed_at IS NULL
        UNION SELECT m.account_id FROM mail_domains m WHERE m.name = u.name AND m.removed_at IS NULL
    ) held JOIN hosting_accounts a ON a.id = held.account_id HAVING count(DISTINCT a.customer_id) = 1 AND count(*) = count(a.customer_id)
) h ON true
LEFT JOIN organizations c ON c.id = h.id
ORDER BY u.own, u.name, r.kind;

-- name: GetUnsold :one
SELECT * FROM unsold_domains WHERE registrar_id = @registrar_id AND name = @name;

-- name: RegistrarOfUnsold :one
-- The account of a seller in which a domain is that nobody here has, and that is not the host's own.
SELECT r.* FROM unsold_domains u JOIN registrars r ON r.id = u.registrar_id WHERE u.name = @name AND r.seller_id = @seller_id AND r.disconnected_at IS NULL AND NOT u.own LIMIT 1;

-- name: UnsoldAgain :exec
-- A domain that somebody has given back who brought it along: it is in the host's account as before.
INSERT INTO unsold_domains (registrar_id, name, ends_at, found_at) SELECT d.registrar_id, d.name, d.ends_at, @now::timestamptz FROM domains d
WHERE d.subscription_id = @subscription_id::uuid AND d.registrar_id IS NOT NULL AND d.ends_at IS NOT NULL ON CONFLICT (registrar_id, name) DO NOTHING;

-- name: SetUnsoldOwn :execrows
UPDATE unsold_domains SET own = @own WHERE registrar_id = @registrar_id AND name = @name;

-- name: DropUnsold :exec
DELETE FROM unsold_domains WHERE name = @name;

-- name: InsertGivenDomain :one
-- It is there already, and was theirs before Innkeeper knew of it. If somebody here has it, there is no
-- row.
INSERT INTO domains (name, customer_id, subscription_id, registrar_id, holder, project_id, zone_id, name_servers, brought, state, registered_at, ready_at, ends_at, created_at, began_at, next_at)
VALUES (@name, @customer_id, @subscription_id, @registrar_id, @holder, sqlc.narg('project_id'), sqlc.narg('zone_id'), @name_servers::text[], true, 'active', @registered_at, @now::timestamptz, @ends_at, @now::timestamptz, @now::timestamptz, @now::timestamptz)
ON CONFLICT (name) WHERE state NOT IN ('back', 'lost', 'ended') DO NOTHING RETURNING *;
