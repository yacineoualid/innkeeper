-- SPDX-License-Identifier: AGPL-3.0-only

-- Copies of WordPress sites, to try things on (ADR-0087).

-- +goose Up

ALTER TABLE sites
    -- The site that it is a copy of: one of the same project, and no copy itself.
    ADD COLUMN copy_of uuid REFERENCES sites,
    -- The host that the live site had when the copy was made, which the copy says on its pages.
    ADD COLUMN copy_address text NOT NULL DEFAULT '',
    -- When the copy was there; NULL while it is being made.
    ADD COLUMN copied_at timestamptz,
    ADD CONSTRAINT sites_copied_if_a_copy CHECK (copied_at IS NULL OR copy_of IS NOT NULL),
    ADD CONSTRAINT sites_no_copy_of_itself CHECK (copy_of IS DISTINCT FROM id);
CREATE INDEX sites_copy_of ON sites (copy_of) WHERE copy_of IS NOT NULL;

-- +goose Down

ALTER TABLE sites DROP COLUMN copied_at, DROP COLUMN copy_address, DROP COLUMN copy_of;
