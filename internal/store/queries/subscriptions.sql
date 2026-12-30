-- SPDX-License-Identifier: AGPL-3.0-only
-- What customers have, and at which price (ADR-0045).

-- name: ListSubscriptions :many
-- Those that a customer has, the newest first, and then those that ended. A zero ID of a
-- subscription is all.
SELECT sqlc.embed(s), sqlc.embed(p), sqlc.embed(c), coalesce(l.name, '')::text AS plan_name, coalesce(k.name, '')::text AS reseller_plan_name, u.name AS agreed_by_name, coalesce(d.name, '')::text AS domain_name,
    coalesce((SELECT n.name FROM product_prices x JOIN products n ON n.id = x.product_id WHERE x.id = s.becomes_price_id), '')::text AS becomes,
    -- Another price that somebody asks for, or told them of.
    f.state AS offer_state, r.starts_on AS offer_on, n.amount AS offer_amount, n.tax_included AS offer_tax_included,
    a.id AS project_id, a.name AS project_name, a.removed_at AS project_removed_at,
    coalesce(v.code, '')::text AS voucher, coalesce(v.kind, '')::text AS voucher_kind, coalesce(v.percent, 0)::integer AS voucher_percent, coalesce(v.amount, 0)::bigint AS voucher_amount
FROM subscriptions s
JOIN products p ON p.id = s.product_id
JOIN product_prices c ON c.id = s.price_id
LEFT JOIN plans l ON l.id = p.plan_id
LEFT JOIN reseller_plans k ON k.id = p.reseller_plan_id
LEFT JOIN users u ON u.id = s.agreed_by
LEFT JOIN hosting_accounts a ON a.id = s.account_id OR (a.subscription_id = s.id OR a.ended_with = s.id) AND a.removed_at IS NULL
LEFT JOIN price_offers f ON f.subscription_id = s.id AND f.state IN ('asked', 'agreed', 'told')
LEFT JOIN price_changes r ON r.id = f.change_id
LEFT JOIN product_prices n ON n.id = r.to_price_id
LEFT JOIN vouchers v ON v.id = s.voucher_id
LEFT JOIN domains d ON d.subscription_id = s.id
WHERE s.customer_id = @customer_id
    AND (@id::uuid = '00000000-0000-0000-0000-000000000000' OR s.id = @id)
ORDER BY s.ended_at IS NOT NULL, s.ended_at DESC, s.started_at DESC, s.id;

-- name: GetSubscription :one
SELECT * FROM subscriptions WHERE id = @id;

-- name: LockSubscription :one
SELECT * FROM subscriptions WHERE id = @id FOR UPDATE;

-- name: InsertSubscription :one
INSERT INTO subscriptions (customer_id, product_id, price_id, agreed_amount, agreed_by, agreed_at, account_id, started_at, started_by)
VALUES (@customer_id, @product_id, @price_id, @agreed_amount, @agreed_by, @agreed_at, @account_id, @now, @by)
RETURNING *;

-- name: AgreePrice :exec
-- What is agreed takes the place of a voucher, too.
UPDATE subscriptions SET agreed_amount = @agreed_amount, agreed_by = @agreed_by, agreed_at = @agreed_at, voucher_left = CASE WHEN voucher_id IS NOT NULL THEN 0 END WHERE id = @id;

-- name: EndSubscription :exec
UPDATE subscriptions SET ended_at = @now::timestamptz, ended_by = @by WHERE id = @id AND ended_at IS NULL;

-- name: GetPrice :one
SELECT * FROM product_prices WHERE id = @id;

-- name: CurrencyOfCustomer :one
-- In which a customer pays for what they have. No row if they have nothing.
SELECT c.currency FROM subscriptions s JOIN product_prices c ON c.id = s.price_id
WHERE s.customer_id = @customer_id AND s.ended_at IS NULL LIMIT 1;

-- name: CountSubscriptions :many
-- How many customers have a product at each price, and how many had it.
SELECT product_id, price_id, count(*) FILTER (WHERE ended_at IS NULL)::integer AS living, count(*)::integer AS ever
FROM subscriptions WHERE product_id = ANY (@product_ids::uuid[]) GROUP BY product_id, price_id;

