-- SPDX-License-Identifier: AGPL-3.0-only
-- A first look at new tickets, and long ones summed up (ADR-0056, decisions 13 to 15).

-- +goose Up
-- Tickets from before somebody turned it on are not read.
ALTER TABLE ai_settings ADD COLUMN first_look_since timestamptz;

CREATE TABLE ai_first_looks (
    ticket_id uuid PRIMARY KEY REFERENCES tickets ON DELETE CASCADE,
    at timestamptz NOT NULL,
    -- How often it was tried. There is a line once it has worked.
    tries integer NOT NULL DEFAULT 1,
    line text NOT NULL DEFAULT '',
    language text NOT NULL DEFAULT '',
    topic text NOT NULL DEFAULT '' CHECK (topic IN ('', 'trouble', 'billing', 'other')),
    -- The words of the ticket that sound urgent.
    urgent text NOT NULL DEFAULT ''
);

CREATE TABLE ai_summaries (
    ticket_id uuid PRIMARY KEY REFERENCES tickets ON DELETE CASCADE,
    -- The last message that is in it. With another one after it, it is an old one.
    message_id uuid NOT NULL,
    at timestamptz NOT NULL,
    -- {"asked": …, "done": […], "open": […]}
    summary jsonb NOT NULL
);

-- +goose Down
DROP TABLE ai_summaries;
DROP TABLE ai_first_looks;
ALTER TABLE ai_settings DROP COLUMN first_look_since;
