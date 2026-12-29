-- SPDX-License-Identifier: AGPL-3.0-only
-- Cancellations without a sign-in (ADR-0048).

-- name: InsertCancellation :one
INSERT INTO cancellations (received_at, extraordinary, reason, name, identity, contract, email, wanted_on, language, brand_id, seller_id)
VALUES (@now, @extraordinary, @reason, @name, @identity, @contract, @email, @wanted_on, @language, @brand_id, @seller_id) RETURNING id;

-- name: CountCancellationsOf :one
-- How many came in for an address since a time, whoever sells: so that nobody floods somebody.
SELECT count(*) FROM cancellations WHERE lower(email) = lower(@email) AND received_at > @since;

-- name: NewCancellations :many
SELECT * FROM cancellations WHERE state = 'new' ORDER BY received_at, id LIMIT 100;

-- name: LockCancellation :one
SELECT * FROM cancellations WHERE id = @id FOR UPDATE;

-- name: GetCancellation :one
SELECT * FROM cancellations WHERE id = @id;

-- name: CustomersOfAddress :many
-- Those of whom an address is an owner's, or the one for bills. Of all brands of a seller: whoever ends a
-- contract at the address of another one has ended it, too, and only that address hears of it.
SELECT o.id FROM organizations o JOIN brands t ON t.id = o.brand_id AND t.seller_id = @seller_id
WHERE o.kind = 'customer' AND (
    EXISTS (SELECT 1 FROM memberships m JOIN users u ON u.id = m.user_id WHERE m.organization_id = o.id AND m.role = 'owner' AND lower(u.email) = lower(@email))
    OR EXISTS (SELECT 1 FROM buyers b WHERE b.customer_id = o.id AND lower(b.email) = lower(@email)))
ORDER BY o.id;

-- name: DomainsOfProject :many
SELECT d.name FROM site_domains d JOIN sites s ON s.id = d.site_id WHERE s.account_id = @account_id AND s.removed_at IS NULL
UNION SELECT z.name FROM zones z WHERE z.account_id = @account_id AND z.removed_at IS NULL;

-- name: SetCancellation :exec
UPDATE cancellations SET state = @state, customer_id = @customer_id, subscription_id = @subscription_id, what = @what, ends_on = @ends_on WHERE id = @id;

-- name: ConfirmedCancellation :exec
UPDATE cancellations SET confirmed_at = @confirmed_at, problem = @problem WHERE id = @id;

-- name: CloseCancellation :execrows
UPDATE cancellations SET state = 'closed', closed_at = @now::timestamptz, closed_by = @by WHERE id = @id AND (state = 'open' OR state = 'entered' AND problem <> '');

-- name: ListCancellations :many
-- Those that wait for the staff, the oldest first: also those that were entered, but whose
-- confirmation could not be sent.
SELECT sqlc.embed(c), coalesce(o.name, '')::text AS customer_name FROM cancellations c LEFT JOIN organizations o ON o.id = c.customer_id
WHERE c.seller_id = @seller_id AND (c.state IN ('open', 'new') OR c.state = 'entered' AND c.problem <> '') ORDER BY c.received_at, c.id LIMIT 200;

-- name: DeleteOldCancellations :exec
DELETE FROM cancellations WHERE received_at < @before AND state IN ('entered', 'closed');
