-- SPDX-License-Identifier: AGPL-3.0-only
-- What customers' projects reach in a server's private networks (ADR-0052, decision 19).

-- +goose Up
-- Each has an address or a network, and a note.
ALTER TABLE firewalls ADD COLUMN inside jsonb NOT NULL DEFAULT '[]';

-- +goose Down
ALTER TABLE firewalls DROP COLUMN inside;
