-- SPDX-License-Identifier: AGPL-3.0-only
-- Advice that somebody put away (ADR-0041, decision 15). The advice itself is worked out
-- from what is known anyway.

-- +goose Up
CREATE TABLE advice_put_away (
    -- As innkeeper.advice.v1.Advice has it.
    id         text NOT NULL PRIMARY KEY CHECK (id <> '' AND octet_length(id) <= 300),
    -- For advice about a project.
    account_id uuid REFERENCES hosting_accounts (id) ON DELETE CASCADE,
    -- The grade that it had, as a number: 1 is the most pressing. It is back once it gets worse.
    grade      integer NOT NULL,
    reason     text NOT NULL DEFAULT '' CHECK (octet_length(reason) <= 1000),
    user_id    uuid REFERENCES users (id) ON DELETE SET NULL,
    at         timestamptz NOT NULL
);
CREATE INDEX advice_put_away_account_id ON advice_put_away (account_id);

-- +goose Down
DROP TABLE advice_put_away;
