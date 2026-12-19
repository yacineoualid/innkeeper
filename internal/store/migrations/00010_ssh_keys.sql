-- SPDX-License-Identifier: AGPL-3.0-only
-- Projects' SSH keys (ADR-0024).

-- +goose Up

CREATE TABLE ssh_keys (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    -- The project: a hosting account (P1 plan, D1). Its server's desired
    -- state carries its keys in the account's object.
    account_id uuid NOT NULL REFERENCES hosting_accounts ON DELETE CASCADE,
    name text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 64),
    -- The key as an authorized_keys file has it: its type, such as
    -- ssh-ed25519, and its base64 encoding.
    type text NOT NULL,
    public_key text NOT NULL,
    -- SHA256:…, as ssh-keygen -l shows it.
    fingerprint text NOT NULL,
    created_by uuid REFERENCES users ON DELETE SET NULL,
    created_at timestamptz NOT NULL
);

CREATE UNIQUE INDEX ssh_keys_fingerprint ON ssh_keys (account_id, fingerprint);
CREATE INDEX ssh_keys_created_by ON ssh_keys (created_by);

-- +goose Down

DROP TABLE ssh_keys;
