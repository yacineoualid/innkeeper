-- SPDX-License-Identifier: AGPL-3.0-only
-- A name of their own for resellers (ADR-0068, decisions 17 and 18).

-- +goose Up
-- Whose brand it is. NULL for the host's. One that a reseller leaves behind is the host's.
ALTER TABLE brands ADD COLUMN reseller_id uuid REFERENCES resellers ON DELETE SET NULL;
CREATE UNIQUE INDEX brands_reseller ON brands (reseller_id) WHERE reseller_id IS NOT NULL AND removed_at IS NULL;
-- The first one is the installation itself, and the shop is the host's.
ALTER TABLE brands ADD CONSTRAINT brands_reseller_check CHECK (reseller_id IS NULL OR host IS NOT NULL AND NOT shop_open);

-- Nobody but the customers of a reseller knows the host by the reseller's name. It is looked at once all
-- of a transaction is done, as whoever goes to somebody else changes both, one after the other.
-- +goose StatementBegin
CREATE FUNCTION brand_of_whoever_looks_after() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    now_there organizations%ROWTYPE;
    of uuid;
BEGIN
    SELECT * INTO now_there FROM organizations WHERE id = NEW.id;
    of := (SELECT b.reseller_id FROM brands b WHERE b.id = now_there.brand_id);
    IF of IS NOT NULL AND of IS DISTINCT FROM now_there.reseller_id THEN
        RAISE EXCEPTION 'a customer cannot have the brand of somebody else''s reseller';
    END IF;
    RETURN NULL;
END
$$;
-- +goose StatementEnd
CREATE CONSTRAINT TRIGGER organizations_brand_of AFTER INSERT OR UPDATE OF brand_id, reseller_id ON organizations
    DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION brand_of_whoever_looks_after();

-- +goose Down
DROP TRIGGER organizations_brand_of ON organizations;
DROP FUNCTION brand_of_whoever_looks_after;
ALTER TABLE brands DROP CONSTRAINT brands_reseller_check;
DROP INDEX brands_reseller;
ALTER TABLE brands DROP COLUMN reseller_id;
