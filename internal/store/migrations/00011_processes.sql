-- SPDX-License-Identifier: AGPL-3.0-only
-- Projects' processes and their environment (ADR-0025).

-- +goose Up

CREATE TABLE processes (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    account_id uuid NOT NULL REFERENCES hosting_accounts,
    -- The account's server, kept here so that a port is unique on it.
    node_id uuid NOT NULL REFERENCES nodes,
    name text NOT NULL CHECK (name ~ '^[a-z][a-z0-9-]{0,30}[a-z0-9]$'),
    kind text NOT NULL CHECK (kind IN ('web', 'worker', 'scheduled')),
    command text NOT NULL CHECK (command <> ''),
    -- The working folder, from the home; '' is the home.
    folder text NOT NULL DEFAULT '',
    runtime_kind text NOT NULL CHECK (runtime_kind IN ('none', 'node', 'python', 'php')),
    runtime_version text NOT NULL DEFAULT '',
    memory_max_bytes bigint NOT NULL DEFAULT 0 CHECK (memory_max_bytes >= 0),
    -- A web app's port; NULL for the other kinds.
    port integer CHECK (port BETWEEN 20000 AND 29999),
    health_path text NOT NULL DEFAULT '',
    -- A scheduled job's schedule, in cron's five fields, and time zone.
    schedule text NOT NULL DEFAULT '',
    time_zone text NOT NULL DEFAULT '',
    time_limit_seconds integer NOT NULL DEFAULT 3600 CHECK (time_limit_seconds BETWEEN 60 AND 86400),
    build_command text NOT NULL DEFAULT '',
    -- Goes up on every change to what the server must apply, its
    -- environment's included.
    generation bigint NOT NULL DEFAULT 1,
    created_by uuid REFERENCES users ON DELETE SET NULL,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    removed_at timestamptz,
    -- The server confirmed that it removed the process. Until then its name
    -- and its port stay taken.
    deleted_at timestamptz,
    CHECK ((kind = 'web') = (port IS NOT NULL)),
    CHECK ((kind = 'scheduled') = (schedule <> '')),
    CHECK (deleted_at IS NULL OR removed_at IS NOT NULL)
);

CREATE UNIQUE INDEX processes_name ON processes (account_id, name) WHERE deleted_at IS NULL;
CREATE UNIQUE INDEX processes_port ON processes (node_id, port) WHERE deleted_at IS NULL AND port IS NOT NULL;
CREATE INDEX processes_account ON processes (account_id);

-- The environment of a project (process_id NULL), which all its processes
-- get, or of one of its processes.
CREATE TABLE environment_variables (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    account_id uuid NOT NULL REFERENCES hosting_accounts,
    process_id uuid REFERENCES processes,
    name text NOT NULL CHECK (name ~ '^[A-Za-z_][A-Za-z0-9_]{0,127}$'),
    -- A setting's value; NULL for a secret.
    value text,
    -- A secret's value, sealed with the key-encryption key and bound to its
    -- account, process and name; NULL for a setting. Never shown again.
    sealed bytea,
    updated_by uuid REFERENCES users ON DELETE SET NULL,
    updated_at timestamptz NOT NULL,
    CHECK ((value IS NULL) <> (sealed IS NULL)),
    UNIQUE NULLS NOT DISTINCT (account_id, process_id, name)
);

-- +goose Down

DROP TABLE environment_variables;
DROP TABLE processes;
