-- SPDX-License-Identifier: AGPL-3.0-only
-- Step-up, more passkey ceremonies, staff invitations and recovery links
-- (ADR-0010).

-- +goose Up

-- When the session's user last used a passkey: to sign in or to confirm.
ALTER TABLE sessions ADD COLUMN verified_at timestamptz;
UPDATE sessions SET verified_at = created_at;
ALTER TABLE sessions ALTER COLUMN verified_at SET NOT NULL;

-- Ceremonies now also confirm a user, add a passkey, accept an invitation
-- or recover an account. token_hash holds the setup, invitation or recovery
-- token that the ceremony will use up; user_id the existing user, if any.
ALTER TABLE webauthn_ceremonies RENAME COLUMN setup_token_hash TO token_hash;
ALTER TABLE webauthn_ceremonies ADD COLUMN user_id uuid REFERENCES users ON DELETE CASCADE;
ALTER TABLE webauthn_ceremonies DROP CONSTRAINT webauthn_ceremonies_kind_check;
ALTER TABLE webauthn_ceremonies ADD CONSTRAINT webauthn_ceremonies_kind_check
    CHECK (kind IN ('first_admin', 'sign_in', 'verify', 'add_passkey', 'invitation', 'recovery'));

CREATE TABLE invitations (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id uuid NOT NULL REFERENCES organizations ON DELETE CASCADE,
    email text NOT NULL,
    role text NOT NULL,
    -- SHA-256 of the token in the link; the token itself is never stored.
    token_hash bytea NOT NULL UNIQUE,
    invited_by uuid REFERENCES users ON DELETE SET NULL,
    created_at timestamptz NOT NULL,
    expires_at timestamptz NOT NULL,
    accepted_at timestamptz,
    accepted_by uuid REFERENCES users ON DELETE SET NULL,
    revoked_at timestamptz
);
-- At most one open invitation per address and organisation.
CREATE UNIQUE INDEX invitations_one_open ON invitations (organization_id, lower(email))
    WHERE accepted_at IS NULL AND revoked_at IS NULL;

-- One-time links that let a user add a passkey after losing theirs.
CREATE TABLE recovery_tokens (
    token_hash bytea PRIMARY KEY,
    user_id uuid NOT NULL REFERENCES users ON DELETE CASCADE,
    created_at timestamptz NOT NULL,
    expires_at timestamptz NOT NULL,
    used_at timestamptz
);
CREATE INDEX recovery_tokens_user_id ON recovery_tokens (user_id);

-- +goose Down
DROP TABLE recovery_tokens;
DROP TABLE invitations;
DELETE FROM webauthn_ceremonies WHERE kind NOT IN ('first_admin', 'sign_in');
ALTER TABLE webauthn_ceremonies DROP CONSTRAINT webauthn_ceremonies_kind_check;
ALTER TABLE webauthn_ceremonies ADD CONSTRAINT webauthn_ceremonies_kind_check
    CHECK (kind IN ('first_admin', 'sign_in'));
ALTER TABLE webauthn_ceremonies DROP COLUMN user_id;
ALTER TABLE webauthn_ceremonies RENAME COLUMN token_hash TO setup_token_hash;
ALTER TABLE sessions DROP COLUMN verified_at;
