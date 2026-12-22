-- SPDX-License-Identifier: AGPL-3.0-only
-- Sites closed to visitors (ADR-0027, decision 4).

-- +goose Up

ALTER TABLE sites
    -- The key that lets a browser in to a closed site, sealed for the panel,
    -- and its SHA-256, which is all that the server gets. None for a site
    -- that is open to everyone.
    ADD COLUMN lock_key_sealed bytea,
    ADD COLUMN lock_sha256 bytea CHECK (octet_length(lock_sha256) = 32),
    ADD CONSTRAINT sites_lock_whole CHECK (num_nonnulls(lock_key_sealed, lock_sha256) IN (0, 2));

-- +goose Down

ALTER TABLE sites DROP COLUMN lock_key_sealed, DROP COLUMN lock_sha256;
