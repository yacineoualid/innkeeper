-- SPDX-License-Identifier: AGPL-3.0-only
-- Money that goes back, and what a payment service does with the host's money (ADR-0049,
-- decisions 17 to 21).

-- +goose Up
ALTER TABLE ledger_entries DROP CONSTRAINT ledger_entries_account_check;
ALTER TABLE ledger_entries ADD CONSTRAINT ledger_entries_account_check
    CHECK (account IN ('receivable', 'credit', 'income', 'tax', 'bank', 'cash', 'gateway', 'fees', 'exchange', 'elsewhere', 'written_off'));
ALTER TABLE ledger_movements DROP CONSTRAINT ledger_movements_kind_check;
ALTER TABLE ledger_movements ADD CONSTRAINT ledger_movements_kind_check
    CHECK (kind IN ('issued', 'credited', 'received', 'applied', 'refunded', 'written_off', 'taken_back', 'settled'));

-- The service's name for the money of a payment, by which it is found on its statement.
ALTER TABLE payment_attempts ADD COLUMN charge_id text;
CREATE INDEX payment_attempts_charge ON payment_attempts (service_id, charge_id) WHERE charge_id IS NOT NULL;

-- Money that is given back to where it came from. It leaves the customer's credit at once.
CREATE TABLE gateway_refunds (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    service_id uuid NOT NULL REFERENCES payment_services,
    attempt_id uuid NOT NULL REFERENCES payment_attempts,
    currency text NOT NULL CHECK (currency ~ '^[A-Z]{3}$'),
    amount bigint NOT NULL CHECK (amount > 0),
    -- The service's name. NULL as long as there was no answer.
    refund_id text,
    -- new: the service may not know of it yet. done: it is on its way, or there. failed: the
    -- money came back, and is the customer's credit again.
    state text NOT NULL DEFAULT 'new' CHECK (state IN ('new', 'done', 'failed')),
    problem text NOT NULL DEFAULT '',
    movement_id uuid NOT NULL REFERENCES ledger_movements,
    created_at timestamptz NOT NULL,
    -- NULL if somebody did it at the service, and not here.
    created_by uuid REFERENCES users ON DELETE SET NULL,
    UNIQUE (service_id, refund_id),
    CHECK (state = 'new' OR state = 'failed' OR refund_id IS NOT NULL)
);
CREATE INDEX gateway_refunds_attempt ON gateway_refunds (attempt_id);
CREATE INDEX gateway_refunds_new ON gateway_refunds (created_at) WHERE state = 'new';

-- Payments that somebody takes back through their bank.
CREATE TABLE gateway_disputes (
    service_id uuid NOT NULL REFERENCES payment_services,
    dispute_id text NOT NULL,
    attempt_id uuid NOT NULL REFERENCES payment_attempts,
    currency text NOT NULL CHECK (currency ~ '^[A-Z]{3}$'),
    amount bigint NOT NULL CHECK (amount > 0),
    -- Why, in the service's word.
    reason text NOT NULL,
    -- asked: the bank only asks, and has taken nothing. open: the host can answer until a day.
    -- waiting: the host has answered. won, lost: it is over.
    state text NOT NULL CHECK (state IN ('asked', 'open', 'waiting', 'won', 'lost')),
    answer_by timestamptz,
    -- The bank took the money, and gave it back if the host won.
    taken_id uuid REFERENCES ledger_movements,
    returned_id uuid REFERENCES ledger_movements,
    opened_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    PRIMARY KEY (service_id, dispute_id)
);
CREATE INDEX gateway_disputes_attempt ON gateway_disputes (attempt_id);

