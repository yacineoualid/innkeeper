-- SPDX-License-Identifier: AGPL-3.0-only
-- Projects that are backed up before they are removed, and can come back for a
-- while (ADR-0028, decisions 11 and 12).

-- +goose Up

ALTER TABLE hosting_accounts
    -- It is to be removed once its last backup is made: since when, and who
    -- asked.
    ADD COLUMN leaving_since timestamptz,
    ADD COLUMN leaving_by uuid REFERENCES users ON DELETE SET NULL,
    -- Why it was not removed when that was last asked for.
    ADD COLUMN removal_problem text NOT NULL DEFAULT '',
    -- It was removed, and its backups and its rows are kept until then, so that
    -- it can come back. Not set if nothing is left to bring back.
    ADD COLUMN kept_until timestamptz,
    -- When its backups were last to be deleted, and why they could not be.
    ADD COLUMN delete_tried_at timestamptz,
    ADD COLUMN delete_problem text NOT NULL DEFAULT '',
    -- Its data is still to come back: nothing of it runs until then.
    ADD COLUMN held boolean NOT NULL DEFAULT false,
    ADD CONSTRAINT hosting_accounts_leaving CHECK (leaving_since IS NULL OR removed_at IS NULL),
    ADD CONSTRAINT hosting_accounts_kept CHECK (kept_until IS NULL OR removed_at IS NOT NULL),
    ADD CONSTRAINT hosting_accounts_held CHECK (NOT held OR removed_at IS NULL);

-- The domains of removed projects' sites. Other sites can have them meanwhile.
CREATE TABLE removed_site_domains (
    site_id uuid NOT NULL REFERENCES sites ON DELETE CASCADE,
    name text NOT NULL,
    is_primary boolean NOT NULL,
    redirect_to text,
    created_at timestamptz NOT NULL,
    PRIMARY KEY (site_id, name)
);

ALTER TABLE backups DROP CONSTRAINT backups_kind_check;
ALTER TABLE backups ADD CONSTRAINT backups_kind_check CHECK (kind IN ('nightly', 'manual', 'before_restore', 'last'));

ALTER TABLE restores
    -- All of a project that was removed.
    ADD COLUMN whole boolean NOT NULL DEFAULT false,
    -- What did not come back with it, as sentences.
    ADD COLUMN left_out text NOT NULL DEFAULT '';

-- +goose Down

ALTER TABLE restores DROP COLUMN whole, DROP COLUMN left_out;
UPDATE backups SET kind = 'manual' WHERE kind = 'last';
ALTER TABLE backups DROP CONSTRAINT backups_kind_check;
ALTER TABLE backups ADD CONSTRAINT backups_kind_check CHECK (kind IN ('nightly', 'manual', 'before_restore'));
DROP TABLE removed_site_domains;
ALTER TABLE hosting_accounts
    DROP COLUMN leaving_since, DROP COLUMN leaving_by, DROP COLUMN removal_problem,
    DROP COLUMN kept_until, DROP COLUMN delete_tried_at, DROP COLUMN delete_problem, DROP COLUMN held;
