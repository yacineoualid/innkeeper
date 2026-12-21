-- SPDX-License-Identifier: AGPL-3.0-only
-- A process stopped as asked stays stopped until started again
-- (ADR-0025, decision 7).

-- +goose Up

ALTER TABLE processes ADD COLUMN stopped boolean NOT NULL DEFAULT false;

-- +goose Down

ALTER TABLE processes DROP COLUMN stopped;
