-- SPDX-License-Identifier: AGPL-3.0-only
-- What resellers may have, and plans of theirs (ADR-0068, decisions 9 to 13).

-- +goose Up
CREATE TABLE reseller_plans (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    name text NOT NULL,
    description text NOT NULL DEFAULT '',
    -- How many customers and projects, and how much disk space all of these have together. NULL is no
    -- limit.
    most_customers integer CHECK (most_customers > 0),
    most_projects integer CHECK (most_projects > 0),
    disk_bytes bigint CHECK (disk_bytes > 0),
    -- Whether they may promise their customers more disk space than that, as long as it is not used.
    promise_more boolean NOT NULL DEFAULT false,
    -- A plan of the host's: no project gets more than that, of anything.
    largest_id uuid NOT NULL REFERENCES plans,
    -- Whether they may have a name of their own.
    own_brand boolean NOT NULL DEFAULT false,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL
);
CREATE UNIQUE INDEX reseller_plans_name ON reseller_plans (lower(name));
CREATE INDEX reseller_plans_largest ON reseller_plans (largest_id);

-- NULL for one who has none yet: then nothing new can be made.
ALTER TABLE resellers ADD COLUMN plan_id uuid REFERENCES reseller_plans;
CREATE INDEX resellers_plan ON resellers (plan_id) WHERE plan_id IS NOT NULL;

-- Whose plan it is. NULL for the host's.
ALTER TABLE plans ADD COLUMN reseller_id uuid REFERENCES resellers ON DELETE CASCADE;
DROP INDEX plans_name;
CREATE UNIQUE INDEX plans_name ON plans (coalesce(reseller_id, '00000000-0000-0000-0000-000000000000'), lower(name));
CREATE INDEX plans_reseller ON plans (reseller_id) WHERE reseller_id IS NOT NULL;

-- A reseller suspends projects of their customers for reasons of their own.
ALTER TABLE suspensions DROP CONSTRAINT suspensions_kind_check;
ALTER TABLE suspensions ADD CONSTRAINT suspensions_kind_check CHECK (kind IN ('staff', 'fraud', 'unpaid', 'ended', 'elsewhere', 'reseller'));

-- A project has a plan of whoever looks after its customer, and of nobody else. So nobody gets the
-- numbers of somebody else's plan, and nobody else changes theirs.
-- +goose StatementBegin
CREATE FUNCTION plan_of_whoever_looks_after() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    of uuid := (SELECT p.reseller_id FROM plans p WHERE p.id = NEW.plan_id);
    after uuid := (SELECT o.reseller_id FROM organizations o WHERE o.id = NEW.customer_id);
BEGIN
    IF NEW.plan_id IS NOT NULL AND of IS DISTINCT FROM after THEN
        RAISE EXCEPTION 'a project or a place cannot have the plan of somebody else';
    END IF;
    RETURN NEW;
END
$$;
CREATE FUNCTION plans_stay_with_whom_they_are() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF OLD.reseller_id IS DISTINCT FROM NEW.reseller_id AND (
        EXISTS (SELECT 1 FROM hosting_accounts a WHERE a.customer_id = NEW.id AND a.plan_id IS NOT NULL)
        OR EXISTS (SELECT 1 FROM customer_places c WHERE c.customer_id = NEW.id)) THEN
        RAISE EXCEPTION 'a customer who goes to somebody else cannot take plans along';
    END IF;
    RETURN NEW;
END
$$;
-- +goose StatementEnd
CREATE TRIGGER hosting_accounts_plan_of BEFORE INSERT OR UPDATE OF plan_id, customer_id ON hosting_accounts FOR EACH ROW EXECUTE FUNCTION plan_of_whoever_looks_after();
CREATE TRIGGER customer_places_plan_of BEFORE INSERT OR UPDATE ON customer_places FOR EACH ROW EXECUTE FUNCTION plan_of_whoever_looks_after();
CREATE TRIGGER organizations_plans_stay BEFORE UPDATE OF reseller_id ON organizations FOR EACH ROW EXECUTE FUNCTION plans_stay_with_whom_they_are();

-- +goose Down
DROP TRIGGER organizations_plans_stay ON organizations;
DROP TRIGGER customer_places_plan_of ON customer_places;
DROP TRIGGER hosting_accounts_plan_of ON hosting_accounts;
DROP FUNCTION plans_stay_with_whom_they_are;
DROP FUNCTION plan_of_whoever_looks_after;
DELETE FROM suspensions WHERE kind = 'reseller';
ALTER TABLE suspensions DROP CONSTRAINT suspensions_kind_check;
ALTER TABLE suspensions ADD CONSTRAINT suspensions_kind_check CHECK (kind IN ('staff', 'fraud', 'unpaid', 'ended', 'elsewhere'));
DROP INDEX plans_reseller;
DELETE FROM plans WHERE reseller_id IS NOT NULL;
DROP INDEX plans_name;
CREATE UNIQUE INDEX plans_name ON plans (lower(name));
ALTER TABLE plans DROP COLUMN reseller_id;
ALTER TABLE resellers DROP COLUMN plan_id;
DROP TABLE reseller_plans;
