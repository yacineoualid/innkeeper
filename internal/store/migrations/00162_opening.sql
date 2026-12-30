-- SPDX-License-Identifier: AGPL-3.0-only
-- What was open when a customer came from another billing program (ADR-0071), and copies of bills.

-- +goose Up
-- An opening is what was still to be paid of a bill that another program wrote. It has the number of that bill, which
-- is none of ours: so two of them may have the same one, such as after a move that was taken back.
ALTER TABLE invoices DROP CONSTRAINT invoices_kind_check;
ALTER TABLE invoices ADD CONSTRAINT invoices_kind_check CHECK (kind IN ('invoice', 'credit_note', 'opening'));
DROP INDEX invoices_number;
CREATE UNIQUE INDEX invoices_number ON invoices (seller_id, number) WHERE number IS NOT NULL AND kind <> 'opening';
CREATE INDEX invoices_opening ON invoices (seller_id, number) WHERE kind = 'opening';

-- Its other side is an account of its own: it is neither income nor tax.
ALTER TABLE ledger_entries DROP CONSTRAINT ledger_entries_account_check;
ALTER TABLE ledger_entries ADD CONSTRAINT ledger_entries_account_check
    CHECK (account IN ('receivable', 'credit', 'income', 'tax', 'bank', 'cash', 'gateway', 'fees', 'exchange', 'elsewhere', 'written_off', 'opening'));
ALTER TABLE ledger_movements DROP CONSTRAINT ledger_movements_kind_check;
ALTER TABLE ledger_movements ADD CONSTRAINT ledger_movements_kind_check
    CHECK (kind IN ('issued', 'credited', 'received', 'applied', 'refunded', 'written_off', 'taken_back', 'settled', 'opening'));

-- Programs hear of bills that are written here, and of what is paid. An opening is neither.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION invoices_happen() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.kind <> 'opening' AND (TG_OP = 'INSERT' OR OLD.number IS NULL) THEN
        PERFORM happened(CASE NEW.kind WHEN 'invoice' THEN 'bill.issued' ELSE 'credit_note.issued' END, NEW.id, NEW.customer_id, NULL);
    END IF;
    RETURN NULL;
END;
$$;
CREATE OR REPLACE FUNCTION debts_happen() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    owed bigint := (SELECT sum(amount) FROM ledger_entries WHERE invoice_id = NEW.invoice_id);
BEGIN
    IF EXISTS (SELECT 1 FROM ledger_movements m WHERE m.id = NEW.movement_id AND m.kind = 'opening') THEN
        RETURN NULL;
    END IF;
    IF owed = 0 AND NEW.amount < 0 THEN
        PERFORM happened('bill.settled', NEW.invoice_id, NEW.customer_id, NULL);
    ELSIF owed = NEW.amount AND NEW.amount > 0 AND EXISTS (SELECT 1 FROM ledger_entries WHERE invoice_id = NEW.invoice_id AND id < NEW.id) THEN
        PERFORM happened('bill.reopened', NEW.invoice_id, NEW.customer_id, NULL);
    END IF;
    RETURN NULL;
END;
$$;
-- +goose StatementEnd

-- Who else gets a customer's bills, besides the address in their billing details.
ALTER TABLE buyers ADD COLUMN copies text[] NOT NULL DEFAULT '{}' CHECK (cardinality(copies) <= 5);

-- +goose Down
ALTER TABLE buyers DROP COLUMN copies;
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION debts_happen() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    owed bigint := (SELECT sum(amount) FROM ledger_entries WHERE invoice_id = NEW.invoice_id);
BEGIN
    IF owed = 0 AND NEW.amount < 0 THEN
        PERFORM happened('bill.settled', NEW.invoice_id, NEW.customer_id, NULL);
    ELSIF owed = NEW.amount AND NEW.amount > 0 AND EXISTS (SELECT 1 FROM ledger_entries WHERE invoice_id = NEW.invoice_id AND id < NEW.id) THEN
        PERFORM happened('bill.reopened', NEW.invoice_id, NEW.customer_id, NULL);
    END IF;
    RETURN NULL;
END;
$$;
CREATE OR REPLACE FUNCTION invoices_happen() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'INSERT' OR OLD.number IS NULL THEN
        PERFORM happened(CASE NEW.kind WHEN 'invoice' THEN 'bill.issued' ELSE 'credit_note.issued' END, NEW.id, NEW.customer_id, NULL);
    END IF;
    RETURN NULL;
END;
$$;
-- +goose StatementEnd
-- Refused if there are openings, as the books cannot lose them.
ALTER TABLE ledger_movements DROP CONSTRAINT ledger_movements_kind_check;
ALTER TABLE ledger_movements ADD CONSTRAINT ledger_movements_kind_check
    CHECK (kind IN ('issued', 'credited', 'received', 'applied', 'refunded', 'written_off', 'taken_back', 'settled'));
ALTER TABLE ledger_entries DROP CONSTRAINT ledger_entries_account_check;
ALTER TABLE ledger_entries ADD CONSTRAINT ledger_entries_account_check
    CHECK (account IN ('receivable', 'credit', 'income', 'tax', 'bank', 'cash', 'gateway', 'fees', 'exchange', 'elsewhere', 'written_off'));
DROP INDEX invoices_opening;
DROP INDEX invoices_number;
CREATE UNIQUE INDEX invoices_number ON invoices (seller_id, number) WHERE number IS NOT NULL;
ALTER TABLE invoices DROP CONSTRAINT invoices_kind_check;
ALTER TABLE invoices ADD CONSTRAINT invoices_kind_check CHECK (kind IN ('invoice', 'credit_note'));
