-- SPDX-License-Identifier: AGPL-3.0-only
-- Resellers who sell here as a firm of their own (ADR-0069, decisions 13 to 20).

-- +goose Up
-- They may sell to their customers here, under their own name.
ALTER TABLE reseller_plans ADD COLUMN sells boolean NOT NULL DEFAULT false, ADD CONSTRAINT reseller_plans_sells CHECK (own_brand OR NOT sells);

-- Whose firm it is: NULL for the host's. It is a customer of the host's, and stays theirs once that one is no
-- reseller any more: the law wants its books kept.
ALTER TABLE sellers ADD COLUMN reseller_id uuid UNIQUE REFERENCES organizations;

-- +goose StatementBegin
-- At the brand of a reseller, only that one sells. Until they do, it has the first firm of the host, which sells
-- nothing there.
CREATE FUNCTION brand_of_its_seller() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    of uuid := (SELECT s.reseller_id FROM sellers s WHERE s.id = NEW.seller_id);
BEGIN
    IF of IS NOT NULL AND of IS DISTINCT FROM NEW.reseller_id THEN
        RAISE EXCEPTION 'the firm of a reseller sells at the brand of that one alone';
    END IF;
    RETURN NEW;
END $$;
-- +goose StatementEnd
CREATE TRIGGER brand_of_its_seller BEFORE INSERT OR UPDATE OF seller_id, reseller_id ON brands FOR EACH ROW EXECUTE FUNCTION brand_of_its_seller();

-- Whose sales an entry is about, if it is about some: the host does not read what resellers sell. It is not in the
-- hash, as it says nothing that the entry does not.
ALTER TABLE audit_events ADD COLUMN seller_id uuid;

-- The same for what programs hear of.
ALTER TABLE happenings ADD COLUMN seller_id uuid;
-- +goose StatementBegin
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

-- +goose Down
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION happened(kind text, subject uuid, customer uuid, project uuid) RETURNS void LANGUAGE sql AS $$
    INSERT INTO happenings (kind, subject_id, customer_id, project_id)
    VALUES (kind, subject, coalesce(customer, (SELECT a.customer_id FROM hosting_accounts a WHERE a.id = project)), project);
$$;
-- +goose StatementEnd
ALTER TABLE happenings DROP COLUMN seller_id;
ALTER TABLE audit_events DROP COLUMN seller_id;
DROP TRIGGER brand_of_its_seller ON brands;
DROP FUNCTION brand_of_its_seller;
ALTER TABLE sellers DROP COLUMN reseller_id;
ALTER TABLE reseller_plans DROP CONSTRAINT reseller_plans_sells, DROP COLUMN sells;
