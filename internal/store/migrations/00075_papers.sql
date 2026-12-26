-- SPDX-License-Identifier: AGPL-3.0-only
-- The papers of bills, their language and their day, and the emails that bring them
-- (ADR-0047, decisions 9 to 12).

-- +goose Up
ALTER TABLE billing_settings
    -- Of papers for customers who did not choose one.
    ADD COLUMN language text NOT NULL DEFAULT 'en',
    -- It decides which day a bill has. Empty for that of the seller's country.
    ADD COLUMN time_zone text NOT NULL DEFAULT '';

-- Empty for the seller's usual one.
ALTER TABLE buyers ADD COLUMN language text NOT NULL DEFAULT '';

ALTER TABLE invoices
    -- The day that is on the paper, and the last one to pay on, where the seller is.
    ADD COLUMN issued_on date,
    ADD COLUMN due_on date,
    -- The tax in the currency of the seller's country, if the bill is in another one: at the
    -- rate of the European Central Bank of a day, in millionths of that currency for one of
    -- the bill's.
    ADD COLUMN home_currency text NOT NULL DEFAULT '',
    ADD COLUMN home_tax bigint NOT NULL DEFAULT 0 CHECK (home_tax >= 0),
    ADD COLUMN home_rate bigint NOT NULL DEFAULT 0 CHECK (home_rate >= 0),
    ADD COLUMN home_rate_on date,
    ADD CHECK ((number IS NULL) = (issued_on IS NULL)),
    ADD CHECK ((home_currency = '') = (home_rate_on IS NULL));

-- The file that people get. It is made once, with the bill, and is never made again.
CREATE TABLE invoice_papers (
    invoice_id uuid PRIMARY KEY REFERENCES invoices,
    pdf bytea NOT NULL,
    -- The same for programs (EN 16931); empty where the seller's country has no use for it.
    data bytea NOT NULL,
    made_at timestamptz NOT NULL
);
-- +goose StatementBegin
CREATE FUNCTION papers_stay() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'the paper of a bill is made once, and stays as it is';
END;
$$;
-- +goose StatementEnd
CREATE TRIGGER invoice_papers_no_change BEFORE UPDATE OR DELETE ON invoice_papers FOR EACH ROW EXECUTE FUNCTION papers_stay();
CREATE TRIGGER invoice_papers_no_truncate BEFORE TRUNCATE ON invoice_papers EXECUTE FUNCTION papers_stay();

-- An email that brings a paper. Each address has its own, so that one which goes wrong is
-- tried again alone.
CREATE TABLE invoice_emails (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    invoice_id uuid NOT NULL REFERENCES invoices ON DELETE CASCADE,
    address text NOT NULL,
    asked_at timestamptz NOT NULL,
    sent_at timestamptz,
    -- Why it was not sent yet.
    problem text NOT NULL DEFAULT ''
);
CREATE INDEX invoice_emails_invoice ON invoice_emails (invoice_id, asked_at);

-- What one euro is in other currencies on a day, in millionths, as the European Central Bank
-- published it.
CREATE TABLE exchange_rates (
    day date NOT NULL,
    currency text NOT NULL CHECK (currency ~ '^[A-Z]{3}$'),
    millionths bigint NOT NULL CHECK (millionths > 0),
    PRIMARY KEY (currency, day)
);

-- +goose Down
DROP TABLE exchange_rates;
DROP TABLE invoice_emails;
DROP TABLE invoice_papers;
DROP FUNCTION papers_stay;
ALTER TABLE invoices DROP COLUMN home_rate_on, DROP COLUMN home_rate, DROP COLUMN home_tax, DROP COLUMN home_currency, DROP COLUMN due_on, DROP COLUMN issued_on;
ALTER TABLE buyers DROP COLUMN language;
ALTER TABLE billing_settings DROP COLUMN time_zone, DROP COLUMN language;
