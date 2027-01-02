-- SPDX-License-Identifier: AGPL-3.0-only
-- Invoices and credit notes (ADR-0047).

-- name: GetBillingSettings :one
SELECT * FROM billing_settings WHERE seller_id = @seller_id;

-- name: SaveBillingSettings :exec
INSERT INTO billing_settings (seller_id, due_days, footer, language, time_zone, updated_at) VALUES (@seller_id, @due_days, @footer, @language, @time_zone, @now)
ON CONFLICT (seller_id) DO UPDATE SET due_days = @due_days, footer = @footer, language = @language, time_zone = @time_zone, updated_at = @now;

-- name: ListInvoiceSeries :many
SELECT * FROM invoice_series WHERE seller_id = @seller_id;

-- name: SaveInvoiceSeries :exec
INSERT INTO invoice_series (seller_id, kind, prefix, digits, next, year, updated_at)
VALUES (@seller_id, @kind, @prefix, @digits, @next, @year, @now)
ON CONFLICT (seller_id, kind) DO UPDATE SET prefix = @prefix, digits = @digits, next = @next, year = @year, updated_at = @now;

-- name: TakeInvoiceNumber :one
-- The number that comes next, which nobody else gets: the row is locked until the
-- transaction ends, and if that fails, the number is still free.
UPDATE invoice_series SET next = CASE WHEN year <> 0 AND year <> @year::integer THEN 2 ELSE next + 1 END,
    year = CASE WHEN year <> 0 THEN @year ELSE 0 END, updated_at = @now
WHERE seller_id = @seller_id AND kind = @kind
RETURNING prefix, digits, (next - 1)::bigint AS number;

-- name: HighestInvoiceNumber :one
-- The highest number that was given with some words before it.
SELECT coalesce(max(substr(number, length(@prefix::text) + 1)::bigint), 0)::bigint AS highest
FROM invoices WHERE seller_id = @seller_id AND number LIKE @pattern::text AND substr(number, length(@prefix) + 1) ~ '^[0-9]{1,18}$';

-- name: InsertInvoice :one
INSERT INTO invoices (id, seller_id, customer_id, kind, corrects_id, currency, net, tax, gross, language, note, created_at, created_by, updated_at)
VALUES (coalesce(sqlc.narg('id')::uuid, gen_random_uuid()), @seller_id, @customer_id, @kind, @corrects_id, @currency, @net, @tax, @gross, @language, @note, @now, @by, @now)
RETURNING *;

-- name: UpdateDraftInvoice :one
UPDATE invoices SET currency = @currency, net = @net, tax = @tax, gross = @gross, language = @language, note = @note, updated_at = @now
WHERE id = @id AND number IS NULL
RETURNING *;

-- name: IssueInvoice :one
UPDATE invoices SET number = @number::text, issued_at = @now::timestamptz, issued_on = @issued_on::date, due_at = @due_at, due_on = @due_on, reference = @reference, parties = @parties,
    buyer_country = @buyer_country, buyer_firm = @buyer_firm, home_currency = @home_currency, home_tax = @home_tax, home_rate = @home_rate, home_rate_on = @home_rate_on,
    updated_at = @now
WHERE id = @id AND number IS NULL
RETURNING *;

-- name: DeleteDraftInvoice :execrows
DELETE FROM invoices WHERE id = @id AND customer_id = @customer_id::uuid AND number IS NULL;

-- name: DeleteInvoiceLines :exec
DELETE FROM invoice_lines WHERE invoice_id = @invoice_id;

-- name: DeleteInvoiceTaxes :exec
DELETE FROM invoice_taxes WHERE invoice_id = @invoice_id;

-- name: InsertInvoiceLine :exec
INSERT INTO invoice_lines (invoice_id, position, description, quantity, price, tax_included, by_hand, net, tax_position, period_from, period_to, subscription_id, credits_line)
VALUES (@invoice_id, @position, @description, @quantity, @price, @tax_included, @by_hand, @net, @tax_position, @period_from, @period_to, @subscription_id, @credits_line);

-- name: InsertInvoiceTax :exec
INSERT INTO invoice_taxes (invoice_id, position, kind, country, name, rate, net, tax, parts)
VALUES (@invoice_id, @position, @kind, @country, @name, @rate, @net, @tax, @parts);

-- name: GetInvoice :one
SELECT * FROM invoices WHERE id = @id;

