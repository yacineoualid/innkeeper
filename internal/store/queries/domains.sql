-- SPDX-License-Identifier: AGPL-3.0-only
-- Domains that customers ordered (ADR-0053).

-- name: EndingsOnSale :many
-- What somebody can order now, in the order in which they see it. Those of an account for trying
-- out are for the staff.
SELECT sqlc.embed(e), sqlc.embed(p), sqlc.embed(r) FROM domain_endings e JOIN products p ON p.id = e.product_id JOIN registrars r ON r.id = e.registrar_id
WHERE p.shelf = 'on_sale' AND e.cannot = '' AND r.disconnected_at IS NULL AND r.problem = '' AND (NOT r.trial OR @staff::boolean)
ORDER BY e.place, e.name;

-- name: InsertOrderDomain :exec
-- If the same order is sent again before it is accepted, what was entered last counts.
INSERT INTO order_domains (order_id, name, price_id, registrar_id, holder, project_id, site_id, name_servers, voucher)
VALUES (@order_id, @name, @price_id, @registrar_id, @holder, sqlc.narg('project_id'), sqlc.narg('site_id'), @name_servers::text[], @voucher)
ON CONFLICT (order_id) DO UPDATE SET holder = @holder, project_id = sqlc.narg('project_id'), site_id = sqlc.narg('site_id'), name_servers = @name_servers::text[];

-- name: GetOrderDomain :one
SELECT * FROM order_domains WHERE order_id = @order_id;

-- name: OrderVoucherForDomain :one
-- Whether the voucher of an order is for the domain, and not for the hosting that goes with it.
SELECT EXISTS (SELECT 1 FROM order_domains WHERE order_id = @order_id AND voucher)::boolean;

-- name: InsertDomain :one
-- One that goes to a site which is yet to be made waits for that. If somebody here has the name
-- already, there is no row.
INSERT INTO domains (name, customer_id, subscription_id, order_id, registrar_id, holder, project_id, site_id, name_servers, created_at, began_at, next_at)
SELECT o.name, @customer_id, @subscription_id, o.order_id, o.registrar_id, o.holder, o.project_id, o.site_id, o.name_servers, @now::timestamptz, @now::timestamptz,
    CASE WHEN o.project_id IS NOT NULL OR o.name_servers <> '{}' THEN @now::timestamptz END
FROM order_domains o WHERE o.order_id = @order_id
ON CONFLICT (name) WHERE state NOT IN ('back', 'lost', 'ended') DO NOTHING RETURNING *;

-- name: InsertDomainBack :one
-- Somebody here was faster, and this one is paid already. Its money goes back at its turn.
INSERT INTO domains (name, customer_id, subscription_id, order_id, registrar_id, holder, project_id, site_id, name_servers, state, created_at, began_at, next_at)
SELECT o.name, @customer_id, @subscription_id, o.order_id, o.registrar_id, o.holder, o.project_id, o.site_id, o.name_servers, 'back', @now::timestamptz, @now::timestamptz, @next_at::timestamptz
FROM order_domains o WHERE o.order_id = @order_id RETURNING *;

-- name: PlaceDomain :execrows
-- The site to which it is to lead is there.
UPDATE domains SET project_id = @project_id, site_id = @site_id, began_at = @now::timestamptz, next_at = @now::timestamptz,
    move_at = CASE WHEN @moves::boolean THEN @now::timestamptz END
WHERE order_id = @order_id::uuid AND state = 'ordered' AND project_id IS NULL AND name_servers = '{}';

-- name: DomainWithoutPlace :execrows
-- The site to which it was to lead is not made any more. Its turn comes, and it finds no place.
UPDATE domains SET state = 'back', next_at = @now::timestamptz WHERE order_id = @order_id::uuid AND state = 'ordered' AND project_id IS NULL AND name_servers = '{}';

-- name: LapseDomainOfOrder :one
-- Nobody paid the order, so nobody asked for its domain. Its contract ends with the order.
UPDATE domains SET state = 'lost', ended_at = @now::timestamptz, problem = '', stuck = false, next_at = NULL
WHERE order_id = @order_id::uuid AND state IN ('ordered', 'back') AND asked_at IS NULL RETURNING subscription_id;

-- name: GetDomain :one
SELECT * FROM domains WHERE id = @id;

-- name: LockDomain :one
SELECT * FROM domains WHERE id = @id FOR UPDATE;

-- name: DomainOfOrder :one
SELECT * FROM domains WHERE order_id = @order_id::uuid;

