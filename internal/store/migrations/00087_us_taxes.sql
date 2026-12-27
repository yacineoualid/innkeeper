-- SPDX-License-Identifier: AGPL-3.0-only
-- Taxes in the USA, which a payment service says (ADR-0049, decision 23).

-- +goose Up
ALTER TABLE payment_services
    -- It says what the tax is for buyers in the USA. On an account for trying out, only for the
    -- customer who tries it.
    ADD COLUMN says_us_taxes boolean NOT NULL DEFAULT false,
    -- The states in which the host is registered, as the service had them the last time.
    ADD COLUMN us_states text[] NOT NULL DEFAULT '{}';

-- What a tax is made of, if somebody else said it: that of the state, the county and the city.
-- [{"place": "Texas", "rate": "6.25", "on": 800, "tax": 50}]
ALTER TABLE invoice_taxes ADD COLUMN parts jsonb NOT NULL DEFAULT '[]';

-- The service hears of each bill and each credit note, so that the host's reports there are
-- complete.
CREATE TABLE us_tax_reports (
    invoice_id uuid PRIMARY KEY REFERENCES invoices ON DELETE CASCADE,
    service_id uuid NOT NULL REFERENCES payment_services,
    -- What it worked out for a bill. NULL for a credit note.
    calculation_id text,
    -- Its names for what was told, once it heard of it: of the bill, and of each of its taxes by
    -- their position.
    transaction_id text,
    lines jsonb NOT NULL DEFAULT '{}',
    -- Why it does not take it. Then somebody has to look at it.
    problem text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL,
    told_at timestamptz
);
CREATE INDEX us_tax_reports_open ON us_tax_reports (created_at) WHERE told_at IS NULL AND problem = '';

-- +goose Down
DROP TABLE us_tax_reports;
ALTER TABLE invoice_taxes DROP COLUMN parts;
ALTER TABLE payment_services DROP COLUMN us_states, DROP COLUMN says_us_taxes;
