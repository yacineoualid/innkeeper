-- SPDX-License-Identifier: AGPL-3.0-only
-- Addresses for new sites, below a domain of the host's (ADR-0051, decision 22).

-- +goose Up
CREATE TABLE new_sites (
    id boolean PRIMARY KEY DEFAULT true CHECK (id),
    -- Such as sites.example.com. A new site is at quiet-otter.sites.example.com then.
    domain text NOT NULL CHECK (domain <> ''),
    -- Whether all names below it led here when Innkeeper last looked. Without that, new sites
    -- have the address that they have without a domain.
    leads_here boolean NOT NULL DEFAULT false,
    -- What was found, and what kept Innkeeper from finding it.
    found text[] NOT NULL DEFAULT '{}',
    problem text NOT NULL DEFAULT '',
    looked_at timestamptz,
    updated_at timestamptz NOT NULL
);

-- The address that a site keeps whatever domains it gets, as a whole name. Empty for one at
-- sslip.io, which follows from the server's address. No name is ever given twice: links and
-- search engines may still know who had it.
ALTER TABLE sites ADD COLUMN preview text NOT NULL DEFAULT '';
CREATE UNIQUE INDEX sites_preview ON sites (preview) WHERE preview <> '';

-- +goose Down
DROP INDEX sites_preview;
ALTER TABLE sites DROP COLUMN preview;
DROP TABLE new_sites;
