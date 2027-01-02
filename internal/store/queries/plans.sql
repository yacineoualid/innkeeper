-- SPDX-License-Identifier: AGPL-3.0-only
-- Plans, and what projects may have (ADR-0035).

-- name: ListPlans :many
-- With how many projects have each, removed ones left out. One of anybody's, or with a zero ID all of
-- a reseller's, or of the host's.
SELECT sqlc.embed(p), (SELECT count(*) FROM hosting_accounts a WHERE a.plan_id = p.id AND a.removed_at IS NULL)::integer AS projects
FROM plans p
WHERE @id::uuid = '00000000-0000-0000-0000-000000000000' AND p.reseller_id IS NOT DISTINCT FROM sqlc.narg('reseller_id')::uuid OR p.id = @id
ORDER BY (SELECT l.most FROM plan_limits l WHERE l.plan_id = p.id AND l.kind = 'memory'), lower(p.name);

-- name: ListPlanLimits :many
SELECT * FROM plan_limits WHERE plan_id = ANY (@plan_ids::uuid[]);

-- name: LockPlan :one
SELECT * FROM plans WHERE id = @id FOR UPDATE;

-- name: InsertPlan :one
INSERT INTO plans (name, description, reseller_id, created_at, updated_at) VALUES (@name, @description, sqlc.narg('reseller_id'), @now, @now)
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

-- name: CeilingsOfProjects :many
-- What projects of resellers' customers can have at the most: the largest that the reseller may make.
-- NULL is no limit, and a kind that is not there is as in any plan that does not speak of it.
SELECT a.id AS account_id, l.kind, l.most
FROM hosting_accounts a JOIN organizations c ON c.id = a.customer_id
JOIN resellers r ON r.organization_id = c.reseller_id
JOIN reseller_plans p ON p.id = r.plan_id
JOIN plan_limits l ON l.plan_id = p.largest_id
WHERE a.id = ANY (@account_ids::uuid[]);

-- name: ProjectsUnderPlan :many
-- Those that get no more than a plan has, as it is the largest that their resellers may make.
SELECT a.id FROM hosting_accounts a JOIN organizations c ON c.id = a.customer_id
JOIN resellers r ON r.organization_id = c.reseller_id JOIN reseller_plans p ON p.id = r.plan_id
WHERE p.largest_id = @plan_id AND a.removed_at IS NULL ORDER BY a.id FOR UPDATE OF a;

-- name: ProjectsUnderResellerPlan :many
SELECT a.id FROM hosting_accounts a JOIN organizations c ON c.id = a.customer_id
JOIN resellers r ON r.organization_id = c.reseller_id
WHERE r.plan_id = @plan_id::uuid AND a.removed_at IS NULL ORDER BY a.id FOR UPDATE OF a;

-- name: ProjectsOfReseller :many
SELECT a.id FROM hosting_accounts a JOIN organizations c ON c.id = a.customer_id
WHERE c.reseller_id = @reseller_id::uuid AND a.removed_at IS NULL ORDER BY a.id FOR UPDATE OF a;

-- name: AllProjectsOfCustomer :many
-- With those that are removed and can come back.
SELECT * FROM hosting_accounts WHERE customer_id = @customer_id::uuid ORDER BY id FOR UPDATE;

-- name: UsedByProjects :many
-- What projects have of what is counted. Redirects to a site's own domain do
-- not count, nor does anything that is being removed.
SELECT a.id AS account_id, a.name,
    (SELECT count(*) FROM sites s WHERE s.account_id = a.id AND s.removed_at IS NULL AND NOT s.for_trying) AS sites,
    (SELECT count(*) FROM site_domains d JOIN sites s ON s.id = d.site_id
        WHERE s.account_id = a.id AND s.removed_at IS NULL AND d.redirect_to IS NULL
            -- The www name of a domain is not another one, also where it does not redirect.
            AND NOT (d.name LIKE 'www.%' AND EXISTS (SELECT 1 FROM site_domains w WHERE w.site_id = d.site_id AND 'www.' || w.name = d.name))) AS domains,
    (SELECT count(*) FROM zones z WHERE z.account_id = a.id AND z.removed_at IS NULL) AS zones,
    (SELECT count(*) FROM mail_domains m WHERE m.account_id = a.id AND m.removed_at IS NULL) AS mail_domains,
    (SELECT count(*) FROM mailboxes b JOIN mail_domains m ON m.id = b.domain_id WHERE m.account_id = a.id AND m.removed_at IS NULL) AS mailboxes,
    (SELECT count(*) FROM databases d WHERE d.account_id = a.id AND d.removed_at IS NULL
        AND NOT EXISTS (SELECT 1 FROM app_installations i JOIN sites s ON s.id = i.site_id WHERE i.database_id = d.id AND s.for_trying)) AS databases,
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

