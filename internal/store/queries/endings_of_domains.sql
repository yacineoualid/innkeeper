-- SPDX-License-Identifier: AGPL-3.0-only
-- Endings of domains that are sold (ADR-0053).

-- name: ListDomainEndings :many
-- In the order in which customers see them. A zero ID is all.
SELECT sqlc.embed(e), sqlc.embed(p), r.kind AS registrar_kind, (r.disconnected_at IS NULL)::boolean AS registrar_there,
    (SELECT count(*) FROM subscriptions s WHERE s.product_id = p.id AND s.ended_at IS NULL) AS living
FROM domain_endings e JOIN products p ON p.id = e.product_id JOIN registrars r ON r.id = e.registrar_id
WHERE @id::uuid = '00000000-0000-0000-0000-000000000000' OR e.product_id = @id
ORDER BY e.place, e.name;

-- name: ProductOfEnding :one
SELECT product_id FROM domain_endings WHERE name = @name;

-- name: LockDomainEnding :one
SELECT sqlc.embed(e), sqlc.embed(p) FROM domain_endings e JOIN products p ON p.id = e.product_id WHERE e.product_id = @id FOR UPDATE;

-- name: InsertDomainEnding :exec
INSERT INTO domain_endings (product_id, name, registrar_id, place, looked_at)
VALUES (@product_id, @name, @registrar_id, (SELECT coalesce(max(place), 0) + 1 FROM domain_endings), @now);

-- name: NoteDomainEnding :exec
-- What the registrar said just now.
UPDATE domain_endings SET cannot = @cannot, cost_currency = sqlc.narg('cost_currency'), cost_register = sqlc.narg('cost_register'), cost_renew = sqlc.narg('cost_renew'), cost_move = sqlc.narg('cost_move'),
    cost_restore = sqlc.narg('cost_restore'), cost_restore_early = sqlc.narg('cost_restore_early'), early_days = @early_days, restore_days = @restore_days, asks = @asks::text[], signs = @signs, moves_by_code = @moves_by_code,
    looked_at = @now
WHERE product_id = @product_id AND registrar_id = @registrar_id;

-- name: SetDomainEndingRegistrar :exec
UPDATE domain_endings SET registrar_id = @registrar_id WHERE product_id = @product_id;

-- name: PlaceDomainEndings :execrows
-- The first of the list is seen first.
UPDATE domain_endings e SET place = o.place::integer FROM unnest(@ids::uuid[]) WITH ORDINALITY AS o(id, place) WHERE e.product_id = o.id;

-- name: SetShelf :exec
UPDATE products SET shelf = @shelf, updated_at = @now WHERE id = @id;

-- name: NoteLowPrice :exec
-- The staff know now that the price of an ending is too low, or it is not any more.
UPDATE domain_endings SET low_told_at = sqlc.narg('told_at') WHERE product_id = @product_id;

-- name: GetDomainSettings :one
SELECT * FROM domain_settings WHERE seller_id = @seller_id;

-- name: SaveDomainRule :exec
INSERT INTO domain_settings (seller_id, rule_percent, rule_plus, rule_currency, rule_rounding, rule_tax_included)
VALUES (@seller_id, @percent, @plus, @currency, @rounding, @tax_included)
ON CONFLICT (seller_id) DO UPDATE SET rule_percent = excluded.rule_percent, rule_plus = excluded.rule_plus, rule_currency = excluded.rule_currency,
    rule_rounding = excluded.rule_rounding, rule_tax_included = excluded.rule_tax_included;
