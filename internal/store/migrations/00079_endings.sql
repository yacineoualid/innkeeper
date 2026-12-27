-- SPDX-License-Identifier: AGPL-3.0-only
-- What customers have ends on a day that is said before (ADR-0048, decisions 11 to 16).

-- +goose Up
ALTER TABLE billing_settings
    -- Consumers can leave after their first period at any time, with a month's notice.
    ADD COLUMN leave_early boolean NOT NULL DEFAULT true;

ALTER TABLE subscriptions
    -- The last day on which the customer has it. NULL for one that goes on.
    ADD COLUMN ends_on date,
    -- When that was said, by whom, and where: by the customer in the panel, by the staff, or
    -- on the page that needs no sign-in.
    ADD COLUMN ending_at timestamptz,
    ADD COLUMN ending_by uuid REFERENCES users ON DELETE SET NULL,
    ADD COLUMN ending_how text CHECK (ending_how IN ('customer', 'staff', 'page')),
    -- Of an extra: the hosting with which it ends.
    ADD COLUMN ends_with uuid REFERENCES subscriptions ON DELETE SET NULL,
    -- What the staff said: the project goes on without a product, and what was paid for the
    -- time after the end stays with the host.
    ADD COLUMN keep_project boolean NOT NULL DEFAULT false,
    ADD COLUMN keep_money boolean NOT NULL DEFAULT false,
    ADD CHECK ((ends_on IS NULL) = (ending_at IS NULL)),
    ADD CHECK ((ends_on IS NULL) = (ending_how IS NULL));
CREATE INDEX subscriptions_ending ON subscriptions (ends_on) WHERE ended_at IS NULL AND ends_on IS NOT NULL;

ALTER TABLE hosting_accounts
    -- The product with which it was suspended. NULL once it belongs to another one, or goes on.
    ADD COLUMN ended_with uuid REFERENCES subscriptions ON DELETE SET NULL;

-- +goose Down
ALTER TABLE hosting_accounts DROP COLUMN ended_with;
DROP INDEX subscriptions_ending;
ALTER TABLE subscriptions DROP COLUMN keep_money, DROP COLUMN keep_project, DROP COLUMN ends_with, DROP COLUMN ending_how, DROP COLUMN ending_by, DROP COLUMN ending_at, DROP COLUMN ends_on;
ALTER TABLE billing_settings DROP COLUMN leave_early;
