-- SPDX-License-Identifier: AGPL-3.0-only
-- What is put back from backups (ADR-0028, decision 7).

-- +goose Up

-- A backup of the state before a restore in place is kept for seven days.
ALTER TABLE backups DROP CONSTRAINT backups_kind_check;
ALTER TABLE backups ADD CONSTRAINT backups_kind_check CHECK (kind IN ('nightly', 'manual', 'before_restore'));

CREATE TABLE restores (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    account_id uuid NOT NULL REFERENCES hosting_accounts,
    -- The backup that it is from, unless that is gone by now, and when it was
    -- made.
    backup_id uuid REFERENCES backups ON DELETE SET NULL,
    backup_at timestamptz NOT NULL,
    in_place boolean NOT NULL,
    -- What is put back: innkeeper.backup.v1.RestoreItem, as JSON.
    items jsonb NOT NULL,
    -- The folder in the home for what does not go in place.
    folder text NOT NULL,
    -- The backup of the state before; not set for a restore beside that.
    before_id uuid REFERENCES backups ON DELETE SET NULL,
    state text NOT NULL CHECK (state IN ('waiting', 'running', 'succeeded', 'incomplete', 'failed')),
    -- Why it failed, or what could not be made again.
    problem text NOT NULL DEFAULT '',
    created_by uuid REFERENCES users ON DELETE SET NULL,
    created_at timestamptz NOT NULL,
    started_at timestamptz,
    ended_at timestamptz,
    CHECK ((state IN ('waiting', 'running')) = (ended_at IS NULL))
);

CREATE INDEX restores_account ON restores (account_id, created_at DESC);
-- One at a time.
CREATE UNIQUE INDEX restores_going_on ON restores (account_id) WHERE state IN ('waiting', 'running');

-- +goose Down

DROP TABLE restores;
UPDATE backups SET kind = 'manual' WHERE kind = 'before_restore';
ALTER TABLE backups DROP CONSTRAINT backups_kind_check;
ALTER TABLE backups ADD CONSTRAINT backups_kind_check CHECK (kind IN ('nightly', 'manual'));
