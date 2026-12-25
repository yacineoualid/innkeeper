-- SPDX-License-Identifier: AGPL-3.0-only
-- What servers and projects do (ADR-0029, decisions 1 and 2), by the minute for
-- 2 days and by the hour for 90. store.Dump leaves these tables' rows out of
-- Innkeeper's own backup.

-- +goose Up

CREATE TABLE server_samples (
    node_id uuid NOT NULL REFERENCES nodes ON DELETE CASCADE,
    -- How long a row covers: 1 or 60 minutes.
    minutes smallint NOT NULL,
    -- When that began.
    at timestamptz NOT NULL,
    -- How much of it was measured.
    seconds integer NOT NULL CHECK (seconds > 0),
    -- Shares of all processors' time, from 0 to 1.
    cpu real NOT NULL,
    cpu_waiting real NOT NULL,
    cpu_stolen real NOT NULL,
    load real NOT NULL,
    memory_used bigint NOT NULL,
    memory_total bigint NOT NULL,
    swap_used bigint NOT NULL,
    swap_total bigint NOT NULL,
    -- Amounts, not speeds.
    disk_read bigint NOT NULL,
    disk_written bigint NOT NULL,
    network_received bigint NOT NULL,
    network_sent bigint NOT NULL,
    memory_kills integer NOT NULL,
    -- As at the end: [{"path", "size", "used", "files", "files_used"}] and
    -- [{"service", "running"}].
    disks jsonb NOT NULL,
    services jsonb NOT NULL,
    PRIMARY KEY (node_id, minutes, at)
);
-- Rows come in the order of their time, so this small index finds the new and
-- the old ones.
CREATE INDEX server_samples_at ON server_samples USING brin (at);

CREATE TABLE project_samples (
    account_id uuid NOT NULL REFERENCES hosting_accounts ON DELETE CASCADE,
    minutes smallint NOT NULL,
    at timestamptz NOT NULL,
    seconds integer NOT NULL CHECK (seconds > 0),
    -- Milliseconds of one processor.
    cpu bigint NOT NULL,
    memory bigint NOT NULL,
    processes integer NOT NULL,
    disk_read bigint NOT NULL,
    disk_written bigint NOT NULL,
    PRIMARY KEY (account_id, minutes, at)
);
CREATE INDEX project_samples_at ON project_samples USING brin (at);

-- +goose Down

DROP TABLE project_samples;
DROP TABLE server_samples;
