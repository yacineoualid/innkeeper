-- SPDX-License-Identifier: AGPL-3.0-only
-- Sites that somebody removed can be put back for a while (ADR-0043, decision 4).

-- +goose Up

ALTER TABLE sites
    -- What a removed site had besides this row: its domains, its path routes, and whether
    -- it was closed to visitors. None if it is there, went with its project, or never got
    -- its app installed.
    ADD COLUMN had jsonb,
    ADD CONSTRAINT sites_had_removed CHECK (had IS NULL OR removed_at IS NOT NULL);

-- +goose Down

ALTER TABLE sites DROP COLUMN had;
