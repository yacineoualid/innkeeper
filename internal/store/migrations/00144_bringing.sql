-- SPDX-License-Identifier: AGPL-3.0-only
-- Customers bring their sites themselves, with the backup that their old host's cPanel makes
-- (ADR-0066).

-- +goose Up

-- What they uploaded. It lies on the project's server, by its ID.
CREATE TABLE brought_archives (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    account_id uuid NOT NULL REFERENCES hosting_accounts ON DELETE CASCADE,
    customer_id uuid REFERENCES organizations ON DELETE CASCADE,
    node_id uuid NOT NULL REFERENCES nodes ON DELETE CASCADE,
    -- As the file is called on their computer, how large it is, and a hash of its first part:
    -- whoever chooses the same file again goes on.
    name text NOT NULL,
    size_bytes bigint NOT NULL CHECK (size_bytes > 0),
    beginning bytea NOT NULL,
    -- How much of it is there, as far as somebody said.
    came_bytes bigint NOT NULL DEFAULT 0,
    created_by uuid REFERENCES users ON DELETE SET NULL,
    created_at timestamptz NOT NULL,
    -- When it is deleted by itself; null while a project is filled from it.
    delete_on timestamptz,
    -- Once it is deleted. The row stays for a while, for the count of a day.
    gone_at timestamptz
);
CREATE UNIQUE INDEX brought_archives_project ON brought_archives (account_id) WHERE gone_at IS NULL;
CREATE INDEX brought_archives_customer ON brought_archives (customer_id, created_at);

ALTER TABLE moves
    -- The archive, if a customer brought it, and the project that it is to fill.
    ADD COLUMN brought_id uuid REFERENCES brought_archives ON DELETE CASCADE,
    ADD COLUMN into_id uuid REFERENCES hosting_accounts ON DELETE CASCADE,
    -- Somebody gave it up, and the project is being emptied.
    ADD COLUMN giving_up boolean NOT NULL DEFAULT false,
    -- For that case, the domain of the site that the project had before: empty for one without a
    -- domain, and NULL if there was no site.
    ADD COLUMN had_domain text;
CREATE UNIQUE INDEX moves_brought ON moves (brought_id) WHERE brought_id IS NOT NULL;

-- Whether they may. Without a row, they may.
CREATE TABLE bring_settings (
    only_one boolean PRIMARY KEY DEFAULT true CHECK (only_one),
    let_in boolean NOT NULL,
    updated_by uuid REFERENCES users ON DELETE SET NULL,
    updated_at timestamptz NOT NULL
);

-- +goose Down

DROP TABLE bring_settings;
DELETE FROM moves WHERE brought_id IS NOT NULL;
ALTER TABLE moves DROP COLUMN brought_id, DROP COLUMN into_id, DROP COLUMN giving_up, DROP COLUMN had_domain;
DROP TABLE brought_archives;
