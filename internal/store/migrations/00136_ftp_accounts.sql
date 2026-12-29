-- SPDX-License-Identifier: AGPL-3.0-only
-- Projects' FTP accounts, and failed sign-ins to them (ADR-0062).

-- +goose Up

CREATE TABLE ftp_accounts (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    -- The project. Its server's desired state carries its accounts in the
    -- project's object, as it does the SSH keys.
    account_id uuid NOT NULL REFERENCES hosting_accounts ON DELETE CASCADE,
    -- designer@bakery, or what it was on the server that it came from.
    login text NOT NULL CHECK (char_length(login) BETWEEN 1 AND 200),
    -- The folder that it sees, relative to the home; empty for all of it.
    folder text NOT NULL,
    read_only boolean NOT NULL,
    -- In the form of crypt(3); empty for one that lets nobody in yet.
    hash text NOT NULL,
    created_by uuid REFERENCES users ON DELETE SET NULL,
    created_at timestamptz NOT NULL
);

CREATE UNIQUE INDEX ftp_accounts_login ON ftp_accounts (account_id, lower(login));
CREATE INDEX ftp_accounts_by_login ON ftp_accounts (lower(login));
CREATE INDEX ftp_accounts_created_by ON ftp_accounts (created_by);

ALTER TABLE sign_in_failures DROP CONSTRAINT sign_in_failures_service_check;
ALTER TABLE sign_in_failures ADD CONSTRAINT sign_in_failures_service_check CHECK (service IN ('ssh', 'panel', 'servers', 'mail', 'ftp'));

-- +goose Down

DELETE FROM sign_in_failures WHERE service = 'ftp';
ALTER TABLE sign_in_failures DROP CONSTRAINT sign_in_failures_service_check;
ALTER TABLE sign_in_failures ADD CONSTRAINT sign_in_failures_service_check CHECK (service IN ('ssh', 'panel', 'servers', 'mail'));
DROP TABLE ftp_accounts;
