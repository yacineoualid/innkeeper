-- SPDX-License-Identifier: AGPL-3.0-only
-- Files that belong in a project, though they look odd (ADR-0041, decision 10): until they
-- change. What was found is in the report of the project's object on its node.

-- +goose Up
CREATE TABLE accepted_files (
    account_id uuid NOT NULL REFERENCES hosting_accounts (id) ON DELETE CASCADE,
    path       text NOT NULL CHECK (path <> '' AND octet_length(path) <= 1024),
    sha256     text NOT NULL CHECK (sha256 ~ '^[0-9a-f]{64}$'),
    at         timestamptz NOT NULL,
    user_id    uuid REFERENCES users (id) ON DELETE SET NULL,
    PRIMARY KEY (account_id, path)
);

ALTER TABLE alerts DROP CONSTRAINT alerts_kind_check;
ALTER TABLE alerts ADD CONSTRAINT alerts_kind_check
    CHECK (kind IN ('disk', 'service', 'server', 'certificate', 'site', 'project', 'limit', 'dnssec', 'mail', 'mail_list', 'files'));

-- +goose Down
DELETE FROM alerts WHERE kind = 'files';
ALTER TABLE alerts DROP CONSTRAINT alerts_kind_check;
ALTER TABLE alerts ADD CONSTRAINT alerts_kind_check
    CHECK (kind IN ('disk', 'service', 'server', 'certificate', 'site', 'project', 'limit', 'dnssec', 'mail', 'mail_list'));
DROP TABLE accepted_files;
