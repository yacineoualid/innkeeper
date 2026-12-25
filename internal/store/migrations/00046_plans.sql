-- SPDX-License-Identifier: AGPL-3.0-only
-- What projects may have and use (ADR-0035).

-- +goose Up
CREATE TABLE plans (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    name text NOT NULL,
    description text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL
);
CREATE UNIQUE INDEX plans_name ON plans (lower(name));

CREATE TABLE plan_limits (
    plan_id uuid NOT NULL REFERENCES plans ON DELETE CASCADE,
    -- What it is about, such as 'memory' or 'sites' (internal/plans).
    kind text NOT NULL,
    -- NULL is no limit, which a kind that has no row has too.
    most bigint CHECK (most >= 0),
    PRIMARY KEY (plan_id, kind)
);

ALTER TABLE hosting_accounts
    -- NULL for a project with limits of its own alone.
    ADD COLUMN plan_id uuid REFERENCES plans,
    -- How many domains were added in the hour since then.
    ADD COLUMN domains_added integer NOT NULL DEFAULT 0,
    ADD COLUMN domains_since timestamptz;
CREATE INDEX hosting_accounts_plan ON hosting_accounts (plan_id) WHERE plan_id IS NOT NULL;

-- A project's own limits: all that it has, or its exceptions from its plan.
CREATE TABLE project_limits (
    account_id uuid NOT NULL REFERENCES hosting_accounts ON DELETE CASCADE,
    kind text NOT NULL,
    most bigint CHECK (most >= 0),
    PRIMARY KEY (account_id, kind)
);
-- cpu_percent, memory_bytes, processes and disk_bytes of a project stay: they
-- are what comes of its plan and its own limits, for all who need no more.
INSERT INTO project_limits (account_id, kind, most)
SELECT id, 'cpu', cpu_percent FROM hosting_accounts
UNION ALL SELECT id, 'memory', memory_bytes FROM hosting_accounts
UNION ALL SELECT id, 'processes', processes FROM hosting_accounts
UNION ALL SELECT id, 'disk_space', disk_bytes FROM hosting_accounts WHERE disk_bytes > 0;

-- +goose Down
DROP TABLE project_limits;
ALTER TABLE hosting_accounts DROP COLUMN plan_id, DROP COLUMN domains_added, DROP COLUMN domains_since;
DROP TABLE plan_limits;
DROP TABLE plans;
