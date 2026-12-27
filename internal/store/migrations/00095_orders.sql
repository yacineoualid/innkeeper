-- SPDX-License-Identifier: AGPL-3.0-only
-- The shop: whether it is open, and what people ordered there (ADR-0051).

-- +goose Up
CREATE TABLE shop_settings (
    seller_id uuid PRIMARY KEY REFERENCES sellers ON DELETE CASCADE,
    open boolean NOT NULL DEFAULT false,
    -- A direct debit that is on its way does not count as paid yet.
    wait_for_debits boolean NOT NULL DEFAULT false,
    updated_at timestamptz NOT NULL
);

-- An order is nobody's in the books until it is paid. The names of what it becomes are made up
-- beforehand: whatever happens to an answer, there is one customer, one bill and one payment.
CREATE TABLE orders (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    -- For people, and the last part of the address at which whoever ordered sees how it goes on.
    number text NOT NULL UNIQUE,
    token text NOT NULL UNIQUE DEFAULT replace(gen_random_uuid()::text, '-', ''),
    -- open: nobody has paid. moving: the host waits for a debit that is on its way. waiting: they
    -- are a customer, and pay by transfer. accepted: paid, or on its way. lapsed: no transfer
    -- came. dropped: nobody paid. odd: the payment is not what was asked for, and somebody has to
    -- look.
    state text NOT NULL DEFAULT 'open' CHECK (state IN ('open', 'moving', 'waiting', 'accepted', 'lapsed', 'dropped', 'odd')),
    problem text NOT NULL DEFAULT '',
    -- What it becomes.
    customer_id uuid NOT NULL UNIQUE DEFAULT gen_random_uuid(),
    invoice_id uuid NOT NULL UNIQUE DEFAULT gen_random_uuid(),
    attempt_id uuid NOT NULL UNIQUE DEFAULT gen_random_uuid(),
    subscription_id uuid REFERENCES subscriptions ON DELETE SET NULL,
    product_id uuid NOT NULL REFERENCES products,
    price_id uuid NOT NULL REFERENCES product_prices,
    voucher_id uuid REFERENCES vouchers,
    -- Who buys, as innkeeper.sales.v1.Buyer. Empty once it is over: what is needed of an accepted
    -- one stands with the customer.
    buyer jsonb NOT NULL,
    language text NOT NULL,
    currency text NOT NULL CHECK (currency ~ '^[A-Z]{3}$'),
    gross bigint NOT NULL CHECK (gross > 0),
    -- The words right above the button, and what they ticked, as they read them.
    facts text[] NOT NULL,
    agreed jsonb NOT NULL,
    ip inet,
    -- NULL for a transfer.
    service_id uuid REFERENCES payment_services,
    real boolean NOT NULL,
    payer_id text,
    -- NULL as long as the service did not answer.
    payment_id text,
    -- What they agree to if it is paid with the same way from now on.
    keep_text text NOT NULL DEFAULT '',
    refusal text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL,
    looked_at timestamptz NOT NULL,
    -- When they became a customer, and when it was over in another way.
    accepted_at timestamptz,
    ended_at timestamptz,
    -- The email that confirms it went out.
    confirmed_at timestamptz,
    UNIQUE (service_id, payment_id),
    CHECK ((state = 'odd') = (problem <> '')),
    CHECK ((state IN ('waiting', 'accepted', 'lapsed')) = (accepted_at IS NOT NULL)),
    CHECK ((state IN ('lapsed', 'dropped', 'odd')) = (ended_at IS NOT NULL))
);
CREATE INDEX orders_open ON orders (created_at) WHERE state IN ('open', 'moving', 'waiting');
CREATE INDEX orders_voucher ON orders (voucher_id) WHERE state IN ('open', 'moving');
CREATE INDEX orders_newest ON orders (created_at DESC, id);

-- The texts of that day: those to which they agreed, and those that go with the confirmation.
CREATE TABLE order_texts (
    order_id uuid NOT NULL REFERENCES orders ON DELETE CASCADE,
    version_id uuid NOT NULL REFERENCES term_versions,
    agreed boolean NOT NULL,
    PRIMARY KEY (order_id, version_id)
);

-- +goose Down
DROP TABLE order_texts;
DROP TABLE orders;
DROP TABLE shop_settings;