-- name: LockInvoice :one
SELECT * FROM invoices WHERE id = @id AND customer_id = @customer_id::uuid FOR UPDATE;

-- name: ListInvoices :many
-- With what is still owed for each. An empty filter is all: of all sellers only for the customer who had
-- the bills. paying_since is for those whose money
-- is on its way, and for orders whose payment is there and is being booked.
SELECT sqlc.embed(i), coalesce(o.name, i.parties->'buyer'->>'name', '')::text AS customer_name, coalesce(c.number, '')::text AS corrects_number,
    coalesce((SELECT sum(e.amount) FROM ledger_entries e WHERE e.invoice_id = i.id), 0)::bigint AS owed,
    EXISTS (SELECT 1 FROM invoices n WHERE n.corrects_id = i.id)::boolean AS credited, p.moving_since, p.created_at AS paying_since,
    coalesce(nullif(s.trade_name, ''), s.legal_name)::text AS seller_name,
    ARRAY(SELECT l.description FROM invoice_lines l WHERE l.invoice_id = i.id ORDER BY l.position LIMIT 3)::text[] AS what,
    (SELECT count(*) FROM invoice_lines l WHERE l.invoice_id = i.id)::integer AS lines
FROM invoices i JOIN sellers s ON s.id = i.seller_id LEFT JOIN organizations o ON o.id = i.customer_id LEFT JOIN invoices c ON c.id = i.corrects_id
LEFT JOIN payment_attempts p ON p.invoice_id = i.id AND p.real
    AND (p.state = 'moving' OR p.state = 'open' AND EXISTS (SELECT 1 FROM orders r WHERE r.attempt_id = p.id))
WHERE (sqlc.narg('seller_id')::uuid IS NULL OR i.seller_id = sqlc.narg('seller_id'))
    AND (sqlc.narg('customer_id')::uuid IS NULL OR i.customer_id = sqlc.narg('customer_id'))
    AND (sqlc.narg('id')::uuid IS NULL OR i.id = sqlc.narg('id'))
    AND (sqlc.narg('corrects_id')::uuid IS NULL OR i.corrects_id = sqlc.narg('corrects_id'))
    AND (@drafts::boolean OR i.number IS NOT NULL)
    -- What was open when somebody came, and went back again, is nobody's any more.
    AND (sqlc.narg('id') IS NOT NULL OR i.kind <> 'opening' OR NOT EXISTS (SELECT 1 FROM ledger_movements m JOIN ledger_movements u ON u.undoes_id = m.id WHERE m.key = 'opening:' || i.id::text))
    AND (@search::text = '' OR i.number ILIKE '%' || @search || '%' OR o.name ILIKE '%' || @search || '%')
    AND (@state::text = ''
        OR @state = 'draft' AND i.number IS NULL
        OR i.number IS NOT NULL AND (@state = 'settled') = (coalesce((SELECT sum(e.amount) FROM ledger_entries e WHERE e.invoice_id = i.id), 0) = 0) AND @state <> 'draft'
            AND (@state = 'settled' OR (@state = 'overdue') = (i.due_at < @now::timestamptz)))
    AND (sqlc.narg('before')::timestamptz IS NULL OR (coalesce(i.issued_at, i.created_at), i.id) < (sqlc.narg('before'), sqlc.narg('before_id')::uuid))
ORDER BY coalesce(i.issued_at, i.created_at) DESC, i.id DESC
LIMIT @most::integer;

-- name: CountInvoices :many
-- How many bills of a seller there are in each state, for each currency, and what is owed for them. It counts
-- what ListInvoices lists.
SELECT i.currency, count(*)::bigint AS "all", count(*) FILTER (WHERE i.number IS NULL)::bigint AS drafts,
    count(*) FILTER (WHERE i.number IS NOT NULL AND e.owed <> 0 AND i.due_at >= @now::timestamptz)::bigint AS open,
    count(*) FILTER (WHERE i.number IS NOT NULL AND e.owed <> 0 AND i.due_at < @now::timestamptz)::bigint AS overdue,
    coalesce(sum(e.owed), 0)::bigint AS owed, coalesce(sum(e.owed) FILTER (WHERE i.due_at < @now::timestamptz), 0)::bigint AS late