-- What the service paid out to the host's bank.
CREATE TABLE gateway_payouts (
    service_id uuid NOT NULL REFERENCES payment_services,
    payout_id text NOT NULL,
    currency text NOT NULL CHECK (currency ~ '^[A-Z]{3}$'),
    -- Below zero if the service took it from the bank.
    amount bigint NOT NULL CHECK (amount <> 0),
    -- The day on which it should be there.
    arrives_on date NOT NULL,
    failed boolean NOT NULL DEFAULT false,
    -- What it is made of was read, and is the sum of it.
    parts_read boolean NOT NULL DEFAULT false,
    fits boolean NOT NULL DEFAULT false,
    created_at timestamptz NOT NULL,
    PRIMARY KEY (service_id, payout_id)
);
CREATE INDEX gateway_payouts_arrives ON gateway_payouts (arrives_on);

-- The service's statement: everything that moved on the host's account there.
CREATE TABLE gateway_entries (
    service_id uuid NOT NULL REFERENCES payment_services,
    entry_id text NOT NULL,
    kind text NOT NULL,
    -- In the currency of the account. The fee is what the service kept of it.
    currency text NOT NULL CHECK (currency ~ '^[A-Z]{3}$'),
    amount bigint NOT NULL,
    fee bigint NOT NULL,
    -- What it is about: a payment's money, a refund, a dispute or a payout.
    source text NOT NULL,
    happened_at timestamptz NOT NULL,
    payout_id text,
    -- It has nothing to do with Innkeeper: the host uses the account for something else, too.
    elsewhere boolean NOT NULL DEFAULT false,
    -- NULL as long as it waits for what it is about.
    booked_at timestamptz,
    movement_id uuid REFERENCES ledger_movements,
    PRIMARY KEY (service_id, entry_id)
);
CREATE INDEX gateway_entries_waiting ON gateway_entries (happened_at) WHERE booked_at IS NULL;
CREATE INDEX gateway_entries_payout ON gateway_entries (service_id, payout_id) WHERE payout_id IS NOT NULL;

ALTER TABLE payment_services
    -- The host of the page for paying that the service knows, and the ways to pay that it does
    -- not show there, each with why.
    ADD COLUMN announced text NOT NULL DEFAULT '',
    ADD COLUMN not_shown text[] NOT NULL DEFAULT '{}',
    -- The last entry of the statement that was read. What was there before is written down once.
    ADD COLUMN statement_after text NOT NULL DEFAULT '',
    ADD COLUMN statement_begun boolean NOT NULL DEFAULT false,
    -- What the service says it has, by currency, and when: {"EUR": 1190}.
    ADD COLUMN balance jsonb NOT NULL DEFAULT '{}',
    ADD COLUMN balance_at timestamptz;

ALTER TABLE bank_entries
    -- The payout that it is.
    ADD COLUMN payout_service uuid,
    ADD COLUMN payout_id text,
    ADD FOREIGN KEY (payout_service, payout_id) REFERENCES gateway_payouts (service_id, payout_id);
CREATE UNIQUE INDEX bank_entries_payout ON bank_entries (payout_service, payout_id) WHERE payout_id IS NOT NULL;

-- +goose Down
DROP INDEX bank_entries_payout;
ALTER TABLE bank_entries DROP COLUMN payout_id, DROP COLUMN payout_service;
ALTER TABLE payment_services DROP COLUMN balance_at, DROP COLUMN balance, DROP COLUMN statement_begun, DROP COLUMN statement_after,
    DROP COLUMN not_shown, DROP COLUMN announced;
DROP TABLE gateway_entries;
DROP TABLE gateway_payouts;
DROP TABLE gateway_disputes;
DROP TABLE gateway_refunds;
ALTER TABLE payment_attempts DROP COLUMN charge_id;
ALTER TABLE ledger_movements DROP CONSTRAINT ledger_movements_kind_check;
ALTER TABLE ledger_movements ADD CONSTRAINT ledger_movements_kind_check
    CHECK (kind IN ('issued', 'credited', 'received', 'applied', 'refunded', 'written_off', 'taken_back'));
ALTER TABLE ledger_entries DROP CONSTRAINT ledger_entries_account_check;
ALTER TABLE ledger_entries ADD CONSTRAINT ledger_entries_account_check
    CHECK (account IN ('receivable', 'credit', 'income', 'tax', 'bank', 'cash', 'gateway', 'written_off'));
