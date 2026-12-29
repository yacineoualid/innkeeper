-- SPDX-License-Identifier: AGPL-3.0-only
-- Plans for resellers can be sold (ADR-0068, decision 16), and whoever does not pay for one changes nothing
-- as a reseller (decision 14).

-- +goose Up
ALTER TABLE products
    -- Of reselling: how much whoever has it may have.
    ADD COLUMN reseller_plan_id uuid REFERENCES reseller_plans,
    DROP CONSTRAINT products_kind_check,
    ADD CONSTRAINT products_kind_check CHECK (kind IN ('hosting', 'extra', 'other', 'domain', 'reselling')),
    ADD CONSTRAINT products_reselling CHECK ((kind = 'reselling') = (reseller_plan_id IS NOT NULL));
CREATE INDEX products_reseller_plan ON products (reseller_plan_id) WHERE reseller_plan_id IS NOT NULL;

-- What they are a reseller by. NULL for one whom the staff made one.
ALTER TABLE resellers ADD COLUMN subscription_id uuid UNIQUE REFERENCES subscriptions ON DELETE SET NULL;

-- fraud is for a bank that says that the owner of the card did not pay.
ALTER TABLE reseller_stops DROP CONSTRAINT reseller_stops_kind_check,
    ADD CONSTRAINT reseller_stops_kind_check CHECK (kind IN ('staff', 'fraud', 'unpaid', 'ended'));

-- For which bills a reseller is stopped, as late_projects has it for projects.
CREATE TABLE late_resellers (
    invoice_id uuid NOT NULL REFERENCES late_bills ON DELETE CASCADE,
    reseller_id uuid NOT NULL REFERENCES resellers ON DELETE CASCADE,
    PRIMARY KEY (invoice_id, reseller_id)
);
CREATE INDEX late_resellers_reseller ON late_resellers (reseller_id);

-- +goose Down
DROP TABLE late_resellers;
DELETE FROM reseller_stops WHERE kind = 'fraud';
ALTER TABLE reseller_stops DROP CONSTRAINT reseller_stops_kind_check,
    ADD CONSTRAINT reseller_stops_kind_check CHECK (kind IN ('staff', 'unpaid', 'ended'));
ALTER TABLE resellers DROP COLUMN subscription_id;
-- What somebody has bought stays, as something that is only on a bill.
ALTER TABLE products DROP CONSTRAINT products_reselling, DROP CONSTRAINT products_kind_check, DROP COLUMN reseller_plan_id;
UPDATE products SET kind = 'other' WHERE kind = 'reselling';
ALTER TABLE products ADD CONSTRAINT products_kind_check CHECK (kind IN ('hosting', 'extra', 'other', 'domain'));
