-- SPDX-License-Identifier: AGPL-3.0-only
-- A container app stopped as asked stays stopped until started again
-- (ADR-0026, decision 12).

-- +goose Up

ALTER TABLE container_apps ADD COLUMN stopped boolean NOT NULL DEFAULT false;

-- +goose Down

ALTER TABLE container_apps DROP COLUMN stopped;
