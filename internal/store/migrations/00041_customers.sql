-- SPDX-License-Identifier: AGPL-3.0-only
-- Whose project is whose (ADR-0034).

-- +goose Up
ALTER TABLE hosting_accounts
    -- The customer that has the project; NULL for the host's own.
    ADD COLUMN customer_id uuid REFERENCES organizations;
CREATE INDEX hosting_accounts_customer ON hosting_accounts (customer_id) WHERE customer_id IS NOT NULL;

-- People who may touch one project only, whoever has it.
CREATE TABLE project_members (
    account_id uuid NOT NULL REFERENCES hosting_accounts ON DELETE CASCADE,
    user_id uuid NOT NULL REFERENCES users ON DELETE CASCADE,
    role text NOT NULL CHECK (role IN ('member', 'read_only')),
    created_at timestamptz NOT NULL,
    PRIMARY KEY (account_id, user_id)
);
CREATE INDEX project_members_user ON project_members (user_id);

-- +goose Down
DROP TABLE project_members;
ALTER TABLE hosting_accounts DROP COLUMN customer_id;
