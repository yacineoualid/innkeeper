-- SPDX-License-Identifier: AGPL-3.0-only
-- What the bank's files say that came in (ADR-0047).

-- name: InsertBankEntry :execrows
-- No row if it is there already.
INSERT INTO bank_entries (seller_id, key, booked_on, currency, amount, payer, payer_account, reference, text, loaded_at, loaded_by)
VALUES (@seller_id, @key, @booked_on::date, @currency, @amount, @payer, @payer_account, @reference, @text, @now, @by)
ON CONFLICT (seller_id, key) DO NOTHING;

-- name: ListOpenBankEntries :many
SELECT * FROM bank_entries WHERE seller_id = @seller_id AND state = 'open' ORDER BY booked_on, id LIMIT @most;

-- name: CountOpenBankEntries :one
SELECT count(*) FROM bank_entries WHERE seller_id = @seller_id AND state = 'open';

-- name: LockBankEntry :one
SELECT * FROM bank_entries WHERE id = @id FOR UPDATE;

-- name: BookBankEntry :exec
UPDATE bank_entries SET state = 'booked', movement_id = @movement_id::uuid, customer_id = @customer_id::uuid WHERE id = @id;

-- name: SetAsideBankEntries :execrows
UPDATE bank_entries SET state = 'other', payer = '', payer_account = '', reference = '', text = '' WHERE seller_id = @seller_id AND id = ANY (@ids::uuid[]) AND state = 'open';

-- name: PutBankEntryBack :execrows
UPDATE bank_entries SET state = 'open', movement_id = NULL, customer_id = NULL WHERE movement_id = @movement_id::uuid;

-- name: InvoicesInTransfers :many
-- The bills whose numbers, or references, stand in transfers.
SELECT i.id, i.number::text AS number, i.reference, i.currency, i.customer_id::uuid AS customer_id, o.name AS customer_name,
    coalesce((SELECT sum(e.amount) FROM ledger_entries e WHERE e.account = 'receivable' AND e.invoice_id = i.id), 0)::bigint AS owed
FROM invoices i JOIN organizations o ON o.id = i.customer_id
WHERE i.seller_id = @seller_id AND i.kind <> 'credit_note' AND i.reference <> '' AND substr(i.reference, 5) = ANY (@words::text[]);

-- name: InvoicesOwed :many
-- All bills that are not paid, the oldest first.
SELECT i.id, i.number::text AS number, i.reference, i.currency, i.customer_id::uuid AS customer_id, o.name AS customer_name,
    coalesce(i.parties->'buyer'->>'name', '')::text AS buyer_name, sum(e.amount)::bigint AS owed
FROM ledger_entries e JOIN invoices i ON i.id = e.invoice_id JOIN organizations o ON o.id = i.customer_id
WHERE i.seller_id = @seller_id AND e.account = 'receivable'
GROUP BY i.id, o.name HAVING sum(e.amount) > 0
ORDER BY i.due_at, i.id;

-- name: CustomersOfAccounts :many
-- For whom some accounts paid before.
SELECT DISTINCT b.payer_account, b.customer_id::uuid AS customer_id, o.name AS customer_name
FROM bank_entries b JOIN organizations o ON o.id = b.customer_id
WHERE b.seller_id = @seller_id AND b.state = 'booked' AND b.payer_account = ANY (@accounts::text[]) AND b.payer_account <> '';

-- name: GetBankTable :one
SELECT columns FROM bank_tables WHERE seller_id = @seller_id AND header = @header;

-- name: SaveBankTable :exec
INSERT INTO bank_tables (seller_id, header, columns, updated_at) VALUES (@seller_id, @header, @columns, @now)
ON CONFLICT (seller_id, header) DO UPDATE SET columns = @columns, updated_at = @now;
