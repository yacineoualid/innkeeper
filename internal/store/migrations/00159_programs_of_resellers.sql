-- SPDX-License-Identifier: AGPL-3.0-only
-- Programs and webhooks of resellers, for what they look after here (ADR-0069, decision 21).

-- +goose Up
-- It does with the customers of a reseller what the reseller's owners do. customer_id is the reseller then. Without
-- this, a program of the same one is for what they have themselves.
-- stopped_by_reseller says that whoever stopped a customer's program from outside was their reseller, who can let
-- it go on as well.
ALTER TABLE programs ADD COLUMN of_reseller boolean NOT NULL DEFAULT false, ADD COLUMN stopped_by_reseller boolean NOT NULL DEFAULT false,
    ADD CONSTRAINT programs_of_reseller CHECK (NOT of_reseller OR customer_id IS NOT NULL AND project_id IS NULL);

-- Who works for a reseller, and as what: their people, and their programs, which are asked what is ticked besides.
CREATE VIEW people_of_resellers AS
    SELECT m.user_id, m.organization_id AS reseller_id, m.role FROM memberships m
    UNION ALL
    SELECT p.id, p.customer_id, 'owner' FROM programs p WHERE p.of_reseller;

-- Whose webhook it is: NULL for the host.
ALTER TABLE hooks ADD COLUMN reseller_id uuid REFERENCES organizations ON DELETE CASCADE;
DROP INDEX hooks_name;
CREATE UNIQUE INDEX hooks_name ON hooks (coalesce(reseller_id, '00000000-0000-0000-0000-000000000000'), lower(name));

-- The reseller who hears of it: whose sale it was, or else who looked after the customer then.
ALTER TABLE happenings ADD COLUMN reseller_id uuid;
CREATE INDEX happenings_reseller ON happenings (reseller_id, n) WHERE reseller_id IS NOT NULL;
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION happened(kind text, subject uuid, customer uuid, project uuid) RETURNS void LANGUAGE sql AS $$
    INSERT INTO happenings (kind, subject_id, customer_id, project_id, seller_id, reseller_id)
    SELECT kind, subject, w.customer, project, s.seller, CASE WHEN s.seller IS NULL THEN (SELECT o.reseller_id FROM organizations o WHERE o.id = w.customer)
        ELSE (SELECT f.reseller_id FROM sellers f WHERE f.id = s.seller) END
    FROM (SELECT coalesce(customer, (SELECT a.customer_id FROM hosting_accounts a WHERE a.id = project)) AS customer) w,
        (SELECT CASE split_part(kind, '.', 1)
            WHEN 'order' THEN (SELECT o.seller_id FROM orders o WHERE o.id = subject)
            WHEN 'subscription' THEN (SELECT p.seller_id FROM subscriptions s JOIN products p ON p.id = s.product_id WHERE s.id = subject)
            WHEN 'bill' THEN (SELECT i.seller_id FROM invoices i WHERE i.id = subject)
            WHEN 'credit_note' THEN (SELECT i.seller_id FROM invoices i WHERE i.id = subject)
            WHEN 'payment' THEN (SELECT m.seller_id FROM ledger_movements m WHERE m.id = subject)
            WHEN 'refund' THEN (SELECT m.seller_id FROM ledger_movements m WHERE m.id = subject)
            END AS seller) s;
$$;

CREATE OR REPLACE FUNCTION customers_happen() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'INSERT' THEN
        PERFORM happened('customer.created', NEW.id, NEW.id, NULL);
    ELSIF TG_OP = 'DELETE' THEN
        -- Nobody can look up any more whose they were.
        INSERT INTO happenings (kind, subject_id, customer_id, reseller_id) VALUES ('customer.removed', OLD.id, OLD.id, OLD.reseller_id);
    ELSIF NEW.name <> OLD.name THEN
        PERFORM happened('customer.changed', NEW.id, NEW.id, NULL);
    END IF;
    RETURN NULL;
END;
$$;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION customers_happen() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'INSERT' THEN
        PERFORM happened('customer.created', NEW.id, NEW.id, NULL);
    ELSIF TG_OP = 'DELETE' THEN
        PERFORM happened('customer.removed', OLD.id, OLD.id, NULL);
    ELSIF NEW.name <> OLD.name THEN
        PERFORM happened('customer.changed', NEW.id, NEW.id, NULL);
    END IF;
    RETURN NULL;
END;
$$;

CREATE OR REPLACE FUNCTION happened(kind text, subject uuid, customer uuid, project uuid) RETURNS void LANGUAGE sql AS $$
    INSERT INTO happenings (kind, subject_id, customer_id, project_id, seller_id)
    VALUES (kind, subject, coalesce(customer, (SELECT a.customer_id FROM hosting_accounts a WHERE a.id = project)), project,
        CASE split_part(kind, '.', 1)
        WHEN 'order' THEN (SELECT o.seller_id FROM orders o WHERE o.id = subject)
        WHEN 'subscription' THEN (SELECT p.seller_id FROM subscriptions s JOIN products p ON p.id = s.product_id WHERE s.id = subject)
        WHEN 'bill' THEN (SELECT i.seller_id FROM invoices i WHERE i.id = subject)
        WHEN 'credit_note' THEN (SELECT i.seller_id FROM invoices i WHERE i.id = subject)
        WHEN 'payment' THEN (SELECT m.seller_id FROM ledger_movements m WHERE m.id = subject)
        WHEN 'refund' THEN (SELECT m.seller_id FROM ledger_movements m WHERE m.id = subject)
        END);
$$;
-- +goose StatementEnd
ALTER TABLE happenings DROP COLUMN reseller_id;
DELETE FROM hooks WHERE reseller_id IS NOT NULL;
DROP INDEX hooks_name;
ALTER TABLE hooks DROP COLUMN reseller_id;
CREATE UNIQUE INDEX hooks_name ON hooks (lower(name));
DROP VIEW people_of_resellers;
UPDATE users SET disabled_at = now() WHERE id IN (SELECT id FROM programs WHERE of_reseller) AND disabled_at IS NULL;
ALTER TABLE programs DROP COLUMN of_reseller, DROP COLUMN stopped_by_reseller;
