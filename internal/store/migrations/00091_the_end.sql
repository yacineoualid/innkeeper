-- SPDX-License-Identifier: AGPL-3.0-only
-- What is not paid for ends, and projects whose product has ended are removed (ADR-0050).

-- +goose Up
ALTER TABLE billing_settings
    -- How many days after its projects were suspended the products on a late bill end. 0 for
    -- never.
    ADD COLUMN end_after integer NOT NULL DEFAULT 45 CHECK (end_after = 0 OR end_after BETWEEN 14 AND 365),
    -- How many days after its product has ended a project is removed, and from which day on.
    -- What had ended before counts from it. NULL for not at all.
    ADD COLUMN remove_after integer NOT NULL DEFAULT 30 CHECK (remove_after BETWEEN 7 AND 365),
    ADD COLUMN remove_from date;

ALTER TABLE late_bills
    -- When the letter went out that says when it ends.
    ADD COLUMN end_said_on date,
    -- The products that it is for have ended, as nobody paid it.
    ADD COLUMN ended_on date;

-- What is to become of projects whose product has ended.
CREATE TABLE ended_projects (
    account_id uuid PRIMARY KEY REFERENCES hosting_accounts ON DELETE CASCADE,
    -- The staff keep it until the end of this day at least.
    keep_until date,
    keep_by uuid REFERENCES users ON DELETE SET NULL,
    -- When its owners were written to that it is removed, and when Innkeeper asked for that.
    said_on date,
    asked_on date
);

ALTER TABLE invoice_emails DROP CONSTRAINT invoice_emails_letter_check;
ALTER TABLE invoice_emails ADD CONSTRAINT invoice_emails_letter_check CHECK (letter IN ('', 'first', 'second', 'last', 'suspended', 'goes_on', 'ends'));

ALTER TABLE backups DROP CONSTRAINT backups_kind_check;
ALTER TABLE backups ADD CONSTRAINT backups_kind_check CHECK (kind IN ('nightly', 'manual', 'before_restore', 'last', 'suspended'));

-- +goose Down
UPDATE backups SET kind = 'manual' WHERE kind = 'suspended';
ALTER TABLE backups DROP CONSTRAINT backups_kind_check;
ALTER TABLE backups ADD CONSTRAINT backups_kind_check CHECK (kind IN ('nightly', 'manual', 'before_restore', 'last'));
DELETE FROM invoice_emails WHERE letter = 'ends';
ALTER TABLE invoice_emails DROP CONSTRAINT invoice_emails_letter_check;
ALTER TABLE invoice_emails ADD CONSTRAINT invoice_emails_letter_check CHECK (letter IN ('', 'first', 'second', 'last', 'suspended', 'goes_on'));
DROP TABLE ended_projects;
ALTER TABLE late_bills DROP COLUMN ended_on, DROP COLUMN end_said_on;
ALTER TABLE billing_settings DROP COLUMN remove_from, DROP COLUMN remove_after, DROP COLUMN end_after;
