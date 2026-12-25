-- SPDX-License-Identifier: AGPL-3.0-only
-- Setup wizard answers, profile and settings secrets (ADR-0014).

-- name: GetInstallation :one
SELECT answers, profile, setup_finished_at, updated_at FROM installation;

-- name: LockInstallationSetup :one
-- Locks the installation row for a change to the answers.
SELECT answers, profile, setup_finished_at, updated_at FROM installation FOR UPDATE;

-- name: SaveSetupAnswers :exec
UPDATE installation SET answers = @answers, profile = @profile, updated_at = @now;

-- name: FinishSetup :execrows
UPDATE installation SET profile = @profile, setup_finished_at = @now::timestamptz, updated_at = @now
WHERE setup_finished_at IS NULL;

-- name: ShareProfile :one
-- The profile, which does not change until the transaction ends.
SELECT profile FROM installation FOR SHARE;

-- name: PutSettingsSecret :exec
INSERT INTO settings_secrets (name, sealed, updated_at) VALUES (@name, @sealed, @now)
ON CONFLICT (name) DO UPDATE SET sealed = excluded.sealed, updated_at = excluded.updated_at;

-- name: DeleteSettingsSecret :execrows
DELETE FROM settings_secrets WHERE name = @name;

-- name: ListSettingsSecretNames :many
SELECT name FROM settings_secrets ORDER BY name;

-- name: GetSettingsSecret :one
SELECT sealed FROM settings_secrets WHERE name = @name;

-- name: ControlNodes :many
-- Servers with the control role that are not removed, oldest first.
SELECT * FROM nodes WHERE removed_at IS NULL AND 'control' = ANY (roles) ORDER BY enrolled_at, id;

-- name: SetNodeRoles :exec
UPDATE nodes SET roles = @roles WHERE id = @id AND removed_at IS NULL;

-- name: CountNodeAccounts :one
-- Hosting accounts on a server, including those it has not removed yet.
SELECT count(*)::integer FROM hosting_accounts WHERE node_id = @node_id AND deleted_at IS NULL;
