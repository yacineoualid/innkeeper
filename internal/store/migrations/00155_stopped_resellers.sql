-- SPDX-License-Identifier: AGPL-3.0-only
-- Resellers who may change nothing for now (ADR-0068, decision 14).

-- +goose Up
-- Why. As with a suspended project, several reasons can stand beside each other.
CREATE TABLE reseller_stops (
    reseller_id uuid NOT NULL REFERENCES resellers ON DELETE CASCADE,
    -- staff is for what the staff wrote, unpaid for a bill, and ended for a product that has ended.
    kind text NOT NULL CHECK (kind IN ('staff', 'unpaid', 'ended')),
    at timestamptz NOT NULL,
    -- NULL for Innkeeper itself.
    by uuid REFERENCES users ON DELETE SET NULL,
    -- For the reseller's people to read.
    reason text NOT NULL,
    PRIMARY KEY (reseller_id, kind)
);
CREATE INDEX reseller_stops_by ON reseller_stops (by) WHERE by IS NOT NULL;

-- above is for a project that stands still because of the reseller who looks after its customer.
ALTER TABLE suspensions DROP CONSTRAINT suspensions_kind_check;
ALTER TABLE suspensions ADD CONSTRAINT suspensions_kind_check CHECK (kind IN ('staff', 'fraud', 'unpaid', 'ended', 'elsewhere', 'reseller', 'above'));

-- +goose Down
-- They stay suspended, and the staff let them go on.
DELETE FROM suspensions s WHERE kind = 'above' AND EXISTS (SELECT 1 FROM suspensions o WHERE o.account_id = s.account_id AND o.kind = 'staff');
UPDATE suspensions SET kind = 'staff' WHERE kind = 'above';
ALTER TABLE suspensions DROP CONSTRAINT suspensions_kind_check;
ALTER TABLE suspensions ADD CONSTRAINT suspensions_kind_check CHECK (kind IN ('staff', 'fraud', 'unpaid', 'ended', 'elsewhere', 'reseller'));
DROP TABLE reseller_stops;
