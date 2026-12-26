-- SPDX-License-Identifier: AGPL-3.0-only
-- What customers have, and at which price (ADR-0045, decisions 14 to 17).

-- +goose Up
CREATE TABLE subscriptions (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    customer_id uuid NOT NULL REFERENCES organizations ON DELETE CASCADE,
    product_id uuid NOT NULL REFERENCES products,
    -- The price at which they took it. It says the currency and the period, too.
    price_id uuid NOT NULL REFERENCES product_prices,
    -- What was agreed with this customer instead of the price's amount.
    agreed_amount bigint CHECK (agreed_amount >= 0),
    agreed_by uuid REFERENCES users ON DELETE SET NULL,
    agreed_at timestamptz,
    -- Of an extra: the project that has more. A project of hosting says itself what it
    -- belongs to.
    account_id uuid REFERENCES hosting_accounts ON DELETE SET NULL,
    started_at timestamptz NOT NULL,
    started_by uuid REFERENCES users ON DELETE SET NULL,
    ended_at timestamptz,
    ended_by uuid REFERENCES users ON DELETE SET NULL,
    CHECK ((agreed_amount IS NULL) = (agreed_at IS NULL))
);
CREATE INDEX subscriptions_customer ON subscriptions (customer_id);
CREATE INDEX subscriptions_product ON subscriptions (product_id);
CREATE INDEX subscriptions_price ON subscriptions (price_id);
CREATE INDEX subscriptions_account ON subscriptions (account_id) WHERE account_id IS NOT NULL AND ended_at IS NULL;

ALTER TABLE hosting_accounts
    -- NULL for a project that comes with no product.
    ADD COLUMN subscription_id uuid REFERENCES subscriptions ON DELETE SET NULL;
-- A place is for one project. One that is removed keeps what it belonged to, in case it
-- comes back.
CREATE UNIQUE INDEX hosting_accounts_subscription ON hosting_accounts (subscription_id) WHERE subscription_id IS NOT NULL AND removed_at IS NULL;

-- +goose Down
ALTER TABLE hosting_accounts DROP COLUMN subscription_id;
DROP TABLE subscriptions;
