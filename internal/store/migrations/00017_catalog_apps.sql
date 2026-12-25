-- SPDX-License-Identifier: AGPL-3.0-only
-- Container apps from the catalogue (ADR-0027).

-- +goose Up

ALTER TABLE container_apps
    -- The app of the catalogue, the revision that the file is from, and that
    -- file's SHA-256, which tells whether it was changed since.
    ADD COLUMN catalog_app text CHECK (catalog_app ~ '^[a-z][a-z0-9-]{0,30}[a-z0-9]$'),
    ADD COLUMN catalog_revision integer CHECK (catalog_revision > 0),
    ADD COLUMN catalog_file_sha256 bytea CHECK (octet_length(catalog_file_sha256) = 32),
    ADD CONSTRAINT container_apps_catalog_whole CHECK (num_nonnulls(catalog_app, catalog_revision, catalog_file_sha256) IN (0, 3)),
    -- The app was removed and its volumes were not. Another app of the same
    -- name gets them, with whatever passwords their data has.
    ADD COLUMN kept_volumes boolean NOT NULL DEFAULT false,
    ADD CONSTRAINT container_apps_kept_once_removed CHECK (NOT kept_volumes OR (removed_at IS NOT NULL AND NOT delete_volumes));

-- +goose Down

ALTER TABLE container_apps
    DROP COLUMN kept_volumes,
    DROP COLUMN catalog_app, DROP COLUMN catalog_revision, DROP COLUMN catalog_file_sha256;
