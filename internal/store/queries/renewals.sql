-- SPDX-License-Identifier: AGPL-3.0-only
-- Bills that come by themselves (ADR-0048).

-- name: SaveAutomaticBilling :exec
INSERT INTO billing_settings (seller_id, due_days, footer, automatic, lead_days, updated_at) VALUES (@seller_id, @due_days, '', @automatic, @lead_days, @now)
ON CONFLICT (seller_id) DO UPDATE SET automatic = @automatic, lead_days = @lead_days, updated_at = @now,
    restored_from = CASE WHEN @automatic THEN NULL ELSE billing_settings.restored_from END;

-- name: HoldAutomaticBilling :execrows
-- Nobody's bills come by themselves any longer, as those since a backup are not known any more.
UPDATE billing_settings SET automatic = false, restored_from = @restored_from::timestamptz WHERE automatic;

-- name: CloseShopAfterRestore :execrows
UPDATE shop_settings SET open = false, updated_at = now() WHERE open;

-- name: HoldNumbers :exec
-- For a shop without bills that come by themselves.
UPDATE billing_settings SET restored_from = @restored_from::timestamptz WHERE restored_from IS NULL;

-- name: MissedPayments :exec
-- Nobody knows what was paid through payment services since a backup.
UPDATE payment_services SET missed_since = @copied_at::timestamptz;

-- name: NoteCopy :exec
INSERT INTO billing_settings (seller_id, due_days, footer, updated_at, copied_at) SELECT id, @due_days::integer, '', @copied_at::timestamptz, @copied_at::timestamptz FROM sellers WHERE legal_name <> ''
ON CONFLICT (seller_id) DO UPDATE SET copied_at = @copied_at::timestamptz;

-- name: CustomersToBill :many
-- Those who have something whose next period begins on a day or before it, or that was never
-- billed, the longest waiting first. A domain is billed by the day of its registrar, or by that on
-- which its next period begins if that is earlier: it was registered some days after it was ordered
-- (see renewBy).
SELECT s.customer_id FROM subscriptions s JOIN products p ON p.id = s.product_id LEFT JOIN domains d ON d.subscription_id = s.id
WHERE p.seller_id = @seller_id AND s.ended_at IS NULL AND s.billed_to IS NOT NULL AND (s.ends_on IS NULL OR s.billed_to < s.ends_on)
    AND (s.fresh OR s.billed_to < @before::date
        OR least((d.ends_at AT TIME ZONE 'UTC')::date, s.billed_to + 1) <= @domains_before::date AND s.billed_to < (d.ends_at AT TIME ZONE 'UTC')::date + 60)
    AND EXISTS (SELECT 1 FROM product_prices c WHERE c.id = s.price_id AND (c.period <> 'once' OR s.fresh))
GROUP BY s.customer_id ORDER BY min(s.billed_to), s.customer_id;

-- name: LivingSubscriptions :many
-- What a customer has, or all of a seller's: hosting, then the extras for projects, then the rest.
SELECT sqlc.embed(s), (CASE WHEN s.called <> '' THEN s.called WHEN d.name IS NULL THEN p.name ELSE 'Domain ' || d.name END)::text AS product_name, p.kind, p.by_hand, sqlc.embed(c), o.name AS customer_name,
    coalesce(a.name, '')::text AS project_name, a.id AS project_id, a.subscription_id AS hosting_id,
    -- Another price that they agreed to, or were told of, for periods from a day on.
    r.starts_on AS rise_on, n.amount AS rise_amount, n.tax_included AS rise_tax_included,
    -- By when the registrar of a domain has to know that it goes on.
    d.ends_at AS domain_ends,
    -- Its project is suspended because a bill is not paid, or for a warning of a bank, or a reseller is
    -- stopped for that.
    (EXISTS (SELECT 1 FROM suspensions u WHERE u.account_id = a.id AND u.kind IN ('unpaid', 'fraud'))
        OR EXISTS (SELECT 1 FROM resellers k JOIN reseller_stops u ON u.reseller_id = k.organization_id WHERE k.subscription_id = s.id AND u.kind IN ('unpaid', 'fraud')))::boolean AS unpaid,
    -- What they pay less.
    coalesce(v.code, '')::text AS voucher, coalesce(v.kind, '')::text AS voucher_kind, coalesce(v.percent, 0)::integer AS voucher_percent, coalesce(v.amount, 0)::bigint AS voucher_amount
