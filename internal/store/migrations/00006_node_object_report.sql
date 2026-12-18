-- SPDX-License-Identifier: AGPL-3.0-only
-- What a node reports about an object besides its state, such as what its
-- edge has (ADR-0006, ADR-0013).

-- +goose Up

ALTER TABLE node_objects
    -- The protobuf of the report's message, such as
    -- innkeeper.agent.v1.EdgeReport; NULL if there is none.
    ADD COLUMN report bytea;

-- +goose Down

ALTER TABLE node_objects DROP COLUMN report;
