-- SPDX-License-Identifier: AGPL-3.0-only
-- The shop, and what people ordered there (ADR-0051).

-- name: GetShopSettings :one
SELECT * FROM shop_settings WHERE seller_id = @seller_id;

-- name: SaveShopSettings :exec
INSERT INTO shop_settings (seller_id, open, wait_for_debits, updated_at) VALUES (@seller_id, @open, @wait_for_debits, @now)
ON CONFLICT (seller_id) DO UPDATE SET open = @open, wait_for_debits = @wait_for_debits, updated_at = @now;

-- name: InsertOrder :one
-- A customer who is one already has an ID, and the order one that their page made up. No row if it
-- is there.
INSERT INTO orders (id, customer_id, again, by_user, number, product_id, price_id, voucher_id, buyer, language, currency, gross, facts, agreed, ip, service_id, real, keep_text, begins, domain, created_at, looked_at)
VALUES (coalesce(sqlc.narg('id')::uuid, gen_random_uuid()), coalesce(sqlc.narg('customer_id')::uuid, gen_random_uuid()), sqlc.narg('customer_id')::uuid IS NOT NULL, sqlc.narg('by_user'),
    @number, @product_id, @price_id, sqlc.narg('voucher_id'), @buyer, @language, @currency, @gross, @facts::text[], @agreed, sqlc.narg('ip'), sqlc.narg('service_id'), @real, @keep_text, @begins, @domain, @now, @now)
ON CONFLICT (id) DO NOTHING RETURNING *;

-- name: SetOrderedSite :exec
-- How the site begins says nothing about the price: it can change until somebody pays.
UPDATE orders SET begins = @begins, domain = @domain WHERE id = @id AND state = 'open';

-- name: InsertOrderText :exec
INSERT INTO order_texts (order_id, version_id, agreed) VALUES (@order_id, @version_id, @agreed);

-- name: OrderTexts :many
-- The texts that go with an order, and what each is.
SELECT o.agreed, sqlc.embed(v), t.name, t.role FROM order_texts o
JOIN term_versions v ON v.id = o.version_id JOIN terms t ON t.id = v.terms_id
WHERE o.order_id = @order_id ORDER BY o.agreed DESC, lower(t.name), v.id;

-- name: OrderOfToken :one
SELECT * FROM orders WHERE token = @token;

-- name: GetOrder :one
SELECT * FROM orders WHERE id = @id;

-- name: LockOrder :one
SELECT * FROM orders WHERE id = @id FOR UPDATE;

-- name: OrderOfAttempt :one
SELECT * FROM orders WHERE attempt_id = @attempt_id;

-- name: NameOrderPayment :exec
UPDATE orders SET payment_id = @payment_id::text, payer_id = sqlc.narg('payer_id') WHERE id = @id AND payment_id IS NULL;

-- name: LookedAtOrder :exec
UPDATE orders SET state = @state, refusal = @refusal, looked_at = @now WHERE id = @id;

-- name: EndOrder :exec
-- It is over, and became nothing. Who it was goes with it, unless somebody is to hear of it, or
-- has to look.
UPDATE orders SET state = @state, problem = @problem, looked_at = @now, ended_at = @now::timestamptz,
    buyer = CASE WHEN @keep::boolean THEN buyer ELSE '{}' END WHERE id = @id;

-- name: AcceptOrder :exec
UPDATE orders SET state = @state, subscription_id = @subscription_id::uuid, refusal = '', looked_at = @now, accepted_at = coalesce(accepted_at, @now::timestamptz),
    paid_at = CASE WHEN @state = 'accepted' THEN @now::timestamptz END, site_next_at = @now::timestamptz WHERE id = @id;

-- name: OrderPaid :exec
-- The transfer came.
UPDATE orders SET state = 'accepted', looked_at = @now, paid_at = @now::timestamptz, site_next_at = @now::timestamptz WHERE id = @id AND state = 'waiting';

