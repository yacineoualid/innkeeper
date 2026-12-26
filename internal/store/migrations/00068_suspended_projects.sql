-- SPDX-License-Identifier: AGPL-3.0-only
-- Staff can suspend a project (ADR-0044).

-- +goose Up

ALTER TABLE hosting_accounts
    ADD COLUMN suspended_at timestamptz,
    ADD COLUMN suspended_by uuid REFERENCES users (id) ON DELETE SET NULL,
    -- Why, for the project's people to read.
    ADD COLUMN suspended_for text NOT NULL DEFAULT '',
    ADD CONSTRAINT hosting_accounts_suspended CHECK ((suspended_at IS NULL) = (suspended_for = '') AND (suspended_at IS NOT NULL OR suspended_by IS NULL));

-- +goose Down

ALTER TABLE hosting_accounts DROP COLUMN suspended_at, DROP COLUMN suspended_by, DROP COLUMN suspended_for;
