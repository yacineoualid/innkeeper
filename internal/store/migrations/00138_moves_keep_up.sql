-- SPDX-License-Identifier: AGPL-3.0-only
-- What was made on an old server since an account came here comes along, too (ADR-0063).

-- +goose Up
ALTER TABLE moves
    -- What the project has got of its account so far, to compare with what the account has
    -- now: a plan of internal/migrate/plan as JSON, compressed and sealed, as it has hashes
    -- of passwords. Only for accounts of running servers, until the project goes live.
    ADD COLUMN had_sealed bytea,
    -- What was new, changed or gone there, for people.
    ADD COLUMN changes jsonb;

-- +goose Down
ALTER TABLE moves DROP COLUMN had_sealed, DROP COLUMN changes;