-- name: SitesToMake :many
-- The orders whose site is not there yet, and whose turn it is.
SELECT id FROM orders WHERE state = 'accepted' AND begins <> '' AND site_ready_at IS NULL AND site_next_at <= @now::timestamptz ORDER BY paid_at, id LIMIT 200;

-- name: NextSiteToMake :one
-- When it is the next one's turn.
SELECT site_next_at::timestamptz AS at FROM orders WHERE state = 'accepted' AND begins <> '' AND site_ready_at IS NULL AND site_next_at IS NOT NULL ORDER BY site_next_at LIMIT 1;

-- name: OrderedSiteMade :exec
UPDATE orders SET site_id = @site_id::uuid, domain_left_out = @domain_left_out, at_domain = @at_domain, site_next_at = @now::timestamptz WHERE id = @id;

-- name: OrderedSiteWaits :exec
UPDATE orders SET site_problem = @problem, site_next_at = @next::timestamptz WHERE id = @id;

-- name: OrderedSiteTold :exec
UPDATE orders SET site_told_at = @now::timestamptz WHERE id = @id;

-- name: OrderedSiteReady :exec
UPDATE orders SET site_ready_at = @now::timestamptz, site_problem = '', domain_left_out = @domain_left_out WHERE id = @id;

-- name: LapseOrder :exec
UPDATE orders SET state = 'lapsed', looked_at = @now, ended_at = @now::timestamptz WHERE id = @id AND state = 'waiting';

-- name: ForgetOrderer :exec
-- Whoever ordered heard that it is over.
UPDATE orders SET buyer = '{}' WHERE id = @id AND state = 'dropped';

-- name: ConfirmedOrder :exec
UPDATE orders SET confirmed_at = @now::timestamptz WHERE id = @id;

-- name: OrdersToLookAt :many
-- Those that nobody has paid since a time, and those that are on their way.
SELECT id FROM orders WHERE state = 'open' AND created_at < @before::timestamptz OR state = 'moving' AND looked_at <= @moving_before::timestamptz
ORDER BY looked_at LIMIT 200;

-- name: WaitingOrders :many
-- Those whose bill is paid by transfer, with what is owed for it, and whether the staff took all
-- of it back.
SELECT o.id, o.accepted_at,
    (SELECT coalesce(sum(c.gross), 0) >= i.gross FROM invoices c WHERE c.corrects_id = i.id AND c.number IS NOT NULL)::boolean AS credited, coalesce((SELECT sum(e.amount) FROM ledger_entries e WHERE e.invoice_id = o.invoice_id), 0)::bigint AS owed
FROM orders o JOIN invoices i ON i.id = o.invoice_id WHERE o.state = 'waiting' ORDER BY o.accepted_at, o.id;

-- name: WaitsForTransfer :one
-- Whether what a customer ordered is not paid yet, because they pay by transfer.
SELECT EXISTS (SELECT 1 FROM orders WHERE customer_id = @customer_id AND state = 'waiting');

-- name: OrdersToForget :many
SELECT * FROM orders WHERE state = 'dropped' AND ended_at < @before::timestamptz ORDER BY ended_at LIMIT 200;

-- name: DeleteOrder :exec
DELETE FROM orders WHERE id = @id AND state = 'dropped';

-- name: ListOrders :many
-- The newest first, for the staff.
SELECT o.id, o.number, o.state, o.problem, o.refusal, o.customer_id, o.invoice_id, o.currency, o.gross, o.language, o.real, (o.service_id IS NULL AND NOT o.again)::boolean AS transfer, o.again, o.created_at, o.accepted_at, o.begins, o.site_id, o.site_ready_at, o.site_problem,
    p.name AS product_name, coalesce(c.name, '')::text AS customer_name, coalesce(o.buyer->>'name', '')::text AS buyer_name, coalesce(i.number, '')::text AS invoice_number, coalesce(v.code, '')::text AS voucher
