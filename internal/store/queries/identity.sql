-- SPDX-License-Identifier: AGPL-3.0-only

-- name: CountUsers :one
SELECT count(*) FROM users;

-- name: LockInstallation :exec
-- Serialises first-admin creation.
SELECT id FROM installation FOR UPDATE;

-- name: DeleteUnusedSetupTokens :exec
DELETE FROM setup_tokens WHERE used_at IS NULL;

-- name: InsertSetupToken :exec
INSERT INTO setup_tokens (token_hash, created_at, expires_at)
VALUES (@token_hash, @now, @expires_at);

-- name: IsSetupTokenValid :one
SELECT EXISTS (
    SELECT 1 FROM setup_tokens
    WHERE token_hash = @token_hash AND used_at IS NULL AND expires_at > @now
);

-- name: UseSetupToken :execrows
UPDATE setup_tokens SET used_at = @now::timestamptz
WHERE token_hash = @token_hash AND used_at IS NULL AND expires_at > @now;

-- name: InsertUser :one
INSERT INTO users (brand_id, email, email_confirmed_at, name, webauthn_handle, created_at)
VALUES (@brand_id, @email, sqlc.narg('confirmed_at'), @name, @webauthn_handle, @now)
RETURNING *;

-- name: GetUser :one
SELECT * FROM users WHERE id = @id;

-- name: GetUserByWebAuthnHandle :one
SELECT * FROM users WHERE webauthn_handle = @webauthn_handle;

-- name: GetUserByEmail :one
-- Whoever has shown that the address is theirs, of those of a brand.
SELECT * FROM users WHERE brand_id = @brand_id AND lower(email) = lower(@email) AND email_confirmed_at IS NOT NULL;

-- name: LockUser :exec
-- Serialises changes to a user's passkeys.
SELECT id FROM users WHERE id = @id FOR UPDATE;

-- name: InsertOrganization :one
INSERT INTO organizations (name, kind, brand_id, reseller_id, created_at)
VALUES (@name, @kind, @brand_id, sqlc.narg('reseller_id'), @now)
RETURNING *;

-- name: InsertMembership :exec
INSERT INTO memberships (user_id, organization_id, role, created_at)
VALUES (@user_id, @organization_id, @role, @now);

-- name: InsertPasskey :one
-- It works at the address that the brand of the account has now.
INSERT INTO passkeys (id, user_id, name, credential, created_at, host)
VALUES (@id, @user_id, @name, @credential, @now, (SELECT coalesce(b.host, '') FROM users u JOIN brands b ON b.id = u.brand_id WHERE u.id = @user_id))
RETURNING *;

-- name: ListPasskeysForUser :many
-- Those that work: some may be from before the account went to another brand, or the brand to
-- another address.
SELECT p.* FROM passkeys p JOIN users u ON u.id = p.user_id JOIN brands b ON b.id = u.brand_id AND coalesce(b.host, '') = p.host
WHERE p.user_id = @user_id ORDER BY p.created_at, p.id;

-- name: CountPasskeysForUser :one
SELECT count(*) FROM passkeys p JOIN users u ON u.id = p.user_id JOIN brands b ON b.id = u.brand_id AND coalesce(b.host, '') = p.host WHERE p.user_id = @user_id;

-- name: RenamePasskey :execrows
UPDATE passkeys SET name = @name WHERE id = @id AND user_id = @user_id;

-- name: DeletePasskey :execrows
DELETE FROM passkeys WHERE id = @id AND user_id = @user_id;

-- name: UpdatePasskeyAfterUse :exec
UPDATE passkeys SET credential = @credential, last_used_at = @now::timestamptz WHERE id = @id;

-- name: DeleteExpiredCeremonies :exec
DELETE FROM webauthn_ceremonies WHERE expires_at <= @now;

-- name: KeepNewestSignIns :exec
-- Deletes the oldest open sign-ins beyond the newest @keep. Everything else that
-- opens a ceremony needs a session or a link, so strangers cannot push it out.
DELETE FROM webauthn_ceremonies WHERE id IN (
    SELECT id FROM webauthn_ceremonies WHERE kind = 'sign_in'
    ORDER BY expires_at DESC, id OFFSET @keep::int
);

-- name: InsertCeremony :one
INSERT INTO webauthn_ceremonies (
    kind, session_data, user_name, user_email, user_handle, user_id, token_hash, created_at, expires_at
) VALUES (
    @kind, @session_data, @user_name, @user_email, @user_handle, @user_id, @token_hash, @now, @expires_at
)
RETURNING id;

-- name: TakeCeremony :one
-- Deletes and returns the ceremony, so each one can be finished only once.
DELETE FROM webauthn_ceremonies
WHERE id = @id AND kind = @kind AND expires_at > @now
RETURNING *;
