-- SPDX-License-Identifier: AGPL-3.0-only
-- Projects that were not paid for are suspended, and go on with the payment (ADR-0050).

-- +goose Up
-- Why a project is suspended: one row for each kind of reason. hosting_accounts has the first
-- of them, and when the first one came.
CREATE TABLE suspensions (
    account_id uuid NOT NULL REFERENCES hosting_accounts ON DELETE CASCADE,
    -- staff: the staff wrote why. unpaid: a bill is not paid. ended: its product has ended.
    kind text NOT NULL CHECK (kind IN ('staff', 'unpaid', 'ended')),
    at timestamptz NOT NULL,
    by uuid REFERENCES users ON DELETE SET NULL,
    -- For the project's people to read.
    reason text NOT NULL CHECK (reason <> ''),
    PRIMARY KEY (account_id, kind)
);
CREATE INDEX suspensions_unpaid ON suspensions (account_id) WHERE kind = 'unpaid';
INSERT INTO suspensions (account_id, kind, at, by, reason)
SELECT id, CASE WHEN ended_with IS NULL THEN 'staff' ELSE 'ended' END, suspended_at, suspended_by, suspended_for FROM hosting_accounts WHERE suspended_at IS NOT NULL;

ALTER TABLE billing_settings
    -- How many days after the first letter the projects are suspended for which nobody paid.
    -- 0 for never.
    ADD COLUMN suspend_after integer NOT NULL DEFAULT 14 CHECK (suspend_after = 0 OR suspend_after BETWEEN 7 AND 90),
    -- Until which day the books know the transfers that came to the bank.
    ADD COLUMN transfers_to date,
    -- When the staff heard last that nobody is suspended because the books are old, and of what
    -- comes in the next seven days.
    ADD COLUMN old_books_told_on date,
    ADD COLUMN week_told_on date;

-- From which sum on projects are suspended, by currency.
CREATE TABLE late_sums (
    seller_id uuid NOT NULL REFERENCES sellers ON DELETE CASCADE,
    currency text NOT NULL CHECK (currency ~ '^[A-Z]{3}$'),
    least bigint NOT NULL CHECK (least >= 0),
    PRIMARY KEY (seller_id, currency)
);

ALTER TABLE late_bills
    -- The second letter is left out if the last one comes too soon after it.
    DROP CONSTRAINT late_bills_check1,
    -- The day that the letters say, and when the first one that says it went out.
    ADD COLUMN suspend_on date,
    ADD COLUMN said_on date,
    -- Its projects are suspended for it.
    ADD COLUMN suspended_on date;
CREATE INDEX late_bills_suspended ON late_bills (invoice_id) WHERE suspended_on IS NOT NULL;

-- The projects that are, or were, suspended for a bill.
CREATE TABLE late_projects (
    invoice_id uuid NOT NULL REFERENCES late_bills ON DELETE CASCADE,
    account_id uuid NOT NULL REFERENCES hosting_accounts ON DELETE CASCADE,
    PRIMARY KEY (invoice_id, account_id)
);
CREATE INDEX late_projects_account ON late_projects (account_id);

ALTER TABLE invoice_emails DROP CONSTRAINT invoice_emails_letter_check;
ALTER TABLE invoice_emails ADD CONSTRAINT invoice_emails_letter_check CHECK (letter IN ('', 'first', 'second', 'last', 'suspended', 'goes_on'));

-- +goose Down
DELETE FROM invoice_emails WHERE letter IN ('suspended', 'goes_on');
ALTER TABLE invoice_emails DROP CONSTRAINT invoice_emails_letter_check;
ALTER TABLE invoice_emails ADD CONSTRAINT invoice_emails_letter_check CHECK (letter IN ('', 'first', 'second', 'last'));
DROP TABLE late_projects;
ALTER TABLE late_bills DROP COLUMN suspended_on, DROP COLUMN said_on, DROP COLUMN suspend_on;
UPDATE late_bills SET second_on = last_on WHERE second_on IS NULL AND last_on IS NOT NULL;
ALTER TABLE late_bills ADD CONSTRAINT late_bills_check1 CHECK (last_on IS NULL OR second_on IS NOT NULL);
DROP TABLE late_sums;
ALTER TABLE billing_settings DROP COLUMN week_told_on, DROP COLUMN old_books_told_on, DROP COLUMN transfers_to, DROP COLUMN suspend_after;
DROP TABLE suspensions;
