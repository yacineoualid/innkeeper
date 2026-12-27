-- SPDX-License-Identifier: AGPL-3.0-only
-- How sales are taxed (ADR-0046).

-- +goose Up
CREATE TABLE seller_taxes (
    seller_id uuid PRIMARY KEY REFERENCES sellers ON DELETE CASCADE,
    status text NOT NULL CHECK (status IN ('registered', 'small', 'untaxed')),
    -- Consumers in the EU pay their own country's tax, through the One-Stop-Shop.
    one_stop boolean NOT NULL,
    -- Other countries where the seller is registered, by their codes.
    elsewhere text[] NOT NULL,
    -- What an invoice without tax says, for small enterprises.
    note text NOT NULL,
    updated_at timestamptz NOT NULL
);

-- Rates that the seller entered. They go before those that come with Innkeeper.
CREATE TABLE tax_rates (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    seller_id uuid NOT NULL REFERENCES sellers ON DELETE CASCADE,
    country text NOT NULL CHECK (country ~ '^[A-Z]{2}$'),
    -- A state or province; empty for the whole country.
    region text NOT NULL,
    name text NOT NULL,
    -- In hundredths of a percent.
    rate integer NOT NULL CHECK (rate BETWEEN 0 AND 10000),
    -- Firms pay it, too.
    firms boolean NOT NULL,
    holds_from date NOT NULL,
    created_at timestamptz NOT NULL,
    removed_at timestamptz
);
CREATE UNIQUE INDEX tax_rates_day ON tax_rates (seller_id, country, lower(region), holds_from) WHERE removed_at IS NULL;

ALTER TABLE products
    -- People do it, and not a program: the tax office tells the two apart.
    ADD COLUMN by_hand boolean NOT NULL DEFAULT false;
UPDATE products SET by_hand = true WHERE kind = 'other';
ALTER TABLE products ADD CHECK (kind = 'other' OR NOT by_hand);

-- +goose Down
ALTER TABLE products DROP COLUMN by_hand;
DROP TABLE tax_rates;
DROP TABLE seller_taxes;
