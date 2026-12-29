-- SPDX-License-Identifier: AGPL-3.0-only
-- Resellers (ADR-0068): customers who have customers.

-- +goose Up
CREATE TABLE resellers (
    -- The customer that is one.
    organization_id uuid PRIMARY KEY REFERENCES organizations ON DELETE CASCADE,
    since timestamptz NOT NULL
);

-- Who looks after a customer. NULL for the host. A reseller stays one as long as somebody is theirs.
ALTER TABLE organizations ADD COLUMN reseller_id uuid REFERENCES resellers;
ALTER TABLE organizations ADD CONSTRAINT organizations_reseller_kind CHECK (reseller_id IS NULL OR kind = 'customer');
CREATE INDEX organizations_reseller ON organizations (reseller_id) WHERE reseller_id IS NOT NULL;

-- A name is taken among those whom one looks after. That it is taken at somebody else says who is a
-- customer there.
DROP INDEX organizations_customer_name;
CREATE UNIQUE INDEX organizations_customer_name ON organizations (coalesce(reseller_id, '00000000-0000-0000-0000-000000000000'), lower(name)) WHERE kind = 'customer';

-- There is one level: whoever has a reseller is none. Both sides lock the customer, so that they
-- cannot become both at the same moment.
-- +goose StatementBegin
CREATE FUNCTION one_level_of_resellers() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_TABLE_NAME = 'resellers' THEN
        PERFORM 1 FROM organizations o WHERE o.id = NEW.organization_id AND o.kind = 'customer' AND o.reseller_id IS NULL FOR UPDATE;
        IF NOT FOUND THEN
            RAISE EXCEPTION 'only a customer of the host can be a reseller';
        END IF;
    ELSIF NEW.reseller_id IS NOT NULL AND EXISTS (SELECT 1 FROM resellers r WHERE r.organization_id = NEW.id) THEN
        RAISE EXCEPTION 'a reseller cannot have a reseller';
    END IF;
    RETURN NEW;
END
$$;
-- +goose StatementEnd
CREATE TRIGGER resellers_one_level BEFORE INSERT OR UPDATE ON resellers FOR EACH ROW EXECUTE FUNCTION one_level_of_resellers();
CREATE TRIGGER organizations_one_level BEFORE INSERT OR UPDATE OF reseller_id ON organizations FOR EACH ROW EXECUTE FUNCTION one_level_of_resellers();

-- +goose Down
DROP TRIGGER organizations_one_level ON organizations;
DROP TRIGGER resellers_one_level ON resellers;
DROP FUNCTION one_level_of_resellers;
DROP INDEX organizations_customer_name;
CREATE UNIQUE INDEX organizations_customer_name ON organizations (lower(name)) WHERE kind = 'customer';
ALTER TABLE organizations DROP COLUMN reseller_id;
DROP TABLE resellers;
