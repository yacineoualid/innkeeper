-- SPDX-License-Identifier: AGPL-3.0-only
-- What waits for somebody is worked out whenever they look (ADR-0076). All that is kept is what they
-- have put away, each for themselves.

-- +goose Up
CREATE TABLE needs_put_away (
    user_id uuid NOT NULL REFERENCES users ON DELETE CASCADE,
    -- What it is and what it is about, such as "tickets:".
    need text NOT NULL,
    -- How pressing it was then, and how much: if it is more now, it is back.
    urgency integer NOT NULL,
    size bigint NOT NULL,
    until timestamptz NOT NULL,
    PRIMARY KEY (user_id, need)
);

-- +goose Down
DROP TABLE needs_put_away;
