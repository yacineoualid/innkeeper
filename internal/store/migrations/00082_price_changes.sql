-- SPDX-License-Identifier: AGPL-3.0-only
-- Another price for those who have a product, and reminders before something renews (ADR-0048,
-- decisions 21 to 26).

-- +goose Up
CREATE TABLE price_changes (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    from_price_id uuid NOT NULL REFERENCES product_prices,
    to_price_id uuid NOT NULL REFERENCES product_prices,
    -- It is for periods that begin on this day or later.
    starts_on date NOT NULL,
    created_at timestamptz NOT NULL,
    created_by uuid REFERENCES users ON DELETE SET NULL,
    -- The host changed their mind: what was not billed at the new price yet stays as it is.
    stopped_at timestamptz,
    CHECK (from_price_id <> to_price_id)
);
CREATE INDEX price_changes_from ON price_changes (from_price_id);
CREATE INDEX price_changes_to ON price_changes (to_price_id);

-- What it is for each of them.
CREATE TABLE price_offers (
    change_id uuid NOT NULL REFERENCES price_changes ON DELETE CASCADE,
    subscription_id uuid NOT NULL REFERENCES subscriptions ON DELETE CASCADE,
    -- asked: they have not answered, and pay the old price until they agree. told: they pay it
    -- unless they leave. applied: something was billed at it. dropped: the host stopped it, or
    -- something else came between.
    state text NOT NULL CHECK (state IN ('asked', 'agreed', 'declined', 'told', 'applied', 'dropped')),
    answered_at timestamptz,
    answered_by uuid REFERENCES users ON DELETE SET NULL,
    PRIMARY KEY (change_id, subscription_id)
);
CREATE UNIQUE INDEX price_offers_open ON price_offers (subscription_id) WHERE state IN ('asked', 'agreed', 'told');
CREATE INDEX price_offers_subscription ON price_offers (subscription_id);

ALTER TABLE billing_settings
    -- How many days before a period of half a year or more begins its customer is reminded. 0
    -- for not at all.
    ADD COLUMN remind_days integer NOT NULL DEFAULT 45 CHECK (remind_days BETWEEN 0 AND 90),
    -- Consumers with shorter periods are reminded twice a year of what they have.
    ADD COLUMN remind_short boolean NOT NULL DEFAULT true;
ALTER TABLE subscriptions
    -- The first day of the period of which the customer was reminded, and when.
    ADD COLUMN reminded_for date,
    ADD COLUMN reminded_at timestamptz;

-- +goose Down
ALTER TABLE subscriptions DROP COLUMN reminded_at, DROP COLUMN reminded_for;
ALTER TABLE billing_settings DROP COLUMN remind_short, DROP COLUMN remind_days;
DROP TABLE price_offers;
DROP TABLE price_changes;
