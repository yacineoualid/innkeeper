-- SPDX-License-Identifier: AGPL-3.0-only
-- Who sells, what, and at which prices (ADR-0045).

-- +goose Up
CREATE TABLE sellers (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    legal_name text NOT NULL,
    trade_name text NOT NULL DEFAULT '',
    address_lines text[] NOT NULL,
    postcode text NOT NULL DEFAULT '',
    city text NOT NULL,
    region text NOT NULL DEFAULT '',
    country text NOT NULL CHECK (country ~ '^[A-Z]{2}$'),
    email text NOT NULL DEFAULT '',
    phone text NOT NULL DEFAULT '',
    tax_number text NOT NULL DEFAULT '',
    registration text NOT NULL DEFAULT '',
    bank_holder text NOT NULL DEFAULT '',
    -- Empty for no account.
    bank_number text NOT NULL DEFAULT '',
    bank_code text NOT NULL DEFAULT '',
    bank_name text NOT NULL DEFAULT '',
    currency text NOT NULL CHECK (currency ~ '^[A-Z]{3}$'),
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL
);

CREATE TABLE products (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    kind text NOT NULL CHECK (kind IN ('hosting', 'extra', 'other')),
    name text NOT NULL,
    description text NOT NULL DEFAULT '',
    shelf text NOT NULL CHECK (shelf IN ('preparing', 'on_sale', 'on_request', 'retired')),
    plan_id uuid REFERENCES plans,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    CHECK ((kind = 'hosting') = (plan_id IS NOT NULL))
);
CREATE UNIQUE INDEX products_name ON products (lower(name));
CREATE INDEX products_plan ON products (plan_id) WHERE plan_id IS NOT NULL;

-- How much more of something an extra gives.
CREATE TABLE product_extras (
    product_id uuid NOT NULL REFERENCES products ON DELETE CASCADE,
    -- As in plan_limits (internal/plans).
    kind text NOT NULL,
    more bigint NOT NULL CHECK (more > 0),
    PRIMARY KEY (product_id, kind)
);

-- All prices that a product ever had. Amounts are in the smallest unit of their
-- currency.
CREATE TABLE product_prices (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    product_id uuid NOT NULL REFERENCES products ON DELETE CASCADE,
    currency text NOT NULL CHECK (currency ~ '^[A-Z]{3}$'),
    period text NOT NULL CHECK (period IN ('once', 'month', 'quarter', 'half_year', 'year', 'two_years', 'three_years')),
    amount bigint NOT NULL CHECK (amount >= 0),
    setup bigint NOT NULL DEFAULT 0 CHECK (setup >= 0),
    tax_included boolean NOT NULL,
    created_at timestamptz NOT NULL,
    -- NULL for one that is offered.
    ended_at timestamptz,
    CHECK (period <> 'once' OR setup = 0)
);
CREATE INDEX product_prices_product ON product_prices (product_id, created_at);
CREATE UNIQUE INDEX product_prices_offered ON product_prices (product_id, currency, period) WHERE ended_at IS NULL;

-- A price never changes: whoever has it pays what it says. It can only end, once.
-- +goose StatementBegin
CREATE FUNCTION product_prices_only_end() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF OLD.ended_at IS NOT NULL OR NEW.ended_at IS NULL
        OR (to_jsonb(NEW) - 'ended_at') IS DISTINCT FROM (to_jsonb(OLD) - 'ended_at') THEN
        RAISE EXCEPTION 'a price never changes: another one takes its place';
    END IF;
    RETURN NEW;
END;
$$;
-- +goose StatementEnd
CREATE TRIGGER product_prices_no_change BEFORE UPDATE ON product_prices
    FOR EACH ROW EXECUTE FUNCTION product_prices_only_end();

-- +goose Down
DROP TABLE product_prices;
DROP FUNCTION product_prices_only_end;
DROP TABLE product_extras;
DROP TABLE products;
DROP TABLE sellers;
