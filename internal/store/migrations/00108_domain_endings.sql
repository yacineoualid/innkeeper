-- SPDX-License-Identifier: AGPL-3.0-only
-- Endings of domains that are sold, such as .com (ADR-0053, decisions 5 to 9). Each is a
-- product. Its price for a year is that of a domain, and one that is paid once is for getting a
-- domain back that ran out.
-- +goose Up
ALTER TABLE products DROP CONSTRAINT products_kind_check;
ALTER TABLE products ADD CONSTRAINT products_kind_check CHECK (kind IN ('hosting', 'extra', 'other', 'domain'));

CREATE TABLE domain_endings (
    product_id uuid PRIMARY KEY REFERENCES products ON DELETE CASCADE,
    -- Without the dot.
    name text NOT NULL UNIQUE CHECK (name ~ '^[a-z0-9-]{2,63}$'),
    -- With whom new ones are registered.
    registrar_id uuid NOT NULL REFERENCES registrars,
    -- The order in which customers see them.
    place integer NOT NULL,
    -- What the registrar said at the last look. Costs are in its currency; NULL for what it does
    -- not say.
    cannot text NOT NULL DEFAULT '',
    cost_currency text CHECK (cost_currency ~ '^[A-Z]{3}$'),
    cost_register bigint,
    cost_renew bigint,
    cost_move bigint,
    cost_restore bigint,
    cost_restore_early bigint,
    early_days integer NOT NULL DEFAULT 0,
    restore_days integer NOT NULL DEFAULT 0,
    asks text[] NOT NULL DEFAULT '{}',
    signs boolean NOT NULL DEFAULT false,
    moves_by_code boolean NOT NULL DEFAULT false,
    looked_at timestamptz NOT NULL,
    -- Since when the staff know that the price is lower than what the registrar charges.
    low_told_at timestamptz,
    CHECK ((cost_currency IS NULL) = (cost_register IS NULL AND cost_renew IS NULL AND cost_move IS NULL AND cost_restore IS NULL AND cost_restore_early IS NULL))
);
CREATE INDEX domain_endings_registrar ON domain_endings (registrar_id);

-- How prices are proposed, as it was used last.
CREATE TABLE domain_settings (
    seller_id uuid PRIMARY KEY REFERENCES sellers,
    rule_percent integer NOT NULL CHECK (rule_percent BETWEEN 0 AND 1000),
    rule_plus bigint NOT NULL CHECK (rule_plus >= 0),
    rule_currency text NOT NULL CHECK (rule_currency ~ '^[A-Z]{3}$'),
    rule_rounding text NOT NULL CHECK (rule_rounding IN ('none', '99', '90', '50', 'whole')),
    rule_tax_included boolean NOT NULL
);

-- +goose Down
DROP TABLE domain_settings;
DROP TABLE domain_endings;
DELETE FROM products WHERE kind = 'domain';
ALTER TABLE products DROP CONSTRAINT products_kind_check;
ALTER TABLE products ADD CONSTRAINT products_kind_check CHECK (kind IN ('hosting', 'extra', 'other'));
