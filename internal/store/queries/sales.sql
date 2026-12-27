-- SPDX-License-Identifier: AGPL-3.0-only
-- Who sells, what, and at which prices (ADR-0045).

-- name: GetSeller :one
-- There is one for now.
SELECT * FROM sellers ORDER BY created_at, id LIMIT 1;

-- name: LockSeller :one
SELECT * FROM sellers WHERE id = @id FOR UPDATE;

-- name: InsertSeller :one
INSERT INTO sellers (legal_name, trade_name, address_lines, postcode, city, region, country, email, phone, tax_number, registration,
    bank_holder, bank_number, bank_code, bank_name, currency, created_at, updated_at)
VALUES (@legal_name, @trade_name, @address_lines, @postcode, @city, @region, @country, @email, @phone, @tax_number, @registration,
    @bank_holder, @bank_number, @bank_code, @bank_name, @currency, @now, @now)
RETURNING *;

-- name: UpdateSeller :one
UPDATE sellers SET legal_name = @legal_name, trade_name = @trade_name, address_lines = @address_lines, postcode = @postcode, city = @city,
    region = @region, country = @country, email = @email, phone = @phone, tax_number = @tax_number, registration = @registration,
    bank_holder = @bank_holder, bank_number = @bank_number, bank_code = @bank_code, bank_name = @bank_name, currency = @currency,
    updated_at = @now
WHERE id = @id
RETURNING *;

-- name: ListProducts :many
-- Those on sale first. A zero ID is all.
SELECT sqlc.embed(p), coalesce(l.name, '')::text AS plan_name
FROM products p LEFT JOIN plans l ON l.id = p.plan_id
WHERE @id::uuid = '00000000-0000-0000-0000-000000000000' OR p.id = @id
ORDER BY array_position(ARRAY['on_sale', 'on_request', 'preparing', 'retired'], p.shelf), lower(p.name);

-- name: LockProduct :one
SELECT * FROM products WHERE id = @id FOR UPDATE;

-- name: InsertProduct :one
INSERT INTO products (kind, name, description, language, shelf, plan_id, by_hand, created_at, updated_at)
VALUES (@kind, @name, @description, @language, @shelf, @plan_id, @by_hand, @now, @now)
RETURNING *;

-- name: UpdateProduct :exec
UPDATE products SET name = @name, description = @description, shelf = @shelf, plan_id = @plan_id, by_hand = @by_hand, updated_at = @now WHERE id = @id;

-- name: DeleteProduct :exec
DELETE FROM products WHERE id = @id;

-- name: NamesOfProductsWithPlan :many
SELECT name FROM products WHERE plan_id = @plan_id ORDER BY lower(name);

-- name: ListProductExtras :many
SELECT * FROM product_extras WHERE product_id = ANY (@product_ids::uuid[]);

-- name: DeleteProductExtras :exec
DELETE FROM product_extras WHERE product_id = @product_id;

-- name: InsertProductExtra :exec
INSERT INTO product_extras (product_id, kind, more) VALUES (@product_id, @kind, @more);

-- name: ListOfferedPrices :many
SELECT * FROM product_prices WHERE product_id = ANY (@product_ids::uuid[]) AND ended_at IS NULL
ORDER BY currency, array_position(ARRAY['once', 'month', 'quarter', 'half_year', 'year', 'two_years', 'three_years'], period);

-- name: ListAllPrices :many
SELECT * FROM product_prices WHERE product_id = @product_id
ORDER BY created_at DESC, currency, array_position(ARRAY['once', 'month', 'quarter', 'half_year', 'year', 'two_years', 'three_years'], period);

-- name: InsertPrice :exec
INSERT INTO product_prices (product_id, currency, period, amount, setup, tax_included, created_at)
VALUES (@product_id, @currency, @period, @amount, @setup, @tax_included, @now);

-- name: EndPrice :exec
UPDATE product_prices SET ended_at = @now::timestamptz WHERE id = @id AND ended_at IS NULL;

-- name: ListProductWords :many
SELECT * FROM product_words WHERE product_id = ANY (@product_ids::uuid[]) ORDER BY product_id, language;

-- name: ProductWordsIn :many
-- What products are called and say in a language, if they were not described in it first.
SELECT * FROM product_words WHERE language = @language;

-- name: DeleteProductWords :exec
DELETE FROM product_words WHERE product_id = @product_id;

-- name: InsertProductWords :exec
INSERT INTO product_words (product_id, language, name, description) VALUES (@product_id, @language, @name, @description);
