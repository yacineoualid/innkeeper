-- SPDX-License-Identifier: AGPL-3.0-only
-- Newer releases of Innkeeper (ADR-0033).

-- name: GetUpdates :one
SELECT * FROM updates;

-- name: LockUpdates :one
SELECT * FROM updates FOR UPDATE;

-- name: SetUpdatesFound :exec
-- An answer: the newest release, or none.
UPDATE updates SET asked_at = @now::timestamptz, looked_at = @now::timestamptz, problem = '', newest = sqlc.narg('newest');

-- name: SetUpdatesFailed :exec
-- No answer. What was known before stays.
UPDATE updates SET asked_at = @now::timestamptz, problem = @problem;

-- name: SetUpdatesDaily :one
UPDATE updates SET daily = @daily WHERE daily <> @daily RETURNING daily;

-- name: SetUpdatesTold :exec
UPDATE updates SET told = @told;
