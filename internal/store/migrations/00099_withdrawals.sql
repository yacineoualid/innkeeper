-- SPDX-License-Identifier: AGPL-3.0-only
-- Consumers who withdraw from what they ordered within 14 days (ADR-0051, decisions 28 to 32).

-- +goose Up
CREATE TABLE withdrawals (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    received_at timestamptz NOT NULL,
    -- page: it came in without a sign-in. panel: somebody did it who may.
    how text NOT NULL CHECK (how IN ('page', 'panel')),
    by_user uuid REFERENCES users ON DELETE SET NULL,
    -- The words of whoever withdraws, and where the receipt goes.
    name text NOT NULL,
    contract text NOT NULL,
    email text NOT NULL,
    language text NOT NULL,
    -- new: nobody looked at it yet. waits: it is clear what it is about, and that stops at
    -- stops_at. done: that is over. open: the staff have to look at it. refused: an owner says that
    -- it was not them, and the staff should know. closed: the staff dealt with it.
    state text NOT NULL DEFAULT 'new' CHECK (state IN ('new', 'waits', 'done', 'open', 'refused', 'closed')),
    customer_id uuid REFERENCES organizations ON DELETE SET NULL,
    subscription_id uuid REFERENCES subscriptions ON DELETE SET NULL,
    -- What they had, in their language.
    what text NOT NULL DEFAULT '',
    stops_at timestamptz,
    -- What is to go back to them, and how much of it Innkeeper has sent through the payment
    -- service. to_send says that the rest takes a transfer by the staff.
    currency text NOT NULL DEFAULT '',
    back bigint NOT NULL DEFAULT 0 CHECK (back >= 0),
    sent bigint NOT NULL DEFAULT 0 CHECK (sent >= 0 AND sent <= back),
    to_send boolean NOT NULL DEFAULT false,
    -- What became of the receipt: an email's time, or why there was none.
    confirmed_at timestamptz,
    problem text NOT NULL DEFAULT '',
    closed_at timestamptz,
    closed_by uuid REFERENCES users ON DELETE SET NULL,
    CHECK ((state = 'waits') <= (stops_at IS NOT NULL AND subscription_id IS NOT NULL AND customer_id IS NOT NULL))
);
CREATE INDEX withdrawals_state ON withdrawals (state, received_at);
CREATE INDEX withdrawals_email ON withdrawals (lower(email), received_at);
CREATE INDEX withdrawals_customer ON withdrawals (customer_id);
-- One declaration for each contract is enough.
CREATE UNIQUE INDEX withdrawals_waiting ON withdrawals (subscription_id) WHERE state = 'waits';

-- Renewals after which consumers in the United Kingdom can withdraw once more: of a year or more,
-- or the first at the full price. They have to be told on that day.
CREATE TABLE renewal_notices (
    subscription_id uuid NOT NULL REFERENCES subscriptions ON DELETE CASCADE,
    -- The first day of the new period.
    since date NOT NULL,
    -- It is because what a voucher took off is over. That happens once.
    after_less boolean NOT NULL,
    told_on date,
    PRIMARY KEY (subscription_id, since)
);
CREATE UNIQUE INDEX renewal_notices_less ON renewal_notices (subscription_id) WHERE after_less;
CREATE INDEX renewal_notices_untold ON renewal_notices (since) WHERE told_on IS NULL;

-- What a withdrawal gives back: all, or all but the days on which they had it.
ALTER TABLE billing_settings ADD COLUMN all_back boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE billing_settings DROP COLUMN all_back;
DROP TABLE renewal_notices;
DROP TABLE withdrawals;
