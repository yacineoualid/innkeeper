-- SPDX-License-Identifier: AGPL-3.0-only
-- Accounts with payment services (ADR-0049).

-- name: GetPaymentService :one
-- The one that is connected, with the name of the customer who can try it.
SELECT sqlc.embed(p), coalesce(o.name, '')::text AS trial_customer_name FROM payment_services p
LEFT JOIN organizations o ON o.id = p.trial_customer_id
WHERE p.seller_id = @seller_id AND p.disconnected_at IS NULL;

-- name: InsertPaymentService :exec
INSERT INTO payment_services (id, seller_id, service, account_id, account_name, country, real, public_key, key_sealed, key_hint, missing, checked_at, connected_at, connected_by)
VALUES (@id, @seller_id, @service, @account_id, @account_name, @country, @real, @public_key, @key_sealed, @key_hint, @missing, @now, @now, sqlc.narg('by'));

-- name: FormerPaymentService :one
-- The same account, if it was connected before.
SELECT * FROM payment_services WHERE seller_id = @seller_id AND service = @service AND account_id = @account_id AND real = @real AND disconnected_at IS NOT NULL
ORDER BY disconnected_at DESC LIMIT 1;

-- name: ReplacePaymentServiceKey :exec
-- Another key for an account, also for one that was disconnected.
UPDATE payment_services SET public_key = @public_key, key_sealed = @key_sealed, key_hint = @key_hint, account_name = @account_name, country = @country,
    missing = @missing, checked_at = @now, problem = '', problem_since = NULL, disconnected_at = NULL WHERE id = @id;

-- name: NotePaymentServiceCheck :exec
-- What the last look at the service showed. A problem keeps the time at which it began.
UPDATE payment_services SET account_name = @account_name, country = @country, missing = @missing, checked_at = @now, problem = '', problem_since = NULL
WHERE id = @id AND disconnected_at IS NULL;

-- name: NotePaymentServiceProblem :execrows
UPDATE payment_services SET problem = @problem::text, problem_since = coalesce(problem_since, @now) WHERE id = @id AND disconnected_at IS NULL AND problem <> @problem::text;

-- name: SetTrialCustomer :exec
UPDATE payment_services SET trial_customer_id = sqlc.narg('customer_id') WHERE id = @id;

-- name: DisconnectPaymentService :exec
UPDATE payment_services SET key_sealed = NULL, problem = '', problem_since = NULL, disconnected_at = @now::timestamptz WHERE id = @id;

-- name: PaymentServiceOf :one
-- One of a payment, also if it is not connected any more.
SELECT * FROM payment_services WHERE id = @id;

-- name: SetPaymentServiceNews :exec
UPDATE payment_services SET news_after = @news_after, news_at = @now::timestamptz WHERE id = @id;

-- name: InsertPayLink :exec
INSERT INTO pay_links (invoice_id) VALUES (@invoice_id) ON CONFLICT DO NOTHING;

-- name: GetPayLink :one
SELECT token FROM pay_links WHERE invoice_id = @invoice_id;

-- name: InvoiceOfPayLink :one
SELECT i.* FROM pay_links l JOIN invoices i ON i.id = l.invoice_id WHERE l.token = @token;

-- name: InsertAttempt :one
INSERT INTO payment_attempts (service_id, customer_id, invoice_id, currency, amount, real, by_itself, way_id, created_at, looked_at)
VALUES (@service_id, @customer_id::uuid, @invoice_id, @currency, @amount, @real, sqlc.narg('way_id')::uuid IS NOT NULL, sqlc.narg('way_id')::uuid, @now, @now)
RETURNING *;

-- name: GetAttempt :one
SELECT * FROM payment_attempts WHERE id = @id;

-- name: LockAttempt :one
SELECT * FROM payment_attempts WHERE id = @id FOR UPDATE;

-- name: OpenAttempt :one
-- The one with which a bill can still be paid.
SELECT * FROM payment_attempts WHERE invoice_id = @invoice_id AND state IN ('new', 'open', 'asked', 'moving');

-- name: AttemptOfPayment :one
SELECT * FROM payment_attempts WHERE service_id = @service_id AND payment_id = @payment_id::text;

