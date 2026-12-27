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

-- name: ReplacePaymentServiceKey :exec
UPDATE payment_services SET public_key = @public_key, key_sealed = @key_sealed, key_hint = @key_hint, account_name = @account_name, country = @country,
    missing = @missing, checked_at = @now, problem = '', problem_since = NULL WHERE id = @id;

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
