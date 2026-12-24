-- SPDX-License-Identifier: AGPL-3.0-only
-- Backups that somebody else than Innkeeper removed from their place, such as a
-- thief with the server's key to a bucket (ADR-0028, decision 9).

-- +goose Up

ALTER TABLE backups
    -- When that was found. The backup stays listed for a while: it may come
    -- back, from the old versions that a bucket keeps.
    ADD COLUMN gone_at timestamptz;

-- +goose Down

DELETE FROM backups WHERE gone_at IS NOT NULL;
ALTER TABLE backups DROP COLUMN gone_at;
