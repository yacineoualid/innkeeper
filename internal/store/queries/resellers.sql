-- SPDX-License-Identifier: AGPL-3.0-only
-- Resellers: customers who have customers (ADR-0068).

-- name: GetReseller :one
-- brand_id is that of their customers: their own, or else the one by which they know the host themselves.
SELECT r.organization_id, r.since, o.name, o.brand_id AS own_brand_id,
    coalesce((SELECT b.id FROM brands b WHERE b.reseller_id = r.organization_id AND b.removed_at IS NULL), o.brand_id)::uuid AS brand_id
FROM resellers r JOIN organizations o ON o.id = r.organization_id WHERE r.organization_id = @id;

-- name: LockReseller :one
-- One that stays a reseller until the end of the transaction. Locks no more than that: many can get
-- customers at the same time.
SELECT r.organization_id, r.since, o.name, o.brand_id AS own_brand_id,
    coalesce((SELECT b.id FROM brands b WHERE b.reseller_id = r.organization_id AND b.removed_at IS NULL), o.brand_id)::uuid AS brand_id
FROM resellers r JOIN organizations o ON o.id = r.organization_id WHERE r.organization_id = @id FOR SHARE OF r;

-- name: LockResellerToEnd :one
SELECT r.organization_id, r.since, o.name FROM resellers r JOIN organizations o ON o.id = r.organization_id WHERE r.organization_id = @id FOR UPDATE OF r;

-- name: CustomerSoldElsewhere :one
-- A project of a customer's that a program of the host's sells, such as WHMCS; empty if there is none.
SELECT coalesce((SELECT a.name FROM elsewhere_services e JOIN hosting_accounts a ON a.id = e.project_id WHERE a.customer_id = @customer_id::uuid ORDER BY a.name LIMIT 1), '')::text;

-- name: ProjectToGive :one
-- A project, and what a customer who is made for it is called.
SELECT a.id, a.name, a.customer_id, coalesce((SELECT d.name FROM site_domains d JOIN sites s ON s.id = d.site_id
    WHERE s.account_id = a.id AND s.removed_at IS NULL AND d.is_primary ORDER BY s.created_at, s.id LIMIT 1), a.name)::text AS called
FROM hosting_accounts a WHERE a.id = @id AND a.removed_at IS NULL FOR UPDATE OF a;

-- name: FreeCustomerName :one
-- The name for a customer of a reseller's, with a number if somebody has it already.
SELECT n.name::text FROM (SELECT @name::text AS name, 1 AS i UNION ALL SELECT @name::text || ' (' || i || ')', i FROM generate_series(2, 1000) i) n
WHERE NOT EXISTS (SELECT 1 FROM organizations o WHERE o.kind = 'customer' AND o.reseller_id = @reseller_id::uuid AND lower(o.name) = lower(n.name))
ORDER BY n.i LIMIT 1;

-- name: ListResellers :many
SELECT r.organization_id FROM resellers r JOIN organizations o ON o.id = r.organization_id
ORDER BY lower(o.name), o.id;

-- name: InsertReseller :exec
INSERT INTO resellers (organization_id, plan_id, since) VALUES (@id, @plan_id::uuid, @now);

-- name: SetPlanOfReseller :exec
UPDATE resellers SET plan_id = @plan_id::uuid WHERE organization_id = @id;

-- name: LockResellerToCount :one
-- One who gets no more customers and projects until the end of the transaction.
SELECT organization_id FROM resellers WHERE organization_id = @id FOR UPDATE;

