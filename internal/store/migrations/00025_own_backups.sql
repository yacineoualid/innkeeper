-- SPDX-License-Identifier: AGPL-3.0-only
-- Backups of Innkeeper itself, and the recovery kit (ADR-0028, decision 11).

-- +goose Up

-- Without an account, it is Innkeeper's own: a repository's ID then names its
-- folder in the place.
ALTER TABLE backup_repositories ALTER COLUMN account_id DROP NOT NULL;
ALTER TABLE backups ALTER COLUMN account_id DROP NOT NULL;
CREATE UNIQUE INDEX backup_repositories_own ON backup_repositories (place_id) WHERE account_id IS NULL;
CREATE UNIQUE INDEX backups_own_going_on ON backups ((true)) WHERE account_id IS NULL AND state IN ('waiting', 'running');
CREATE INDEX backups_own ON backups (created_at DESC) WHERE account_id IS NULL;

-- What opens the backups of Innkeeper itself, in every place. The recovery kit
-- has it.
CREATE TABLE recovery_key (
    id boolean PRIMARY KEY DEFAULT true CHECK (id),
    sealed bytea NOT NULL,
    created_at timestamptz NOT NULL,
    -- When somebody last took the kit, who (nobody for the command line), and
    -- for which repository.
    kit_at timestamptz,
    kit_by uuid REFERENCES users ON DELETE SET NULL,
    kit_repository_id uuid REFERENCES backup_repositories
);

-- +goose Down

DROP TABLE recovery_key;
DELETE FROM backups WHERE account_id IS NULL;
DELETE FROM backup_repositories WHERE account_id IS NULL;
DROP INDEX backups_own;
DROP INDEX backups_own_going_on;
DROP INDEX backup_repositories_own;
ALTER TABLE backups ALTER COLUMN account_id SET NOT NULL;
ALTER TABLE backup_repositories ALTER COLUMN account_id SET NOT NULL;