-- name: LimitsReached :many
-- What projects reached of their limits since some time: from the hours up to
-- the last full one, and from the minutes after it, which the hours may not have
-- yet.
SELECT m.account_id, COALESCE(sum(m.slowed), 0)::bigint AS slowed, COALESCE(sum(m.programs_ended), 0)::bigint AS programs_ended,
    COALESCE(sum(m.programs_refused), 0)::bigint AS programs_refused, COALESCE(sum(m.visitors_refused), 0)::bigint AS visitors_refused,
    COALESCE(sum(m.connections_full), 0)::bigint AS connections_full,
    COALESCE(sum(m.connections_refused), 0)::bigint AS connections_refused, COALESCE(sum(m.network_sent), 0)::bigint AS network_sent,
    COALESCE(sum(m.recipients_refused), 0)::bigint AS recipients_refused
FROM project_samples m
WHERE m.account_id = ANY (@account_ids::uuid[]) AND m.at >= @since
    AND (m.minutes = 60 AND m.at < @minutes_from::timestamptz OR m.minutes = 1 AND m.at >= @minutes_from)
GROUP BY m.account_id;

-- name: SitesSent :one
-- What the edge sent to the visitors of a project's sites since some time.
SELECT COALESCE(sum(m.sent), 0)::bigint AS sent
FROM site_samples m JOIN sites s ON s.id = m.site_id
WHERE s.account_id = @account_id AND m.at >= @since
    AND (m.minutes = 60 AND m.at < @minutes_from::timestamptz OR m.minutes = 1 AND m.at >= @minutes_from);

-- name: LatestProjectSample :one
SELECT seconds, cpu, memory, processes, at FROM project_samples
WHERE account_id = @account_id AND minutes = 1 AND at >= @since
ORDER BY at DESC LIMIT 1;

-- name: LimitsThatHarmed :many
-- The projects whose limits did harm since some time, and when that was last. Of
-- the last two days, all minutes are kept.
SELECT a.id, a.name, a.node_id, sum(m.programs_ended)::bigint AS programs_ended, sum(m.visitors_refused)::bigint AS visitors_refused,
    sum(m.connections_refused)::bigint AS connections_refused, sum(m.recipients_refused)::bigint AS recipients_refused, max(m.at)::timestamptz AS last_at
FROM project_samples m JOIN hosting_accounts a ON a.id = m.account_id
WHERE m.minutes = 1 AND m.at >= @since AND (m.programs_ended > 0 OR m.visitors_refused > 0 OR m.connections_refused > 0 OR m.recipients_refused > 0)
    AND a.removed_at IS NULL
GROUP BY a.id;

-- name: ListPlaces :many
-- A customer's places, with how many projects of the plan it has. Those that belong to a
-- product have a place of their own.
SELECT sqlc.embed(p), c.places, (
        SELECT count(*) FROM hosting_accounts a
        WHERE a.plan_id = p.id AND a.customer_id = c.customer_id AND a.removed_at IS NULL AND a.subscription_id IS NULL
    )::integer AS taken
FROM customer_places c JOIN plans p ON p.id = c.plan_id
WHERE c.customer_id = @customer_id
ORDER BY (SELECT l.most FROM plan_limits l WHERE l.plan_id = p.id AND l.kind = 'memory'), lower(p.name);

-- name: DeletePlaces :exec
DELETE FROM customer_places WHERE customer_id = @customer_id;

-- name: InsertPlaces :exec
INSERT INTO customer_places (customer_id, plan_id, places) VALUES (@customer_id, @plan_id, @places);

-- name: ProjectsMadeSince :one
-- How many projects a customer got since some time, those that are removed by
-- now as well.
SELECT count(*) FROM hosting_accounts WHERE customer_id = @customer_id AND created_at >= @since;

-- name: CustomersWithPlaces :one
SELECT count(*) FROM customer_places WHERE plan_id = @plan_id;

-- name: KeepPlansLimits :exec
-- Gives all projects that have a plan what it says as limits of their own, those
-- that are removed and can come back as well.
INSERT INTO project_limits (account_id, kind, most)
SELECT a.id, l.kind, l.most FROM hosting_accounts a JOIN plan_limits l ON l.plan_id = a.plan_id
ON CONFLICT (account_id, kind) DO NOTHING;

-- name: LeavePlans :execrows
UPDATE hosting_accounts SET plan_id = NULL WHERE plan_id IS NOT NULL;
