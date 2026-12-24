-- SPDX-License-Identifier: AGPL-3.0-only
-- How long the edge keeps a site's pages for the next visitors (ADR-0032); 0 for
-- not at all.

-- +goose Up

ALTER TABLE sites ADD COLUMN cache_seconds integer NOT NULL DEFAULT 0 CHECK (cache_seconds = 0 OR cache_seconds BETWEEN 10 AND 3600);

-- +goose Down

ALTER TABLE sites DROP COLUMN cache_seconds;
