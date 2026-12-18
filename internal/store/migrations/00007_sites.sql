-- SPDX-License-Identifier: AGPL-3.0-only
-- Sites and their domains (ADR-0020).

-- +goose Up

CREATE TABLE sites (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    -- The project: a hosting account (P1 plan, D1).
    account_id uuid NOT NULL REFERENCES hosting_accounts,
    name text NOT NULL CHECK (name ~ '^[a-z][a-z0-9-]{1,30}[a-z0-9]$'),
    kind text NOT NULL CHECK (kind IN ('static')),
    -- Goes up on every change to what the server must apply.
    generation bigint NOT NULL DEFAULT 1,
    created_by uuid REFERENCES users ON DELETE SET NULL,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    removed_at timestamptz
);

CREATE UNIQUE INDEX sites_name ON sites (account_id, name) WHERE removed_at IS NULL;

-- A host name belongs to one site in the whole installation.
CREATE TABLE site_domains (
    name text PRIMARY KEY,
    site_id uuid NOT NULL REFERENCES sites ON DELETE CASCADE,
    is_primary boolean NOT NULL DEFAULT false,
    -- For an alias that redirects, such as www., the domain it goes to.
    redirect_to text,
    created_at timestamptz NOT NULL
);

CREATE UNIQUE INDEX site_domains_primary ON site_domains (site_id) WHERE is_primary;
CREATE INDEX site_domains_site ON site_domains (site_id);

-- +goose Down

DROP TABLE site_domains;
DROP TABLE sites;
