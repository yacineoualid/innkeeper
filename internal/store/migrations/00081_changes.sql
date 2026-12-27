-- SPDX-License-Identifier: AGPL-3.0-only
-- Another plan or period in the place of what a customer has (ADR-0048, decisions 17 to 20).

-- +goose Up
ALTER TABLE subscriptions
    -- What it came in the place of, and when the contract began with the first of them. NULL
    -- for one that is new.
    ADD COLUMN follows_id uuid REFERENCES subscriptions ON DELETE SET NULL,
    ADD COLUMN contract_since timestamptz,
    -- The first period ends before this day, so that it renews when what was before would have.
    ADD COLUMN coterm_to date,
    -- What comes in its place after its last day.
    ADD COLUMN becomes_price_id uuid REFERENCES product_prices,
    -- How often somebody took back that it ends or changes: each time may leave a bill and a
    -- credit note in the books.
    ADD COLUMN taken_back integer NOT NULL DEFAULT 0,
    ADD CHECK (becomes_price_id IS NULL OR ends_on IS NOT NULL);
CREATE INDEX subscriptions_becomes ON subscriptions (becomes_price_id) WHERE becomes_price_id IS NOT NULL;

-- +goose Down
DROP INDEX subscriptions_becomes;
ALTER TABLE subscriptions DROP COLUMN taken_back, DROP COLUMN becomes_price_id, DROP COLUMN coterm_to, DROP COLUMN contract_since, DROP COLUMN follows_id;
