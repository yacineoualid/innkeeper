-- SPDX-License-Identifier: AGPL-3.0-only
-- Withdrawals within 14 days (ADR-0051).

-- name: InsertWithdrawal :one
INSERT INTO withdrawals (received_at, how, by_user, name, contract, email, language, brand_id, seller_id) VALUES (@now, @how, sqlc.narg('by_user'), @name, @contract, @email, @language, @brand_id, @seller_id) RETURNING *;

-- name: CountWithdrawalsOf :one
SELECT count(*) FROM withdrawals WHERE lower(email) = lower(@email) AND received_at > @since AND how = 'page';

-- name: WithdrawalsToSee :many
-- Those that nobody looked at yet, those whose day has come, and those of which money is still to
-- go back.
SELECT id, state, seller_id FROM withdrawals
WHERE state = 'new' OR state = 'waits' AND stops_at <= @now::timestamptz OR state = 'done' AND sent < back AND NOT to_send
ORDER BY received_at, id LIMIT 200;

-- name: GetWithdrawal :one
SELECT * FROM withdrawals WHERE id = @id;

-- name: LockWithdrawal :one
SELECT * FROM withdrawals WHERE id = @id FOR UPDATE;

-- name: SetWithdrawal :exec
UPDATE withdrawals SET state = @state, customer_id = @customer_id, subscription_id = @subscription_id, what = @what, stops_at = sqlc.narg('stops_at') WHERE id = @id;

-- name: WithdrawalDone :exec
UPDATE withdrawals SET state = 'done', currency = @currency, back = @back WHERE id = @id;

-- name: WithdrawalSent :exec
-- What has gone back by now. What can come back is less if a debit bounced meanwhile.
UPDATE withdrawals SET sent = @sent, back = @back, to_send = @to_send WHERE id = @id;

-- name: ReceiptOfWithdrawal :exec
UPDATE withdrawals SET confirmed_at = @confirmed_at, problem = @problem WHERE id = @id;

-- name: WaitingWithdrawals :many
SELECT * FROM withdrawals WHERE customer_id = @customer_id::uuid AND state = 'waits' ORDER BY stops_at, id;

-- name: RefuseWithdrawal :execrows
UPDATE withdrawals SET state = 'refused' WHERE id = @id AND customer_id = @customer_id::uuid AND state = 'waits';

-- name: DropWaitingWithdrawal :exec
-- It ended in another way meanwhile.
UPDATE withdrawals SET state = 'closed', closed_at = @now::timestamptz WHERE subscription_id = @subscription_id::uuid AND state = 'waits';

-- name: CloseWithdrawal :execrows
UPDATE withdrawals SET state = CASE WHEN state = 'done' THEN 'done' ELSE 'closed' END, to_send = false, problem = '',
    sent = CASE WHEN to_send THEN back ELSE sent END, closed_at = @now::timestamptz, closed_by = @by
WHERE id = @id AND (state IN ('open', 'refused') OR to_send OR problem <> '');

-- name: ListWithdrawals :many
-- Those that wait for the staff, the oldest first.
SELECT sqlc.embed(w), coalesce(o.name, '')::text AS customer_name FROM withdrawals w LEFT JOIN organizations o ON o.id = w.customer_id
WHERE w.seller_id = @seller_id AND (w.state IN ('new', 'open', 'refused') OR w.to_send OR w.problem <> '' AND w.state <> 'closed') ORDER BY w.received_at, w.id LIMIT 200;

-- name: DeleteOldWithdrawals :exec
DELETE FROM withdrawals WHERE received_at < @before AND state IN ('done', 'closed');

-- name: OrdersToWithdraw :many
-- The orders of a customer since a time, with what they have of each now: it may have become
-- another product since. chain is all that it was and is.
WITH RECURSIVE became AS (
    SELECT o.id AS order_id, o.subscription_id AS id FROM orders o
    WHERE o.customer_id = @customer_id AND o.state IN ('waiting', 'accepted') AND o.accepted_at > @since::timestamptz AND o.subscription_id IS NOT NULL
    UNION
    SELECT b.order_id, n.id FROM became b JOIN subscriptions n ON n.follows_id = b.id
)
SELECT sqlc.embed(o), s.id AS living, (SELECT array_agg(c.id) FROM became c WHERE c.order_id = o.id)::uuid[] AS chain
FROM orders o JOIN became b ON b.order_id = o.id JOIN subscriptions s ON s.id = b.id AND s.ended_at IS NULL
ORDER BY o.accepted_at, o.id;

-- name: CustomerOfOrder :many
SELECT customer_id FROM orders WHERE seller_id = @seller_id AND number = ANY (@numbers::text[]) AND state IN ('waiting', 'accepted');

-- name: MovingFor :one
-- Money for a bill that is on its way.
SELECT coalesce(sum(amount), 0)::bigint FROM payment_attempts WHERE invoice_id = @invoice_id AND state = 'moving' AND real;

-- name: CustomerHasMoving :one
SELECT EXISTS (SELECT 1 FROM payment_attempts WHERE customer_id = @customer_id::uuid AND state = 'moving' AND real)::boolean;

-- name: HasTextOf :one
-- Whether a seller has a text of a role that holds.
SELECT EXISTS (SELECT 1 FROM terms t JOIN term_versions v ON v.terms_id = t.id WHERE t.seller_id = @seller_id AND t.role = @role AND t.retired_at IS NULL)::boolean;

-- name: InsertRenewalNotice :exec
INSERT INTO renewal_notices (subscription_id, since, after_less) VALUES (@subscription_id, @since, @after_less) ON CONFLICT DO NOTHING;

-- name: RenewalsToTell :many
-- The customers who have to hear that they can withdraw from a renewal.
SELECT DISTINCT s.customer_id FROM renewal_notices n JOIN subscriptions s ON s.id = n.subscription_id JOIN products p ON p.id = s.product_id
WHERE p.seller_id = @seller_id AND n.told_on IS NULL AND n.since <= @today AND s.ended_at IS NULL AND s.billed_to >= n.since ORDER BY s.customer_id;

-- name: RenewalNotices :many
-- The newest renewal of each thing that a customer has.
SELECT DISTINCT ON (n.subscription_id) n.* FROM renewal_notices n JOIN subscriptions s ON s.id = n.subscription_id
WHERE s.customer_id = @customer_id AND s.ended_at IS NULL AND n.since <= @today AND s.billed_to >= n.since ORDER BY n.subscription_id, n.since DESC;

-- name: ToldOfRenewal :exec
UPDATE renewal_notices SET told_on = @today::date WHERE subscription_id = @subscription_id AND since <= @since AND told_on IS NULL;
