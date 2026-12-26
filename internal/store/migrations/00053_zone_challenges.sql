-- SPDX-License-Identifier: AGPL-3.0-only
-- Records that a certificate authority wants to see before it gives a server's
-- edge a certificate for all names below a domain (ADR-0036, decision 9). They
-- are there for a minute or so.

-- +goose Up
CREATE TABLE zone_challenges (
    node_id uuid NOT NULL REFERENCES nodes ON DELETE CASCADE,
    -- The zone that has the name.
    zone_id uuid NOT NULL REFERENCES zones ON DELETE CASCADE,
    -- The whole name, such as _acme-challenge.example.com.
    name text NOT NULL,
    value text NOT NULL,
    created_at timestamptz NOT NULL,
    PRIMARY KEY (node_id, zone_id, name, value)
);
CREATE INDEX zone_challenges_zone ON zone_challenges (zone_id);

-- +goose Down
DROP TABLE zone_challenges;
