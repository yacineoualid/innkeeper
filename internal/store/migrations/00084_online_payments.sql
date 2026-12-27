-- SPDX-License-Identifier: AGPL-3.0-only
-- Bills that are paid through a payment service (ADR-0049, decisions 5 to 13).

-- +goose Up
-- The end of the address at which a bill can be paid. Whoever has it can read the number and
-- the sum, and pay, and nothing else. So it is kept as it is: the email and the panel show it.
CREATE TABLE pay_links (
    invoice_id uuid PRIMARY KEY REFERENCES invoices ON DELETE CASCADE,
    token text NOT NULL UNIQUE DEFAULT replace(gen_random_uuid()::text, '-', '')
);
INSERT INTO pay_links (invoice_id) SELECT id FROM invoices WHERE kind = 'invoice' AND number IS NOT NULL;

-- What a payment service has of the host's is an account of its own.
ALTER TABLE ledger_entries DROP CONSTRAINT ledger_entries_account_check;
ALTER TABLE ledger_entries ADD CONSTRAINT ledger_entries_account_check
    CHECK (account IN ('receivable', 'credit', 'income', 'tax', 'bank', 'cash', 'gateway', 'written_off'));

-- Each try to pay a bill. It is written down before the service hears of it.
CREATE TABLE payment_attempts (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    service_id uuid NOT NULL REFERENCES payment_services,
    customer_id uuid REFERENCES organizations ON DELETE SET NULL,
    invoice_id uuid NOT NULL REFERENCES invoices,
    currency text NOT NULL CHECK (currency ~ '^[A-Z]{3}$'),
    amount bigint NOT NULL CHECK (amount > 0),
    -- Real money moves. If not, nothing of it gets into the ledger.
    real boolean NOT NULL,
    -- The service's name for the payment. NULL as long as there was no answer.
    payment_id text,
    -- new: the service may not know of it yet. open: nobody has paid. asked: the bank wants to
    -- see the customer. moving: on its way. paid, cancelled: over. odd: the payment is not
    -- what was asked for, and somebody has to look.
    state text NOT NULL DEFAULT 'new' CHECK (state IN ('new', 'open', 'asked', 'moving', 'paid', 'cancelled', 'odd')),
    moving_since timestamptz,
    -- With what it was paid, or tried last: the service's words, and the last digits.
    way_kind text NOT NULL DEFAULT '',
    way_brand text NOT NULL DEFAULT '',
    way_last4 text NOT NULL DEFAULT '',
    -- Why the last try failed, in the service's words, and what helps (internal/pay.Next).
    refusal_code text NOT NULL DEFAULT '',
    refusal_text text NOT NULL DEFAULT '',
    refusal_next text NOT NULL DEFAULT '' CHECK (refusal_next IN ('', 'again', 'another', 'see')),
    refused_at timestamptz,
    -- What it became in the ledger.
    movement_id uuid UNIQUE REFERENCES ledger_movements,
    -- Why it is odd, for people.
    problem text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL,
    looked_at timestamptz NOT NULL,
    finished_at timestamptz,
    UNIQUE (service_id, payment_id),
    CHECK ((state = 'moving') = (moving_since IS NOT NULL)),
    CHECK ((state IN ('paid', 'cancelled', 'odd')) = (finished_at IS NOT NULL)),
    CHECK (state = 'new' OR payment_id IS NOT NULL OR state = 'cancelled'),
    CHECK ((movement_id IS NOT NULL) = (state = 'paid' AND real)),
    CHECK ((state = 'odd') = (problem <> ''))
);
-- A bill has one at most that somebody could still pay.
CREATE UNIQUE INDEX payment_attempts_one ON payment_attempts (invoice_id) WHERE state IN ('new', 'open', 'asked', 'moving');
CREATE INDEX payment_attempts_invoice ON payment_attempts (invoice_id, created_at);
CREATE INDEX payment_attempts_customer ON payment_attempts (customer_id) WHERE customer_id IS NOT NULL;
CREATE INDEX payment_attempts_unfinished ON payment_attempts (looked_at) WHERE finished_at IS NULL;
CREATE INDEX payment_attempts_odd ON payment_attempts (finished_at) WHERE state = 'odd';

ALTER TABLE payment_services
    -- The last thing that the service said happened, and when Innkeeper asked.
    ADD COLUMN news_after text NOT NULL DEFAULT '',
    ADD COLUMN news_at timestamptz;

-- +goose Down
ALTER TABLE payment_services DROP COLUMN news_at, DROP COLUMN news_after;
DROP TABLE payment_attempts;
ALTER TABLE ledger_entries DROP CONSTRAINT ledger_entries_account_check;
ALTER TABLE ledger_entries ADD CONSTRAINT ledger_entries_account_check
    CHECK (account IN ('receivable', 'credit', 'income', 'tax', 'bank', 'cash', 'written_off'));
DROP TABLE pay_links;