-- name: LivingDomain :one
-- Whether somebody has it here.
SELECT * FROM domains WHERE name = @name AND state NOT IN ('back', 'lost', 'ended');

-- name: LastHolder :one
SELECT holder FROM domains WHERE customer_id = $1 ORDER BY created_at DESC LIMIT 1;

-- name: DomainsToTend :many
SELECT id FROM domains WHERE next_at <= @now::timestamptz ORDER BY next_at, id LIMIT 100;

-- name: NextDomain :one
SELECT soon.at::timestamptz FROM (
    SELECT next_at AS at FROM domains WHERE next_at IS NOT NULL
    UNION ALL SELECT move_at FROM domains WHERE move_at IS NOT NULL AND state = 'active' AND ready_at IS NOT NULL
) soon ORDER BY 1 LIMIT 1;

-- name: UnpaidDomains :one
-- How many domains a customer has whose first bill is not paid, and for which no money is on its
-- way.
SELECT count(*) FROM domains d JOIN orders o ON o.id = d.order_id
WHERE d.customer_id = @customer_id AND d.state NOT IN ('back', 'lost', 'ended')
    AND (SELECT coalesce(sum(l.amount), 0) FROM ledger_entries l WHERE l.invoice_id = o.invoice_id AND l.account = 'receivable') > 0
    AND NOT EXISTS (SELECT 1 FROM payment_attempts a WHERE a.invoice_id = o.invoice_id AND a.state IN ('new', 'asked', 'moving'));

-- name: DomainHasZone :exec
UPDATE domains SET zone_id = @zone_id, made_zone = @made, key_state = @key_state WHERE id = @id;

-- name: DomainAsked :exec
UPDATE domains SET state = 'asked', asked_at = coalesce(asked_at, @now::timestamptz), problem = '', stuck = false, next_at = @next_at::timestamptz WHERE id = @id;

-- name: DomainsToMoveTo :many
-- Those to which a new WordPress is to move.
SELECT * FROM domains WHERE move_at <= @now::timestamptz AND state = 'active' AND ready_at IS NOT NULL ORDER BY move_at, id LIMIT 100;

-- name: MoveToDomainAt :exec
-- NULL once there is nothing left to move.
UPDATE domains SET move_at = sqlc.narg('move_at') WHERE id = @id;

-- name: DomainWaits :exec
-- What keeps it, and when to go on.
UPDATE domains SET state = @state, problem = @problem, stuck = @stuck, next_at = sqlc.narg('next_at') WHERE id = @id;

-- name: DomainTold :exec
UPDATE domains SET told_at = @now::timestamptz WHERE id = @id;

-- name: DomainRegistered :exec
UPDATE domains SET state = 'active', registered_at = @now::timestamptz, problem = '', stuck = false, told_at = NULL, next_at = @now::timestamptz WHERE id = @id;

-- name: DomainLooked :exec
-- What the registrar says of it.
UPDATE domains SET ends_at = sqlc.narg('ends_at'), locked = @locked, proof = @proof, proof_by = sqlc.narg('proof_by'), holder_email = @holder_email, looked_at = @now::timestamptz WHERE id = @id;

-- name: DomainReady :exec
UPDATE domains SET ready_at = @now::timestamptz, left_out = @left_out WHERE id = @id;

-- name: SetDomainKey :exec
UPDATE domains SET key_state = @key_state WHERE id = @id;

-- name: DomainOver :exec
-- It was not to be had, or its contract ended before.
UPDATE domains SET state = @state, ended_at = @now::timestamptz, problem = '', stuck = false, next_at = NULL WHERE id = @id;

-- name: RetryDomain :execrows
UPDATE domains SET problem = '', stuck = false, told_at = NULL, next_at = @now::timestamptz WHERE id = @id AND state NOT IN ('lost', 'ended') AND next_at IS NOT NULL;

-- name: ListDomains :many
SELECT sqlc.embed(d), o.name AS customer_name, coalesce(a.name, '')::text AS project_name, r.kind AS registrar_kind, r.trial
FROM domains d JOIN organizations o ON o.id = d.customer_id JOIN registrars r ON r.id = d.registrar_id LEFT JOIN hosting_accounts a ON a.id = d.project_id
WHERE d.state NOT IN ('lost', 'ended') OR d.ended_at > @since::timestamptz
ORDER BY NOT d.stuck, d.state NOT IN ('ordered', 'asked', 'back'), d.state IN ('lost', 'ended'), d.name, d.created_at LIMIT 1000;
