-- SPDX-License-Identifier: AGPL-3.0-only
-- Domains that go back to their registry before their year is over (ADR-0053, decision 31).

-- +goose Up
ALTER TABLE domains
    -- When that is to happen, and why: a consumer withdrew from it, or it was paid with a stolen card.
    -- why stays if the registry does not take it back.
    ADD COLUMN goes_back_at timestamptz,
    ADD COLUMN goes_back_why text NOT NULL DEFAULT '' CHECK (goes_back_why IN ('', 'withdrawn', 'stolen')),
    ADD CONSTRAINT domains_go_back CHECK (goes_back_at IS NULL OR goes_back_why <> '');
ALTER TABLE domains DROP CONSTRAINT domains_ended_why_check;
ALTER TABLE domains ADD CONSTRAINT domains_ended_why_check CHECK (ended_why IN ('', 'left', 'ran_out', 'went_back'));

-- +goose Down
UPDATE domains SET ended_why = '' WHERE ended_why = 'went_back';
ALTER TABLE domains DROP CONSTRAINT domains_ended_why_check;
ALTER TABLE domains ADD CONSTRAINT domains_ended_why_check CHECK (ended_why IN ('', 'left', 'ran_out'));
ALTER TABLE domains DROP CONSTRAINT domains_go_back, DROP COLUMN goes_back_why, DROP COLUMN goes_back_at;
