-- SPDX-License-Identifier: AGPL-3.0-only
-- When somebody does not pay (ADR-0050): letters, more time, and trying again.

-- +goose Up
ALTER TABLE billing_settings
    -- Customers are written to about bills that are late. What was due before that day counts
    -- from it. NULL for not at all.
    ADD COLUMN late_from date,
    -- How many days after a bill was due the first letter goes out.
    ADD COLUMN first_letter integer NOT NULL DEFAULT 3 CHECK (first_letter BETWEEN 1 AND 60);

-- What was done about a bill that is late. It stays when the bill is paid: if the bank takes
-- the money back, it goes on from there.
CREATE TABLE late_bills (
    invoice_id uuid PRIMARY KEY REFERENCES invoices ON DELETE CASCADE,
    -- The days on which the letters went out, where the seller is.
    first_on date,
    second_on date,
    last_on date,
    -- The last day on which the customer was written to about it, or was to be.
    told_on date,
    -- The staff gave more time, until the end of this day.
    more_until date,
    more_why text NOT NULL DEFAULT '',
    more_by uuid REFERENCES users ON DELETE SET NULL,
    -- Why nobody could be written to, for people.
    problem text NOT NULL DEFAULT '',
    -- When the staff heard that nothing more happens by itself.
    gave_up_at timestamptz,
    CHECK (second_on IS NULL OR first_on IS NOT NULL),
    CHECK (last_on IS NULL OR second_on IS NOT NULL)
);

-- Customers to whom nothing happens.
CREATE TABLE left_out (
    customer_id uuid PRIMARY KEY REFERENCES organizations ON DELETE CASCADE,
    why text NOT NULL,
    at timestamptz NOT NULL,
    by uuid REFERENCES users ON DELETE SET NULL
);

ALTER TABLE invoice_emails
    -- Empty for the one that brings the bill, and otherwise which letter about a late one.
    ADD COLUMN letter text NOT NULL DEFAULT '' CHECK (letter IN ('', 'first', 'second', 'last'));

ALTER TABLE payment_attempts
    -- What came of it when Innkeeper took money by itself, for good: whatever becomes of the
    -- attempt later. A refusal is what helps, and the rest a state.
    ADD COLUMN taken_result text NOT NULL DEFAULT '' CHECK (taken_result IN ('', 'again', 'another', 'see', 'asked', 'moving', 'paid', 'cancelled', 'odd'));
UPDATE payment_attempts SET taken_result = CASE WHEN refusal_next <> '' THEN refusal_next ELSE state END
WHERE by_itself AND taken_at IS NOT NULL AND (refusal_next <> '' OR state NOT IN ('new', 'open'));
CREATE INDEX payment_attempts_way ON payment_attempts (invoice_id, way_id) WHERE way_id IS NOT NULL;

ALTER TABLE gateway_disputes
    -- When it was over: a bill counts as late from then on, if the host lost.
    ADD COLUMN closed_at timestamptz;
UPDATE gateway_disputes SET closed_at = updated_at WHERE state IN ('won', 'lost');

ALTER TABLE keep_links
    -- The bills that were late already, and that the words named which they agreed to. These are
    -- taken at once, too, and no others.
    ADD COLUMN late_bills uuid[] NOT NULL DEFAULT '{}';

-- +goose Down
ALTER TABLE keep_links DROP COLUMN late_bills;
ALTER TABLE gateway_disputes DROP COLUMN closed_at;
DROP INDEX payment_attempts_way;
ALTER TABLE payment_attempts DROP COLUMN taken_result;
ALTER TABLE invoice_emails DROP COLUMN letter;
DROP TABLE left_out;
DROP TABLE late_bills;
ALTER TABLE billing_settings DROP COLUMN first_letter, DROP COLUMN late_from;
