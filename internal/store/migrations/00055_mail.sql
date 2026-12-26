-- SPDX-License-Identifier: AGPL-3.0-only
-- Mailboxes (ADR-0037).

-- +goose Up
CREATE TABLE mail_domains (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    account_id uuid NOT NULL REFERENCES hosting_accounts,
    -- Such as example.com, in lowercase and without a dot at its end.
    name text NOT NULL,
    -- Whether its mail leads here, as its MX record has it.
    leads text NOT NULL DEFAULT '' CHECK (leads IN ('', 'not_yet', 'used', 'no_longer')),
    found_servers text[] NOT NULL DEFAULT '{}',
    looked_at timestamptz,
    -- Who gets what no mailbox and no address takes; empty to refuse it.
    rest text NOT NULL DEFAULT '',
    -- The key that signs what it sends: its name in the DNS, the public part as the
    -- record has it, and the private one, sealed.
    selector text NOT NULL,
    public_key text NOT NULL,
    private_key bytea NOT NULL,
    generation bigint NOT NULL DEFAULT 1,
    created_by uuid REFERENCES users ON DELETE SET NULL,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    removed_at timestamptz,
    -- The server does not have it any more.
    deleted_at timestamptz
);
-- A removed one's name is free at once.
CREATE UNIQUE INDEX mail_domains_name ON mail_domains (name) WHERE removed_at IS NULL;
CREATE INDEX mail_domains_account ON mail_domains (account_id);

CREATE TABLE mailboxes (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    domain_id uuid NOT NULL REFERENCES mail_domains ON DELETE CASCADE,
    -- What is before the @, in lowercase.
    name text NOT NULL,
    size_bytes bigint NOT NULL CHECK (size_bytes > 0),
    created_by uuid REFERENCES users ON DELETE SET NULL,
    created_at timestamptz NOT NULL,
    UNIQUE (domain_id, name)
);

CREATE TABLE mail_passwords (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    mailbox_id uuid NOT NULL REFERENCES mailboxes ON DELETE CASCADE,
    -- What it is for, such as a phone.
    name text NOT NULL,
    -- bcrypt.
    hash text NOT NULL,
    created_by uuid REFERENCES users ON DELETE SET NULL,
    created_at timestamptz NOT NULL
);
CREATE INDEX mail_passwords_mailbox ON mail_passwords (mailbox_id);

-- Addresses that lead to others.
CREATE TABLE mail_addresses (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    domain_id uuid NOT NULL REFERENCES mail_domains ON DELETE CASCADE,
    name text NOT NULL,
    leads_to text[] NOT NULL CHECK (cardinality(leads_to) > 0),
    created_by uuid REFERENCES users ON DELETE SET NULL,
    created_at timestamptz NOT NULL,
    UNIQUE (domain_id, name)
);

-- Of each server with a mail server: the secret with which it makes the senders of
-- what it forwards, sealed.
CREATE TABLE mail_servers (
    node_id uuid PRIMARY KEY REFERENCES nodes ON DELETE CASCADE,
    seal bytea NOT NULL,
    created_at timestamptz NOT NULL
);

-- +goose Down
DROP TABLE mail_servers;
DROP TABLE mail_addresses;
DROP TABLE mail_passwords;
DROP TABLE mailboxes;
DROP TABLE mail_domains;
