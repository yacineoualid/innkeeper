-- SPDX-License-Identifier: AGPL-3.0-only
-- Whose an email address is (ADR-0051, decision 20).

-- name: ConfirmAddress :one
-- Gives an account an address that is its own, and returns the one from before.
WITH was AS (SELECT u.id, u.email, u.email_confirmed_at FROM users u WHERE u.id = @id FOR UPDATE)
UPDATE users u SET email = @email, email_confirmed_at = @now::timestamptz FROM was WHERE u.id = was.id
RETURNING was.email AS old_email, was.email_confirmed_at AS old_confirmed_at;

-- name: InsertAddressRequest :one
INSERT INTO address_requests (user_id, email, created_at) VALUES (@user_id, @email, @now) RETURNING id;

-- name: CountAddressRequests :one
SELECT count(*) FROM address_requests WHERE user_id = @user_id AND created_at > @since::timestamptz;

-- name: DeleteOldAddressRequests :exec
DELETE FROM address_requests WHERE created_at < @before::timestamptz;

-- name: GetAddressRequest :one
-- One that waits to be sent, with whose it is, and whether the address is another account's.
SELECT r.id, r.user_id, r.email, r.created_at, u.email AS now_email, u.email_confirmed_at, u.brand_id,
    EXISTS (SELECT 1 FROM users o WHERE o.brand_id = u.brand_id AND lower(o.email) = lower(r.email) AND o.email_confirmed_at IS NOT NULL AND o.id <> r.user_id)::boolean AS taken
FROM address_requests r JOIN users u ON u.id = r.user_id AND u.disabled_at IS NULL
WHERE r.id = @id AND r.used_at IS NULL;

-- name: SetAddressToken :exec
UPDATE address_requests SET token_hash = @token_hash WHERE id = @id;

-- name: UseAddressRequest :one
-- Only the last one that somebody asked for counts.
UPDATE address_requests r SET used_at = @now::timestamptz
WHERE r.token_hash = @token_hash AND r.user_id = @user_id AND r.used_at IS NULL AND r.created_at > @since::timestamptz
    AND NOT EXISTS (SELECT 1 FROM address_requests n WHERE n.user_id = r.user_id AND n.created_at > r.created_at)
RETURNING r.email;

-- name: AddressRequestOf :one
-- Whose a link is, as long as it can be used.
SELECT r.user_id FROM address_requests r
WHERE r.token_hash = @token_hash AND r.used_at IS NULL AND r.created_at > @since::timestamptz;

-- name: InvitationToConfirm :one
-- An invitation that somebody accepted on the page of their order. The link in the email then
-- shows that the address is theirs.
SELECT i.id, i.email, i.accepted_by, i.expires_at, coalesce(d.number, '')::text AS order_number, coalesce(d.language, '')::text AS order_language,
    coalesce((SELECT CASE WHEN b.name <> '' THEN b.name ELSE (SELECT coalesce(nullif(s.trade_name, ''), s.legal_name) FROM sellers s ORDER BY s.created_at, s.id LIMIT 1) END FROM brands b WHERE b.id = u.brand_id), '')::text AS host
FROM invitations i JOIN users u ON u.id = i.accepted_by
LEFT JOIN orders d ON d.customer_id = i.organization_id AND i.role = 'owner' AND i.invited_by IS NULL
WHERE i.token_hash = @token_hash AND u.brand_id = @brand_id AND i.proves AND i.revoked_at IS NULL AND i.expires_at > @now::timestamptz
    AND u.email_confirmed_at IS NULL AND lower(u.email) = lower(i.email);

-- name: OwnerOfOrder :one
-- The invitation of whoever ordered.
SELECT i.id, i.accepted_at, (i.revoked_at IS NULL AND i.expires_at > @now::timestamptz)::boolean AS holds FROM invitations i
WHERE i.organization_id = @customer_id AND i.account_id IS NULL AND i.role = 'owner' AND i.invited_by IS NULL
ORDER BY i.created_at LIMIT 1;

-- name: RenewOwnerInvitation :one
-- The transfer for an order came: the link in the email holds for as long as if it had just been
-- sent. Returns whether it had not any more.
WITH was AS (
    SELECT i.id, i.expires_at FROM invitations i
    WHERE i.organization_id = @customer_id AND i.account_id IS NULL AND i.role = 'owner' AND i.invited_by IS NULL AND i.accepted_at IS NULL AND i.revoked_at IS NULL
    ORDER BY i.created_at LIMIT 1 FOR UPDATE
)
UPDATE invitations i SET expires_at = @expires_at FROM was WHERE i.id = was.id
RETURNING i.id, (was.expires_at <= @now::timestamptz)::boolean AS was_over;

-- name: SetPageToken :execrows
UPDATE invitations SET page_token_hash = @token_hash
WHERE id = @id AND accepted_at IS NULL AND revoked_at IS NULL AND expires_at > @now::timestamptz;

-- name: PeopleWithEmail :many
-- All accounts of a brand that say that an address is theirs.
SELECT * FROM users WHERE brand_id = @brand_id AND lower(email) = lower(@email) ORDER BY email_confirmed_at NULLS LAST, created_at, id;

-- name: LanguageOfUser :one
-- That of the bills of the first customer of which somebody is an owner.
SELECT b.language FROM memberships m JOIN buyers b ON b.customer_id = m.organization_id
WHERE m.user_id = @user_id AND m.role = 'owner' ORDER BY m.created_at, b.customer_id LIMIT 1;
