-- SPDX-License-Identifier: AGPL-3.0-only

-- +goose Up

-- Databases and their users that come from other servers keep their names, which may have
-- capital letters and hyphens (ADR-0060, decision 10). Those that people make here still have
-- the form that ADR-0023 chose.
ALTER TABLE databases DROP CONSTRAINT databases_name_check;
ALTER TABLE databases ADD CONSTRAINT databases_name_check
    CHECK (name ~ '^[a-z][a-z0-9]{2,15}_[A-Za-z0-9][A-Za-z0-9_-]{0,45}$' AND length(name) <= 63);
ALTER TABLE database_users DROP CONSTRAINT database_users_name_check;
ALTER TABLE database_users ADD CONSTRAINT database_users_name_check
    CHECK (name ~ '^[a-z][a-z0-9]{2,15}_[A-Za-z0-9][A-Za-z0-9_-]{0,45}$' AND length(name) <= 63);

-- An account of another server that becomes a project here (ADR-0060).
CREATE TABLE moves (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    node_id uuid NOT NULL REFERENCES nodes ON DELETE CASCADE,
    -- The archive's file or folder on that server.
    arrival text NOT NULL,
    -- looking: the server reads the archive. looked: its list is there. unusable: it cannot be
    -- taken. moving: it goes into the project, which is held. failed: that broke off. moved: all
    -- is there, closed to visitors. live: open. given_up: the project was removed again.
    state text NOT NULL CHECK (state IN ('looking', 'looked', 'unusable', 'moving', 'failed', 'moved', 'live', 'given_up')),
    -- Why it is unusable or failed, as sentences.
    problem text NOT NULL DEFAULT '',
    -- The server knows the look, or the try to move, by this. Each has a new one.
    attempt uuid NOT NULL DEFAULT gen_random_uuid(),
    -- When it was first asked for that; until then nobody was.
    asked_at timestamptz,
    -- How far the server is, and with what.
    at text NOT NULL DEFAULT '',
    bytes_read bigint NOT NULL DEFAULT 0 CHECK (bytes_read >= 0),
    bytes bigint NOT NULL DEFAULT 0 CHECK (bytes >= 0),
    -- The account's name and its main domain, once they are known.
    account_name text NOT NULL DEFAULT '',
    domain text NOT NULL DEFAULT '',
    -- What the archive has, as JSON compressed with gzip.
    manifest bytea,
    -- What an import needs besides, sealed: crontabs and hashes of passwords. Once the move
    -- begins, the order for the server takes its place, which goes when all is there.
    contents_sealed bytea,
    order_sealed bytea,
    -- What somebody chose, the list as it was when the move began, and what came of it.
    choices jsonb NOT NULL DEFAULT '{}',
    lines jsonb NOT NULL DEFAULT '{}',
    result jsonb,
    -- The project, and the sites and jobs that wait in it for Go live.
    account_id uuid REFERENCES hosting_accounts ON DELETE SET NULL,
    sites uuid[] NOT NULL DEFAULT '{}',
    jobs uuid[] NOT NULL DEFAULT '{}',
    created_by uuid REFERENCES users ON DELETE SET NULL,
    created_at timestamptz NOT NULL,
    started_at timestamptz,
    ended_at timestamptz,
    live_at timestamptz,
    CHECK (state IN ('looking', 'looked', 'unusable') OR started_at IS NOT NULL)
);
-- One at a time for each archive, and one for each project.
CREATE UNIQUE INDEX moves_arrival ON moves (node_id, arrival) WHERE state IN ('looking', 'looked', 'unusable', 'moving', 'failed');
CREATE UNIQUE INDEX moves_account ON moves (account_id) WHERE state NOT IN ('given_up');
CREATE INDEX moves_open ON moves (state) WHERE state IN ('looking', 'moving');

-- +goose Down
DROP TABLE moves;
ALTER TABLE databases DROP CONSTRAINT databases_name_check;
ALTER TABLE databases ADD CONSTRAINT databases_name_check CHECK (name ~ '^[a-z][a-z0-9]{2,15}_[a-z][a-z0-9_]{0,31}$') NOT VALID;
ALTER TABLE database_users DROP CONSTRAINT database_users_name_check;
ALTER TABLE database_users ADD CONSTRAINT database_users_name_check CHECK (name ~ '^[a-z][a-z0-9]{2,15}_[a-z][a-z0-9_]{0,31}$') NOT VALID;
