-- SPDX-License-Identifier: AGPL-3.0-only
-- What the tax office wants to know (ADR-0047, decisions 19 to 21).

-- name: DistanceSales :many
-- What programs did for buyers in other countries who pay the seller a tax, or would if the
-- seller were no small enterprise: that counts for the limit of 10,000 euros.
SELECT i.issued_on::date AS issued_on, i.buyer_country, i.currency, sum(CASE i.kind WHEN 'invoice' THEN l.net ELSE -l.net END)::bigint AS net
FROM invoices i
JOIN invoice_lines l ON l.invoice_id = i.id
JOIN invoice_taxes t ON t.invoice_id = i.id AND t.position = l.tax_position
WHERE i.seller_id = @seller_id AND i.issued_on >= @since::date AND i.buyer_country <> @home AND NOT l.by_hand AND t.kind IN ('home', 'abroad', 'exempt', 'own')
GROUP BY i.issued_on, i.buyer_country, i.currency;

-- name: SetOneStop :exec
INSERT INTO seller_taxes (seller_id, status, one_stop, elsewhere, note, updated_at) VALUES (@seller_id, 'registered', true, '{}', '', @now)
ON CONFLICT (seller_id) DO UPDATE SET one_stop = true, updated_at = @now;

-- name: SetLimitTold :execrows
-- No row if it was told already.
INSERT INTO seller_taxes AS t (seller_id, status, one_stop, elsewhere, note, limit_told, updated_at) VALUES (@seller_id, 'registered', false, '{}', '', @year, @now)
ON CONFLICT (seller_id) DO UPDATE SET limit_told = @year WHERE t.limit_told <> @year;

-- name: RateFrom :one
-- What was published for a day, or if there was nothing, for the next one.
SELECT * FROM exchange_rates WHERE currency = @currency AND day >= @day::date ORDER BY day LIMIT 1;

-- name: CrossBorderBills :many
-- The bills whose tax may belong to a time: those that are for something in it or after it,
-- and those of which something was taken back in it.
SELECT i.id, i.issued_on::date AS issued_on, i.currency, i.buyer_country, coalesce(i.parties->'buyer'->>'taxNumber', '')::text AS buyer_number,
    coalesce(i.parties->'buyer'->>'name', '')::text AS buyer_name, i.home_currency, i.home_rate
FROM invoices i
WHERE i.seller_id = @seller_id AND i.kind = 'invoice' AND i.issued_on IS NOT NULL
    AND EXISTS (SELECT 1 FROM invoice_taxes t WHERE t.invoice_id = i.id AND t.kind IN ('abroad', 'own', 'reverse'))
    AND (SELECT least(i.issued_on, min(l.period_to)) FROM invoice_lines l WHERE l.invoice_id = i.id) <= @last::date
    AND ((SELECT greatest(i.issued_on, max(l.period_to)) FROM invoice_lines l WHERE l.invoice_id = i.id) >= @first::date
        OR EXISTS (SELECT 1 FROM invoices c WHERE c.corrects_id = i.id AND c.issued_on BETWEEN @first AND @last))
ORDER BY i.issued_on, i.id;

-- name: LinesOfBills :many
-- The lines of some bills and of the credit notes for them. Bill is that of a credit note.
SELECT coalesce(i.corrects_id, i.id)::uuid AS bill, i.kind, i.issued_on::date AS issued_on, l.position, l.credits_line, l.net, l.tax_position, l.period_to
FROM invoice_lines l JOIN invoices i ON i.id = l.invoice_id
WHERE i.issued_on IS NOT NULL AND (i.id = ANY (@bills::uuid[]) OR i.corrects_id = ANY (@bills::uuid[]))
ORDER BY i.issued_on, i.id, l.position;

