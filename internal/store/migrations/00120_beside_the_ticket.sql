-- SPDX-License-Identifier: AGPL-3.0-only
-- Answers that one writes often, and tickets that belong together (ADR-0054, decisions 26 and 27).

-- +goose Up
CREATE TABLE saved_answers (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    name text NOT NULL,
    language text NOT NULL CHECK (language IN ('en', 'de')),
    body text NOT NULL,
    updated_at timestamptz NOT NULL,
    UNIQUE (name, language)
);

ALTER TABLE tickets
    -- Its messages are in that one now. This row stays, so that its number, its links and answers to its
    -- emails lead there.
    ADD COLUMN joined_into uuid REFERENCES tickets ON DELETE CASCADE,
    ADD CHECK (joined_into <> id);
CREATE INDEX tickets_joined_into ON tickets (joined_into) WHERE joined_into IS NOT NULL;

-- Of one that was joined, nobody reads anything: all of it is in the other one.
CREATE OR REPLACE VIEW ticket_readers AS
SELECT t.id AS ticket_id, m.user_id FROM tickets t JOIN memberships m ON m.organization_id = t.customer_id WHERE t.joined_into IS NULL AND (m.role = 'owner' OR m.user_id = t.asked_by)
UNION
SELECT t.id, p.user_id FROM tickets t JOIN project_members p ON p.account_id = t.project_id AND p.user_id = t.asked_by WHERE t.joined_into IS NULL
UNION
-- Whoever asked in one that was joined reads the one that it is in, if they are with the customer still.
SELECT t.id, m.user_id FROM tickets t JOIN tickets j ON j.joined_into = t.id JOIN memberships m ON m.organization_id = t.customer_id AND m.user_id = j.asked_by;

-- +goose Down
CREATE OR REPLACE VIEW ticket_readers AS
SELECT t.id AS ticket_id, m.user_id FROM tickets t JOIN memberships m ON m.organization_id = t.customer_id WHERE m.role = 'owner' OR m.user_id = t.asked_by
UNION
SELECT t.id, p.user_id FROM tickets t JOIN project_members p ON p.account_id = t.project_id AND p.user_id = t.asked_by;
ALTER TABLE tickets DROP COLUMN joined_into;
DROP TABLE saved_answers;
