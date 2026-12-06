-- SPDX-License-Identifier: AGPL-3.0-only

-- name: LockAuditLog :exec
-- Serialises appends, so each event links to the one before it.
SELECT pg_advisory_xact_lock(7307779136271869249);

-- name: LastAuditHash :one
SELECT hash FROM audit_events ORDER BY id DESC LIMIT 1;

-- name: InsertAuditEvent :one
INSERT INTO audit_events (
    occurred_at, actor_user_id, actor_ip, action, target_type, target_id, details, prev_hash, hash
) VALUES (
    @occurred_at, @actor_user_id, @actor_ip, @action, @target_type, @target_id, @details, @prev_hash, @hash
)
RETURNING id;

-- name: ListAuditEvents :many
SELECT * FROM audit_events WHERE id > @after_id ORDER BY id LIMIT @max_count;
