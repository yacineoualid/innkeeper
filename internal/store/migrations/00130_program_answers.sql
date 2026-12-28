-- SPDX-License-Identifier: AGPL-3.0-only
-- What programs asked for with a key for once, and the answers, for a day (ADR-0057, decision 7).

-- +goose Up
CREATE TABLE program_answers (
    program_id uuid NOT NULL REFERENCES programs ON DELETE CASCADE,
    -- The program's own choice.
    key text NOT NULL,
    -- SHA-256 of what was asked for.
    request bytea NOT NULL,
    at timestamptz NOT NULL,
    -- The answer, sealed, as it can have a new password in it. Null while the call goes on, and for good
    -- if nobody knows how it ended.
    status integer,
    answer bytea,
    PRIMARY KEY (program_id, key)
);
CREATE INDEX program_answers_at ON program_answers (at);

-- +goose Down
DROP TABLE program_answers;