-- name: NameAttempt :exec
-- The service has made the payment.
UPDATE payment_attempts SET payment_id = @payment_id::text, state = 'open' WHERE id = @id AND state = 'new';

-- name: SetAttempt :exec
UPDATE payment_attempts SET state = @state, moving_since = CASE WHEN @state = 'moving' THEN coalesce(moving_since, @now::timestamptz) END,
    way_kind = @way_kind, way_brand = @way_brand, way_last4 = @way_last4,
    refusal_code = @refusal_code, refusal_text = @refusal_text, refusal_next = @refusal_next,
    refused_at = CASE WHEN @refusal_code = '' THEN NULL WHEN refusal_code = @refusal_code THEN refused_at ELSE @now END,
    movement_id = sqlc.narg('movement_id'), problem = @problem, looked_at = @now,
    -- What Innkeeper does by itself is done once there is an answer.
    taken_at = CASE WHEN by_itself AND taken_at IS NULL AND (@state NOT IN ('new', 'open') OR @refusal_code <> '') THEN @now ELSE taken_at END,
    finished_at = CASE WHEN @state IN ('paid', 'cancelled', 'odd') THEN @now END
WHERE id = @id;

-- name: ListAttempts :many
-- The last one first, and of two at once the one that goes on.
SELECT * FROM payment_attempts WHERE invoice_id = @invoice_id ORDER BY created_at DESC, finished_at IS NOT NULL, id LIMIT 50;

-- name: AttemptsToLookAt :many
-- Those that are not finished and that nobody looked at for a while, and those for bills that
-- were paid in another way since, or of which something else is owed: these are cancelled.
SELECT p.id FROM payment_attempts p
WHERE p.service_id = @service_id AND p.finished_at IS NULL
    AND (p.looked_at < @before::timestamptz
        OR p.state <> 'moving' AND p.amount <> coalesce((SELECT sum(e.amount) FROM ledger_entries e WHERE e.invoice_id = p.invoice_id), 0))
ORDER BY p.looked_at LIMIT 500;

-- name: OddAttempts :many
SELECT sqlc.embed(p), coalesce(o.name, '')::text AS customer_name, i.number::text AS number
FROM payment_attempts p JOIN invoices i ON i.id = p.invoice_id LEFT JOIN organizations o ON o.id = p.customer_id
WHERE p.state = 'odd' ORDER BY p.finished_at DESC LIMIT 50;

-- name: AttemptsToEnd :many
-- Those that somebody could still pay, and that are not on their way.
SELECT * FROM payment_attempts WHERE service_id = @service_id AND state IN ('new', 'open', 'asked') ORDER BY created_at;

-- name: KeepWithAttempt :exec
-- Whoever pays wants it kept, and agreed to these words, or does not.
UPDATE payment_attempts SET keep = @keep, agreed_text = @agreed_text, agreed_at = CASE WHEN @keep THEN @now::timestamptz END, agreed_ip = CASE WHEN @keep THEN sqlc.narg('ip')::inet END
WHERE id = @id AND finished_at IS NULL;

-- name: GetPayer :one
SELECT payer_id FROM payers WHERE service_id = @service_id AND customer_id = @customer_id::uuid;

-- name: PayersToForget :many
SELECT payer_id FROM payers WHERE service_id = @service_id AND customer_id IS NULL LIMIT 100;

-- name: DeletePayer :exec
DELETE FROM payers WHERE service_id = @service_id AND payer_id = @payer_id;

-- name: InsertPayer :exec
INSERT INTO payers (service_id, customer_id, payer_id) VALUES (@service_id, @customer_id::uuid, @payer_id) ON CONFLICT DO NOTHING;

-- name: GetWay :one
-- The one that a customer keeps, at the service that is connected.
SELECT * FROM ways_to_pay WHERE customer_id = @customer_id::uuid AND service_id = @service_id AND removed_at IS NULL;

-- name: WayByID :one
SELECT * FROM ways_to_pay WHERE id = @id;

-- name: WayOfService :one
-- One by the service's name for it, if it is kept.
SELECT * FROM ways_to_pay WHERE service_id = @service_id AND way_id = @way_id AND removed_at IS NULL;

