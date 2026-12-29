-- SPDX-License-Identifier: AGPL-3.0-only
-- Accounts with registrars (ADR-0053).

-- name: ListRegistrars :many
-- Those that are connected.
SELECT * FROM registrars WHERE seller_id = @seller_id AND disconnected_at IS NULL ORDER BY kind;

-- name: GetRegistrar :one
SELECT * FROM registrars WHERE id = @id AND disconnected_at IS NULL;

-- name: RegistrarOfDomain :one
-- Also one that is disconnected.
SELECT * FROM registrars WHERE id = @id;

-- name: RegistrarOfKind :one
SELECT * FROM registrars WHERE seller_id = @seller_id AND kind = @kind AND disconnected_at IS NULL FOR UPDATE;

-- name: FormerRegistrar :one
-- The same account, if it was connected before.
SELECT * FROM registrars WHERE seller_id = @seller_id AND kind = @kind AND account_id = @account_id AND trial = @trial AND disconnected_at IS NOT NULL
ORDER BY disconnected_at DESC LIMIT 1;

-- name: InsertRegistrar :exec
INSERT INTO registrars (id, seller_id, kind, account_id, account_name, trial, username, secret_sealed, currency, balance, checked_at, connected_at, connected_by)
VALUES (@id, @seller_id, @kind, @account_id, @account_name, @trial, @username, @secret_sealed, @currency, @balance, @now, @now, sqlc.narg('by'));

-- name: ReplaceRegistrarSecret :exec
-- Another secret for an account, also for one that was disconnected.
UPDATE registrars SET username = @username, secret_sealed = @secret_sealed, account_name = @account_name, currency = @currency, balance = @balance,
    checked_at = @now, problem = '', problem_since = NULL, disconnected_at = NULL WHERE id = @id;

-- name: NoteRegistrarCheck :exec
-- What the last look showed.
UPDATE registrars SET account_name = @account_name, currency = @currency, balance = @balance, checked_at = @now, problem = '', problem_since = NULL
WHERE id = @id AND disconnected_at IS NULL;

-- name: NoteRegistrarProblem :execrows
-- A problem keeps the time at which it began, and is told once.
UPDATE registrars SET problem = @problem::text, problem_since = coalesce(problem_since, @now) WHERE id = @id AND disconnected_at IS NULL AND problem <> @problem::text;

-- name: DisconnectRegistrar :execrows
UPDATE registrars SET secret_sealed = NULL, problem = '', problem_since = NULL, disconnected_at = @now::timestamptz WHERE id = @id AND disconnected_at IS NULL;
