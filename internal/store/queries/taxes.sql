-- SPDX-License-Identifier: AGPL-3.0-only
-- How sales are taxed (ADR-0046).

-- name: GetSellerTaxes :one
SELECT * FROM seller_taxes WHERE seller_id = @seller_id;

-- name: SaveSellerTaxes :exec
INSERT INTO seller_taxes (seller_id, status, one_stop, elsewhere, note, updated_at)
VALUES (@seller_id, @status, @one_stop, @elsewhere, @note, @now)
ON CONFLICT (seller_id) DO UPDATE SET status = @status, one_stop = @one_stop, elsewhere = @elsewhere, note = @note, updated_at = @now;

-- name: ListTaxRates :many
-- By place, the newest first.
SELECT * FROM tax_rates WHERE seller_id = @seller_id AND removed_at IS NULL
ORDER BY country, lower(region), holds_from DESC;

-- name: InsertTaxRate :one
INSERT INTO tax_rates (seller_id, country, region, name, rate, firms, holds_from, created_at)
VALUES (@seller_id, @country, @region, @name, @rate, @firms, @holds_from, @now)
RETURNING *;

-- name: RemoveTaxRate :one
UPDATE tax_rates SET removed_at = @now::timestamptz WHERE id = @id AND removed_at IS NULL RETURNING *;