-- name: InsertWay :one
INSERT INTO ways_to_pay (service_id, customer_id, way_id, kind, brand, last4, ends_month, ends_year, agreed_text, agreed_at, agreed_on, agreed_ip)
VALUES (@service_id, @customer_id::uuid, @way_id, @kind, @brand, @last4, @ends_month, @ends_year, @agreed_text, @agreed_at, @agreed_on::date, @agreed_ip)
RETURNING id;

-- name: SetWay :exec
UPDATE ways_to_pay SET kind = @kind, brand = @brand, last4 = @last4, ends_month = @ends_month, ends_year = @ends_year WHERE id = @id;

-- name: RemoveWays :many
-- All that a customer has, which is one at most.
UPDATE ways_to_pay SET removed_at = @now::timestamptz WHERE customer_id = @customer_id::uuid AND removed_at IS NULL RETURNING *;

-- name: WaysToForget :many
-- Those that the service still has, though they were removed, or the customer was.
SELECT * FROM ways_to_pay WHERE service_id = @service_id AND forgotten_at IS NULL AND (removed_at IS NOT NULL OR customer_id IS NULL) ORDER BY agreed_at LIMIT 100;

-- name: ForgotWay :exec
UPDATE ways_to_pay SET removed_at = coalesce(removed_at, @now::timestamptz), forgotten_at = @now::timestamptz WHERE id = @id;

-- name: DropOldWays :execrows
-- The proof that somebody agreed is kept until no bank can ask for it any more.
DELETE FROM ways_to_pay w WHERE w.forgotten_at < @before::timestamptz AND NOT EXISTS (SELECT 1 FROM payment_attempts a WHERE a.way_id = w.id);

-- name: InsertKeepLink :one
INSERT INTO keep_links (service_id, customer_id, created_at, expires_at, created_by) VALUES (@service_id, @customer_id, @now, @expires_at, sqlc.narg('by')) RETURNING token;

-- name: GetKeepLink :one
SELECT * FROM keep_links WHERE token = @token;

-- name: LockKeepLink :one
SELECT * FROM keep_links WHERE token = @token FOR UPDATE;

-- name: BeginKeepLink :exec
UPDATE keep_links SET setup_id = @setup_id::text, agreed_text = @agreed_text, agreed_at = @now::timestamptz, agreed_ip = sqlc.narg('ip')::inet WHERE token = @token AND done_at IS NULL;

-- name: FinishKeepLink :exec
UPDATE keep_links SET done_at = @now::timestamptz WHERE token = @token;

-- name: KeepLinksToLookAt :many
-- Those that somebody began and whose browser never came back.
SELECT * FROM keep_links WHERE service_id = @service_id AND setup_id IS NOT NULL AND done_at IS NULL AND expires_at > @now::timestamptz AND agreed_at < @before::timestamptz ORDER BY created_at LIMIT 100;

-- name: DropOldKeepLinks :execrows
DELETE FROM keep_links WHERE expires_at < @before::timestamptz;

-- name: BillsToTake :many
-- Bills that are due, of customers who keep a way to pay that was there when they were not due
-- yet, and that it did not try by itself.
SELECT i.id, w.customer_id::uuid AS customer_id FROM invoices i JOIN ways_to_pay w ON w.customer_id = i.customer_id AND w.service_id = @service_id AND w.removed_at IS NULL
WHERE i.kind = 'invoice' AND i.number IS NOT NULL AND i.due_on BETWEEN w.agreed_on AND @today::date
    AND coalesce((SELECT sum(e.amount) FROM ledger_entries e WHERE e.invoice_id = i.id), 0) > 0
    AND NOT EXISTS (SELECT 1 FROM payment_attempts a WHERE a.invoice_id = i.id AND (a.way_id = w.id OR a.state = 'moving'))
ORDER BY i.due_on, i.issued_at, i.id LIMIT 1000;

-- name: AttemptsToTake :many
SELECT * FROM payment_attempts WHERE service_id = @service_id AND by_itself AND taken_at IS NULL AND finished_at IS NULL ORDER BY created_at LIMIT 1000;

-- name: TriedWith :one
-- Whether Innkeeper tried by itself to pay a bill with a way.
SELECT EXISTS (SELECT 1 FROM payment_attempts WHERE invoice_id = @invoice_id AND way_id = @way_id::uuid)::boolean;
