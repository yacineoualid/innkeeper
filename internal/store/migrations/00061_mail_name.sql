-- SPDX-License-Identifier: AGPL-3.0-only
-- The good name of a server and of its domains (ADR-0038, decisions 17 and 18).

-- +goose Up
-- Whether others are asked to refuse messages that only claim to be from the domain.
ALTER TABLE mail_domains ADD COLUMN refuse_fakes boolean NOT NULL DEFAULT false;

ALTER TABLE alerts DROP CONSTRAINT alerts_kind_check;
ALTER TABLE alerts ADD CONSTRAINT alerts_kind_check
    CHECK (kind IN ('disk', 'service', 'server', 'certificate', 'site', 'project', 'limit', 'dnssec', 'mail', 'mail_list'));

-- +goose Down
DELETE FROM alerts WHERE kind = 'mail_list';
ALTER TABLE alerts DROP CONSTRAINT alerts_kind_check;
ALTER TABLE alerts ADD CONSTRAINT alerts_kind_check
    CHECK (kind IN ('disk', 'service', 'server', 'certificate', 'site', 'project', 'limit', 'dnssec', 'mail'));
ALTER TABLE mail_domains DROP COLUMN refuse_fakes;
