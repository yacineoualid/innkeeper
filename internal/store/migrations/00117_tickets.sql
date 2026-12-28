-- SPDX-License-Identifier: AGPL-3.0-only
-- The support desk: questions of customers, and their answers (ADR-0054).

-- +goose Up
CREATE TABLE support_settings (
    only_one boolean PRIMARY KEY DEFAULT true CHECK (only_one),
    -- Whether customers can ask in the panel.
    offered boolean NOT NULL,
    -- For how long closed tickets are kept.
    keep_years integer NOT NULL CHECK (keep_years BETWEEN 1 AND 10),
    updated_at timestamptz NOT NULL
);

CREATE TABLE tickets (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    number text NOT NULL UNIQUE,
    -- Stands in each email about it, where mail programs repeat it in an answer. Nobody can guess it.
    thread text NOT NULL UNIQUE,
    -- Whose it is. NULL as long as nobody knows.
    customer_id uuid REFERENCES organizations ON DELETE CASCADE,
    -- Who asked, of the customer's people or of a project's guests.
    asked_by uuid REFERENCES users ON DELETE SET NULL,
    topic text NOT NULL CHECK (topic IN ('trouble', 'billing', 'other')),
    subject text NOT NULL,
    -- What it is about, and what that was called then.
    project_id uuid REFERENCES hosting_accounts ON DELETE SET NULL,
    domain_id uuid REFERENCES domains ON DELETE SET NULL,
    invoice_id uuid REFERENCES invoices ON DELETE SET NULL,
    about text NOT NULL DEFAULT '',
    -- open waits for the host, answered for the customer.
    state text NOT NULL DEFAULT 'open' CHECK (state IN ('open', 'answered', 'closed')),
    -- Since when it waits for whoever it waits for, or is closed.
    since timestamptz NOT NULL,
    language text NOT NULL,
    taken_by uuid REFERENCES users ON DELETE SET NULL,
    on_top boolean NOT NULL DEFAULT false,
    created_at timestamptz NOT NULL,
    changed_at timestamptz NOT NULL,
    first_answer_at timestamptz,
    -- The one that was closed for too long to go on.
    follows uuid REFERENCES tickets ON DELETE SET NULL,
    helped boolean,
    helped_why text NOT NULL DEFAULT ''
);
CREATE INDEX tickets_state ON tickets (state, since);
CREATE INDEX tickets_customer ON tickets (customer_id, created_at);
CREATE INDEX tickets_asked_by ON tickets (asked_by) WHERE asked_by IS NOT NULL;
CREATE INDEX tickets_project ON tickets (project_id) WHERE project_id IS NOT NULL;
CREATE INDEX tickets_follows ON tickets (follows) WHERE follows IS NOT NULL;

CREATE TABLE ticket_messages (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    -- In which order they came.
    position bigint GENERATED ALWAYS AS IDENTITY UNIQUE,
    ticket_id uuid NOT NULL REFERENCES tickets ON DELETE CASCADE,
    -- A note is for the staff alone.
    kind text NOT NULL CHECK (kind IN ('customer', 'staff', 'note')),
    user_id uuid REFERENCES users ON DELETE SET NULL,
    -- What they were called then. Empty once they deleted their account.
    name text NOT NULL,
    body text NOT NULL,
    at timestamptz NOT NULL
);
CREATE INDEX ticket_messages_ticket ON ticket_messages (ticket_id, position);
CREATE INDEX ticket_messages_user ON ticket_messages (user_id) WHERE user_id IS NOT NULL;
CREATE INDEX ticket_messages_words ON ticket_messages USING gin (to_tsvector('simple', body));

-- To whom the answers go.
CREATE TABLE ticket_people (
    ticket_id uuid NOT NULL REFERENCES tickets ON DELETE CASCADE,
    user_id uuid NOT NULL REFERENCES users ON DELETE CASCADE,
    PRIMARY KEY (ticket_id, user_id)
);
CREATE INDEX ticket_people_user ON ticket_people (user_id);

-- Answers that somebody of the staff has begun.
CREATE TABLE ticket_drafts (
    ticket_id uuid NOT NULL REFERENCES tickets ON DELETE CASCADE,
    user_id uuid NOT NULL REFERENCES users ON DELETE CASCADE,
    body text NOT NULL,
    updated_at timestamptz NOT NULL,
    PRIMARY KEY (ticket_id, user_id)
);
CREATE INDEX ticket_drafts_user ON ticket_drafts (user_id);

-- Who reads a ticket in the panel: whoever asked, as long as they are with the customer or in the
-- project, and the customer's owners.
CREATE VIEW ticket_readers AS
SELECT t.id AS ticket_id, m.user_id FROM tickets t JOIN memberships m ON m.organization_id = t.customer_id WHERE m.role = 'owner' OR m.user_id = t.asked_by
UNION
SELECT t.id, p.user_id FROM tickets t JOIN project_members p ON p.account_id = t.project_id AND p.user_id = t.asked_by;

ALTER TABLE notice_choices DROP CONSTRAINT notice_choices_kind_check;
ALTER TABLE notice_choices ADD CONSTRAINT notice_choices_kind_check
    CHECK (kind IN ('sites', 'space', 'limits', 'backups', 'servers', 'updates', 'mail', 'billing', 'reports', 'tickets_trouble', 'tickets_billing', 'tickets_other', 'tickets_mine'));

-- +goose Down
DELETE FROM notice_choices WHERE kind LIKE 'tickets_%';
ALTER TABLE notice_choices DROP CONSTRAINT notice_choices_kind_check;
ALTER TABLE notice_choices ADD CONSTRAINT notice_choices_kind_check
    CHECK (kind IN ('sites', 'space', 'limits', 'backups', 'servers', 'updates', 'mail', 'billing', 'reports'));
DROP VIEW ticket_readers;
DROP TABLE ticket_drafts;
DROP TABLE ticket_people;
DROP TABLE ticket_messages;
DROP TABLE tickets;
DROP TABLE support_settings;
