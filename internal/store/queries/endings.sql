-- SPDX-License-Identifier: AGPL-3.0-only
-- What customers have ends (ADR-0048).

-- name: SaveLeaveEarly :exec
INSERT INTO billing_settings (seller_id, due_days, footer, leave_early, all_back, updated_at) VALUES (@seller_id, @due_days, '', @leave_early, @all_back, @now)
ON CONFLICT (seller_id) DO UPDATE SET leave_early = @leave_early, all_back = @all_back, updated_at = @now;

-- name: PlanEnding :exec
UPDATE subscriptions SET ends_on = @ends_on::date, ending_at = @now::timestamptz, ending_by = @by, ending_how = @how::text, ends_with = @ends_with, keep_project = @keep_project, keep_money = @keep_money, becomes_price_id = @becomes_price_id
WHERE id = @id AND ended_at IS NULL;

-- name: TakeBackEnding :exec
-- Also of the extras that were to end with it.
UPDATE subscriptions SET ends_on = NULL, ending_at = NULL, ending_by = NULL, ending_how = NULL, ends_with = NULL, keep_project = false, keep_money = false, becomes_price_id = NULL, ending_why = '', taken_back = taken_back + 1
WHERE (id = @id OR ends_with = @id) AND ended_at IS NULL;

-- name: CustomersToEnd :many
SELECT s.customer_id FROM subscriptions s JOIN products p ON p.id = s.product_id
WHERE p.seller_id = @seller_id AND s.ended_at IS NULL AND s.ends_on < @today::date GROUP BY s.customer_id ORDER BY min(s.ends_on), s.customer_id;

-- name: ListEndings :many
-- What ends, the next one first.
SELECT sqlc.embed(s), (CASE WHEN s.called <> '' THEN s.called WHEN d.name IS NULL THEN p.name ELSE 'Domain ' || d.name END)::text AS product_name, o.name AS customer_name, coalesce(a.name, '')::text AS project_name, coalesce(u.name, '')::text AS by_name,
    coalesce((SELECT n.name FROM product_prices c JOIN products n ON n.id = c.product_id WHERE c.id = s.becomes_price_id), '')::text AS becomes
FROM subscriptions s
JOIN products p ON p.id = s.product_id
JOIN organizations o ON o.id = s.customer_id
LEFT JOIN hosting_accounts a ON (a.id = s.account_id OR a.subscription_id = s.id) AND a.removed_at IS NULL
LEFT JOIN users u ON u.id = s.ending_by
LEFT JOIN domains d ON d.subscription_id = s.id
WHERE p.seller_id = @seller_id AND s.ended_at IS NULL AND s.ends_on IS NOT NULL
ORDER BY s.ends_on, o.name, s.id LIMIT 200;

-- name: BillsBeyond :many
-- The bills for a time after a day, for one of these subscriptions.
SELECT * FROM invoices i WHERE i.customer_id = @customer_id::uuid AND i.kind = 'invoice' AND i.number IS NOT NULL
    AND EXISTS (SELECT 1 FROM invoice_lines l WHERE l.invoice_id = i.id AND l.subscription_id = ANY (@subscription_ids::uuid[]) AND l.period_to > @day::date)
ORDER BY i.issued_at, i.id;

-- name: ForgetEnded :exec
-- A project goes on, though its product has ended.
UPDATE hosting_accounts SET ended_with = NULL WHERE id = @id;

-- name: SetEndedWith :exec
UPDATE hosting_accounts SET subscription_id = NULL, ended_with = sqlc.narg('ended_with'), updated_at = @now WHERE id = @id;

-- name: MoneyToSendBack :many
-- Customers who have nothing of a seller any more, and money with them.
SELECT o.id, o.name, e.currency, (-sum(e.amount))::bigint AS credit
FROM ledger_entries e JOIN ledger_movements m ON m.id = e.movement_id AND m.seller_id = @seller_id JOIN organizations o ON o.id = e.customer_id
WHERE e.account = 'credit' AND NOT EXISTS (SELECT 1 FROM subscriptions s JOIN products p ON p.id = s.product_id WHERE s.customer_id = o.id AND p.seller_id = @seller_id AND s.ended_at IS NULL)
GROUP BY o.id, o.name, e.currency HAVING sum(e.amount) < 0 ORDER BY o.name, o.id, e.currency;
