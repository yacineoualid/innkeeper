-- SPDX-License-Identifier: AGPL-3.0-only
-- Somebody orders who has a website already, and brings it (ADR-0066).

-- +goose Up
ALTER TABLE orders DROP CONSTRAINT orders_begins_check;
ALTER TABLE orders ADD CONSTRAINT orders_begins_check CHECK (begins IN ('', 'wordpress', 'empty', 'brings'));

-- +goose Down
UPDATE orders SET begins = 'empty' WHERE begins = 'brings';
ALTER TABLE orders DROP CONSTRAINT orders_begins_check;
ALTER TABLE orders ADD CONSTRAINT orders_begins_check CHECK (begins IN ('', 'wordpress', 'empty'));
