-- SPDX-License-Identifier: AGPL-3.0-only
-- The list of known holes in WordPress (ADR-0089).

-- +goose Up

CREATE TABLE known_holes (
    singleton boolean PRIMARY KEY DEFAULT true CHECK (singleton),
    -- When it was last asked for, and when there last was an answer.
    asked_at timestamptz,
    looked_at timestamptz,
    -- Why the last question had no answer that can be used; empty if it had.
    problem text NOT NULL DEFAULT '',
    -- By what the server knows whether it has changed.
    etag text NOT NULL DEFAULT '',
    -- When the list that is there was made, and the list as it was published. Its signature was checked.
    made_at timestamptz,
    list bytea
);
INSERT INTO known_holes DEFAULT VALUES;

-- +goose Down

DROP TABLE known_holes;
