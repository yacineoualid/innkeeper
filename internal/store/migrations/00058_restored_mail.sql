-- SPDX-License-Identifier: AGPL-3.0-only
-- How many messages a restore brought back into mailboxes (ADR-0037).

-- +goose Up
ALTER TABLE restores ADD COLUMN messages bigint NOT NULL DEFAULT 0;

-- +goose Down
ALTER TABLE restores DROP COLUMN messages;
