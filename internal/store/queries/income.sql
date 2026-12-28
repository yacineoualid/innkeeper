-- SPDX-License-Identifier: AGPL-3.0-only
-- The numbers of sales (ADR-0058).

-- name: IncomeTakenOn :one
-- Whether it was written down on a day already.
SELECT EXISTS (SELECT 1 FROM income_months WHERE taken_on = @today::date)::boolean;

-- name: StartIncomeMonth :exec
INSERT INTO income_months (month, taken_on, taken_at) VALUES (@month::date, @today::date, @now)
ON CONFLICT (month) DO UPDATE SET taken_on = excluded.taken_on, taken_at = excluded.taken_at;

-- name: ClearIncomeMonth :exec
DELETE FROM income_marks WHERE month = @month::date;

-- name: MarkIncome :exec
INSERT INTO income_marks (month, subscription_id, customer_id, product_id, currency, amount, unpaid, ends)
SELECT @month::date, unnest(@subscriptions::uuid[]), unnest(@customers::uuid[]), unnest(@products::uuid[]), unnest(@currencies::text[]), unnest(@amounts::bigint[]), unnest(@unpaid::boolean[]), unnest(@ends::boolean[]);

-- name: IncomeMonths :many
SELECT * FROM income_months WHERE month < @before::date ORDER BY month DESC LIMIT @most;

-- name: IncomeOfMonths :many
-- What each customer paid in each month since one.
SELECT month, customer_id, currency, sum(amount)::bigint AS amount FROM income_marks
WHERE month >= @since::date AND month < @before::date
GROUP BY month, customer_id, currency ORDER BY month, customer_id, currency;

-- name: CustomersBefore :many
-- Who paid something in a month before one.
SELECT DISTINCT customer_id FROM income_marks WHERE month < @before::date;

-- name: IncomeEnded :exec
INSERT INTO income_ends (subscription_id, customer_id, ended_at, how) VALUES (@subscription_id, @customer_id, @now, @how);

-- name: IncomeEnds :many
SELECT * FROM income_ends WHERE ended_at > @since ORDER BY ended_at, subscription_id;

-- name: SayWhyItEnds :execrows
UPDATE subscriptions SET ending_why = @why WHERE id = @id AND customer_id = @customer_id AND ends_on IS NOT NULL AND ended_at IS NULL;

-- name: WordsOfLeaving :many
-- What people wrote when they ended something, the newest first: in the panel, and on the page
-- that needs no sign-in.
SELECT coalesce(s.ending_at, s.started_at)::timestamptz AS at, s.customer_id, o.name AS customer_name, p.name AS product_name, s.ending_why AS words
FROM subscriptions s JOIN organizations o ON o.id = s.customer_id JOIN products p ON p.id = s.product_id
WHERE s.ending_why <> '' AND s.ending_at >= @since::timestamptz
UNION ALL
SELECT c.received_at, coalesce(c.customer_id, '00000000-0000-0000-0000-000000000000')::uuid, coalesce(o.name, c.name), c.what, c.reason
FROM cancellations c LEFT JOIN organizations o ON o.id = c.customer_id
WHERE c.reason <> '' AND c.state IN ('entered', 'closed') AND c.received_at >= @since::timestamptz
ORDER BY at DESC, customer_name LIMIT 50;

-- name: BilledByMonth :many
SELECT date_trunc('month', i.issued_on)::date AS month, i.currency,
    coalesce(sum(i.net) FILTER (WHERE i.kind = 'invoice'), 0)::bigint AS billed, coalesce(sum(i.net) FILTER (WHERE i.kind = 'credit_note'), 0)::bigint AS credited
FROM invoices i WHERE i.issued_on >= @since::date GROUP BY 1, 2 ORDER BY 1, 2;

-- name: MoneyByMonth :many
-- What came to the host's accounts and what went from them, with tax, and what payment services
-- kept. Their fees and payouts are settled among these accounts, and are no money of customers.
SELECT date_trunc('month', m.happened_at AT TIME ZONE 'UTC')::date AS month, e.currency,
    coalesce(sum(e.amount) FILTER (WHERE m.kind <> 'settled' AND e.amount > 0), 0)::bigint AS received,
    coalesce(-sum(e.amount) FILTER (WHERE m.kind <> 'settled' AND e.amount < 0), 0)::bigint AS returned,
    coalesce(sum(e.amount) FILTER (WHERE e.account = 'fees'), 0)::bigint AS fees
FROM ledger_entries e JOIN ledger_movements m ON m.id = e.movement_id
WHERE e.account IN ('bank', 'cash', 'gateway', 'fees') AND m.happened_at >= @since::timestamptz
GROUP BY 1, 2 ORDER BY 1, 2;

-- name: OwedBills :many
-- What is owed for each bill that is not paid.
SELECT i.currency, i.customer_id, i.due_on::date AS due_on, sum(l.amount)::bigint AS owed
FROM ledger_entries l JOIN invoices i ON i.id = l.invoice_id AND i.kind = 'invoice'
WHERE l.account = 'receivable' GROUP BY i.id HAVING sum(l.amount) > 0 ORDER BY i.currency, i.due_on;

-- name: IncomeKnownSince :one
SELECT month FROM income_months ORDER BY month LIMIT 1;

-- name: WhatProductsAre :many
SELECT id, name FROM products WHERE id = ANY (@ids::uuid[]);

-- name: PricesByID :many
SELECT * FROM product_prices WHERE id = ANY (@ids::uuid[]);
