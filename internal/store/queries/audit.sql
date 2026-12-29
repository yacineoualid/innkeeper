-- SPDX-License-Identifier: AGPL-3.0-only

-- name: LockAuditLog :exec
-- Serialises appends, so each event links to the one before it.
SELECT pg_advisory_xact_lock(7307779136271869249);

-- name: LastAuditHash :one
SELECT hash FROM audit_events ORDER BY id DESC LIMIT 1;

-- name: InsertAuditEvent :one
INSERT INTO audit_events (
    occurred_at, actor_user_id, actor_ip, action, target_type, target_id, details, prev_hash, hash, seller_id
) VALUES (
    @occurred_at, @actor_user_id, @actor_ip, @action, @target_type, @target_id, @details, @prev_hash, @hash, sqlc.narg('seller_id')
)
RETURNING id;

-- name: ListAuditEvents :many
SELECT * FROM audit_events WHERE id > @after_id ORDER BY id LIMIT @max_count;

-- name: ListAuditEventsNewestFirst :many
-- A page of events older than before_id (0 for the newest), with the actor's
-- current name and email address, and the reseller of whose sales one is.
SELECT
    e.id, e.occurred_at, e.actor_user_id, e.actor_ip, e.action,
    e.target_type, e.target_id, e.details,
    u.name AS actor_name, u.email AS actor_email, coalesce(u.program, false)::boolean AS actor_is_program,
    (s.reseller_id IS NOT NULL)::boolean AS of_reseller, coalesce(r.name, '')::text AS reseller_name
FROM audit_events e
LEFT JOIN users u ON u.id = e.actor_user_id
LEFT JOIN sellers s ON s.id = e.seller_id
LEFT JOIN organizations r ON r.id = s.reseller_id
WHERE (@before_id::bigint = 0 OR e.id < @before_id::bigint)
ORDER BY e.id DESC
LIMIT @max_count;
