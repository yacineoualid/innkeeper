-- SPDX-License-Identifier: AGPL-3.0-only
-- Another plan or period (ADR-0048).

-- name: InsertFollower :one
-- What comes in the place of something else, at the price of the list.
INSERT INTO subscriptions (customer_id, product_id, price_id, account_id, started_at, started_by, follows_id, contract_since, billed_to, anchor, fresh, coterm_to)
SELECT s.customer_id, @product_id, @price_id, s.account_id, @now, @by, s.id, coalesce(s.contract_since, s.started_at), @billed_to, @anchor, @fresh, @coterm_to
FROM subscriptions s WHERE s.id = @follows_id::uuid
RETURNING *;

-- name: PricesToChangeTo :many
-- What of a kind a seller offers in a currency, or of one product: the cheapest first.
SELECT sqlc.embed(c), sqlc.embed(p), coalesce(l.name, '')::text AS plan_name
FROM product_prices c JOIN products p ON p.id = c.product_id LEFT JOIN plans l ON l.id = p.plan_id
WHERE p.seller_id = @seller_id AND c.ended_at IS NULL AND c.currency = @currency AND c.period <> 'once' AND p.kind = @kind AND p.shelf = ANY (@shelves::text[])
    AND (sqlc.narg('product_id')::uuid IS NULL OR p.id = sqlc.narg('product_id'))
ORDER BY c.amount, lower(p.name), c.id;

-- name: GetPriceOfProduct :one
SELECT sqlc.embed(c), sqlc.embed(p) FROM product_prices c JOIN products p ON p.id = c.product_id WHERE c.id = @id;
