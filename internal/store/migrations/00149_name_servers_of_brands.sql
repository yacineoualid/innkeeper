-- SPDX-License-Identifier: AGPL-3.0-only
-- Names of a brand's own for the name servers that are here (ADR-0067, decision 20).

-- +goose Up
-- Empty for those of the installation. Each stands for the server at the same place in the list.
ALTER TABLE brands ADD COLUMN name_servers text[] NOT NULL DEFAULT '{}';
-- By which names a zone called its name servers when it got its version: if its customer has others
-- by now, it needs a new one.
ALTER TABLE zones ADD COLUMN names_of uuid NOT NULL DEFAULT '00000000-0000-4000-8000-000000000001' REFERENCES brands;

-- +goose Down
ALTER TABLE zones DROP COLUMN names_of;
ALTER TABLE brands DROP COLUMN name_servers;
