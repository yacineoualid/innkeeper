-- SPDX-License-Identifier: AGPL-3.0-only
-- The ledger (ADR-0047). It is only added to: internal/ledger does.

-- name: InsertMovement :one
-- No row if this happened already.
INSERT INTO ledger_movements (seller_id, key, kind, customer_id, happened_at, created_at, created_by, note, undoes_id)
VALUES (@seller_id, @key, @kind, @customer_id, @happened_at, @now, @by, @note, @undoes_id)
ON CONFLICT (seller_id, key) DO NOTHING
RETURNING id;

-- name: InsertEntry :exec
INSERT INTO ledger_entries (movement_id, account, customer_id, invoice_id, currency, amount)
VALUES (@movement_id, @account, @customer_id, @invoice_id, @currency, @amount);

-- name: OwedForInvoices :many
-- What is still owed for each of some invoices. One that was never in the ledger has no row.
SELECT invoice_id::uuid AS invoice_id, sum(amount)::bigint AS owed
FROM ledger_entries WHERE account = 'receivable' AND invoice_id = ANY (@invoice_ids::uuid[])
GROUP BY invoice_id;

-- name: CreditOfCustomer :many
-- Money of a customer's with a seller that belongs to no invoice yet, by currency.
SELECT e.currency, (-sum(e.amount))::bigint AS credit
FROM ledger_entries e JOIN ledger_movements m ON m.id = e.movement_id
WHERE m.seller_id = @seller_id AND e.account = 'credit' AND e.customer_id = @customer_id::uuid
GROUP BY e.currency HAVING sum(e.amount) <> 0 ORDER BY e.currency;

-- name: LedgerTotals :many
-- The sum of each account of a seller, by currency. All of a currency are zero together.
SELECT e.account, e.currency, sum(e.amount)::bigint AS total FROM ledger_entries e JOIN ledger_movements m ON m.id = e.movement_id
WHERE m.seller_id = @seller_id GROUP BY e.account, e.currency ORDER BY e.currency, e.account;

-- name: PaidForInvoices :many
-- What was paid for a customer's invoices in a currency, by money or credit, the last one
-- first.
SELECT e.invoice_id::uuid AS invoice_id, (-sum(e.amount))::bigint AS paid
FROM ledger_entries e JOIN ledger_movements m ON m.id = e.movement_id
WHERE m.seller_id = @seller_id AND e.account = 'receivable' AND e.customer_id = @customer_id::uuid AND e.currency = @currency AND m.kind IN ('applied', 'taken_back')
GROUP BY e.invoice_id HAVING sum(e.amount) < 0
ORDER BY max(e.id) DESC;

-- name: GetMovement :one
SELECT m.*, EXISTS (SELECT 1 FROM ledger_movements u WHERE u.undoes_id = m.id)::boolean AS taken_back,
    coalesce((SELECT e.account FROM ledger_entries e WHERE e.movement_id = m.id AND e.account IN ('bank', 'cash', 'gateway')), '')::text AS method,
    coalesce((SELECT e.currency FROM ledger_entries e WHERE e.movement_id = m.id LIMIT 1), '')::text AS currency,
    coalesce((SELECT sum(e.amount) FROM ledger_entries e WHERE e.movement_id = m.id AND e.account IN ('bank', 'cash', 'gateway')), 0)::bigint AS amount
FROM ledger_movements m WHERE m.id = @id;

-- name: ListMovements :many
-- What happened on a customer's account, the newest first: how much more they owe by it, or
-- less.
SELECT m.id, m.kind, m.happened_at, m.note, coalesce(u.name, '')::text AS by_name,
    EXISTS (SELECT 1 FROM ledger_movements x WHERE x.undoes_id = m.id)::boolean AS taken_back,
    EXISTS (SELECT 1 FROM bank_entries b WHERE b.movement_id = m.id)::boolean AS from_bank,
    e.currency, coalesce(sum(e.amount) FILTER (WHERE e.account IN ('receivable', 'credit')), 0)::bigint AS amount,
    coalesce(max(e.account) FILTER (WHERE e.account IN ('bank', 'cash', 'gateway')), '')::text AS method,
    coalesce((array_agg(e.invoice_id) FILTER (WHERE e.invoice_id IS NOT NULL))[1], '00000000-0000-0000-0000-000000000000')::uuid AS invoice_id
FROM ledger_movements m JOIN ledger_entries e ON e.movement_id = m.id LEFT JOIN users u ON u.id = m.created_by
WHERE m.customer_id = @customer_id::uuid AND (sqlc.narg('seller_id')::uuid IS NULL OR m.seller_id = sqlc.narg('seller_id'))
GROUP BY m.id, u.name, e.currency
ORDER BY (m.happened_at AT TIME ZONE 'UTC')::date DESC, max(e.id) DESC
LIMIT 500;

-- name: AccountIsOpen :one
-- Whether a customer owes something, or is owed something.
SELECT EXISTS (SELECT 1 FROM ledger_entries WHERE customer_id = @customer_id::uuid AND account IN ('receivable', 'credit')
    GROUP BY account, currency, invoice_id HAVING sum(amount) <> 0)::boolean;

-- name: OpenWithOthers :many
-- The other firms with which something of a customer is open.
SELECT s.id, coalesce(nullif(s.trade_name, ''), s.legal_name)::text AS name FROM sellers s
WHERE s.id <> @seller_id AND EXISTS (SELECT 1 FROM ledger_entries e JOIN ledger_movements m ON m.id = e.movement_id
    WHERE m.seller_id = s.id AND e.customer_id = @customer_id::uuid AND e.account IN ('receivable', 'credit') GROUP BY e.account, e.currency, e.invoice_id HAVING sum(e.amount) <> 0)
ORDER BY s.created_at, s.id;

-- name: MovementOfKey :one
SELECT id FROM ledger_movements WHERE seller_id = @seller_id AND key = @key;

-- name: MovementsOfOpening :many
-- All sides of what was booked for a customer, the first ones first: an opening can be taken back as long as nothing
-- came after it.
SELECT m.id, m.key, m.kind, m.seller_id, m.note, m.created_at, m.undoes_id, EXISTS (SELECT 1 FROM ledger_movements u WHERE u.undoes_id = m.id)::boolean AS undone, e.account, e.invoice_id, e.currency, e.amount
FROM ledger_movements m JOIN ledger_entries e ON e.movement_id = m.id WHERE m.customer_id = @customer_id::uuid ORDER BY m.created_at, m.id, e.id;
