-- SPDX-License-Identifier: AGPL-3.0-only
-- Alerts of projects that fill their disk space (ADR-0031, decision 13).

-- +goose Up

ALTER TABLE alerts DROP CONSTRAINT alerts_kind_check;
ALTER TABLE alerts ADD CONSTRAINT alerts_kind_check CHECK (kind IN ('disk', 'service', 'server', 'certificate', 'site', 'project'));
-- The project that it is about, for one that is not about a site.
ALTER TABLE alerts ADD COLUMN account_id uuid REFERENCES hosting_accounts ON DELETE CASCADE;

-- +goose Down

DELETE FROM alerts WHERE kind = 'project';
ALTER TABLE alerts DROP COLUMN account_id;
ALTER TABLE alerts DROP CONSTRAINT alerts_kind_check;
ALTER TABLE alerts ADD CONSTRAINT alerts_kind_check CHECK (kind IN ('disk', 'service', 'server', 'certificate', 'site'));
