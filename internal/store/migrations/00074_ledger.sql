-- SPDX-License-Identifier: AGPL-3.0-only
-- Invoices, and the ledger with every movement of money (ADR-0047).

-- +goose Up
-- A row of numbers, one after the other without a gap: that of invoices, and that of credit
-- notes, for each seller.
CREATE TABLE invoice_series (
    seller_id uuid NOT NULL REFERENCES sellers,
    kind text NOT NULL CHECK (kind IN ('invoice', 'credit_note')),
    -- Before the number, such as "INV-". {year} is the year of the invoice, with which the
    -- numbers begin at one again.
    prefix text NOT NULL,
    digits integer NOT NULL CHECK (digits BETWEEN 1 AND 10),
    -- The number that comes next, and the year it is for; 0 if the prefix has no year.
    next bigint NOT NULL CHECK (next > 0),
    year integer NOT NULL DEFAULT 0,
    updated_at timestamptz NOT NULL,
    PRIMARY KEY (seller_id, kind)
);

-- What holds for all invoices of a seller.
CREATE TABLE billing_settings (
    seller_id uuid PRIMARY KEY REFERENCES sellers,
    due_days integer NOT NULL CHECK (due_days BETWEEN 0 AND 180),
    footer text NOT NULL,
    updated_at timestamptz NOT NULL
);

CREATE TABLE invoices (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    seller_id uuid NOT NULL REFERENCES sellers,
    -- NULL once the customer is gone: what the invoice says of them stays.
    customer_id uuid REFERENCES organizations ON DELETE SET NULL,
    kind text NOT NULL CHECK (kind IN ('invoice', 'credit_note')),
    -- Of a credit note: the invoice that it takes back, or a part of it.
    corrects_id uuid REFERENCES invoices,
    -- NULL for a draft. An invoice gets its number when it is issued, and never changes
    -- from then on.
    number text,
    issued_at timestamptz,
    due_at timestamptz,
    currency text NOT NULL CHECK (currency ~ '^[A-Z]{3}$'),
    -- Always above or at zero, also in a credit note.
    net bigint NOT NULL CHECK (net >= 0),
    tax bigint NOT NULL CHECK (tax >= 0),
    gross bigint NOT NULL CHECK (gross = net + tax),
    -- The language that the customer reads.
    language text NOT NULL,
    -- For the bank transfer (ISO 11649).
    reference text NOT NULL DEFAULT '',
    note text NOT NULL DEFAULT '',
    -- All that it says of who sells and who buys, as it was then (innkeeper.billing.v1.Parties).
    parties jsonb NOT NULL DEFAULT '{}',
    -- Of the buyer, for what the tax offices want to know: where they were, and whether they
    -- were a firm.
    buyer_country text NOT NULL DEFAULT '',
    buyer_firm boolean NOT NULL DEFAULT false,
    created_at timestamptz NOT NULL,
    created_by uuid REFERENCES users ON DELETE SET NULL,
    updated_at timestamptz NOT NULL,
    CHECK ((number IS NULL) = (issued_at IS NULL)),
    CHECK ((kind = 'credit_note') = (corrects_id IS NOT NULL))
);
CREATE UNIQUE INDEX invoices_number ON invoices (seller_id, number) WHERE number IS NOT NULL;
CREATE INDEX invoices_customer ON invoices (customer_id, created_at);
CREATE INDEX invoices_corrects ON invoices (corrects_id) WHERE corrects_id IS NOT NULL;
CREATE INDEX invoices_issued ON invoices (issued_at) WHERE issued_at IS NOT NULL;

CREATE TABLE invoice_lines (
    invoice_id uuid NOT NULL REFERENCES invoices ON DELETE CASCADE,
    position integer NOT NULL CHECK (position > 0),
    description text NOT NULL,
    quantity integer NOT NULL CHECK (quantity > 0),
    -- What one costs, with the tax in it or not, as the price says.
    price bigint NOT NULL CHECK (price >= 0),
    tax_included boolean NOT NULL,
    -- People did it, and not a program.
    by_hand boolean NOT NULL,
    -- The line without its tax. All lines are the net of the invoice.
    net bigint NOT NULL CHECK (net >= 0),
    -- Which of the invoice's taxes it has.
    tax_position integer NOT NULL CHECK (tax_position > 0),
    -- The days that it is for; NULL for what is done at once.
    period_from date,
    period_to date,
    subscription_id uuid REFERENCES subscriptions ON DELETE SET NULL,
    -- Of a credit note: which line of the invoice it takes back, or a part of it.
    credits_line integer,
    PRIMARY KEY (invoice_id, position),
    CHECK ((period_from IS NULL) = (period_to IS NULL) AND period_from <= period_to)
);
CREATE INDEX invoice_lines_subscription ON invoice_lines (subscription_id) WHERE subscription_id IS NOT NULL;

