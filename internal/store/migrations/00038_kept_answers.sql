-- SPDX-License-Identifier: AGPL-3.0-only
-- How many of a site's answers came from the page cache (ADR-0032).

-- +goose Up

ALTER TABLE site_samples ADD COLUMN kept bigint NOT NULL DEFAULT 0;

-- +goose Down

ALTER TABLE site_samples DROP COLUMN kept;
