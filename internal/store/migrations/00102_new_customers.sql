-- SPDX-License-Identifier: AGPL-3.0-only
-- Who comes through the shop begins small (ADR-0052, decisions 9 to 12).

-- +goose Up
-- Until when a customer is new. NULL for one that the host knows.
ALTER TABLE organizations ADD COLUMN new_until timestamptz CHECK (new_until IS NULL OR kind = 'customer');
CREATE INDEX organizations_new ON organizations (new_until) WHERE new_until IS NOT NULL;

-- Whether the staff hear of what is wrong with a customer's project: too, or only they.
ALTER TABLE alerts ADD COLUMN staff text NOT NULL DEFAULT '' CHECK (staff IN ('', 'too', 'only'));
UPDATE alerts SET staff = 'too' WHERE kind = 'mail';
ALTER TABLE alerts DROP CONSTRAINT alerts_kind_check;
ALTER TABLE alerts ADD CONSTRAINT alerts_kind_check
    CHECK (kind IN ('disk', 'service', 'server', 'certificate', 'site', 'project', 'limit', 'dnssec', 'mail', 'mail_list', 'files', 'busy'));

-- +goose Down
DELETE FROM alerts WHERE kind = 'busy';
ALTER TABLE alerts DROP CONSTRAINT alerts_kind_check;
ALTER TABLE alerts ADD CONSTRAINT alerts_kind_check
    CHECK (kind IN ('disk', 'service', 'server', 'certificate', 'site', 'project', 'limit', 'dnssec', 'mail', 'mail_list', 'files'));
ALTER TABLE alerts DROP COLUMN staff;
DROP INDEX organizations_new;
ALTER TABLE organizations DROP COLUMN new_until;
