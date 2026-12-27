-- SPDX-License-Identifier: AGPL-3.0-only
-- What the bank's files say that came in (ADR-0047, decision 13).

-- +goose Up
CREATE TABLE bank_entries (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    seller_id uuid NOT NULL REFERENCES sellers,
    -- The same whenever the same entry comes in another file: it is there once.
    key text NOT NULL,
    booked_on date NOT NULL,
    currency text NOT NULL CHECK (currency ~ '^[A-Z]{3}$'),
    amount bigint NOT NULL CHECK (amount > 0),
    -- These are empty once somebody said that it is no customer's.
    payer text NOT NULL,
    payer_account text NOT NULL,
    reference text NOT NULL,
    text text NOT NULL,
    -- "other" is money that is no customer's.
    state text NOT NULL DEFAULT 'open' CHECK (state IN ('open', 'booked', 'other')),
    -- The payment that it became, and whose.
    movement_id uuid REFERENCES ledger_movements,
    customer_id uuid REFERENCES organizations ON DELETE SET NULL,
    loaded_at timestamptz NOT NULL,
    loaded_by uuid REFERENCES users ON DELETE SET NULL,
    UNIQUE (seller_id, key),
    CHECK ((state = 'booked') = (movement_id IS NOT NULL)),
    CHECK (state <> 'other' OR payer || payer_account || reference || text = '')
);
CREATE INDEX bank_entries_open ON bank_entries (booked_on, id) WHERE state = 'open';
CREATE INDEX bank_entries_account ON bank_entries (payer_account) WHERE state = 'booked' AND payer_account <> '';
CREATE INDEX bank_entries_movement ON bank_entries (movement_id) WHERE movement_id IS NOT NULL;

-- What somebody said of the columns of a bank's table, so that they say it once.
CREATE TABLE bank_tables (
    seller_id uuid NOT NULL REFERENCES sellers,
    -- The names of all columns.
    header text NOT NULL,
    -- innkeeper.billing.v1.BankColumns.
    columns jsonb NOT NULL,
    updated_at timestamptz NOT NULL,
    PRIMARY KEY (seller_id, header)
);

-- To find a bill by what stands in a transfer. After its first four signs, a reference is
-- the number without what is no letter and no digit.
CREATE INDEX invoices_reference ON invoices (substr(reference, 5)) WHERE reference <> '';

-- +goose Down
DROP INDEX invoices_reference;
DROP TABLE bank_tables;
DROP TABLE bank_entries;
