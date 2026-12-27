-- SPDX-License-Identifier: AGPL-3.0-only
-- Accounts with registrars, such as Openprovider (ADR-0053, decisions 1 to 4).
-- +goose Up
CREATE TABLE registrars (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    seller_id uuid NOT NULL REFERENCES sellers,
    kind text NOT NULL CHECK (kind IN ('openprovider', 'opensrs')),
    -- The account there, as the registrar names it, and what the host sees of it.
    account_id text NOT NULL,
    account_name text NOT NULL DEFAULT '',
    -- What is registered with it is not in the world.
    trial boolean NOT NULL,
    username text NOT NULL,
    -- The password or key, sealed with the key-encryption key and bound to this row's ID.
    secret_sealed bytea,
    -- What can be spent, at the last look that was answered.
    currency text NOT NULL CHECK (currency ~ '^[A-Z]{3}$'),
    balance bigint NOT NULL,
    checked_at timestamptz NOT NULL,
    -- Why it cannot be used, and since when; empty for nothing.
    problem text NOT NULL DEFAULT '',
    problem_since timestamptz,
    connected_at timestamptz NOT NULL,
    connected_by uuid REFERENCES users ON DELETE SET NULL,
    -- Domains that came through it stay what they are. The secret is gone.
    disconnected_at timestamptz,
    CHECK ((secret_sealed IS NULL) = (disconnected_at IS NOT NULL)),
    CHECK ((problem = '') = (problem_since IS NULL))
);
CREATE UNIQUE INDEX registrars_one ON registrars (seller_id, kind) WHERE disconnected_at IS NULL;
-- +goose Down
DROP TABLE registrars;
