-- SPDX-License-Identifier: AGPL-3.0-only
-- The letter that says where everything is now (ADR-0071, decisions 19 to 21): the host sends it when it wants.

-- +goose Up
ALTER TABLE old_clients
    -- waiting: it goes out as soon as it is its turn. sent, or failed with a problem. Empty for none.
    ADD COLUMN letter text NOT NULL DEFAULT '' CHECK (letter IN ('', 'waiting', 'sent', 'failed')),
    ADD COLUMN letter_asked_at timestamptz,
    ADD COLUMN letter_asked_by uuid REFERENCES users ON DELETE SET NULL,
    -- To which addresses the last one went, and when.
    ADD COLUMN letter_to text[] NOT NULL DEFAULT '{}',
    ADD COLUMN letter_at timestamptz,
    ADD COLUMN letter_problem text NOT NULL DEFAULT '',
    ADD CHECK (letter <> 'waiting' OR letter_asked_at IS NOT NULL);
CREATE INDEX old_clients_letters ON old_clients (letter_asked_at, client) WHERE letter = 'waiting';
-- What the host has to say in it besides.
ALTER TABLE old_moves ADD COLUMN letter_note text NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE old_moves DROP COLUMN letter_note;
ALTER TABLE old_clients DROP COLUMN letter_problem, DROP COLUMN letter_at, DROP COLUMN letter_to, DROP COLUMN letter_asked_by, DROP COLUMN letter_asked_at, DROP COLUMN letter;
