-- SPDX-License-Identifier: AGPL-3.0-only
-- Plans, and what projects may have (ADR-0035).

-- name: ListPlans :many
-- With how many projects have each, removed ones left out. A zero ID is all.
SELECT sqlc.embed(p), (SELECT count(*) FROM hosting_accounts a WHERE a.plan_id = p.id AND a.removed_at IS NULL)::integer AS projects
FROM plans p
WHERE @id::uuid = '00000000-0000-0000-0000-000000000000' OR p.id = @id
ORDER BY (SELECT l.most FROM plan_limits l WHERE l.plan_id = p.id AND l.kind = 'memory'), lower(p.name);

-- name: ListPlanLimits :many
SELECT * FROM plan_limits WHERE plan_id = ANY (@plan_ids::uuid[]);

-- name: LockPlan :one
SELECT * FROM plans WHERE id = @id FOR UPDATE;

-- name: InsertPlan :one
INSERT INTO plans (name, description, created_at, updated_at) VALUES (@name, @description, @now, @now)
RETURNING *;

-- name: UpdatePlan :exec
UPDATE plans SET name = @name, description = @description, updated_at = @now WHERE id = @id;

-- name: DeletePlan :exec
DELETE FROM plans WHERE id = @id;

-- name: DeletePlanLimits :exec
DELETE FROM plan_limits WHERE plan_id = @plan_id;

-- name: InsertPlanLimit :exec
INSERT INTO plan_limits (plan_id, kind, most) VALUES (@plan_id, @kind, @most);

-- name: LockProjectsOfPlan :many
-- With those that are removed and can come back, in one order for everybody.
SELECT * FROM hosting_accounts WHERE plan_id = @plan_id ORDER BY id FOR UPDATE;

-- name: LivingProjectsOfPlan :many
SELECT id FROM hosting_accounts WHERE plan_id = @plan_id AND removed_at IS NULL;

-- name: LimitsOfProjects :many
-- What projects may have: their own limits, and those of their plans for all
-- else.
SELECT a.id AS account_id, l.kind, l.most, true AS own
FROM hosting_accounts a JOIN project_limits l ON l.account_id = a.id
WHERE a.id = ANY (@account_ids::uuid[])
UNION ALL
SELECT a.id, l.kind, l.most, false
FROM hosting_accounts a JOIN plan_limits l ON l.plan_id = a.plan_id
WHERE a.id = ANY (@account_ids)
    AND NOT EXISTS (SELECT 1 FROM project_limits o WHERE o.account_id = a.id AND o.kind = l.kind);

-- name: UsedByProjects :many
-- What projects have of what is counted. Redirects to a site's own domain do
-- not count, nor does anything that is being removed.
SELECT a.id AS account_id, a.name,
    (SELECT count(*) FROM sites s WHERE s.account_id = a.id AND s.removed_at IS NULL) AS sites,
    (SELECT count(*) FROM site_domains d JOIN sites s ON s.id = d.site_id
        WHERE s.account_id = a.id AND s.removed_at IS NULL AND d.redirect_to IS NULL) AS domains,
    (SELECT count(*) FROM databases d WHERE d.account_id = a.id AND d.removed_at IS NULL) AS databases,
    (SELECT count(*) FROM processes p WHERE p.account_id = a.id AND p.removed_at IS NULL AND p.kind <> 'scheduled') AS apps,
    (SELECT count(*) FROM processes p WHERE p.account_id = a.id AND p.removed_at IS NULL AND p.kind = 'scheduled') AS jobs,
    (SELECT count(*) FROM container_apps c WHERE c.account_id = a.id AND c.removed_at IS NULL) AS container_apps,
    (SELECT count(*) FROM ssh_keys k WHERE k.account_id = a.id) AS ssh_keys,
    -- -1 where it was not measured.
    COALESCE((SELECT m.disk_used FROM project_samples m WHERE m.account_id = a.id AND m.minutes = 1 ORDER BY m.at DESC LIMIT 1), -1)::bigint AS disk_used
FROM hosting_accounts a
WHERE a.id = ANY (@account_ids::uuid[])
ORDER BY a.name;

-- name: SetProjectPlan :exec
UPDATE hosting_accounts SET plan_id = sqlc.narg('plan_id') WHERE id = @id;

-- name: DeleteProjectLimits :exec
DELETE FROM project_limits WHERE account_id = @account_id;

-- name: InsertProjectLimit :exec
INSERT INTO project_limits (account_id, kind, most) VALUES (@account_id, @kind, @most);

-- name: SetDomainsAdded :exec
UPDATE hosting_accounts SET domains_added = @domains_added, domains_since = @domains_since WHERE id = @id;
