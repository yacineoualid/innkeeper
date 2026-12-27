-- SPDX-License-Identifier: AGPL-3.0-only
-- Orders of those who are customers already, in the panel (ADR-0051, decision 33).

-- +goose Up
ALTER TABLE orders
    -- They have it at once, and pay the bill like any other.
    ADD COLUMN again boolean NOT NULL DEFAULT false,
    ADD COLUMN by_user uuid REFERENCES users ON DELETE SET NULL,
    DROP CONSTRAINT orders_customer_id_key;
CREATE INDEX orders_customer ON orders (customer_id);
-- Whoever orders in the shop becomes one customer.
CREATE UNIQUE INDEX orders_new_customer ON orders (customer_id) WHERE NOT again;

-- +goose Down
DELETE FROM orders WHERE again;
DROP INDEX orders_new_customer;
DROP INDEX orders_customer;
ALTER TABLE orders ADD CONSTRAINT orders_customer_id_key UNIQUE (customer_id), DROP COLUMN by_user, DROP COLUMN again;
