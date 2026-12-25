-- SPDX-License-Identifier: AGPL-3.0-only
-- Sites' names in zones that are here, which get their records by themselves
-- (ADR-0036, decision 8).

-- +goose Up
CREATE TABLE zone_sites (
    zone_id uuid NOT NULL REFERENCES zones ON DELETE CASCADE,
    -- The whole name, such as www.example.com.
    name text NOT NULL,
    site_id uuid NOT NULL REFERENCES sites ON DELETE CASCADE,
    PRIMARY KEY (zone_id, name)
);
CREATE INDEX zone_sites_site ON zone_sites (site_id);

-- +goose Down
DROP TABLE zone_sites;
