-- SPDX-License-Identifier: AGPL-3.0-only

-- name: GetFraudWarning :one
SELECT * FROM fraud_warnings WHERE attempt_id = @attempt_id;

-- name: SaveFraudWarning :exec
-- One that comes again, or after the bank has taken the money, opens it again.
INSERT INTO fraud_warnings (attempt_id, reason, taken, stopped, heard_at) VALUES (@attempt_id, @reason, @taken, @stopped, @now)
ON CONFLICT (attempt_id) DO UPDATE SET reason = @reason, taken = @taken, stopped = fraud_warnings.stopped OR @stopped, state = 'open', decided_at = NULL, decided_by = NULL;

-- name: ListFraudWarnings :many
SELECT sqlc.embed(w), p.payment_id, p.currency, p.amount, p.invoice_id, i.number, p.customer_id, coalesce(o.name, '')::text AS customer_name, coalesce(u.name, '')::text AS by_name
FROM fraud_warnings w JOIN payment_attempts p ON p.id = w.attempt_id JOIN invoices i ON i.id = p.invoice_id
LEFT JOIN organizations o ON o.id = p.customer_id LEFT JOIN users u ON u.id = w.decided_by
WHERE i.seller_id = @seller_id AND (w.state = 'open' OR w.decided_at > @since::timestamptz) AND (sqlc.narg('customer_id')::uuid IS NULL OR p.customer_id = sqlc.narg('customer_id'))
ORDER BY w.state <> 'open', w.heard_at DESC, w.attempt_id LIMIT 200;

-- name: DecideFraudWarnings :execrows
-- What the staff say of a customer is about all warnings that are open.
UPDATE fraud_warnings w SET state = @state, decided_at = @now::timestamptz, decided_by = @by::uuid
FROM payment_attempts p WHERE p.id = w.attempt_id AND p.customer_id = @customer_id::uuid AND w.state = 'open';

-- name: BillsToTakeBack :many
-- The bills of a customer, without credit notes, the last one first.
SELECT * FROM invoices WHERE customer_id = @customer_id::uuid AND kind = 'invoice' AND issued_at IS NOT NULL ORDER BY issued_at DESC, id;

-- name: WarningWaits :one
-- Whether somebody still has to decide about a warning of a customer's bank.
SELECT EXISTS (SELECT 1 FROM fraud_warnings w JOIN payment_attempts p ON p.id = w.attempt_id WHERE w.state = 'open' AND p.customer_id = @customer_id::uuid)::boolean;
