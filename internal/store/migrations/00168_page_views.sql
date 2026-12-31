-- SPDX-License-Identifier: AGPL-3.0-only
-- How often somebody opened a page of a site (ADR-0077): by the hour with its
-- other numbers, and by the day for two years. A day without any has no row.

-- +goose Up

ALTER TABLE site_samples ADD COLUMN views bigint NOT NULL DEFAULT 0;

CREATE TABLE page_views (
    site_id uuid NOT NULL REFERENCES sites ON DELETE CASCADE,
    -- In the host's time zone.
    day date NOT NULL,
    views bigint NOT NULL CHECK (views > 0),
    PRIMARY KEY (site_id, day)
);
CREATE INDEX page_views_day ON page_views (day);

-- +goose Down

DROP TABLE page_views;
ALTER TABLE site_samples DROP COLUMN views;
