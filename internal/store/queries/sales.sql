-- SPDX-License-Identifier: AGPL-3.0-only
-- Who sells, what, and at which prices (ADR-0045).

-- name: GetSellerByID :one
SELECT * FROM sellers WHERE id = @id;

-- name: SellerOfBrand :one
SELECT s.* FROM brands b JOIN sellers s ON s.id = b.seller_id WHERE b.id = @brand_id;

-- name: SellerOfCustomer :one
-- Whom a customer buys from: that is up to their brand.
SELECT s.* FROM organizations o JOIN brands b ON b.id = o.brand_id JOIN sellers s ON s.id = b.seller_id WHERE o.id = @customer_id;

-- name: BrandForBill :one
-- The brand under which a firm writes to a customer: the one by which they know it, or if they buy from another
-- firm by now, one at which it sells. The first one if there is none any more.
SELECT coalesce((SELECT b.id FROM brands b JOIN organizations o ON o.brand_id = b.id WHERE o.id = @customer_id::uuid AND b.seller_id = @seller_id),
    (SELECT b.id FROM brands b WHERE b.seller_id = @seller_id AND b.removed_at IS NULL ORDER BY b.host IS NOT NULL, b.created_at, b.id LIMIT 1),
    (SELECT b.id FROM brands b WHERE b.host IS NULL))::uuid AS brand_id;

-- name: ListSellers :many
-- All of whom somebody has said who they are, those of resellers among them, the first one first.
SELECT * FROM sellers WHERE legal_name <> '' ORDER BY created_at, id;

-- name: HostSellers :many
-- The same without those of resellers.
SELECT * FROM sellers WHERE legal_name <> '' AND reseller_id IS NULL ORDER BY created_at, id;

-- name: HostSellerNames :many
-- The firms of the host, with the first one also if nobody has said who that is.
SELECT s.id, coalesce(nullif(s.trade_name, ''), s.legal_name)::text AS name FROM sellers s WHERE s.reseller_id IS NULL ORDER BY s.created_at, s.id;

-- name: SellerOfReseller :one
-- The firm as which a reseller sells here, or sold.
SELECT * FROM sellers WHERE reseller_id = @reseller_id::uuid;

-- name: InsertResellersSeller :one
-- Without a name until its owners say who they are, as the first one is.
INSERT INTO sellers (legal_name, address_lines, city, country, currency, reseller_id, created_at, updated_at) VALUES ('', '{}', '', '', '', @reseller_id::uuid, @now, @now) RETURNING *;

-- name: MayResellerSell :one
-- Whether the host lets a reseller sell here: it is in their plan, and nothing stops them.
SELECT (coalesce(p.sells, false) AND NOT EXISTS (SELECT 1 FROM reseller_stops x WHERE x.reseller_id = r.organization_id))::boolean AS may, coalesce(p.sells, false)::boolean AS in_plan
FROM resellers r LEFT JOIN reseller_plans p ON p.id = r.plan_id WHERE r.organization_id = @reseller_id;

-- name: FirmsWith :many
-- The firms of resellers in which somebody works, and with which a customer has to do: they buy from it, or
-- have bills of it.
SELECT s.id, m.organization_id AS reseller_id, m.role FROM sellers s JOIN memberships m ON m.organization_id = s.reseller_id AND m.user_id = @user_id
WHERE s.id = seller_of_customer(@customer_id::uuid) OR EXISTS (SELECT 1 FROM invoices i WHERE i.customer_id = @customer_id::uuid AND i.seller_id = s.id);

-- name: RoleInFirm :one
-- What somebody is in the reseller who sells here as a firm, also if that one is none any more.
SELECT m.role FROM sellers s JOIN memberships m ON m.organization_id = s.reseller_id AND m.user_id = @user_id WHERE s.reseller_id = @reseller_id::uuid;

-- name: StillBuys :one
-- What keeps a customer with the firm from which they buy; empty for nothing.
SELECT (CASE
    WHEN EXISTS (SELECT 1 FROM subscriptions s WHERE s.customer_id = @customer_id::uuid AND s.ended_at IS NULL) THEN 'product'
    WHEN EXISTS (SELECT 1 FROM orders o WHERE o.customer_id = @customer_id::uuid AND o.state IN ('open', 'moving', 'review', 'waiting')) THEN 'order'
    WHEN EXISTS (SELECT 1 FROM ledger_entries e WHERE e.customer_id = @customer_id::uuid AND e.account IN ('receivable', 'credit')
        GROUP BY e.account, e.currency, e.invoice_id HAVING sum(e.amount) <> 0) THEN 'money'
    ELSE '' END)::text AS what;

