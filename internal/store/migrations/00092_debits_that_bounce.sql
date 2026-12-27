-- SPDX-License-Identifier: AGPL-3.0-only
-- Direct debits for a bill that were on their way, and that the bank did not pay (ADR-0050).

-- +goose Up
ALTER TABLE late_bills
    -- How many. A project goes on while a debit is on its way, and not again and again.
    ADD COLUMN bounced integer NOT NULL DEFAULT 0;

-- +goose Down
ALTER TABLE late_bills DROP COLUMN bounced;
