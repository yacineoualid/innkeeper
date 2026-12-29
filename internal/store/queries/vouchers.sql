-- SPDX-License-Identifier: AGPL-3.0-only

-- name: ListVouchers :many
-- The newest first, and then those that are over.
SELECT * FROM vouchers WHERE seller_id = @seller_id ORDER BY stopped_at IS NOT NULL, created_at DESC, id;

-- name: InsertVoucher :one
INSERT INTO vouchers (seller_id, code, kind, percent, amount, currency, periods, only_products, only_periods, new_only, most_uses, holds_from, holds_to, note, created_at, created_by)
VALUES (@seller_id, @code, @kind, @percent, @amount, sqlc.narg('currency'), @periods, @only_products::uuid[], @only_periods::text[], @new_only, @most_uses, sqlc.narg('holds_from')::date, sqlc.narg('holds_to')::date, @note, @now, @by::uuid)
RETURNING *;

-- name: LockVoucher :one
SELECT * FROM vouchers WHERE id = @id FOR UPDATE;

-- name: VoucherOfCode :one
-- Of whoever sells a product.
SELECT * FROM vouchers WHERE seller_id = (SELECT p.seller_id FROM products p WHERE p.id = @product_id) AND code = @code;

-- name: LockVoucherOfCode :one
SELECT * FROM vouchers WHERE seller_id = (SELECT p.seller_id FROM products p WHERE p.id = @product_id) AND code = @code FOR UPDATE;

-- name: StopVoucher :exec
UPDATE vouchers SET stopped_at = @now::timestamptz WHERE id = @id AND stopped_at IS NULL;

-- name: DeleteVoucher :exec
-- One that nobody has used.
DELETE FROM vouchers WHERE id = @id AND uses = 0;

-- name: UseVoucher :exec
UPDATE vouchers SET uses = uses + 1 WHERE id = @id;

-- name: GiveVoucher :exec
UPDATE subscriptions SET voucher_id = @voucher_id::uuid, voucher_left = sqlc.narg('periods')::integer WHERE id = @id;

-- name: SetVoucherLeft :exec
UPDATE subscriptions SET voucher_left = @voucher_left::integer WHERE id = @id AND voucher_id IS NOT NULL;

-- name: HadSomething :one
-- Whether a customer has or had anything.
SELECT EXISTS (SELECT 1 FROM subscriptions WHERE customer_id = @customer_id)::boolean;