FROM orders o JOIN products p ON p.id = o.product_id
LEFT JOIN organizations c ON c.id = o.customer_id
LEFT JOIN invoices i ON i.id = o.invoice_id
LEFT JOIN vouchers v ON v.id = o.voucher_id
ORDER BY o.created_at DESC, o.id LIMIT @most;

-- name: CountHeldVouchers :one
-- How often a voucher stands in an order that somebody is about to pay.
SELECT count(*)::integer FROM orders WHERE voucher_id = @voucher_id::uuid AND (state = 'moving' OR state = 'open' AND created_at > @since::timestamptz);

-- name: OrderedWith :one
-- Whether an order has a product or a voucher.
SELECT EXISTS (SELECT 1 FROM orders WHERE product_id = sqlc.narg('product_id')::uuid OR voucher_id = sqlc.narg('voucher_id')::uuid)::boolean;

-- name: KnownEmail :one
-- Whether somebody with this address has or had something here.
SELECT EXISTS (
    SELECT 1 FROM subscriptions s
    WHERE s.customer_id IN (SELECT b.customer_id FROM buyers b WHERE lower(b.email) = lower(@email))
        OR s.customer_id IN (SELECT m.organization_id FROM memberships m JOIN users u ON u.id = m.user_id WHERE lower(u.email) = lower(@email))
)::boolean;

-- name: InsertOrderedCustomer :one
-- A customer whose ID was made up when they ordered. No row if another one has the name.
INSERT INTO organizations (id, name, kind, created_at) VALUES (@id, @name, 'customer', @now) ON CONFLICT DO NOTHING RETURNING *;

-- name: InsertOrderedAgreement :exec
INSERT INTO agreements (version_id, customer_id, customer_name, user_name, user_email, agreed_at, ip)
VALUES (@version_id, @customer_id::uuid, @customer_name, @user_name, @user_email, @agreed_at, @ip) ON CONFLICT (version_id, customer_id) DO NOTHING;

-- name: InsertOrderedAttempt :one
-- The payment of an order that has just become a bill: it is there at the service already.
INSERT INTO payment_attempts (id, service_id, customer_id, invoice_id, currency, amount, real, payment_id, state, keep, agreed_text, agreed_at, agreed_ip, created_at, looked_at)
VALUES (@id, @service_id, @customer_id::uuid, @invoice_id, @currency, @amount, @real, @payment_id::text, 'open', @keep, @agreed_text, sqlc.narg('agreed_at'), sqlc.narg('agreed_ip'), @created_at, @now)
RETURNING *;

-- name: BillOfOrder :one
-- Whether a bill is the first one of somebody who ordered in the shop.
SELECT EXISTS (SELECT 1 FROM orders WHERE invoice_id = @invoice_id AND state = 'accepted' AND NOT again);

-- name: CorrectAddress :many
-- Has the bills of those who ordered with a mistyped address go to the right one, and returns
-- their orders.
WITH wrong AS (
    UPDATE buyers b SET email = @email, updated_at = @now::timestamptz
    WHERE lower(b.email) = lower(@before)
        AND EXISTS (SELECT 1 FROM memberships m WHERE m.organization_id = b.customer_id AND m.user_id = @user_id AND m.role = 'owner')
        AND EXISTS (SELECT 1 FROM orders o WHERE o.customer_id = b.customer_id)
    RETURNING b.customer_id
)
SELECT o.id, o.number, o.customer_id, o.invoice_id, c.name AS customer FROM wrong w
JOIN orders o ON o.customer_id = w.customer_id AND o.state IN ('waiting', 'accepted')
JOIN organizations c ON c.id = w.customer_id ORDER BY o.created_at, o.id;

-- name: ConfirmOrderAgain :exec
UPDATE orders SET confirmed_at = NULL WHERE id = @id;

-- name: EmailOfOrder :one
-- Where to write about an order: what the customer has now, or what whoever ordered entered.
SELECT coalesce(nullif(b.email, ''), o.buyer->>'email', '')::text FROM orders o LEFT JOIN buyers b ON b.customer_id = o.customer_id WHERE o.id = @id;
