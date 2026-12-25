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

-- name: InsertUpdateRun :one
INSERT INTO update_runs (version, created_by, created_at, backup_id, backed_up)
VALUES (@version, @created_by, @now::timestamptz, sqlc.narg('backup_id'), sqlc.narg('backup_id')::uuid IS NULL)
RETURNING *;

-- name: InsertUpdateRunNode :exec
INSERT INTO update_run_nodes (run_id, node_id, position) VALUES (@run_id, @node_id, @position);

-- name: LastUpdateRun :one
-- The one that goes on, or the last.
SELECT i.*, COALESCE(u.name, '')::text AS created_by_name FROM update_runs i
LEFT JOIN users u ON u.id = i.created_by
ORDER BY i.ended_at IS NULL DESC, i.created_at DESC LIMIT 1;

-- name: UpdateRunNodes :many
SELECT i.*, n.name, n.agent_version, n.removed_at FROM update_run_nodes i
JOIN nodes n ON n.id = i.node_id
WHERE i.run_id = @run_id ORDER BY i.position;

-- name: SetUpdateRunBackedUp :exec
UPDATE update_runs SET backed_up = true WHERE id = @id;

-- name: SetUpdateRunStarted :execrows
UPDATE update_run_nodes SET started_at = @now::timestamptz
WHERE run_id = @run_id AND node_id = @node_id AND started_at IS NULL;

-- name: SetUpdateRunStep :exec
UPDATE update_run_nodes SET step = @step, result = @result, problem = @problem
WHERE run_id = @run_id AND node_id = @node_id;

-- name: EndUpdateRun :execrows
UPDATE update_runs SET ended_at = @now::timestamptz, result = @result, problem = @problem
WHERE id = @id AND ended_at IS NULL;