-- name: CountSubscriptionsOfCustomer :one
SELECT count(*) FROM subscriptions WHERE customer_id = @customer_id AND ended_at IS NULL;

-- name: ProjectOfSubscription :one
SELECT * FROM hosting_accounts WHERE subscription_id = @subscription_id::uuid AND removed_at IS NULL;

-- name: SetSubscriptionOfProject :exec
UPDATE hosting_accounts SET subscription_id = sqlc.narg('subscription_id'), ended_with = NULL, updated_at = @now WHERE id = @id;

-- name: LeaveLostSubscription :exec
-- A project that comes back finds its place taken, or ended.
UPDATE hosting_accounts a SET subscription_id = NULL
WHERE a.id = @id AND (
    EXISTS (SELECT 1 FROM subscriptions s WHERE s.id = a.subscription_id AND s.ended_at IS NOT NULL)
    OR EXISTS (SELECT 1 FROM hosting_accounts o WHERE o.subscription_id = a.subscription_id AND o.id <> a.id AND o.removed_at IS NULL));

-- name: ProductsOfProject :many
-- What a customer has that is about one project: its hosting first, then its extras.
SELECT p.name FROM subscriptions s JOIN products p ON p.id = s.product_id
LEFT JOIN hosting_accounts a ON a.id = @account_id
WHERE s.ended_at IS NULL AND (s.account_id = @account_id OR s.id = a.subscription_id)
ORDER BY s.account_id IS NOT NULL, lower(p.name);

-- name: ExtrasOfProjects :many
-- How much more projects have than their plans say, and by which products.
SELECT s.account_id::uuid AS account_id, e.kind, sum(e.more)::bigint AS more
FROM subscriptions s JOIN product_extras e ON e.product_id = s.product_id
WHERE s.ended_at IS NULL AND s.account_id = ANY (@account_ids::uuid[])
GROUP BY s.account_id, e.kind;

-- name: LockProjectsWithProduct :many
-- Those that have more by an extra, in one order for everybody.
SELECT * FROM hosting_accounts WHERE id IN (SELECT s.account_id FROM subscriptions s WHERE s.product_id = @product_id AND s.ended_at IS NULL)
ORDER BY id FOR UPDATE;

-- name: ListProductPlaces :many
-- A customer's places that come with products, and the project in each.
SELECT s.id, s.started_at,
    -- As they know it.
    coalesce((SELECT w.name FROM product_words w JOIN buyers b ON b.language = w.language WHERE w.product_id = p.id AND b.customer_id = s.customer_id), p.name)::text AS product_name,
    sqlc.embed(l), a.id AS project_id, a.name AS project_name
FROM subscriptions s
JOIN products p ON p.id = s.product_id
JOIN plans l ON l.id = p.plan_id
LEFT JOIN hosting_accounts a ON a.subscription_id = s.id AND a.removed_at IS NULL
WHERE s.customer_id = @customer_id AND s.ended_at IS NULL
ORDER BY s.started_at, s.id;

-- name: BringSubscription :one
-- What a customer had elsewhere goes on here: since when it was theirs, and up to which day it is billed.
INSERT INTO subscriptions (customer_id, product_id, price_id, agreed_amount, agreed_by, agreed_at, started_at, started_by, billed_to, anchor, fresh,
    ends_on, ending_at, ending_by, ending_how, reminded_for, reminded_at, called)
VALUES (@customer_id, @product_id, @price_id, @agreed_amount, @agreed_by, @agreed_at, @started_at, @by, @billed_to, @anchor, @fresh,
    @ends_on, @ending_at, @ending_by, @ending_how, @reminded_for, @reminded_at, @called)
RETURNING *;

-- name: PriceLike :one
-- A price of a product with these terms: the one that is offered, or the last one that was. A fee at the beginning only matters
-- for what is paid once.
SELECT * FROM product_prices WHERE product_id = @product_id AND currency = @currency AND period = @period AND tax_included = @tax_included AND (setup = 0 OR @period <> 'once')
ORDER BY ended_at IS NOT NULL, setup > 0, created_at DESC, id LIMIT 1;
