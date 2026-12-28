-- SPDX-License-Identifier: AGPL-3.0-only
-- What comes in again each month, written down each night (ADR-0058, decisions 2 to 8). It has
-- IDs and amounts and nothing of people, so it stays when a customer is deleted.

-- +goose Up
CREATE TABLE income_months (
    month date PRIMARY KEY CHECK (extract(day FROM month) = 1),
    -- The day whose first hours wrote it down: how it was at the end of the day before.
    taken_on date NOT NULL,
    taken_at timestamptz NOT NULL
);
CREATE TABLE income_marks (
    month date NOT NULL REFERENCES income_months ON DELETE CASCADE,
    subscription_id uuid NOT NULL,
    customer_id uuid NOT NULL,
    product_id uuid NOT NULL,
    currency text NOT NULL,
    -- What they pay in six years without tax: all periods go into that without a rest.
    amount bigint NOT NULL CHECK (amount > 0),
    -- Its project is suspended because a bill is not paid, and it ends on a day that is known.
    unpaid boolean NOT NULL,
    ends boolean NOT NULL,
    PRIMARY KEY (month, subscription_id)
);
CREATE TABLE income_ends (
    subscription_id uuid PRIMARY KEY,
    customer_id uuid NOT NULL,
    ended_at timestamptz NOT NULL,
    -- cancelled: the customer ended it. withdrawn: they made it undone. unpaid: a bill was not paid.
    -- host: the staff ended it. stolen: the card was not theirs. gone: a domain that is not here
    -- any more, or that never came.
    how text NOT NULL CHECK (how IN ('cancelled', 'withdrawn', 'unpaid', 'host', 'stolen', 'gone'))
);
CREATE INDEX income_ends_ended_at ON income_ends (ended_at);
-- What whoever ended it wrote about why.
ALTER TABLE subscriptions ADD COLUMN ending_why text NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE subscriptions DROP COLUMN ending_why;
DROP TABLE income_ends;
DROP TABLE income_marks;
DROP TABLE income_months;
