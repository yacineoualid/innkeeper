-- SPDX-License-Identifier: AGPL-3.0-only
-- Domains that ran out, and that their owners can have back for a while (ADR-0053, decision 25).

-- +goose Up
-- out: it ran out, and the registrar can still get it back.
ALTER TABLE domains DROP CONSTRAINT domains_state_check;
ALTER TABLE domains ADD CONSTRAINT domains_state_check CHECK (state IN ('ordered', 'asked', 'active', 'out', 'back', 'lost', 'ended'));
-- ran_out: nobody had it back in time.
ALTER TABLE domains DROP CONSTRAINT domains_ended_why_check;
ALTER TABLE domains ADD CONSTRAINT domains_ended_why_check CHECK (ended_why IN ('', 'left', 'ran_out'));
ALTER TABLE domains
    ADD COLUMN ran_out_at timestamptz,
    -- Getting it back costs no more than a year now. Until when that is so, and until when it can be
    -- had back at all, as far as anybody says.
    ADD COLUMN back_early boolean NOT NULL DEFAULT false,
    ADD COLUMN back_early_until timestamptz,
    ADD COLUMN back_until timestamptz,
    -- The end of which its owners were told about a month and about a week before.
    ADD COLUMN said_month_of timestamptz,
    ADD COLUMN said_week_of timestamptz,
    -- Somebody ordered it back at the price for which that costs more than a year.
    ADD COLUMN back_late boolean NOT NULL DEFAULT false,
    ADD CONSTRAINT domains_out CHECK (state <> 'out' OR ran_out_at IS NOT NULL);

-- The domain that an order gets back, and whether for more than a year costs.
ALTER TABLE order_domains
    ADD COLUMN back_id uuid REFERENCES domains ON DELETE CASCADE,
    ADD COLUMN back_late boolean NOT NULL DEFAULT false;
CREATE INDEX order_domains_back ON order_domains (back_id) WHERE back_id IS NOT NULL;

-- +goose Down
DELETE FROM order_domains WHERE back_id IS NOT NULL;
ALTER TABLE order_domains DROP COLUMN back_late, DROP COLUMN back_id;
UPDATE domains SET state = 'ended', ended_at = ran_out_at, next_at = NULL, stuck = false, problem = '' WHERE state = 'out';
UPDATE domains SET ended_why = '' WHERE ended_why = 'ran_out';
ALTER TABLE domains DROP CONSTRAINT domains_out, DROP COLUMN back_late, DROP COLUMN said_week_of, DROP COLUMN said_month_of, DROP COLUMN back_until, DROP COLUMN back_early_until, DROP COLUMN back_early, DROP COLUMN ran_out_at;
ALTER TABLE domains DROP CONSTRAINT domains_ended_why_check;
ALTER TABLE domains ADD CONSTRAINT domains_ended_why_check CHECK (ended_why IN ('', 'left'));
ALTER TABLE domains DROP CONSTRAINT domains_state_check;
ALTER TABLE domains ADD CONSTRAINT domains_state_check CHECK (state IN ('ordered', 'asked', 'active', 'back', 'lost', 'ended'));
