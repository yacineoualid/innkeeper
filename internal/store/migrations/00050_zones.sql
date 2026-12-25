-- SPDX-License-Identifier: AGPL-3.0-only
-- Domains whose DNS is here (ADR-0036).

-- +goose Up
CREATE TABLE zones (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    account_id uuid NOT NULL REFERENCES hosting_accounts,
    -- Such as example.com, in lowercase and without a dot at its end.
    name text NOT NULL,
    -- The newest of its versions.
    version integer NOT NULL DEFAULT 1 CHECK (version > 0),
    -- What other name servers know the version by. It only grows, also when
    -- something else than the records changes, such as the name servers' names.
    serial bigint NOT NULL CHECK (serial BETWEEN 1 AND 4294967295),
    generation bigint NOT NULL DEFAULT 1,
    created_by uuid REFERENCES users ON DELETE SET NULL,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    removed_at timestamptz,
    -- No name server has it any more.
    deleted_at timestamptz
);
CREATE UNIQUE INDEX zones_name ON zones (name) WHERE removed_at IS NULL;
CREATE INDEX zones_account ON zones (account_id);
-- Who had a domain here before.
CREATE INDEX zones_removed ON zones (name, removed_at) WHERE removed_at IS NOT NULL;

CREATE TABLE zone_versions (
    zone_id uuid NOT NULL REFERENCES zones ON DELETE CASCADE,
    number integer NOT NULL CHECK (number > 0),
    -- An array of {name, type, ttl, data}, as internal/hosting/zone keeps them.
    records jsonb NOT NULL,
    added integer NOT NULL,
    removed integer NOT NULL,
    -- The version whose records it brought back.
    brought_back integer,
    created_by uuid REFERENCES users ON DELETE SET NULL,
    created_at timestamptz NOT NULL,
    PRIMARY KEY (zone_id, number)
);

-- +goose Down
DROP TABLE zone_versions;
DROP TABLE zones;
