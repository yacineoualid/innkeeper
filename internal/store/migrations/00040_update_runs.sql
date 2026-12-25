-- SPDX-License-Identifier: AGPL-3.0-only
-- Updates of Innkeeper that are installed from the console (ADR-0033,
-- decisions 5 to 13).

-- +goose Up

CREATE TABLE update_runs (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    version text NOT NULL,
    created_by uuid REFERENCES users ON DELETE SET NULL,
    created_at timestamptz NOT NULL,
    -- The backup of Innkeeper itself that comes first; null for none.
    backup_id uuid REFERENCES backups ON DELETE SET NULL,
    -- It is over, or there is none.
    backed_up boolean NOT NULL,
    ended_at timestamptz,
    result text NOT NULL DEFAULT '' CHECK (result IN ('', 'installed', 'refused', 'went-back', 'broken')),
    problem text NOT NULL DEFAULT '',
    CHECK ((ended_at IS NULL) = (result = ''))
);
-- One at a time.
CREATE UNIQUE INDEX update_runs_going_on ON update_runs ((true)) WHERE ended_at IS NULL;

CREATE TABLE update_run_nodes (
    run_id uuid NOT NULL REFERENCES update_runs ON DELETE CASCADE,
    node_id uuid NOT NULL REFERENCES nodes ON DELETE CASCADE,
    -- The main server is the first.
    position integer NOT NULL,
    -- When it was told to; what it says of itself follows.
    started_at timestamptz,
    step text NOT NULL DEFAULT '',
    result text NOT NULL DEFAULT '' CHECK (result IN ('', 'installed', 'refused', 'went-back', 'broken')),
    problem text NOT NULL DEFAULT '',
    PRIMARY KEY (run_id, node_id)
);

-- +goose Down

DROP TABLE update_run_nodes;
DROP TABLE update_runs;
