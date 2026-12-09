-- SPDX-License-Identifier: AGPL-3.0-only
-- Identity, sessions and the audit log (ADR-0009).

-- +goose Up

-- One row describing this installation.
CREATE TABLE installation (
    id boolean PRIMARY KEY DEFAULT true CHECK (id),
    created_at timestamptz NOT NULL DEFAULT now()
);
INSERT INTO installation DEFAULT VALUES;

-- One-time tokens that allow creating the first administrator.
CREATE TABLE setup_tokens (
    token_hash bytea PRIMARY KEY,
    created_at timestamptz NOT NULL DEFAULT now(),
    expires_at timestamptz NOT NULL,
    used_at timestamptz
);

CREATE TABLE organizations (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    name text NOT NULL,
    kind text NOT NULL CHECK (kind IN ('host', 'reseller', 'customer')),
    created_at timestamptz NOT NULL DEFAULT now()
);
-- Exactly one organization runs the installation.
CREATE UNIQUE INDEX organizations_single_host ON organizations ((true)) WHERE kind = 'host';

CREATE TABLE users (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    email text NOT NULL,
    name text NOT NULL,
    -- Random WebAuthn user handle; never the primary key.
    webauthn_handle bytea NOT NULL UNIQUE,
    created_at timestamptz NOT NULL DEFAULT now(),
    disabled_at timestamptz
);
CREATE UNIQUE INDEX users_email_unique ON users (lower(email));

CREATE TABLE memberships (
    user_id uuid NOT NULL REFERENCES users ON DELETE CASCADE,
    organization_id uuid NOT NULL REFERENCES organizations ON DELETE CASCADE,
    role text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, organization_id)
);
CREATE INDEX memberships_organization_id ON memberships (organization_id);

CREATE TABLE passkeys (
    -- The WebAuthn credential ID.
    id bytea PRIMARY KEY,
    user_id uuid NOT NULL REFERENCES users ON DELETE CASCADE,
    name text NOT NULL DEFAULT '',
    -- The verified credential: public key, flags, signature counter.
    credential jsonb NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    last_used_at timestamptz
);
CREATE INDEX passkeys_user_id ON passkeys (user_id);

-- State kept between the "begin" and "finish" steps of a passkey ceremony.
CREATE TABLE webauthn_ceremonies (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    kind text NOT NULL CHECK (kind IN ('first_admin', 'sign_in')),
    session_data jsonb NOT NULL,
    -- For first_admin: the user to create once the passkey is verified.
    user_name text NOT NULL DEFAULT '',
    user_email text NOT NULL DEFAULT '',
    user_handle bytea,
    setup_token_hash bytea,
    created_at timestamptz NOT NULL DEFAULT now(),
    expires_at timestamptz NOT NULL
);
CREATE INDEX webauthn_ceremonies_expires_at ON webauthn_ceremonies (expires_at);

CREATE TABLE sessions (
    -- SHA-256 of the token in the cookie; the token itself is never stored.
    token_hash bytea PRIMARY KEY,
    id uuid NOT NULL UNIQUE DEFAULT gen_random_uuid(),
    user_id uuid NOT NULL REFERENCES users ON DELETE CASCADE,
    created_at timestamptz NOT NULL,
    last_seen_at timestamptz NOT NULL,
    expires_at timestamptz NOT NULL,
    revoked_at timestamptz,
    user_agent text NOT NULL DEFAULT '',
    ip_address inet
);
CREATE INDEX sessions_user_id ON sessions (user_id);

-- Append-only, hash-chained record of security-relevant actions.
CREATE TABLE audit_events (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    occurred_at timestamptz NOT NULL,
    -- No foreign keys: events outlive the users and objects they mention.
    actor_user_id uuid,
    actor_ip inet,
    action text NOT NULL,
    target_type text NOT NULL DEFAULT '',
    target_id text NOT NULL DEFAULT '',
    details jsonb NOT NULL DEFAULT '{}',
    prev_hash bytea NOT NULL,
    hash bytea NOT NULL UNIQUE
);

-- +goose StatementBegin
CREATE FUNCTION audit_events_append_only() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'audit_events is append-only';
END
$$;
-- +goose StatementEnd

CREATE TRIGGER audit_events_no_change BEFORE UPDATE OR DELETE ON audit_events
    FOR EACH ROW EXECUTE FUNCTION audit_events_append_only();
CREATE TRIGGER audit_events_no_truncate BEFORE TRUNCATE ON audit_events
    FOR EACH STATEMENT EXECUTE FUNCTION audit_events_append_only();

-- +goose Down
DROP TABLE audit_events;
DROP FUNCTION audit_events_append_only;
DROP TABLE sessions;
DROP TABLE webauthn_ceremonies;
DROP TABLE passkeys;
DROP TABLE memberships;
DROP TABLE users;
DROP TABLE organizations;
DROP TABLE setup_tokens;
DROP TABLE installation;