-- How much of an invoice is taxed in which way (internal/tax).
CREATE TABLE invoice_taxes (
    invoice_id uuid NOT NULL REFERENCES invoices ON DELETE CASCADE,
    position integer NOT NULL CHECK (position > 0),
    kind text NOT NULL,
    -- Whose tax it is; empty for none.
    country text NOT NULL,
    name text NOT NULL,
    rate integer NOT NULL CHECK (rate BETWEEN 0 AND 10000),
    net bigint NOT NULL CHECK (net >= 0),
    tax bigint NOT NULL CHECK (tax >= 0),
    PRIMARY KEY (invoice_id, position)
);

-- An invoice that was issued never changes, nor do its lines: a credit note takes it back.
-- Only the customer and whoever wrote it can go.
-- +goose StatementBegin
CREATE FUNCTION invoices_stay() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF OLD.number IS NULL THEN
        IF TG_OP = 'DELETE' THEN
            RETURN OLD;
        END IF;
        RETURN NEW;
    END IF;
    IF TG_OP = 'UPDATE' AND (NEW.customer_id IS NULL OR NEW.customer_id = OLD.customer_id) AND (NEW.created_by IS NULL OR NEW.created_by = OLD.created_by)
        AND (to_jsonb(NEW) - 'customer_id' - 'created_by') = (to_jsonb(OLD) - 'customer_id' - 'created_by') THEN
        RETURN NEW;
    END IF;
    RAISE EXCEPTION 'an invoice that was issued never changes: a credit note takes it back';
END;
$$;
CREATE FUNCTION invoice_parts_stay() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    whole uuid := CASE WHEN TG_OP = 'DELETE' THEN OLD.invoice_id ELSE NEW.invoice_id END;
BEGIN
    IF TG_OP = 'UPDATE' AND TG_TABLE_NAME = 'invoice_lines' AND to_jsonb(NEW)->'subscription_id' = 'null'
        AND (to_jsonb(NEW) - 'subscription_id') = (to_jsonb(OLD) - 'subscription_id') THEN
        RETURN NEW; -- the subscription is gone
    END IF;
    IF EXISTS (SELECT 1 FROM invoices WHERE id = whole AND number IS NOT NULL) THEN
        RAISE EXCEPTION 'an invoice that was issued never changes: a credit note takes it back';
    END IF;
    IF TG_OP = 'DELETE' THEN
        RETURN OLD;
    END IF;
    RETURN NEW;
END;
$$;
-- +goose StatementEnd
CREATE TRIGGER invoices_no_change BEFORE UPDATE OR DELETE ON invoices FOR EACH ROW EXECUTE FUNCTION invoices_stay();
CREATE TRIGGER invoice_lines_no_change BEFORE INSERT OR UPDATE OR DELETE ON invoice_lines FOR EACH ROW EXECUTE FUNCTION invoice_parts_stay();
CREATE TRIGGER invoice_taxes_no_change BEFORE INSERT OR UPDATE OR DELETE ON invoice_taxes FOR EACH ROW EXECUTE FUNCTION invoice_parts_stay();

-- The ledger: every movement of money, with two sides or more that are zero together.
CREATE TABLE ledger_movements (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    -- What it is about, such as "issue:" and the invoice's ID. Nothing moves twice.
    key text NOT NULL UNIQUE,
    kind text NOT NULL CHECK (kind IN ('issued', 'credited', 'received', 'applied', 'refunded', 'written_off', 'taken_back')),
    customer_id uuid REFERENCES organizations ON DELETE SET NULL,
    -- When it happened, such as the day on which the bank had the money, and when it was
    -- written down.
    happened_at timestamptz NOT NULL,
    created_at timestamptz NOT NULL,
    created_by uuid REFERENCES users ON DELETE SET NULL,
    note text NOT NULL DEFAULT '',
    -- What it takes back. Nothing is taken back twice.
    undoes_id uuid UNIQUE REFERENCES ledger_movements
);
CREATE INDEX ledger_movements_customer ON ledger_movements (customer_id, happened_at);
CREATE INDEX ledger_movements_happened ON ledger_movements (happened_at);

