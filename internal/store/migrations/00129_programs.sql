-- SPDX-License-Identifier: AGPL-3.0-only
-- Programs of others, and their keys (ADR-0057). A program is a row among the users, so that all that
-- says who did something works as it is. It has no passkey, and no address that emails could reach.

-- +goose Up
ALTER TABLE users ADD COLUMN program boolean NOT NULL DEFAULT false;

CREATE TABLE programs (
    id uuid PRIMARY KEY REFERENCES users ON DELETE CASCADE,
    -- Whose it is; null for the host's.
    customer_id uuid REFERENCES organizations ON DELETE CASCADE,
    -- The one project that it is for; null for all.
    project_id uuid REFERENCES hosting_accounts ON DELETE CASCADE,
    -- What it may do, such as {"dns": 2}: 1 is see, 2 change, 3 all.
    may jsonb NOT NULL,
    -- Addresses and networks from which its keys work; none for all.
    only_from text[] NOT NULL DEFAULT '{}',
    made_by uuid REFERENCES users ON DELETE SET NULL,
    created_at timestamptz NOT NULL,
    stopped_at timestamptz,
    stopped_by_host boolean NOT NULL DEFAULT false
);
CREATE INDEX programs_customer ON programs (customer_id);
CREATE INDEX programs_project ON programs (project_id);

CREATE TABLE program_keys (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    program_id uuid NOT NULL REFERENCES programs ON DELETE CASCADE,
    -- SHA-256 of the key; the key itself is never stored.
    hash bytea NOT NULL UNIQUE,
    ending text NOT NULL,
    made_by uuid REFERENCES users ON DELETE SET NULL,
    created_at timestamptz NOT NULL,
    ends_at timestamptz,
    ended_at timestamptz,
    used_at timestamptz,
    used_from inet,
    -- For how many days before its end the owners were told of it, last.
    told_days integer
);
CREATE INDEX program_keys_program ON program_keys (program_id);
CREATE INDEX program_keys_ends ON program_keys (ends_at) WHERE ended_at IS NULL;

CREATE TABLE program_settings (
    one boolean PRIMARY KEY DEFAULT true CHECK (one),
    customers boolean NOT NULL DEFAULT true
);
INSERT INTO program_settings DEFAULT VALUES;

-- +goose Down
DROP TABLE program_settings;
DROP TABLE program_keys;
DROP TABLE programs;
DELETE FROM users WHERE program;
ALTER TABLE users DROP COLUMN program;
