-- SPDX-License-Identifier: AGPL-3.0-only

-- name: GetHostOrganization :one
SELECT * FROM organizations WHERE kind = 'host';

-- name: LockOrganization :exec
-- Serialises membership changes, so the owner count stays right.
SELECT id FROM organizations WHERE id = @id FOR UPDATE;

-- name: ListMembers :many
SELECT u.id, u.email, u.email_confirmed_at, u.name, m.role, m.created_at AS joined_at
FROM memberships m
JOIN users u ON u.id = m.user_id
WHERE m.organization_id = @organization_id
ORDER BY lower(u.name), u.id;

-- name: GetMember :one
SELECT u.id, u.email, u.email_confirmed_at, u.name, m.role, m.created_at AS joined_at
FROM memberships m
JOIN users u ON u.id = m.user_id
WHERE m.organization_id = @organization_id AND m.user_id = @user_id;

-- name: LastActivity :many
-- When each of the users last used a session. Users who never signed in
-- are missing.
SELECT user_id, max(last_seen_at)::timestamptz AS last_active_at
FROM sessions
WHERE user_id = ANY(@user_ids::uuid[])
GROUP BY user_id;

-- name: CountMembersWithRole :one
SELECT count(*) FROM memberships WHERE organization_id = @organization_id AND role = @role;

-- name: FirstMemberWithRole :one
-- The email address of who has had a role in the host organisation the longest
-- and can sign in.
SELECT u.email
FROM memberships m
JOIN users u ON u.id = m.user_id
JOIN organizations o ON o.id = m.organization_id
WHERE o.kind = 'host' AND m.role = @role AND u.disabled_at IS NULL
ORDER BY m.created_at, u.id
LIMIT 1;

-- name: UpdateMembershipRole :execrows
UPDATE memberships SET role = @role WHERE organization_id = @organization_id AND user_id = @user_id;

-- name: DeleteMembership :execrows
DELETE FROM memberships WHERE organization_id = @organization_id AND user_id = @user_id;

-- name: RevokeOpenInvitationsForEmail :exec
UPDATE invitations SET revoked_at = @now::timestamptz
WHERE organization_id = @organization_id AND account_id IS NULL AND lower(email) = lower(@email)
    AND accepted_at IS NULL AND revoked_at IS NULL;

-- name: InsertInvitation :one
INSERT INTO invitations (organization_id, email, role, token_hash, invited_by, created_at, expires_at)
VALUES (@organization_id, @email, @role, @token_hash, @invited_by, @now, @expires_at)
RETURNING *;

-- name: ListOpenInvitations :many
SELECT
    i.id, i.email, i.role, i.created_at, i.expires_at, i.invited_by,
    u.email AS inviter_email, u.name AS inviter_name
FROM invitations i
LEFT JOIN users u ON u.id = i.invited_by
WHERE i.organization_id = @organization_id AND i.account_id IS NULL
    AND i.accepted_at IS NULL AND i.revoked_at IS NULL AND i.expires_at > @now
ORDER BY i.created_at DESC, i.id;

-- name: RevokeInvitation :execrows
UPDATE invitations SET revoked_at = @now::timestamptz
WHERE id = @id AND organization_id = @organization_id AND account_id IS NULL
    AND accepted_at IS NULL AND revoked_at IS NULL AND expires_at > @now;

-- name: GetOpenInvitationByToken :one
SELECT
    i.id, i.organization_id, i.email, i.role, i.expires_at, i.account_id,
    o.name AS organization_name, o.kind AS organization_kind, o.brand_id,
    u.name AS inviter_name, a.name AS account_name,
    -- Not so if the link is the one on the page of an order.
    (i.token_hash = @token_hash AND i.proves)::boolean AS proves,
    coalesce(d.number, '')::text AS order_number, coalesce(d.language, '')::text AS order_language,
    coalesce(CASE WHEN NOT coalesce((d.buyer->>'firm')::boolean, false) THEN d.buyer->>'name' END, '')::text AS order_name,
    coalesce((SELECT CASE WHEN b.name <> '' THEN b.name ELSE (SELECT coalesce(nullif(s.trade_name, ''), s.legal_name) FROM sellers s ORDER BY s.created_at, s.id LIMIT 1) END FROM brands b WHERE b.id = o.brand_id), '')::text AS host
FROM invitations i
JOIN organizations o ON o.id = i.organization_id
LEFT JOIN orders d ON d.customer_id = i.organization_id AND i.role = 'owner' AND i.invited_by IS NULL
LEFT JOIN hosting_accounts a ON a.id = i.account_id
LEFT JOIN users u ON u.id = i.invited_by
WHERE (i.token_hash = @token_hash OR i.page_token_hash = @token_hash)
    AND o.brand_id = @brand_id
    AND i.accepted_at IS NULL AND i.revoked_at IS NULL AND i.expires_at > @now;

-- name: UseInvitation :one
-- Marks the invitation accepted, if it is still open, and returns it.
UPDATE invitations SET accepted_at = @now::timestamptz, accepted_by = @user_id
WHERE (token_hash = @token_hash OR page_token_hash = @token_hash)
    AND accepted_at IS NULL AND revoked_at IS NULL AND expires_at > @now
RETURNING *;
