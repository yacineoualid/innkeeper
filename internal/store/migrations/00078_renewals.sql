-- SPDX-License-Identifier: AGPL-3.0-only
-- Bills that come by themselves (ADR-0048, decisions 1 to 10).

-- +goose Up
ALTER TABLE billing_settings
    -- What customers have is billed without anybody doing something.
    ADD COLUMN automatic boolean NOT NULL DEFAULT false,
    -- How many days before a period begins.
    ADD COLUMN lead_days integer NOT NULL DEFAULT 14 CHECK (lead_days BETWEEN 0 AND 60),
    -- Innkeeper was put back from a backup of that time, and does not know the bills since.
    -- It turned automatic billing off for that reason. NULL once somebody turned it on again.
    ADD COLUMN restored_from timestamptz;

ALTER TABLE subscriptions
    -- The last day that is billed: the next period begins after it. NULL for what nobody said
    -- it of, which is not billed by itself.
    ADD COLUMN billed_to date,
    -- The day of the month on which periods begin. A shorter month has its last day instead.
    ADD COLUMN anchor smallint CHECK (anchor BETWEEN 1 AND 31),
    -- Nothing of it was billed yet: the first bill has the fee at the beginning, too, and
    -- that of something without a period is its only one.
    ADD COLUMN fresh boolean NOT NULL DEFAULT false,
    ADD CHECK ((billed_to IS NULL) = (anchor IS NULL));
CREATE INDEX subscriptions_billed ON subscriptions (billed_to) WHERE ended_at IS NULL AND billed_to IS NOT NULL;

-- Customers who could not be billed, and why.
CREATE TABLE billing_problems (
    customer_id uuid PRIMARY KEY REFERENCES organizations ON DELETE CASCADE,
    problem text NOT NULL,
    since timestamptz NOT NULL,
    -- When the staff got an email about it; NULL for not yet.
    told_at timestamptz
);

-- +goose Down
DROP TABLE billing_problems;
DROP INDEX subscriptions_billed;
ALTER TABLE subscriptions DROP COLUMN fresh, DROP COLUMN anchor, DROP COLUMN billed_to;
ALTER TABLE billing_settings DROP COLUMN restored_from, DROP COLUMN lead_days, DROP COLUMN automatic;
