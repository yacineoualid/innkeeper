-- SPDX-License-Identifier: AGPL-3.0-only
-- Answers that a language model drafted, and what became of them (ADR-0056, decisions 7 to 11).

-- +goose Up
-- How the host writes to customers, for the model.
ALTER TABLE ai_settings ADD COLUMN writing text NOT NULL DEFAULT '' CHECK (char_length(writing) <= 2000);

-- The last one that somebody has not sent yet, to compare it with what they send.
CREATE TABLE ai_drafts (
    ticket_id uuid NOT NULL REFERENCES tickets ON DELETE CASCADE,
    user_id uuid NOT NULL REFERENCES users ON DELETE CASCADE,
    body text NOT NULL,
    at timestamptz NOT NULL,
    PRIMARY KEY (ticket_id, user_id)
);
CREATE INDEX ai_drafts_user ON ai_drafts (user_id);

-- How many of a month's drafts were sent as they were, changed a little or a lot, or not used. Not who
-- wrote them, and to whom.
CREATE TABLE ai_draft_outcomes (
    month date NOT NULL,
    outcome text NOT NULL CHECK (outcome IN ('as_it_was', 'little', 'lot', 'not_used')),
    drafts integer NOT NULL,
    PRIMARY KEY (month, outcome)
);

-- +goose Down
DROP TABLE ai_draft_outcomes;
DROP TABLE ai_drafts;
ALTER TABLE ai_settings DROP COLUMN writing;
