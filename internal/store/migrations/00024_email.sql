-- SPDX-License-Identifier: AGPL-3.0-only
-- Emails to the people who run the installation (ADR-0028, decision 10).

-- +goose Up

ALTER TABLE settings_secrets DROP CONSTRAINT settings_secrets_name_check;
ALTER TABLE settings_secrets ADD CONSTRAINT settings_secrets_name_check CHECK (name IN ('s3_secret_key', 'ai_key', 'smtp_password'));

-- What came of the last emails.
CREATE TABLE email_status (
    id boolean PRIMARY KEY DEFAULT true CHECK (id),
    sent_at timestamptz,
    failed_at timestamptz,
    -- Why one could not be sent; empty if they are sent since.
    problem text NOT NULL DEFAULT '',
    -- The address, if the relay refused only that one.
    refused_address text NOT NULL DEFAULT ''
);
INSERT INTO email_status DEFAULT VALUES;

-- What people were told is wrong, such as "backups".
CREATE TABLE notices (
    topic text PRIMARY KEY,
    -- They are to be told once all is well again.
    open boolean NOT NULL DEFAULT false,
    -- When they were last told that something is wrong.
    told_at timestamptz
);
INSERT INTO notices (topic) VALUES ('backups');

-- +goose Down

DROP TABLE notices;
DROP TABLE email_status;
DELETE FROM settings_secrets WHERE name = 'smtp_password';
ALTER TABLE settings_secrets DROP CONSTRAINT settings_secrets_name_check;
ALTER TABLE settings_secrets ADD CONSTRAINT settings_secrets_name_check CHECK (name IN ('s3_secret_key', 'ai_key'));
