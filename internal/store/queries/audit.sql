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

-- name: LatelyIn :many
-- What happened in a project, the newest first, and with people what happened among those of its customer, too.
-- theirs says that whoever did it is one of the customer's people or was, or a program of theirs, and known that they
-- have an account here at all. What was before the project came to this customer is left out.
WITH gone AS MATERIALIZED (
    SELECT DISTINCT g.details ->> 'user' AS id FROM audit_events g
    WHERE g.action IN ('people.removed', 'people.left') AND (g.project_id = @project_id::uuid OR g.project_id IS NULL AND g.customer_id = @customer_id::uuid)
)
SELECT e.id, e.occurred_at, e.action, e.target_type, e.target_id, e.details, e.actor_user_id, (e.project_id IS NOT NULL)::boolean AS in_project,
    coalesce(u.name, '')::text AS actor_name, coalesce(u.program, false)::boolean AS program,
    (EXISTS (SELECT 1 FROM memberships m WHERE m.user_id = u.id AND m.organization_id = @customer_id::uuid)
        OR EXISTS (SELECT 1 FROM project_members m WHERE m.user_id = u.id AND m.account_id = @project_id::uuid)
        OR EXISTS (SELECT 1 FROM programs g WHERE g.id = u.id AND g.customer_id = @customer_id::uuid)
        OR coalesce(e.actor_user_id::text IN (SELECT id FROM gone), false))::boolean AS theirs,
    (u.id IS NOT NULL)::boolean AS known
FROM (
    (SELECT i.* FROM audit_events i
    WHERE i.project_id = @project_id::uuid AND i.customer_id IS NOT DISTINCT FROM nullif(@customer_id::uuid, '00000000-0000-0000-0000-000000000000')
        AND i.id < @before::bigint AND i.occurred_at >= @since AND i.occurred_at < @until AND i.action = ANY (@actions::text[])
    ORDER BY i.id DESC LIMIT @max_count)
    UNION ALL
    (SELECT i.* FROM audit_events i
    WHERE @people::boolean AND i.project_id IS NULL AND i.customer_id = @customer_id::uuid
        AND i.id < @before::bigint AND i.occurred_at >= @since AND i.occurred_at < @until AND i.action = ANY (@actions::text[])
    ORDER BY i.id DESC LIMIT @max_count)
) e
LEFT JOIN users u ON u.id = e.actor_user_id
ORDER BY e.id DESC LIMIT @max_count;

-- name: LastWordPressChanges :many
-- The newest update of WordPress of each of some sites, or what came after it: only the last one can be undone.
SELECT DISTINCT ON (target_id) target_id, id, action FROM audit_events
WHERE project_id = @project_id::uuid AND target_type = 'site' AND action = ANY (@actions::text[])
ORDER BY target_id, id DESC;

-- name: SitesOfProject :many
-- All of a project's sites, also those that were removed.
SELECT id, name, removed_at FROM sites WHERE account_id = @account_id ORDER BY created_at DESC, id;

-- name: ProjectOfWhom :one
SELECT a.id, a.name, a.customer_id, coalesce(o.name, '')::text AS customer_name,
    coalesce(b.name, '')::text AS brand_name
FROM hosting_accounts a LEFT JOIN organizations o ON o.id = a.customer_id
LEFT JOIN brands b ON b.id = coalesce(o.brand_id, '00000000-0000-4000-8000-000000000001')
WHERE a.id = @id AND a.removed_at IS NULL;
