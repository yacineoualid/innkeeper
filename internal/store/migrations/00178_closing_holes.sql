-- SPDX-License-Identifier: AGPL-3.0-only
-- Closing known holes by itself, and updating many sites one after the other (ADR-0089).

-- +goose Up

ALTER TABLE sites
    -- Holes that anybody can use are closed within the hour.
    ADD COLUMN closes_holes boolean NOT NULL DEFAULT false,
    -- When somebody last looked whether there is one to be closed.
    ADD COLUMN holes_looked_at timestamptz,
    -- Since when it waits for its turn to have its updates tried, and who wants that.
    ADD COLUMN try_wanted_at timestamptz,
    ADD COLUMN try_wanted_by uuid REFERENCES users (id) ON DELETE SET NULL;
CREATE INDEX sites_try_wanted ON sites (try_wanted_at) WHERE try_wanted_at IS NOT NULL;

ALTER TABLE known_holes
    -- The host has them closed on all sites.
    ADD COLUMN closes_everywhere boolean NOT NULL DEFAULT false;

ALTER TABLE wordpress_tries
    -- It came by itself to close a hole.
    ADD COLUMN for_a_hole boolean NOT NULL DEFAULT false;

-- +goose Down

ALTER TABLE wordpress_tries DROP COLUMN for_a_hole;
ALTER TABLE known_holes DROP COLUMN closes_everywhere;
DROP INDEX sites_try_wanted;
ALTER TABLE sites DROP COLUMN try_wanted_by, DROP COLUMN try_wanted_at, DROP COLUMN holes_looked_at, DROP COLUMN closes_holes;
