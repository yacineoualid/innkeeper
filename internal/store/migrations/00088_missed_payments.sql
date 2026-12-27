-- SPDX-License-Identifier: AGPL-3.0-only
-- What was paid while an older copy of the database was all that is left (ADR-0049, decision 22).

-- +goose Up
-- The time of the copy, as long as nobody asked the service what was paid since. Until then,
-- nobody pays through it: they may have paid already.
ALTER TABLE payment_services ADD COLUMN missed_since timestamptz;
-- The time of the last copy from which Innkeeper was put back, for a service that is connected
-- only after that.
ALTER TABLE billing_settings ADD COLUMN copied_at timestamptz;

-- Payments for bills that this database does not have, as they were written after the copy.
CREATE TABLE lost_payments (
    service_id uuid NOT NULL REFERENCES payment_services,
    payment_id text NOT NULL,
    charge_id text NOT NULL,
    currency text NOT NULL CHECK (currency ~ '^[A-Z]{3}$'),
    amount bigint NOT NULL CHECK (amount > 0),
    -- The number of the bill, as the service has it.
    number text NOT NULL,
    -- Whose it is, if that customer is there.
    customer_id uuid REFERENCES organizations ON DELETE SET NULL,
    paid_at timestamptz NOT NULL,
    found_at timestamptz NOT NULL,
    -- What somebody made of it: a customer's payment, or nothing.
    movement_id uuid REFERENCES ledger_movements,
    done_at timestamptz,
    PRIMARY KEY (service_id, payment_id)
);
CREATE INDEX lost_payments_charge ON lost_payments (service_id, charge_id);

-- +goose Down
DROP TABLE lost_payments;
ALTER TABLE billing_settings DROP COLUMN copied_at;
ALTER TABLE payment_services DROP COLUMN missed_since;
