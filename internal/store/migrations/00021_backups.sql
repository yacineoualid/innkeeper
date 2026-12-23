-- SPDX-License-Identifier: AGPL-3.0-only
-- Backups of projects (ADR-0028): where they go, each project's repository
-- there, and the backups.

-- +goose Up

-- A place where backups go or went. The one in use is the setup answer; when
-- that changes, the earlier ones stay here, so that what is in them can still
-- be read.
CREATE TABLE backup_places (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    kind text NOT NULL CHECK (kind IN ('directory', 's3')),
    directory text NOT NULL DEFAULT '',
    endpoint text NOT NULL DEFAULT '',
    bucket text NOT NULL DEFAULT '',
    -- The rest of a bucket's can change, and it is the same place still.
    region text NOT NULL DEFAULT '',
    access_key_id text NOT NULL DEFAULT '',
    -- The secret access key, sealed with the key-encryption key.
    secret_sealed bytea,
    -- What the server found when it last tried the place, and when.
    same_disk boolean NOT NULL DEFAULT false,
    -- Whether a bucket keeps what is deleted; empty if it did not say.
    old_versions text NOT NULL DEFAULT '' CHECK (old_versions IN ('', 'kept', 'not_kept')),
    tried_at timestamptz,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    CHECK ((kind = 'directory') = (directory <> '')),
    CHECK ((kind = 's3') = (bucket <> '')),
    CHECK ((kind = 's3') = (secret_sealed IS NOT NULL)),
    UNIQUE (kind, directory, endpoint, bucket)
);

-- A project's repository in a place, with a password of its own.
CREATE TABLE backup_repositories (
    id uuid PRIMARY KEY,
    account_id uuid NOT NULL REFERENCES hosting_accounts,
    place_id uuid NOT NULL REFERENCES backup_places,
    password_sealed bytea NOT NULL,
    stored_bytes bigint NOT NULL DEFAULT 0,
    -- When data that no backup needs was last removed.
    pruned_at timestamptz,
    -- When part of the data was last read back, which part, and what was
    -- wrong; empty if nothing was.
    checked_at timestamptz,
    checked_part integer NOT NULL DEFAULT 0,
    damage text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL,
    UNIQUE (account_id, place_id)
);

CREATE TABLE backups (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    account_id uuid NOT NULL REFERENCES hosting_accounts,
    -- Not set while it waits: the place is the one in use when it starts.
    repository_id uuid REFERENCES backup_repositories,
    kind text NOT NULL CHECK (kind IN ('nightly', 'manual')),
    state text NOT NULL CHECK (state IN ('waiting', 'running', 'succeeded', 'incomplete', 'failed')),
    -- The snapshot's ID in the repository.
    snapshot text NOT NULL DEFAULT '',
    files bigint NOT NULL DEFAULT 0,
    bytes bigint NOT NULL DEFAULT 0,
    added_bytes bigint NOT NULL DEFAULT 0,
    -- Why it failed, or what is missing.
    problem text NOT NULL DEFAULT '',
    created_by uuid REFERENCES users ON DELETE SET NULL,
    created_at timestamptz NOT NULL,
    started_at timestamptz,
    ended_at timestamptz,
    CHECK ((state IN ('succeeded', 'incomplete')) = (snapshot <> '')),
    CHECK ((state = 'waiting') = (started_at IS NULL AND ended_at IS NULL)),
    CHECK ((state IN ('waiting', 'running')) = (ended_at IS NULL))
);

CREATE INDEX backups_account ON backups (account_id, created_at DESC);
CREATE INDEX backups_repository ON backups (repository_id);
-- One at a time.
CREATE UNIQUE INDEX backups_going_on ON backups (account_id) WHERE state IN ('waiting', 'running');

ALTER TABLE hosting_accounts ADD COLUMN nightly_backups boolean NOT NULL DEFAULT true;

-- +goose Down

ALTER TABLE hosting_accounts DROP COLUMN nightly_backups;
DROP TABLE backups;
DROP TABLE backup_repositories;
DROP TABLE backup_places;
