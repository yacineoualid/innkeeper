-- SPDX-License-Identifier: AGPL-3.0-only
-- Whether a project's programs went on while a backup read its files (ADR-0028,
-- decision 4).

-- +goose Up

ALTER TABLE backups ADD COLUMN while_running boolean NOT NULL DEFAULT false;
-- Until now, nothing was paused.
UPDATE backups SET while_running = true WHERE snapshot <> '';

-- +goose Down

ALTER TABLE backups DROP COLUMN while_running;
