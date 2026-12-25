-- SPDX-License-Identifier: AGPL-3.0-only
-- Databases, their users and grants (ADR-0023).

-- +goose Up

CREATE TABLE databases (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    -- The project: a hosting account (P1 plan, D1).
    account_id uuid NOT NULL REFERENCES hosting_accounts,
    engine text NOT NULL CHECK (engine IN ('mariadb', 'postgresql')),
    -- The full name: the account's name, an underscore and the database's
    -- own part, such as alice_shop.
    name text NOT NULL CHECK (name ~ '^[a-z][a-z0-9]{2,15}_[a-z][a-z0-9_]{0,31}$'),
    -- Goes up on every change to what the server must apply.
    generation bigint NOT NULL DEFAULT 1,
    created_by uuid REFERENCES users ON DELETE SET NULL,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    removed_at timestamptz,
    -- The server confirmed that it dropped the database. Until then its name
    -- stays taken, so that a new database cannot be dropped in its place.
    deleted_at timestamptz,
    CHECK (deleted_at IS NULL OR removed_at IS NOT NULL)
);

CREATE UNIQUE INDEX databases_name ON databases (engine, name) WHERE deleted_at IS NULL;
CREATE INDEX databases_account ON databases (account_id);

CREATE TABLE database_users (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    account_id uuid NOT NULL REFERENCES hosting_accounts,
    engine text NOT NULL CHECK (engine IN ('mariadb', 'postgresql')),
    name text NOT NULL CHECK (name ~ '^[a-z][a-z0-9]{2,15}_[a-z][a-z0-9_]{0,31}$'),
    -- What the engine checks the password against: a mysql_native_password
    -- hash or a SCRAM-SHA-256 verifier. The password itself is kept nowhere.
    verifier text NOT NULL,
    connection_limit integer NOT NULL CHECK (connection_limit BETWEEN 1 AND 1000),
    password_set_at timestamptz NOT NULL,
    generation bigint NOT NULL DEFAULT 1,
    created_by uuid REFERENCES users ON DELETE SET NULL,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    removed_at timestamptz,
    deleted_at timestamptz,
    CHECK (deleted_at IS NULL OR removed_at IS NOT NULL)
);

CREATE UNIQUE INDEX database_users_name ON database_users (engine, name) WHERE deleted_at IS NULL;
CREATE INDEX database_users_account ON database_users (account_id);

-- A user's access to a database of the same account and engine.
CREATE TABLE database_grants (
    user_id uuid NOT NULL REFERENCES database_users ON DELETE CASCADE,
    database_id uuid NOT NULL REFERENCES databases ON DELETE CASCADE,
    preset text NOT NULL CHECK (preset IN ('all', 'read_write', 'read_only')),
    PRIMARY KEY (user_id, database_id)
);

CREATE INDEX database_grants_database ON database_grants (database_id);

-- +goose Down

DROP TABLE database_grants;
DROP TABLE database_users;
DROP TABLE databases;