-- name: NumbersOfReseller :one
-- What a reseller has, and what they may have. Of a project that has no limit on its disk space,
-- nothing is promised. What waits is sold already, and has no project yet: the place that comes with a product,
-- and an order that is paid and not accepted.
WITH waits AS (
    SELECT s.id, false AS newcomer, (SELECT l.most FROM plan_limits l WHERE l.plan_id = p.plan_id AND l.kind = 'disk_space') AS disk
    FROM subscriptions s JOIN organizations c ON c.id = s.customer_id JOIN products p ON p.id = s.product_id
    WHERE c.reseller_id = @id AND s.ended_at IS NULL AND p.plan_id IS NOT NULL
        AND NOT EXISTS (SELECT 1 FROM hosting_accounts a WHERE a.subscription_id = s.id AND a.removed_at IS NULL)
    UNION ALL
    SELECT x.id, NOT EXISTS (SELECT 1 FROM organizations c WHERE c.id = x.customer_id), (SELECT l.most FROM plan_limits l WHERE l.plan_id = p.plan_id AND l.kind = 'disk_space')
    FROM orders x JOIN sellers f ON f.id = x.seller_id JOIN products p ON p.id = x.product_id
    WHERE f.reseller_id = @id AND x.state IN ('moving', 'review') AND p.plan_id IS NOT NULL
)
SELECT r.since, r.plan_id, sqlc.embed(o),
    (SELECT count(*) FROM organizations c WHERE c.reseller_id = o.id) AS customers,
    (SELECT count(*) FROM hosting_accounts a JOIN organizations c ON c.id = a.customer_id WHERE c.reseller_id = o.id AND a.removed_at IS NULL) AS projects,
    coalesce((SELECT sum(a.disk_bytes) FROM hosting_accounts a JOIN organizations c ON c.id = a.customer_id WHERE c.reseller_id = o.id AND a.removed_at IS NULL), 0)::bigint AS promised,
    (SELECT count(*) FROM hosting_accounts a JOIN organizations c ON c.id = a.customer_id WHERE c.reseller_id = o.id AND a.removed_at IS NULL AND a.disk_bytes = 0) AS endless,
    coalesce((SELECT sum(m.disk_used) FROM hosting_accounts a JOIN organizations c ON c.id = a.customer_id
        CROSS JOIN LATERAL (SELECT s.disk_used FROM project_samples s WHERE s.account_id = a.id AND s.minutes = 1 ORDER BY s.at DESC LIMIT 1) m
        WHERE c.reseller_id = o.id AND a.removed_at IS NULL AND m.disk_used > 0), 0)::bigint AS used,
    (SELECT count(*) FROM sites t JOIN hosting_accounts a ON a.id = t.account_id JOIN organizations c ON c.id = a.customer_id
        WHERE c.reseller_id = o.id AND a.removed_at IS NULL AND a.suspended_at IS NULL AND t.removed_at IS NULL) AS sites,
    (SELECT count(*) FROM suspensions u JOIN hosting_accounts a ON a.id = u.account_id JOIN organizations c ON c.id = a.customer_id
        WHERE c.reseller_id = o.id AND a.removed_at IS NULL AND u.kind = 'above') AS above,
    (SELECT count(*) FROM waits) AS waiting, (SELECT count(*) FROM waits WHERE newcomer) AS waiting_customers,
    coalesce((SELECT sum(w.disk) FROM waits w), 0)::bigint AS waiting_bytes, (SELECT count(*) FROM waits w WHERE coalesce(w.disk, 0) = 0) AS waiting_endless,
    EXISTS (SELECT 1 FROM reseller_stops x WHERE x.reseller_id = o.id)::boolean AS stopped
FROM resellers r JOIN organizations o ON o.id = r.organization_id WHERE r.organization_id = @id;

-- name: ListResellerPlans :many
-- One, or with a zero ID all.
SELECT sqlc.embed(p), l.name AS largest_name, (SELECT count(*) FROM resellers r WHERE r.plan_id = p.id)::integer AS resellers
FROM reseller_plans p JOIN plans l ON l.id = p.largest_id
WHERE @id::uuid = '00000000-0000-0000-0000-000000000000' OR p.id = @id
ORDER BY lower(p.name);

-- name: LockResellerPlan :one
SELECT * FROM reseller_plans WHERE id = @id FOR UPDATE;

-- name: KeepResellerPlan :one
-- One that stays as it is until the end of the transaction. Whoever holds a customer besides, holds them first.
SELECT * FROM reseller_plans WHERE id = @id FOR SHARE;

-- name: InsertResellerPlan :one
INSERT INTO reseller_plans (name, description, most_customers, most_projects, disk_bytes, promise_more, largest_id, own_brand, sells, created_at, updated_at)
VALUES (@name, @description, sqlc.narg('most_customers'), sqlc.narg('most_projects'), sqlc.narg('disk_bytes'), @promise_more, @largest_id, @own_brand, @sells, @now, @now)
RETURNING id;

-- name: UpdateResellerPlan :exec
UPDATE reseller_plans SET name = @name, description = @description, most_customers = sqlc.narg('most_customers'), most_projects = sqlc.narg('most_projects'),
    disk_bytes = sqlc.narg('disk_bytes'), promise_more = @promise_more, largest_id = @largest_id, own_brand = @own_brand, sells = @sells, updated_at = @now
WHERE id = @id;

