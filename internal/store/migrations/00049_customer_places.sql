-- SPDX-License-Identifier: AGPL-3.0-only
-- How many projects of which plan customers may make themselves (ADR-0035,
-- decision 8).

-- +goose Up
CREATE TABLE customer_places (
    customer_id uuid NOT NULL REFERENCES organizations ON DELETE CASCADE,
    plan_id uuid NOT NULL REFERENCES plans ON DELETE CASCADE,
    places integer NOT NULL CHECK (places > 0),
    PRIMARY KEY (customer_id, plan_id)
);
CREATE INDEX customer_places_plan ON customer_places (plan_id);

-- +goose Down
DROP TABLE customer_places;