CREATE TABLE ledger_entries (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    movement_id uuid NOT NULL REFERENCES ledger_movements,
    account text NOT NULL CHECK (account IN ('receivable', 'credit', 'income', 'tax', 'bank', 'cash', 'written_off')),
    customer_id uuid REFERENCES organizations ON DELETE SET NULL,
    -- Of what is owed: for which invoice.
    invoice_id uuid REFERENCES invoices,
    currency text NOT NULL CHECK (currency ~ '^[A-Z]{3}$'),
    -- In the smallest unit. Above zero is a debit, below it a credit.
    amount bigint NOT NULL CHECK (amount <> 0),
    CHECK ((account = 'receivable') = (invoice_id IS NOT NULL))
);
CREATE INDEX ledger_entries_movement ON ledger_entries (movement_id);
CREATE INDEX ledger_entries_invoice ON ledger_entries (invoice_id) WHERE invoice_id IS NOT NULL;
CREATE INDEX ledger_entries_customer ON ledger_entries (customer_id, account);

-- +goose StatementBegin
CREATE FUNCTION ledger_balances() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    movement uuid := CASE WHEN TG_TABLE_NAME = 'ledger_movements' THEN (to_jsonb(NEW)->>'id')::uuid ELSE (to_jsonb(NEW)->>'movement_id')::uuid END;
BEGIN
    IF (SELECT count(*) FROM ledger_entries WHERE movement_id = movement) < 2 THEN
        RAISE EXCEPTION 'a movement of money has two sides at least';
    END IF;
    IF EXISTS (SELECT 1 FROM ledger_entries WHERE movement_id = movement GROUP BY currency HAVING sum(amount) <> 0) THEN
        RAISE EXCEPTION 'the sides of a movement of money are not zero together';
    END IF;
    RETURN NULL;
END;
$$;
CREATE FUNCTION ledger_only_grows() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'UPDATE' THEN
        -- Whoever it was can go, and nothing else changes.
        IF (to_jsonb(NEW) - 'customer_id' - 'created_by') = (to_jsonb(OLD) - 'customer_id' - 'created_by')
            AND (to_jsonb(NEW)->'customer_id' IN ('null', to_jsonb(OLD)->'customer_id'))
            AND (NOT to_jsonb(OLD) ? 'created_by' OR to_jsonb(NEW)->'created_by' IN ('null', to_jsonb(OLD)->'created_by')) THEN
            RETURN NEW;
        END IF;
    END IF;
    RAISE EXCEPTION 'the ledger only grows: another movement takes one back';
END;
$$;
-- Nobody adds to a movement of before.
CREATE FUNCTION ledger_at_once() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM ledger_movements WHERE id = NEW.movement_id AND xmin = pg_current_xact_id()::xid) THEN
        RAISE EXCEPTION 'the ledger only grows: a movement gets all its sides at once';
    END IF;
    RETURN NEW;
END;
$$;
-- +goose StatementEnd
CREATE CONSTRAINT TRIGGER ledger_movements_balance AFTER INSERT ON ledger_movements DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION ledger_balances();
CREATE CONSTRAINT TRIGGER ledger_entries_balance AFTER INSERT ON ledger_entries DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION ledger_balances();
CREATE TRIGGER ledger_entries_at_once BEFORE INSERT ON ledger_entries FOR EACH ROW EXECUTE FUNCTION ledger_at_once();
CREATE TRIGGER ledger_movements_no_change BEFORE UPDATE OR DELETE ON ledger_movements FOR EACH ROW EXECUTE FUNCTION ledger_only_grows();
CREATE TRIGGER ledger_entries_no_change BEFORE UPDATE OR DELETE ON ledger_entries FOR EACH ROW EXECUTE FUNCTION ledger_only_grows();
CREATE TRIGGER ledger_movements_no_truncate BEFORE TRUNCATE ON ledger_movements EXECUTE FUNCTION ledger_only_grows();
CREATE TRIGGER ledger_entries_no_truncate BEFORE TRUNCATE ON ledger_entries EXECUTE FUNCTION ledger_only_grows();

-- +goose Down
DROP TABLE ledger_entries;
DROP TABLE ledger_movements;
DROP FUNCTION ledger_at_once;
DROP FUNCTION ledger_only_grows;
DROP FUNCTION ledger_balances;
DROP TABLE invoice_taxes;
DROP TABLE invoice_lines;
DROP TABLE invoices;
DROP FUNCTION invoice_parts_stay;
DROP FUNCTION invoices_stay;
DROP TABLE billing_settings;
DROP TABLE invoice_series;