-- name: ForgetBuyer :exec
-- What a customer entered for their bills, and what the firm noted about them.
WITH a AS (DELETE FROM buyers WHERE buyers.customer_id = @customer_id::uuid), b AS (DELETE FROM left_out WHERE left_out.customer_id = @customer_id::uuid),
    c AS (DELETE FROM keep_links WHERE keep_links.customer_id = @customer_id::uuid AND done_at IS NULL)
DELETE FROM billing_problems WHERE billing_problems.customer_id = @customer_id::uuid;

-- name: BuysFrom :one
-- Whether a customer buys from a firm, or has bills of it from before.
SELECT (b.seller_id = @seller_id OR EXISTS (SELECT 1 FROM invoices i WHERE i.customer_id = o.id AND i.seller_id = @seller_id))::boolean
FROM organizations o JOIN brands b ON b.id = o.brand_id WHERE o.id = @customer_id;

-- name: OrderingAtBrand :one
SELECT EXISTS (SELECT 1 FROM orders WHERE brand_id = @brand_id AND state IN ('open', 'moving', 'review', 'waiting'))::boolean;

-- name: LockCustomersOfBrand :many
SELECT * FROM organizations WHERE brand_id = @brand_id AND kind = 'customer' ORDER BY id FOR UPDATE;

-- name: SetBrandSeller :exec
-- The shop there is open as soon as that of the firm is. A reseller has one brand, and says it once.
UPDATE brands SET seller_id = @seller_id, shop_open = reseller_id IS NULL, updated_at = @now WHERE id = @id;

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
-- Those of a seller, on sale first, or one by its ID.
SELECT sqlc.embed(p), coalesce(l.name, '')::text AS plan_name, coalesce(r.name, '')::text AS reseller_plan_name
FROM products p LEFT JOIN plans l ON l.id = p.plan_id LEFT JOIN reseller_plans r ON r.id = p.reseller_plan_id
WHERE CASE @id::uuid WHEN '00000000-0000-0000-0000-000000000000' THEN p.seller_id = @seller_id ELSE p.id = @id END
ORDER BY array_position(ARRAY['on_sale', 'on_request', 'preparing', 'retired'], p.shelf), lower(p.name);

-- name: LockProduct :one
SELECT * FROM products WHERE id = @id FOR UPDATE;

-- name: InsertProduct :one
INSERT INTO products (seller_id, kind, name, description, language, shelf, plan_id, reseller_plan_id, by_hand, created_at, updated_at)
VALUES (@seller_id, @kind, @name, @description, @language, @shelf, @plan_id, sqlc.narg('reseller_plan_id'), @by_hand, @now, @now)
RETURNING *;

-- name: UpdateProduct :exec
UPDATE products SET name = @name, description = @description, shelf = @shelf, plan_id = @plan_id, reseller_plan_id = sqlc.narg('reseller_plan_id'), by_hand = @by_hand, updated_at = @now WHERE id = @id;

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

-- name: PriceWithFee :one
-- A price that was never offered to all, as somebody pays a fee with it.
SELECT * FROM product_prices WHERE product_id = @product_id AND currency = @currency AND period = @period AND amount = @amount AND setup = @setup AND tax_included = @tax_included
ORDER BY created_at LIMIT 1;

-- name: InsertPriceWithFee :one
INSERT INTO product_prices (product_id, currency, period, amount, setup, tax_included, created_at, ended_at)
VALUES (@product_id, @currency, @period, @amount, @setup, @tax_included, @now::timestamptz, @now::timestamptz) RETURNING *;

-- name: FeeIsPaid :exec
-- The fee was on the first bill. From now on, the contract has the same price as all others.
UPDATE subscriptions s SET price_id = (
    SELECT n.id FROM product_prices n WHERE n.product_id = f.product_id AND n.currency = f.currency AND n.period = f.period AND n.amount = f.amount AND n.tax_included = f.tax_included AND n.setup = 0
    ORDER BY n.ended_at IS NOT NULL, n.created_at DESC LIMIT 1)
FROM product_prices f WHERE s.id = @id AND NOT s.fresh AND f.id = s.price_id AND f.setup > 0 AND f.ended_at = f.created_at;

-- name: ListAllPrices :many
-- Without those that were never offered to all.
SELECT * FROM product_prices WHERE product_id = @product_id AND ended_at IS DISTINCT FROM created_at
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
