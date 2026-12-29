-- SPDX-License-Identifier: AGPL-3.0-only
-- Where the domains of an account lead after its switch, and the letter about them (ADR-0064).

-- +goose Up
ALTER TABLE switches
    -- Where its domains lead, as JSON of internal/moves, and when somebody looked.
    ADD COLUMN domains jsonb,
    ADD COLUMN domains_at timestamptz,
    -- What somebody else has to change by then: records in a DNS that is nobody's here, or
    -- only which name servers a domain has.
    ADD COLUMN letter_for text NOT NULL DEFAULT '' CHECK (letter_for IN ('', 'records', 'name_servers')),
    -- When the customer was told what to enter, and told again.
    ADD COLUMN letter_at timestamptz,
    ADD COLUMN letter_again_at timestamptz,
    -- The time that somebody chose for it: they get an email about what became of it.
    ADD COLUMN planned_at timestamptz;

-- +goose Down
ALTER TABLE switches DROP COLUMN domains, DROP COLUMN domains_at, DROP COLUMN letter_for, DROP COLUMN letter_at, DROP COLUMN letter_again_at, DROP COLUMN planned_at;
