-- SPDX-License-Identifier: AGPL-3.0-only
-- Servers, join tokens and the internal certificate authority (ADR-0012).

-- +goose Up
-- The internal CA: one row. The private key is sealed with the
-- key-encryption key, which is kept outside the database.
CREATE TABLE certificate_authority (
    id smallint PRIMARY KEY DEFAULT 1 CHECK (id = 1),
    certificate bytea NOT NULL,
    sealed_key bytea NOT NULL,
    created_at timestamptz NOT NULL
);

CREATE TABLE nodes (
    id uuid PRIMARY KEY,
    -- The host name the node had when it joined.
    name text NOT NULL,
    roles text[] NOT NULL DEFAULT '{}',
    enrolled_at timestamptz NOT NULL,
    removed_at timestamptz,
    -- Serials (hex) of the node's current certificate and the one before
    -- it. Only these two are accepted.
    cert_serial text NOT NULL,
    prev_cert_serial text,
    cert_expires_at timestamptz NOT NULL,
    agent_version text NOT NULL DEFAULT '',
    facts jsonb NOT NULL DEFAULT '{}',
    last_seen_at timestamptz,
    last_address inet
);

CREATE TABLE join_tokens (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    -- SHA-256 of the secret; the secret itself is never stored.
    token_hash bytea NOT NULL UNIQUE,
    roles text[] NOT NULL DEFAULT '{}',
    -- NULL when made on the server with `innkeeper-core join-token`.
    created_by uuid REFERENCES users ON DELETE SET NULL,
    created_at timestamptz NOT NULL,
    expires_at timestamptz NOT NULL,
    used_at timestamptz,
    node_id uuid REFERENCES nodes ON DELETE SET NULL,
    cancelled_at timestamptz
);

-- +goose Down
DROP TABLE join_tokens;
DROP TABLE nodes;
DROP TABLE certificate_authority;
