-- SPDX-License-Identifier: AGPL-3.0-only
-- A database that was put back from a backup (ADR-0028, decision 11). The
-- servers may have seen what it does not know.

-- +goose Up

ALTER TABLE nodes
    -- When the database was last put back while the server was part of the
    -- installation.
    ADD COLUMN restored_at timestamptz,
    -- The revision that the server's desired state got then. It is higher than
    -- any before, so a server with a lower one has it from the time before.
    ADD COLUMN restored_revision bigint NOT NULL DEFAULT 0;

-- +goose Down

ALTER TABLE nodes DROP COLUMN restored_at, DROP COLUMN restored_revision;
