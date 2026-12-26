-- SPDX-License-Identifier: AGPL-3.0-only
-- The records of domains with mail, in the zones here (ADR-0037, decision 7).

-- +goose Up
CREATE TABLE zone_mail (
    zone_id uuid NOT NULL REFERENCES zones ON DELETE CASCADE,
    -- Relative to the zone, as in its own records.
    name text NOT NULL,
    type text NOT NULL,
    data text NOT NULL,
    PRIMARY KEY (zone_id, name, type, data)
);

-- +goose Down
DROP TABLE zone_mail;