-- name: DeleteResellerPlan :exec
DELETE FROM reseller_plans WHERE id = @id;

-- name: ResellerPlansWithLargest :many
SELECT name FROM reseller_plans WHERE largest_id = @plan_id ORDER BY lower(name);

-- name: LeaveBrandToHost :exec
-- That of a reseller who is none any more. The first firm of the host sells there from now on, if it opens a shop.
UPDATE brands SET reseller_id = NULL, seller_id = (SELECT b.seller_id FROM brands b WHERE b.host IS NULL), updated_at = @now WHERE reseller_id = @id::uuid;

-- name: SellsToSomebody :one
-- Whether somebody is ordering from a reseller, who becomes their customer once the money is here.
SELECT EXISTS (SELECT 1 FROM orders o JOIN sellers s ON s.id = o.seller_id WHERE s.reseller_id = @id::uuid AND o.state IN ('open', 'moving', 'review', 'waiting'))::boolean;

-- name: DeleteReseller :execrows
DELETE FROM resellers WHERE organization_id = @id;

-- name: FirmOfReseller :one
-- The firm as which a reseller sells here, and whether its shop is open; none for one who does not.
SELECT s.id, coalesce(nullif(s.trade_name, ''), s.legal_name)::text AS name, coalesce((SELECT o.open FROM shop_settings o WHERE o.seller_id = s.id), false)::boolean AS shop_open
FROM sellers s WHERE s.reseller_id = @reseller_id::uuid;

-- name: CustomersOfReseller :one
SELECT count(*) FROM organizations WHERE reseller_id = @id::uuid;

-- name: LockCustomersOf :many
-- Those of a reseller, locked in the order of their names.
SELECT * FROM organizations WHERE reseller_id = @reseller_id::uuid ORDER BY lower(name), id FOR UPDATE;

-- name: SetResellerOfCustomer :exec
UPDATE organizations SET reseller_id = sqlc.narg('reseller_id') WHERE id = @id;

-- name: PeopleOfReseller :many
-- Who works there, and as what.
SELECT u.id, u.name, m.role FROM memberships m JOIN users u ON u.id = m.user_id WHERE m.organization_id = @reseller_id AND u.disabled_at IS NULL ORDER BY u.name, u.id;

-- name: StopReseller :exec
INSERT INTO reseller_stops (reseller_id, kind, at, by, reason) VALUES (@reseller_id, @kind, @now, sqlc.narg('by'), @reason)
ON CONFLICT (reseller_id, kind) DO UPDATE SET reason = excluded.reason, by = excluded.by;

-- name: LetResellerGoOn :execrows
DELETE FROM reseller_stops WHERE reseller_id = @reseller_id AND kind = @kind;

-- name: ListResellerStops :many
SELECT s.kind, s.at, s.reason, COALESCE(u.name, '')::text AS by_name FROM reseller_stops s LEFT JOIN users u ON u.id = s.by
WHERE s.reseller_id = @reseller_id ORDER BY array_position(ARRAY['staff', 'fraud', 'unpaid', 'ended'], s.kind);

-- name: ProjectsBelow :many
-- The projects of a reseller's customers: with stopped those that stand still because of the reseller, and
-- otherwise all others.
SELECT a.id FROM hosting_accounts a JOIN organizations c ON c.id = a.customer_id
WHERE c.reseller_id = @reseller_id::uuid AND a.removed_at IS NULL
    AND EXISTS (SELECT 1 FROM suspensions s WHERE s.account_id = a.id AND s.kind = 'above') = @stopped::boolean ORDER BY a.id;

-- name: ResellerHasProduct :one
-- Whether somebody is a reseller by a product that has not ended.
SELECT EXISTS (SELECT 1 FROM resellers r JOIN subscriptions s ON s.id = r.subscription_id WHERE r.organization_id = @id AND s.ended_at IS NULL)::boolean;

-- name: ProductOfReseller :one
SELECT subscription_id FROM resellers WHERE organization_id = @id;

-- name: SetProductOfReseller :exec
UPDATE resellers SET subscription_id = sqlc.narg('subscription_id') WHERE organization_id = @id;

-- name: ResellerHasBrand :one
-- Whether a reseller's customers know them by a name of their own.
SELECT EXISTS (SELECT 1 FROM brands WHERE reseller_id = @id::uuid AND removed_at IS NULL)::boolean;

-- name: ProductsWithResellerPlan :one
SELECT count(*) FROM products WHERE reseller_plan_id = @plan_id;
