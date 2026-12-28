-- SPDX-License-Identifier: AGPL-3.0-only
-- Tickets by email (ADR-0054, decisions 9 to 18).

-- +goose Up
CREATE TABLE support_mailboxes (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    address text NOT NULL UNIQUE CHECK (address = lower(address)),
    -- What a ticket is about that comes from here.
    topic text NOT NULL CHECK (topic IN ('trouble', 'billing', 'other')),
    host text NOT NULL,
    port integer NOT NULL CHECK (port BETWEEN 1 AND 65535),
    username text NOT NULL,
    password_sealed bytea NOT NULL,
    -- The word in the email with which it is tried out, and when that one left and came.
    trial text NOT NULL,
    trial_sent_at timestamptz,
    trial_came_at timestamptz,
    visited_at timestamptz NOT NULL,
    problem text NOT NULL DEFAULT '',
    problem_since timestamptz,
    -- Whether the staff have been told of the problem.
    problem_told boolean NOT NULL DEFAULT false,
    created_at timestamptz NOT NULL
);

-- Which emails of a mailbox Innkeeper has seen, for as long as they are there.
CREATE TABLE support_emails (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    mailbox_id uuid NOT NULL REFERENCES support_mailboxes ON DELETE CASCADE,
    -- What the mailbox's server calls it.
    uid text NOT NULL,
    -- before: it was there already, and is left alone. trial: the one of ours. taken: it is in a ticket.
    -- spam, held and broken stand aside. refused, own, twice and automatic went nowhere.
    outcome text NOT NULL CHECK (outcome IN ('before', 'trial', 'taken', 'spam', 'held', 'broken', 'refused', 'own', 'twice', 'automatic')),
    -- Of who wrote it and what it calls itself, to know one that came to two mailboxes.
    digest bytea,
    came_at timestamptz NOT NULL,
    UNIQUE (mailbox_id, uid)
);
CREATE INDEX support_emails_digest ON support_emails (digest, came_at) WHERE digest IS NOT NULL;

ALTER TABLE tickets ADD COLUMN mailbox_id uuid REFERENCES support_mailboxes ON DELETE SET NULL;
CREATE INDEX tickets_mailbox ON tickets (mailbox_id) WHERE mailbox_id IS NOT NULL;

ALTER TABLE ticket_messages
    -- The address that it says it is from, if it came by email.
    ADD COLUMN sender text NOT NULL DEFAULT '',
    -- Whether that is sure. NULL for what was written in the panel or the console.
    ADD COLUMN sure boolean,
    -- The customer does not see it: somebody else may have written it.
    ADD COLUMN hidden boolean NOT NULL DEFAULT false,
    -- What it repeats from before.
    ADD COLUMN quoted text NOT NULL DEFAULT '',
    -- What the files are called that came along and are not here.
    ADD COLUMN left_out text[] NOT NULL DEFAULT '{}',
    -- It was too large, so only its subject is here.
    ADD COLUMN too_large boolean NOT NULL DEFAULT false;
CREATE INDEX ticket_messages_sender ON ticket_messages (sender) WHERE sender <> '';

-- What came in, for 30 days: as a whole, and with who wrote it. It goes with its ticket.
CREATE TABLE support_email_texts (
    email_id uuid PRIMARY KEY REFERENCES support_emails ON DELETE CASCADE,
    ticket_id uuid REFERENCES tickets ON DELETE CASCADE,
    message_id uuid REFERENCES ticket_messages ON DELETE CASCADE,
    sender text NOT NULL,
    name text NOT NULL,
    subject text NOT NULL,
    begins text NOT NULL,
    sure boolean NOT NULL,
    size bigint NOT NULL,
    -- NULL if there was no room for it.
    raw bytea,
    -- Whoever wrote it got the number of the ticket.
    confirmed boolean NOT NULL DEFAULT false,
    came_at timestamptz NOT NULL
);
CREATE INDEX support_email_texts_ticket ON support_email_texts (ticket_id) WHERE ticket_id IS NOT NULL;
CREATE INDEX support_email_texts_message ON support_email_texts (message_id) WHERE message_id IS NOT NULL;
CREATE INDEX support_email_texts_sender ON support_email_texts (sender, came_at);
CREATE INDEX support_email_texts_came ON support_email_texts (came_at);

-- To whom the answers go who have no account, or of whom that is not sure.
CREATE TABLE ticket_writers (
    ticket_id uuid NOT NULL REFERENCES tickets ON DELETE CASCADE,
    email text NOT NULL CHECK (email = lower(email)),
    name text NOT NULL,
    added_at timestamptz NOT NULL,
    PRIMARY KEY (ticket_id, email)
);
CREATE INDEX ticket_writers_email ON ticket_writers (email);

-- Addresses and domains from which nothing is taken.
CREATE TABLE support_refused (
    sender text PRIMARY KEY CHECK (sender = lower(sender)),
    refused_at timestamptz NOT NULL
);

-- +goose Down
DROP TABLE support_refused;
DROP TABLE ticket_writers;
DROP TABLE support_email_texts;
ALTER TABLE ticket_messages DROP COLUMN sender, DROP COLUMN sure, DROP COLUMN hidden, DROP COLUMN quoted, DROP COLUMN left_out, DROP COLUMN too_large;
ALTER TABLE tickets DROP COLUMN mailbox_id;
DROP TABLE support_emails;
DROP TABLE support_mailboxes;
