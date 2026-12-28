-- SPDX-License-Identifier: AGPL-3.0-only
-- Steps that a language model proposes, and a person does with a click (ADR-0056, decisions 16 to 18).

-- +goose Up
CREATE TABLE ai_proposals (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    question_id uuid NOT NULL REFERENCES ai_questions ON DELETE CASCADE,
    -- Whose button it is.
    user_id uuid NOT NULL REFERENCES users ON DELETE CASCADE,
    -- One of the list in package ai, and what it is about.
    step text NOT NULL,
    target uuid NOT NULL,
    -- In our words, with the names that the target had.
    title text NOT NULL,
    at timestamptz NOT NULL,
    done_at timestamptz,
    UNIQUE (question_id, step, target)
);
CREATE INDEX ai_proposals_user ON ai_proposals (user_id);

-- +goose Down
DROP TABLE ai_proposals;
