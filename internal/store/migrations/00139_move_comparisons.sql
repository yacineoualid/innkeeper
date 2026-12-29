-- SPDX-License-Identifier: AGPL-3.0-only
-- Before people come here, a project is compared with the account that it came from (ADR-0064).

-- +goose Up
CREATE TABLE move_comparisons (
    move_id uuid PRIMARY KEY REFERENCES moves ON DELETE CASCADE,
    -- waiting: for its turn, or until the sites are there. comparing: the server is at it.
    -- compared, or failed: with the reason.
    state text NOT NULL DEFAULT 'waiting' CHECK (state IN ('waiting', 'comparing', 'compared', 'failed')),
    problem text NOT NULL DEFAULT '',
    -- The server knows it by this. Each one has a new one, and is begun anew if the server
    -- was started again in the middle, but not for ever.
    attempt uuid NOT NULL DEFAULT gen_random_uuid(),
    tries integer NOT NULL DEFAULT 0,
    asked_at timestamptz,
    sites integer NOT NULL DEFAULT 0,
    sites_done integer NOT NULL DEFAULT 0,
    created_at timestamptz NOT NULL,
    -- What came of the last one that ended: the word for the worst site, and all of it as JSON
    -- of internal/migrate/comparison, compressed with gzip.
    word text NOT NULL DEFAULT '' CHECK (word IN ('', 'unknown', 'same', 'different', 'worse')),
    result bytea,
    ended_at timestamptz,
    -- Somebody has looked at what is worse here, and says that it is all right.
    accepted_at timestamptz,
    accepted_by uuid REFERENCES users ON DELETE SET NULL
);
CREATE INDEX move_comparisons_open ON move_comparisons (created_at) WHERE state IN ('waiting', 'comparing');

-- +goose Down
DROP TABLE move_comparisons;
