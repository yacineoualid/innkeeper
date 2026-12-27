-- SPDX-License-Identifier: AGPL-3.0-only
-- Domains that go on for another year (ADR-0053, decisions 23, 24 and 26).

-- +goose Up
ALTER TABLE domains
    -- The end from which the registrar was asked to renew it last, and when. Another year is asked for
    -- once, whatever becomes of the answer.
    ADD COLUMN renew_from timestamptz,
    ADD COLUMN renew_asked_at timestamptz,
    -- The end from which it was renewed last, as the registrar said, or as it was seen.
    ADD COLUMN renewed_from timestamptz,
    -- The end from which somebody of the staff wants it renewed, whoever pays.
    ADD COLUMN renew_anyway timestamptz,
    -- The end of which the staff were told that it is not renewed.
    ADD COLUMN warned_of timestamptz,
    -- What Innkeeper noticed at the registrar and did not do itself, and when the staff were told.
    ADD COLUMN noticed text NOT NULL DEFAULT '' CHECK (noticed IN ('', 'renewed', 'shorter', 'renews_itself')),
    ADD COLUMN noticed_told_at timestamptz;

ALTER TABLE registrars
    -- When all its domains were looked at last.
    ADD COLUMN listed_at timestamptz,
    -- Since when the staff know that the money there does not reach for what has to be renewed.
    ADD COLUMN low_told_at timestamptz;

-- What a host wants to happen to domains that nobody paid. No row for what is usual: they are
-- renewed for customers who owe nothing else.
CREATE TABLE domain_renewal_rules (
    seller_id uuid PRIMARY KEY REFERENCES sellers,
    unpaid boolean NOT NULL
);

-- +goose Down
DROP TABLE domain_renewal_rules;
ALTER TABLE registrars DROP COLUMN low_told_at, DROP COLUMN listed_at;
ALTER TABLE domains DROP COLUMN noticed_told_at, DROP COLUMN noticed, DROP COLUMN warned_of, DROP COLUMN renew_anyway, DROP COLUMN renewed_from, DROP COLUMN renew_asked_at, DROP COLUMN renew_from;