FROM invoices i LEFT JOIN (
    SELECT l.invoice_id, sum(l.amount) AS owed FROM ledger_entries l WHERE l.invoice_id IS NOT NULL GROUP BY l.invoice_id HAVING sum(l.amount) <> 0
) e ON e.invoice_id = i.id
WHERE i.seller_id = @seller_id
    AND (i.kind <> 'opening' OR NOT EXISTS (SELECT 1 FROM ledger_movements m JOIN ledger_movements u ON u.undoes_id = m.id WHERE m.key = 'opening:' || i.id::text))
GROUP BY i.currency ORDER BY i.currency;

-- name: ListInvoiceLines :many
SELECT * FROM invoice_lines WHERE invoice_id = @invoice_id ORDER BY position;

-- name: ListInvoiceTaxes :many
SELECT * FROM invoice_taxes WHERE invoice_id = @invoice_id ORDER BY position;

-- name: CreditedOfInvoice :many
-- What credit notes took back of each line of an invoice so far, without tax.
SELECT l.credits_line::integer AS line, sum(l.net)::bigint AS net
FROM invoice_lines l JOIN invoices n ON n.id = l.invoice_id
WHERE n.corrects_id = @invoice_id::uuid GROUP BY l.credits_line;

-- name: CreditedTaxOfInvoice :many
-- And of each of its taxes: credit notes have the taxes of the invoice in the same places.
SELECT t.position, sum(t.net)::bigint AS net, sum(t.tax)::bigint AS tax
FROM invoice_taxes t JOIN invoices n ON n.id = t.invoice_id
WHERE n.corrects_id = @invoice_id::uuid GROUP BY t.position;

-- name: OpenInvoices :many
-- A customer's invoices in a currency that are not paid yet, those that are due first.
SELECT i.id, sum(e.amount)::bigint AS owed
FROM invoices i JOIN ledger_entries e ON e.invoice_id = i.id
WHERE i.seller_id = @seller_id AND i.customer_id = @customer_id::uuid AND i.currency = @currency
GROUP BY i.id HAVING sum(e.amount) > 0
ORDER BY i.due_at, i.issued_at, i.id;

-- name: OwedByCustomer :many
SELECT i.currency, sum(e.amount)::bigint AS owed, coalesce(sum(e.amount) FILTER (WHERE i.due_at < @now::timestamptz), 0)::bigint AS overdue
FROM invoices i JOIN ledger_entries e ON e.invoice_id = i.id
WHERE i.customer_id = @customer_id::uuid AND (sqlc.narg('seller_id')::uuid IS NULL OR i.seller_id = sqlc.narg('seller_id'))
GROUP BY i.currency ORDER BY i.currency;

-- name: DeleteDraftsOfCustomer :exec
DELETE FROM invoices WHERE customer_id = @customer_id::uuid AND number IS NULL;

-- name: InsertPaper :exec
INSERT INTO invoice_papers (invoice_id, pdf, data, made_at) VALUES (@invoice_id, @pdf, @data, @now);

-- name: GetPaper :one
SELECT sqlc.embed(p), i.number::text AS number, i.kind, i.language, i.customer_id FROM invoice_papers p JOIN invoices i ON i.id = p.invoice_id
WHERE p.invoice_id = @invoice_id AND (sqlc.narg('customer_id')::uuid IS NULL OR i.customer_id = sqlc.narg('customer_id'));

-- name: InsertInvoiceEmail :one
INSERT INTO invoice_emails (invoice_id, address, letter, asked_at) VALUES (@invoice_id, @address, @letter, @now) RETURNING id;

-- name: GetInvoiceEmail :one
SELECT * FROM invoice_emails WHERE id = @id;

-- name: ListInvoiceEmails :many
SELECT * FROM invoice_emails WHERE invoice_id = @invoice_id ORDER BY asked_at DESC, address LIMIT 100;

-- name: SetInvoiceEmail :exec
UPDATE invoice_emails SET sent_at = @sent_at, problem = @problem WHERE id = @id;

-- name: SaveExchangeRates :exec
INSERT INTO exchange_rates (day, currency, millionths)
SELECT unnest(@days::date[]), unnest(@currencies::text[]), unnest(@millionths::bigint[])
ON CONFLICT (currency, day) DO UPDATE SET millionths = excluded.millionths;

-- name: LatestExchangeRate :one
-- What was published last, on a day or before it.
SELECT * FROM exchange_rates WHERE currency = @currency AND day <= @day::date ORDER BY day DESC LIMIT 1;

-- name: HasIssuedInvoices :one
-- Whoever wrote them.
SELECT EXISTS (SELECT 1 FROM invoices WHERE number IS NOT NULL)::boolean;
