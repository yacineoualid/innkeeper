-- SPDX-License-Identifier: AGPL-3.0-only

-- +goose Up

-- A running server whose accounts come here (ADR-0063). The private key for it is on the
-- server here that reaches it, and nowhere else.
CREATE TABLE old_servers (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    -- The server here that reaches it, and that its accounts come to.
    node_id uuid NOT NULL REFERENCES nodes ON DELETE CASCADE,
    host text NOT NULL CHECK (host <> ''),
    port integer NOT NULL CHECK (port BETWEEN 1 AND 65535),
    -- Our key's public part, and our address on the way there.
    public_key text NOT NULL DEFAULT '',
    from_address text NOT NULL DEFAULT '',
    -- Its own key, as authorized_keys has keys, what answers there, and when somebody
    -- compared the key's fingerprint.
    host_key text NOT NULL DEFAULT '',
    software text NOT NULL DEFAULT '',
    confirmed_at timestamptz,
    -- What is wrong with the way there, for people and as one word.
    problem text NOT NULL DEFAULT '',
    trouble text NOT NULL DEFAULT '' CHECK (trouble IN ('', 'away', 'other', 'not_let_in', 'no_panel', 'else', 'no_room')),
    -- How its accounts are fetched: how many at once, how fast all of them together (0 for as
    -- fast as it goes), whether nothing new begins, and whether what changed comes each night.
    at_once integer NOT NULL DEFAULT 2 CHECK (at_once BETWEEN 1 AND 5),
    megabytes_per_second integer NOT NULL DEFAULT 0 CHECK (megabytes_per_second BETWEEN 0 AND 10000),
    paused boolean NOT NULL DEFAULT false,
    nightly boolean NOT NULL DEFAULT false,
    night_at timestamptz,
    -- Nothing begins before this, as it did not answer.
    wait_until timestamptz,
    -- The look at what it has that goes on, when our server was asked for it, and what came of
    -- the last one: a list of internal/migrate/oldserver as JSON, compressed with gzip.
    look uuid,
    look_asked_at timestamptz,
    looked_at timestamptz,
    list bytea,
    created_by uuid REFERENCES users ON DELETE SET NULL,
    created_at timestamptz NOT NULL,
    CHECK (confirmed_at IS NULL OR host_key <> '')
);
CREATE UNIQUE INDEX old_servers_host ON old_servers (node_id, lower(host), port);

-- What becomes of its packages: a plan, or none if plan_id is null.
CREATE TABLE old_server_packages (
    old_server_id uuid NOT NULL REFERENCES old_servers ON DELETE CASCADE,
    name text NOT NULL,
    plan_id uuid REFERENCES plans ON DELETE CASCADE,
    PRIMARY KEY (old_server_id, name)
);

-- A project that came from such a server, and is not live yet: its server may overwrite its
-- files and databases with what is new over there.
ALTER TABLE hosting_accounts ADD COLUMN arriving boolean NOT NULL DEFAULT false;

ALTER TABLE moves
    ADD COLUMN old_server_id uuid REFERENCES old_servers ON DELETE SET NULL,
    -- The account's name there; empty for an archive.
    ADD COLUMN old_user text NOT NULL DEFAULT '',
    -- It goes on by itself, unless somebody has to decide something.
    ADD COLUMN by_itself boolean NOT NULL DEFAULT false,
    -- The project is here already, and gets what has changed.
    ADD COLUMN again boolean NOT NULL DEFAULT false,
    ADD COLUMN again_result jsonb,
    -- When its turn in the queue came last.
    ADD COLUMN turn_at timestamptz,
    ADD COLUMN fetched_at timestamptz;
-- waiting: an account of a running server waits for its turn.
ALTER TABLE moves DROP CONSTRAINT moves_state_check;
ALTER TABLE moves ADD CONSTRAINT moves_state_check CHECK (state IN ('waiting', 'looking', 'looked', 'unusable', 'moving', 'failed', 'moved', 'live', 'given_up'));
ALTER TABLE moves DROP CONSTRAINT moves_check;
ALTER TABLE moves ADD CONSTRAINT moves_check CHECK (state IN ('waiting', 'looking', 'looked', 'unusable') OR started_at IS NOT NULL);
DROP INDEX moves_arrival;
CREATE UNIQUE INDEX moves_arrival ON moves (node_id, arrival) WHERE old_user = '' AND state IN ('looking', 'looked', 'unusable', 'moving', 'failed');
CREATE UNIQUE INDEX moves_old_account ON moves (old_server_id, old_user) WHERE old_server_id IS NOT NULL AND state <> 'given_up';

-- +goose Down
DROP INDEX moves_old_account;
DELETE FROM moves WHERE old_user <> '';
DROP INDEX moves_arrival;
CREATE UNIQUE INDEX moves_arrival ON moves (node_id, arrival) WHERE state IN ('looking', 'looked', 'unusable', 'moving', 'failed');
ALTER TABLE moves DROP CONSTRAINT moves_check;
ALTER TABLE moves ADD CONSTRAINT moves_check CHECK (state IN ('looking', 'looked', 'unusable') OR started_at IS NOT NULL);
ALTER TABLE moves DROP CONSTRAINT moves_state_check;
ALTER TABLE moves ADD CONSTRAINT moves_state_check CHECK (state IN ('looking', 'looked', 'unusable', 'moving', 'failed', 'moved', 'live', 'given_up'));
ALTER TABLE moves DROP COLUMN old_server_id, DROP COLUMN old_user, DROP COLUMN by_itself, DROP COLUMN again, DROP COLUMN again_result, DROP COLUMN turn_at, DROP COLUMN fetched_at;
ALTER TABLE hosting_accounts DROP COLUMN arriving;
DROP TABLE old_server_packages;
DROP TABLE old_servers;
