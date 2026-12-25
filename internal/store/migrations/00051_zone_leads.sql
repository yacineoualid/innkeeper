-- SPDX-License-Identifier: AGPL-3.0-only
-- Whether a domain leads here, as the registry has it (ADR-0036, decision 3).

-- +goose Up
ALTER TABLE zones
    ADD COLUMN leads text NOT NULL DEFAULT '' CHECK (leads IN ('', 'not_yet', 'used', 'partly', 'no_longer')),
    -- The name servers that the registry had, and the domain's DS records there.
    ADD COLUMN found_servers text[] NOT NULL DEFAULT '{}',
    ADD COLUMN found_signers text[] NOT NULL DEFAULT '{}',
    ADD COLUMN looked_at timestamptz;
CREATE INDEX zones_looked_at ON zones (looked_at NULLS FIRST) WHERE removed_at IS NULL;

-- +goose Down
ALTER TABLE zones DROP COLUMN leads, DROP COLUMN found_servers, DROP COLUMN found_signers, DROP COLUMN looked_at;
