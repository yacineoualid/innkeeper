-- SPDX-License-Identifier: AGPL-3.0-only
-- Another price for those who have a product, and reminders (ADR-0048).

-- name: InsertPriceChange :one
INSERT INTO price_changes (from_price_id, to_price_id, starts_on, created_at, created_by) VALUES (@from_price_id, @to_price_id, @starts_on, @now, @by) RETURNING *;

-- name: SubscriptionsAtPrice :many
-- Those that go on at a price, by customer.
SELECT s.id, s.customer_id FROM subscriptions s WHERE s.price_id = @price_id AND s.ended_at IS NULL ORDER BY s.customer_id, s.id;

-- name: InsertPriceOffer :exec
INSERT INTO price_offers (change_id, subscription_id, state) VALUES (@change_id, @subscription_id, @state);

-- name: OpenPriceOffer :one
-- The one that a customer has for something, if there is one.
SELECT sqlc.embed(o), sqlc.embed(c) FROM price_offers o JOIN price_changes c ON c.id = o.change_id
WHERE o.subscription_id = @subscription_id AND o.state IN ('asked', 'agreed', 'told');

-- name: AnswerPriceOffer :exec
UPDATE price_offers SET state = @state, answered_at = @now::timestamptz, answered_by = @by WHERE change_id = @change_id AND subscription_id = @subscription_id;

-- name: ApplyPriceOffer :exec
-- What was billed at the new price has it from now on.
WITH o AS (
    UPDATE price_offers SET state = 'applied' WHERE price_offers.subscription_id = @subscription_id::uuid AND state IN ('agreed', 'told') RETURNING change_id, subscription_id)
UPDATE subscriptions s SET price_id = c.to_price_id FROM o JOIN price_changes c ON c.id = o.change_id WHERE s.id = o.subscription_id;

-- name: DropPriceOffer :exec
UPDATE price_offers SET state = 'dropped' WHERE subscription_id = @subscription_id AND state IN ('asked', 'agreed', 'told');

-- name: StopPriceChange :execrows
UPDATE price_changes SET stopped_at = @now::timestamptz WHERE id = @id AND stopped_at IS NULL;

-- name: DropPriceOffers :execrows
UPDATE price_offers SET state = 'dropped' WHERE change_id = @change_id AND state IN ('asked', 'agreed', 'told', 'declined');

-- name: ListPriceChanges :many
SELECT sqlc.embed(c), sqlc.embed(f), sqlc.embed(t), p.name AS product_name,
    count(o.*) FILTER (WHERE o.state = 'asked')::integer AS asked, count(o.*) FILTER (WHERE o.state = 'agreed')::integer AS agreed,
    count(o.*) FILTER (WHERE o.state = 'declined')::integer AS declined, count(o.*) FILTER (WHERE o.state = 'told')::integer AS told,
    count(o.*) FILTER (WHERE o.state = 'applied')::integer AS applied
FROM price_changes c JOIN product_prices f ON f.id = c.from_price_id JOIN product_prices t ON t.id = c.to_price_id JOIN products p ON p.id = t.product_id
LEFT JOIN price_offers o ON o.change_id = c.id AND EXISTS (SELECT 1 FROM subscriptions s WHERE s.id = o.subscription_id AND s.ended_at IS NULL)
WHERE p.seller_id = @seller_id
GROUP BY c.id, f.id, t.id, p.name ORDER BY c.created_at DESC, c.id LIMIT 50;

-- name: WhoDidNotAgree :many
-- Those who said no to a change, or nothing yet.
SELECT o.change_id, o.state, s.id AS subscription_id, g.id AS customer_id, g.name AS customer_name
FROM price_offers o JOIN subscriptions s ON s.id = o.subscription_id JOIN organizations g ON g.id = s.customer_id
WHERE o.change_id = ANY (@change_ids::uuid[]) AND o.state IN ('asked', 'declined') AND s.ended_at IS NULL
ORDER BY o.state DESC, g.name, s.id LIMIT 500;

-- name: SaveReminders :exec
INSERT INTO billing_settings (seller_id, due_days, footer, remind_days, remind_short, updated_at) VALUES (@seller_id, @due_days, '', @remind_days, @remind_short, @now)
ON CONFLICT (seller_id) DO UPDATE SET remind_days = @remind_days, remind_short = @remind_short, updated_at = @now;

-- name: CustomersToRemind :many
-- Those with something long that renews soon, and those of whose shorter things nobody
-- reminded them for half a year. A domain is billed by the day of its registrar,
-- and its customer hears of it before that.
SELECT DISTINCT s.customer_id FROM subscriptions s JOIN product_prices c ON c.id = s.price_id JOIN products p ON p.id = s.product_id LEFT JOIN domains d ON d.subscription_id = s.id
WHERE p.seller_id = @seller_id AND s.ended_at IS NULL AND s.ends_on IS NULL AND s.billed_to IS NOT NULL AND NOT s.fresh AND (
    c.period NOT IN ('once', 'month', 'quarter') AND (s.billed_to < @soon::date
            OR least((d.ends_at AT TIME ZONE 'UTC')::date, s.billed_to + 1) <= @domains_soon::date AND s.billed_to < (d.ends_at AT TIME ZONE 'UTC')::date + 60)
        AND (s.reminded_for IS NULL OR s.reminded_for <= s.billed_to)
    OR c.period IN ('month', 'quarter') AND @short::boolean AND coalesce(s.reminded_at, s.contract_since, s.started_at) < @long_ago::timestamptz)
ORDER BY s.customer_id;

-- name: Reminded :exec
UPDATE subscriptions SET reminded_for = @reminded_for, reminded_at = @now::timestamptz WHERE id = @id;
