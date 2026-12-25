-- SPDX-License-Identifier: AGPL-3.0-only
-- Customers' people and guests: how they are invited, and what of theirs ends
-- when they go (ADR-0034).

-- +goose Up
-- Two customers of one name would be mistaken for each other.
CREATE UNIQUE INDEX organizations_customer_name ON organizations (lower(name)) WHERE kind = 'customer';

ALTER TABLE invitations
    -- The project that a guest is invited to; NULL for the whole organisation,
    -- which otherwise is the one that has the project.
    ADD COLUMN account_id uuid REFERENCES hosting_accounts ON DELETE CASCADE,
    -- When an email with the link went out, and why the last could not.
    ADD COLUMN emailed_at timestamptz,
    ADD COLUMN email_problem text NOT NULL DEFAULT '';
DROP INDEX invitations_one_open;
CREATE UNIQUE INDEX invitations_one_open ON invitations (organization_id, account_id, lower(email)) NULLS NOT DISTINCT
    WHERE accepted_at IS NULL AND revoked_at IS NULL;
CREATE INDEX invitations_account ON invitations (account_id) WHERE account_id IS NOT NULL;

-- Who has a database tool open, so that it can be closed before its time.
CREATE TABLE database_tool_sessions (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    account_id uuid NOT NULL REFERENCES hosting_accounts ON DELETE CASCADE,
    user_id uuid NOT NULL REFERENCES users ON DELETE CASCADE,
    -- The panel's session in which it was opened.
    session_id uuid NOT NULL,
    engine text NOT NULL CHECK (engine IN ('mariadb', 'postgresql')),
    -- The temporary user at the engine.
    tool_user text NOT NULL,
    ends_at timestamptz NOT NULL
);

-- +goose Down
DROP TABLE database_tool_sessions;
DELETE FROM invitations WHERE account_id IS NOT NULL;
DROP INDEX invitations_one_open;
ALTER TABLE invitations DROP COLUMN account_id, DROP COLUMN emailed_at, DROP COLUMN email_problem;
CREATE UNIQUE INDEX invitations_one_open ON invitations (organization_id, lower(email))
    WHERE accepted_at IS NULL AND revoked_at IS NULL;
DROP INDEX organizations_customer_name;