-- name: TaxesOfBills :many
SELECT coalesce(i.corrects_id, i.id)::uuid AS bill, i.kind AS paper, i.issued_on::date AS issued_on, t.position, t.kind, t.country, t.rate, t.net, t.tax
FROM invoice_taxes t JOIN invoices i ON i.id = t.invoice_id
WHERE i.issued_on IS NOT NULL AND (i.id = ANY (@bills::uuid[]) OR i.corrects_id = ANY (@bills::uuid[]))
ORDER BY i.issued_on, i.id, t.position;

-- name: PaymentsOfBills :many
-- What was paid for some bills on each day, and what was taken back, below zero.
SELECT e.invoice_id::uuid AS bill, (m.happened_at AT TIME ZONE 'UTC')::date AS day, (-sum(e.amount))::bigint AS paid
FROM ledger_entries e JOIN ledger_movements m ON m.id = e.movement_id
WHERE e.account = 'receivable' AND e.invoice_id = ANY (@bills::uuid[]) AND m.kind IN ('applied', 'taken_back')
GROUP BY e.invoice_id, day ORDER BY day;

-- name: SalesByTax :many
-- All bills and credit notes of a time, by how they were taxed.
SELECT t.kind, t.country, t.name, t.rate, i.currency,
    sum(CASE i.kind WHEN 'invoice' THEN t.net ELSE -t.net END)::bigint AS net, sum(CASE i.kind WHEN 'invoice' THEN t.tax ELSE -t.tax END)::bigint AS tax,
    count(*) AS papers
FROM invoices i JOIN invoice_taxes t ON t.invoice_id = i.id
WHERE i.seller_id = @seller_id AND i.kind <> 'opening' AND i.issued_on BETWEEN @first::date AND @last::date
GROUP BY t.kind, t.country, t.name, t.rate, i.currency
ORDER BY t.kind, t.country, t.rate DESC, i.currency;

-- name: BooksOfPapers :many
-- All papers of a time for the bookkeeper, with a row for each way in which they were taxed.
SELECT i.id, i.number::text AS number, i.kind, i.issued_on::date AS issued_on, i.due_on, coalesce(c.number, '')::text AS corrects_number, i.currency, i.parties, i.buyer_country,
    i.home_currency, i.home_tax, i.home_rate, t.kind AS tax_kind, t.country AS tax_country, t.name AS tax_name, t.rate, t.net, t.tax,
    coalesce((SELECT min(l.period_from) FROM invoice_lines l WHERE l.invoice_id = i.id)::text, '')::text AS period_from,
    coalesce((SELECT max(l.period_to) FROM invoice_lines l WHERE l.invoice_id = i.id)::text, '')::text AS period_to
FROM invoices i JOIN invoice_taxes t ON t.invoice_id = i.id LEFT JOIN invoices c ON c.id = i.corrects_id
WHERE i.seller_id = @seller_id AND i.kind <> 'opening' AND i.issued_on BETWEEN @first::date AND @last::date
ORDER BY i.issued_at, i.number, t.position;

-- name: BooksOfLedger :many
-- All sides of what moved in a time.
SELECT m.id AS movement, m.kind, m.happened_at, m.note, e.account, e.currency, e.amount, coalesce(i.number, '')::text AS number,
    coalesce(o.name, b.parties->'buyer'->>'name', '')::text AS customer
FROM ledger_movements m JOIN ledger_entries e ON e.movement_id = m.id
LEFT JOIN invoices i ON i.id = e.invoice_id
LEFT JOIN organizations o ON o.id = m.customer_id
LEFT JOIN LATERAL (SELECT x.parties FROM ledger_entries y JOIN invoices x ON x.id = y.invoice_id WHERE y.movement_id = m.id LIMIT 1) b ON o.id IS NULL
WHERE m.seller_id = @seller_id AND (m.happened_at AT TIME ZONE 'UTC')::date BETWEEN @first::date AND @last::date
ORDER BY m.happened_at, m.id, e.id;

-- name: PapersOfTime :many
SELECT i.id, i.number::text AS number FROM invoices i WHERE i.seller_id = @seller_id AND i.kind <> 'opening' AND i.issued_on BETWEEN @first::date AND @last::date ORDER BY i.issued_on, i.number;
