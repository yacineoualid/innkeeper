-- SPDX-License-Identifier: AGPL-3.0-only
-- AI for the one who runs the servers (ADR-0042): which model, what it may cost, and all
-- that was asked. The provider and its key are in the setup's answers. Amounts of money are
-- in millionths of a dollar.

-- +goose Up
CREATE TABLE ai_settings (
    only_one       boolean NOT NULL PRIMARY KEY DEFAULT true CHECK (only_one),
    -- The provider that the model is of, as innkeeper.setup.v1.AISettings has it. With
    -- another one there, a model has to be chosen again.
    provider       integer NOT NULL DEFAULT 0,
    base_url       text NOT NULL DEFAULT '',
    model          text NOT NULL DEFAULT '' CHECK (octet_length(model) <= 200),
    -- For a million tokens.
    input_price    bigint NOT NULL DEFAULT 0 CHECK (input_price >= 0),
    output_price   bigint NOT NULL DEFAULT 0 CHECK (output_price >= 0),
    monthly_budget bigint NOT NULL DEFAULT 10000000 CHECK (monthly_budget >= 0),
    send_people    boolean NOT NULL DEFAULT false
);
INSERT INTO ai_settings DEFAULT VALUES;

CREATE TABLE ai_questions (
    id              uuid NOT NULL PRIMARY KEY,
    conversation_id uuid NOT NULL,
    user_id         uuid REFERENCES users (id) ON DELETE SET NULL,
    kind            text NOT NULL CHECK (kind IN ('try', 'question', 'advice')),
    state           text NOT NULL DEFAULT 'open' CHECK (state IN ('open', 'answered', 'failed')),
    at              timestamptz NOT NULL,
    provider        integer NOT NULL,
    model           text NOT NULL,
    about           text NOT NULL DEFAULT '',
    rounds          integer NOT NULL DEFAULT 0,
    tokens_read     bigint NOT NULL DEFAULT 0,
    tokens_written  bigint NOT NULL DEFAULT 0,
    -- What it cost, with what is put aside for the round that goes on.
    cost            bigint NOT NULL DEFAULT 0 CHECK (cost >= 0),
    problem         text NOT NULL DEFAULT '',
    -- What went out and came back, in order: [{"kind": …, "title": …, "text": …}].
    exchange        jsonb NOT NULL DEFAULT '[]'
);
CREATE INDEX ai_questions_at ON ai_questions (at, id);

-- The last explanation of the console's advice, for as long as the advice stays the same.
CREATE TABLE ai_advice (
    only_one boolean NOT NULL PRIMARY KEY DEFAULT true CHECK (only_one),
    -- What was explained, as a hash.
    advice   text NOT NULL,
    at       timestamptz NOT NULL,
    model    text NOT NULL,
    -- {"summary": …, "entries": [{"id": …, "why": …}]}
    answer   jsonb NOT NULL
);

-- +goose Down
DROP TABLE ai_advice;
DROP TABLE ai_questions;
DROP TABLE ai_settings;
