-- SPDX-License-Identifier: AGPL-3.0-only
-- Newer releases of Innkeeper (ADR-0033, decisions 1 to 4).

-- +goose Up

CREATE TABLE updates (
    singleton boolean PRIMARY KEY DEFAULT true CHECK (singleton),
    -- Ask for releases once a day.
    daily boolean NOT NULL DEFAULT true,
    -- When it was last asked, and when there last was an answer.
    asked_at timestamptz,
    looked_at timestamptz,
    -- Why the last question had no answer; empty if it had.
    problem text NOT NULL DEFAULT '',
    -- The newest release, as it says of itself; null if none was found.
    newest jsonb,
    -- The version of which an email told last.
    told text NOT NULL DEFAULT ''
);
INSERT INTO updates DEFAULT VALUES;
INSERT INTO notices (topic) VALUES ('updates');

-- +goose Down

DELETE FROM notices WHERE topic = 'updates';
DROP TABLE updates;
