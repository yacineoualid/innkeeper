-- SPDX-License-Identifier: AGPL-3.0-only
-- What comes in on the page that needs no sign-in (ADR-0048, decisions 13 and 14).

-- +goose Up
CREATE TABLE cancellations (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    received_at timestamptz NOT NULL,
    -- The words of whoever cancels.
    extraordinary boolean NOT NULL,
    reason text NOT NULL,
    name text NOT NULL,
    identity text NOT NULL,
    contract text NOT NULL,
    email text NOT NULL CHECK (email <> ''),
    -- NULL for as soon as possible.
    wanted_on date,
    language text NOT NULL,
    -- new: nobody looked at it yet. entered: something ends by it. open: the staff have to
    -- look at it. closed: they did.
    state text NOT NULL DEFAULT 'new' CHECK (state IN ('new', 'entered', 'open', 'closed')),
    -- Whose address it is, if it is one customer's, and what ends.
    customer_id uuid REFERENCES organizations ON DELETE SET NULL,
    subscription_id uuid REFERENCES subscriptions ON DELETE SET NULL,
    what text NOT NULL DEFAULT '',
    ends_on date,
    -- What became of the confirmation: an email's time, or why there was none.
    confirmed_at timestamptz,
    problem text NOT NULL DEFAULT '',
    closed_at timestamptz,
    closed_by uuid REFERENCES users ON DELETE SET NULL
);
CREATE INDEX cancellations_state ON cancellations (state, received_at);
CREATE INDEX cancellations_email ON cancellations (lower(email), received_at);

-- +goose Down
DROP TABLE cancellations;
