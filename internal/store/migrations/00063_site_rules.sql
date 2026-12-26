-- SPDX-License-Identifier: AGPL-3.0-only
-- What the edge does with a site's requests before the site sees them (ADR-0040): where paths
-- lead, who may come in, headers and pages for errors, as package siterules writes them.
-- Passwords are in them as bcrypt hashes. The version keeps two people from undoing each
-- other's changes.

-- +goose Up
ALTER TABLE sites
    ADD COLUMN rules jsonb NOT NULL DEFAULT '{}' CHECK (jsonb_typeof(rules) = 'object' AND octet_length(rules::text) <= 1048576),
    ADD COLUMN rules_version bigint NOT NULL DEFAULT 0;

-- +goose Down
ALTER TABLE sites DROP COLUMN rules, DROP COLUMN rules_version;
