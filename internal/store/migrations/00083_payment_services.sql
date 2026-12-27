-- SPDX-License-Identifier: AGPL-3.0-only
-- Accounts with payment services, such as Stripe (ADR-0049, decisions 1 to 3).

-- +goose Up
CREATE TABLE payment_services (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    seller_id uuid NOT NULL REFERENCES sellers,
    service text NOT NULL CHECK (service IN ('stripe')),
    -- The account there, as the service names it, and what the host sees of it.
    account_id text NOT NULL,
    account_name text NOT NULL DEFAULT '',
    country text NOT NULL DEFAULT '',
    -- Real money moves with this key. If not, it is for trying out.
    real boolean NOT NULL,
    -- The key that every browser may have, and the secret one, sealed with the
    -- key-encryption key and bound to this row's ID. Its last letters tell people which.
    public_key text NOT NULL,
    key_sealed bytea,
    key_hint text NOT NULL,
    -- Rights that the key lacked at the last check, in the words of the service.
    missing text[] NOT NULL DEFAULT '{}',
    checked_at timestamptz NOT NULL,
    -- Why the service cannot be used, and since when; empty for nothing.
    problem text NOT NULL DEFAULT '',
    problem_since timestamptz,
    -- With a key for trying out: who sees the ways to pay.
    trial_customer_id uuid REFERENCES organizations ON DELETE SET NULL,
    connected_at timestamptz NOT NULL,
    connected_by uuid REFERENCES users ON DELETE SET NULL,
    -- What was paid through it stays in the books. The key is gone.
    disconnected_at timestamptz,
    CHECK ((key_sealed IS NULL) = (disconnected_at IS NOT NULL)),
    CHECK ((problem = '') = (problem_since IS NULL))
);
CREATE UNIQUE INDEX payment_services_one ON payment_services (seller_id) WHERE disconnected_at IS NULL;

-- +goose Down
DROP TABLE payment_services;
