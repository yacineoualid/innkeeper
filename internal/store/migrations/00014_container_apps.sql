-- SPDX-License-Identifier: AGPL-3.0-only
-- Projects' container apps, their variables, and logins for image
-- registries (ADR-0026).

-- +goose Up

-- The project's range of subordinate user and group IDs on its server,
-- counted from 0 (container.IDBase), given with its first container app.
ALTER TABLE hosting_accounts ADD COLUMN container_ids integer CHECK (container_ids BETWEEN 0 AND 17499);
CREATE UNIQUE INDEX hosting_accounts_container_ids ON hosting_accounts (node_id, container_ids)
    WHERE deleted_at IS NULL AND container_ids IS NOT NULL;

CREATE TABLE container_apps (
    id uuid PRIMARY KEY,
    account_id uuid NOT NULL REFERENCES hosting_accounts,
    -- The account's server, as for processes.
    node_id uuid NOT NULL REFERENCES nodes,
    name text NOT NULL CHECK (name ~ '^[a-z][a-z0-9-]{0,30}[a-z0-9]$'),
    -- The Compose file as it was saved: with ${NAME} for the variables, so
    -- without secrets.
    file text NOT NULL CHECK (octet_length(file) <= 262144),
    -- What was read from it: an innkeeper.agent.v1.ContainerAppSpec that has
    -- the services and the volumes only, with its secrets sealed, and an
    -- innkeeper.hosting.v1.CheckComposeFileResponse that has the findings
    -- only. A new version of the reader changes nothing that runs.
    services bytea NOT NULL,
    findings bytea NOT NULL,
    -- The number of the app's network in its project.
    network integer NOT NULL CHECK (network BETWEEN 1 AND 250),
    -- Goes up on every change to what the server must apply.
    generation bigint NOT NULL DEFAULT 1,
    created_by uuid REFERENCES users ON DELETE SET NULL,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    removed_at timestamptz,
    -- The named volumes go with the app.
    delete_volumes boolean NOT NULL DEFAULT false,
    -- The server confirmed that it removed the app. Until then its name, its
    -- network and its ports stay taken.
    deleted_at timestamptz,
    CHECK (removed_at IS NOT NULL OR NOT delete_volumes),
    CHECK (deleted_at IS NULL OR removed_at IS NOT NULL)
);

CREATE UNIQUE INDEX container_apps_name ON container_apps (account_id, name) WHERE deleted_at IS NULL;
CREATE UNIQUE INDEX container_apps_network ON container_apps (account_id, network) WHERE deleted_at IS NULL;
CREATE INDEX container_apps_account ON container_apps (account_id);

-- The server's ports that lead to the services' ports. They share their
-- range with web apps (processes.port); the service keeps the two apart,
-- under the server's lock.
CREATE TABLE container_app_ports (
    app_id uuid NOT NULL REFERENCES container_apps,
    node_id uuid NOT NULL REFERENCES nodes,
    service text NOT NULL,
    container_port integer NOT NULL CHECK (container_port BETWEEN 1 AND 65535),
    port integer NOT NULL CHECK (port BETWEEN 20000 AND 29999),
    PRIMARY KEY (app_id, service, container_port),
    UNIQUE (node_id, port)
);

-- The values for ${NAME} in an app's file.
CREATE TABLE container_app_variables (
    app_id uuid NOT NULL REFERENCES container_apps,
    name text NOT NULL CHECK (name ~ '^[A-Za-z_][A-Za-z0-9_]{0,127}$'),
    -- A setting's value; NULL for a secret.
    value text,
    -- A secret's value, sealed with the key-encryption key and bound to its
    -- app and name; NULL for a setting. Never shown again.
    sealed bytea,
    updated_by uuid REFERENCES users ON DELETE SET NULL,
    updated_at timestamptz NOT NULL,
    PRIMARY KEY (app_id, name),
    CHECK ((value IS NULL) <> (sealed IS NULL))
);

-- A project's logins for image registries.
CREATE TABLE registry_logins (
    account_id uuid NOT NULL REFERENCES hosting_accounts,
    -- Such as ghcr.io; docker.io for Docker Hub.
    server text NOT NULL CHECK (server <> ''),
    username text NOT NULL CHECK (username <> ''),
    -- Sealed as a secret variable is.
    sealed_password bytea NOT NULL,
    updated_by uuid REFERENCES users ON DELETE SET NULL,
    updated_at timestamptz NOT NULL,
    PRIMARY KEY (account_id, server)
);

-- +goose Down

DROP TABLE registry_logins;
DROP TABLE container_app_variables;
DROP TABLE container_app_ports;
DROP TABLE container_apps;
DROP INDEX hosting_accounts_container_ids;
ALTER TABLE hosting_accounts DROP COLUMN container_ids;
