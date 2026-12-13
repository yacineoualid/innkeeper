-- SPDX-License-Identifier: AGPL-3.0-only
-- Desired state per node and hosting accounts (ADR-0013).

-- +goose Up
-- desired_revision counts changes to the node's desired state; the row lock
-- taken to raise it keeps one node's revisions in commit order.
-- acked_revision is what the agent last saved. compacted_revision is the
-- highest revision of a tombstone that was cleared: an agent behind it must
-- start again from scratch.
ALTER TABLE nodes
    ADD COLUMN desired_revision bigint NOT NULL DEFAULT 0,
    ADD COLUMN acked_revision bigint NOT NULL DEFAULT 0,
    ADD COLUMN compacted_revision bigint NOT NULL DEFAULT 0;

-- One row per object placed on a node, or a tombstone for one taken off it.
CREATE TABLE node_objects (
    node_id uuid NOT NULL REFERENCES nodes ON DELETE CASCADE,
    kind text NOT NULL,
    object_id uuid NOT NULL,
    generation bigint NOT NULL,
    -- The spec message for this kind, protobuf-encoded.
    spec bytea NOT NULL,
    revision bigint NOT NULL,
    deleted boolean NOT NULL DEFAULT false,
    -- What the node last reported.
    observed_generation bigint NOT NULL DEFAULT 0,
    state text NOT NULL DEFAULT '',
    reason text NOT NULL DEFAULT '',
    message text NOT NULL DEFAULT '',
    status_at timestamptz,
    PRIMARY KEY (node_id, kind, object_id)
);

CREATE INDEX node_objects_revision ON node_objects (node_id, revision);

-- UIDs of hosting accounts: never reused (ADR-0005).
CREATE SEQUENCE hosting_account_uid AS integer MINVALUE 100000 MAXVALUE 199999 NO CYCLE;

CREATE TABLE hosting_accounts (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    name text NOT NULL,
    uid integer NOT NULL UNIQUE DEFAULT nextval('hosting_account_uid'),
    node_id uuid NOT NULL REFERENCES nodes,
    -- Goes up on every change to what the server must apply.
    generation bigint NOT NULL DEFAULT 1,
    cpu_percent integer NOT NULL,
    memory_bytes bigint NOT NULL,
    processes integer NOT NULL,
    created_by uuid REFERENCES users ON DELETE SET NULL,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    -- When removal was asked for.
    removed_at timestamptz,
    -- When the server confirmed the removal; the name is free again.
    deleted_at timestamptz
);

ALTER SEQUENCE hosting_account_uid OWNED BY hosting_accounts.uid;

CREATE UNIQUE INDEX hosting_accounts_name ON hosting_accounts (name) WHERE deleted_at IS NULL;
CREATE INDEX hosting_accounts_node ON hosting_accounts (node_id) WHERE deleted_at IS NULL;

-- +goose Down
DROP TABLE hosting_accounts;
DROP TABLE node_objects;
ALTER TABLE nodes
    DROP COLUMN compacted_revision,
    DROP COLUMN acked_revision,
    DROP COLUMN desired_revision;
