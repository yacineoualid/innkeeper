-- SPDX-License-Identifier: AGPL-3.0-only
-- Which servers shall have disk quotas (ADR-0031, decision 1). A server without
-- a row has none.

-- +goose Up

CREATE TABLE node_quotas (
    node_id uuid PRIMARY KEY REFERENCES nodes ON DELETE CASCADE,
    wanted boolean NOT NULL,
    chosen_at timestamptz NOT NULL
);

-- +goose Down

DROP TABLE node_quotas;
