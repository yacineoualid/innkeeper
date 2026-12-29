-- SPDX-License-Identifier: AGPL-3.0-only
-- A ticket goes to whoever looks after the customer (ADR-0068, decisions 19 and 20).

-- +goose Up
ALTER TABLE tickets
    -- The reseller whose people answer it. NULL for the host. It changes with the customer, but for what is
    -- closed.
    ADD COLUMN reseller_id uuid REFERENCES resellers ON DELETE SET NULL,
    -- With this one, a reseller asks the host about another one, which is from a customer of theirs.
    ADD COLUMN passed_from uuid REFERENCES tickets ON DELETE SET NULL;
CREATE INDEX tickets_reseller ON tickets (reseller_id, state, since) WHERE reseller_id IS NOT NULL;
CREATE INDEX tickets_passed_from ON tickets (passed_from) WHERE passed_from IS NOT NULL;

ALTER TABLE ticket_messages
    -- Whose people wrote a note: only they read it. NULL for the host's.
    ADD COLUMN noted_by uuid REFERENCES resellers ON DELETE SET NULL;
CREATE INDEX ticket_messages_noted_by ON ticket_messages (noted_by) WHERE noted_by IS NOT NULL;

ALTER TABLE saved_answers
    ADD COLUMN reseller_id uuid REFERENCES resellers ON DELETE CASCADE,
    DROP CONSTRAINT saved_answers_name_language_key,
    ADD UNIQUE NULLS NOT DISTINCT (reseller_id, name, language);

-- +goose Down
DELETE FROM saved_answers WHERE reseller_id IS NOT NULL;
ALTER TABLE saved_answers DROP COLUMN reseller_id, ADD UNIQUE (name, language);
ALTER TABLE ticket_messages DROP COLUMN noted_by;
ALTER TABLE tickets DROP COLUMN passed_from, DROP COLUMN reseller_id;