FROM subscriptions s
JOIN products p ON p.id = s.product_id
JOIN product_prices c ON c.id = s.price_id
JOIN organizations o ON o.id = s.customer_id
LEFT JOIN hosting_accounts a ON (a.id = s.account_id OR a.subscription_id = s.id) AND a.removed_at IS NULL
LEFT JOIN price_offers f ON f.subscription_id = s.id AND f.state IN ('agreed', 'told')
LEFT JOIN price_changes r ON r.id = f.change_id
LEFT JOIN product_prices n ON n.id = r.to_price_id
LEFT JOIN vouchers v ON v.id = s.voucher_id
-- A domain is known by its name, and not by its ending.
LEFT JOIN domains d ON d.subscription_id = s.id
WHERE s.ended_at IS NULL AND (sqlc.narg('customer_id')::uuid IS NULL OR s.customer_id = sqlc.narg('customer_id')) AND (sqlc.narg('seller_id')::uuid IS NULL OR p.seller_id = sqlc.narg('seller_id'))
ORDER BY o.name, s.customer_id, p.kind <> 'hosting', p.kind = 'other', s.started_at, s.id;

-- name: SetCotermTo :exec
-- Its first period ends then, and not when it would.
UPDATE subscriptions SET coterm_to = @coterm_to::date WHERE id = @id;

-- name: SetBilledTo :exec
UPDATE subscriptions SET billed_to = @billed_to::date, anchor = @anchor::smallint, fresh = @fresh WHERE id = @id;

-- name: BilledByHand :many
-- What a bill that somebody wrote says of what the customer has: until when it is billed now.
SELECT l.subscription_id::uuid AS id, min(l.period_from)::date AS period_from, max(l.period_to)::date AS period_to
FROM invoice_lines l WHERE l.invoice_id = @invoice_id AND l.subscription_id IS NOT NULL AND l.period_to IS NOT NULL
GROUP BY l.subscription_id;

-- name: BilledBeyond :one
-- A bill for a time after a day that was not taken back in full. No row for none.
SELECT i.number::text AS number, l.period_to::date AS period_to
FROM invoice_lines l JOIN invoices i ON i.id = l.invoice_id
WHERE l.subscription_id = @subscription_id::uuid AND i.kind <> 'credit_note' AND i.number IS NOT NULL AND l.period_to > @day::date
    AND l.net > coalesce((SELECT sum(b.net) FROM invoice_lines b JOIN invoices c ON c.id = b.invoice_id WHERE c.corrects_id = i.id AND b.credits_line = l.position), 0)
ORDER BY l.period_to DESC LIMIT 1;

-- name: SetBillingProblem :exec
INSERT INTO billing_problems (customer_id, seller_id, problem, since) VALUES (@customer_id, @seller_id, @problem, @now)
ON CONFLICT (customer_id) DO UPDATE SET seller_id = @seller_id, problem = @problem, told_at = CASE WHEN billing_problems.problem = @problem THEN billing_problems.told_at END;

-- name: DeleteBillingProblem :exec
DELETE FROM billing_problems WHERE customer_id = @customer_id;

-- name: ListBillingProblems :many
SELECT sqlc.embed(b), o.name AS customer_name FROM billing_problems b JOIN organizations o ON o.id = b.customer_id WHERE b.seller_id = @seller_id ORDER BY b.since, o.name;

-- name: ToldBillingProblems :exec
UPDATE billing_problems SET told_at = @now::timestamptz WHERE seller_id = @seller_id AND told_at IS NULL;

-- name: BillsAutomatically :one
SELECT EXISTS (SELECT 1 FROM billing_settings WHERE seller_id = @seller_id AND automatic)::boolean;

-- name: HeldAfterRestore :one
-- Whether a backup was put back, and nobody has said yet that bills can come by themselves again.
SELECT EXISTS (SELECT 1 FROM billing_settings WHERE seller_id = @seller_id AND restored_from IS NOT NULL)::boolean;

-- name: SellersHeld :many
-- The sellers of whom that is so.
SELECT seller_id FROM billing_settings WHERE restored_from IS NOT NULL;
