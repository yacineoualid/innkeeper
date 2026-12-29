-- SPDX-License-Identifier: AGPL-3.0-only
-- Hosting accounts (ADR-0013).

-- name: InsertHostingAccount :one
INSERT INTO hosting_accounts (name, node_id, cpu_percent, memory_bytes, processes, disk_bytes, customer_id, subscription_id, created_by, created_at, updated_at)
VALUES (@name, @node_id, @cpu_percent, @memory_bytes, @processes, @disk_bytes, sqlc.narg('customer_id'), sqlc.narg('subscription_id'), @created_by, @now, @now)
RETURNING *;

-- name: GetHostingAccount :one
SELECT * FROM hosting_accounts WHERE id = @id;

-- name: ListHostingAccounts :many
SELECT a.id, a.name, a.uid, a.node_id, a.generation, a.cpu_percent, a.memory_bytes, a.processes, a.disk_bytes,
    a.created_at, a.updated_at, a.removed_at, a.leaving_since, a.removal_problem, a.held, a.customer_id, c.name AS customer_name,
    a.suspended_at, EXISTS (SELECT 1 FROM suspensions s WHERE s.account_id = a.id AND s.kind IN ('staff', 'fraud', 'reseller'))::boolean AS suspended_by_staff,
    -- For the people of the reseller: whether anybody else than they suspended it, and whether the host did.
    EXISTS (SELECT 1 FROM suspensions s WHERE s.account_id = a.id AND s.kind <> 'reseller')::boolean AS suspended_by_others,
    EXISTS (SELECT 1 FROM suspensions s WHERE s.account_id = a.id AND s.kind IN ('staff', 'fraud'))::boolean AS suspended_by_host,
    a.plan_id, p.name AS plan_name,
    COALESCE((SELECT u.name FROM elsewhere_services e JOIN users u ON u.id = e.program_id WHERE e.project_id = a.id), '')::text AS sold_in,
    -- What lets that person in: roles in the customer, and in the project.
    COALESCE((SELECT m.role FROM memberships m WHERE m.organization_id = a.customer_id AND m.user_id = @person::uuid), '')::text AS customer_role,
    COALESCE((SELECT p.role FROM project_members p WHERE p.account_id = a.id AND p.user_id = @person), '')::text AS guest_role,
    COALESCE((SELECT m.role FROM memberships m WHERE m.organization_id = c.reseller_id AND m.user_id = @person), '')::text AS reseller_role,
    c.reseller_id, coalesce((SELECT r.name FROM organizations r WHERE r.id = c.reseller_id), '')::text AS reseller_name,
    EXISTS (SELECT 1 FROM restores r WHERE r.account_id = a.id AND r.state IN ('waiting', 'running')) AS restoring,
    n.name AS node_name, n.removed_at AS node_removed_at,
    (o.object_id IS NOT NULL)::boolean AS placed,
    COALESCE(o.generation, 0)::bigint AS placed_generation,
    COALESCE(o.observed_generation, 0)::bigint AS observed_generation,
    COALESCE(o.state, '')::text AS state,
    COALESCE(o.reason, '')::text AS reason,
    COALESCE(o.message, '')::text AS message,
    q.report AS quotas_report,
    -- -1 where it was not measured.
    COALESCE(m.at, 'epoch')::timestamptz AS measured_at, COALESCE(m.disk_used, -1)::bigint AS disk_used,
    COALESCE(m.files, 0)::bigint AS files, COALESCE(m.files_limit, 0)::bigint AS files_limit
FROM hosting_accounts a
JOIN nodes n ON n.id = a.node_id
LEFT JOIN organizations c ON c.id = a.customer_id
LEFT JOIN plans p ON p.id = a.plan_id
LEFT JOIN node_objects o ON o.node_id = a.node_id AND o.kind = 'account' AND o.object_id = a.id
LEFT JOIN node_objects q ON q.node_id = a.node_id AND q.kind = 'quotas' AND q.object_id = a.node_id
LEFT JOIN LATERAL (
    -- The last minute that was measured.
    SELECT s.at, s.disk_used, s.files, s.files_limit FROM project_samples s
    WHERE s.account_id = a.id AND s.minutes = 1 ORDER BY s.at DESC LIMIT 1
) m ON true
WHERE a.deleted_at IS NULL AND (@id::uuid = '00000000-0000-0000-0000-000000000000' OR a.id = @id)
    -- Only those that the person is let into (ADR-0034), or those of the
    -- customer that somebody looks at, or all.
    AND (NOT @only_theirs::boolean OR a.customer_id = sqlc.narg('customer_id')::uuid
        OR EXISTS (SELECT 1 FROM memberships m WHERE m.organization_id = a.customer_id AND m.user_id = @person)
        OR EXISTS (SELECT 1 FROM project_members p WHERE p.account_id = a.id AND p.user_id = @person))
    -- Those of a reseller's customers.
    AND (sqlc.narg('reseller_id')::uuid IS NULL OR c.reseller_id = sqlc.narg('reseller_id'))
ORDER BY a.name;

-- name: UpdateHostingAccountLimits :one
UPDATE hosting_accounts
SET cpu_percent = @cpu_percent, memory_bytes = @memory_bytes, processes = @processes, disk_bytes = @disk_bytes,
    generation = generation + 1, updated_at = @now
WHERE id = @id AND removed_at IS NULL
RETURNING *;

-- name: TouchHostingAccount :one
-- Its server is to learn of something else about it.
UPDATE hosting_accounts SET generation = generation + 1, updated_at = @now WHERE id = @id AND removed_at IS NULL RETURNING generation;

-- name: SaveSuspension :exec
-- One that there is already gets another text, and keeps its time.
INSERT INTO suspensions (account_id, kind, at, by, reason, ground, basis, because, found, for_good)
VALUES (@account_id, @kind, @now, sqlc.narg('by'), @reason, @ground, @basis, @because, @found, @for_good)
ON CONFLICT (account_id, kind) DO UPDATE SET by = sqlc.narg('by'), reason = @reason, ground = @ground, basis = @basis, because = @because, found = @found, for_good = @for_good;

-- name: DeleteSuspension :execrows
DELETE FROM suspensions WHERE account_id = @account_id AND kind = @kind;

-- name: ListSuspensions :many
-- Why projects are suspended, what people should read first at the top.
SELECT sqlc.embed(s), COALESCE(u.name, '')::text AS by_name FROM suspensions s LEFT JOIN users u ON u.id = s.by
WHERE s.account_id = ANY (@account_ids::uuid[]) ORDER BY s.account_id, array_position(ARRAY['staff', 'above', 'reseller', 'fraud', 'elsewhere', 'unpaid', 'ended'], s.kind);

-- name: ResellersReasonsToStaff :exec
-- Projects that come from a reseller to the host stay suspended for what the reseller wrote, and it
-- is the staff who let them go on. Where these have a reason already, that one stays.
UPDATE suspensions s SET kind = 'staff' WHERE s.kind = 'reseller' AND s.account_id = ANY (@account_ids::uuid[])
    AND NOT EXISTS (SELECT 1 FROM suspensions o WHERE o.account_id = s.account_id AND o.kind = 'staff');

-- name: ForgetResellersReasons :exec
-- Those of projects that the staff have suspended, too.
DELETE FROM suspensions WHERE kind = 'reseller' AND account_id = ANY (@account_ids::uuid[]);

-- name: WarningsToReseller :exec
-- What a bank said of the card with which somebody paid their reseller is no matter of the next one's Stripe:
-- it stays as a reason of whoever looks after them, first as the reseller's.
UPDATE suspensions s SET kind = 'reseller' WHERE s.kind = 'fraud' AND s.account_id = ANY (@account_ids::uuid[])
    AND NOT EXISTS (SELECT 1 FROM suspensions o WHERE o.account_id = s.account_id AND o.kind = 'reseller');

-- name: ForgetWarnings :exec
DELETE FROM suspensions WHERE kind = 'fraud' AND account_id = ANY (@account_ids::uuid[]);

-- name: CustomerOwes :one
-- Whether one of a customer's projects is suspended because a bill is not paid, or they are stopped as a reseller for that, or a product
-- ended for that, and the bill is still open.
SELECT (EXISTS (SELECT 1 FROM suspensions s JOIN hosting_accounts a ON a.id = s.account_id
        WHERE s.kind = 'unpaid' AND a.customer_id = @customer_id::uuid AND a.removed_at IS NULL)
    OR EXISTS (SELECT 1 FROM reseller_stops s WHERE s.kind = 'unpaid' AND s.reseller_id = @customer_id::uuid)
    OR EXISTS (SELECT 1 FROM late_bills l JOIN invoices i ON i.id = l.invoice_id
        WHERE l.ended_on IS NOT NULL AND i.customer_id = @customer_id::uuid AND (SELECT sum(e.amount) FROM ledger_entries e WHERE e.invoice_id = i.id) > 0))::boolean;

-- name: CustomerWarned :one
-- Whether projects of a customer are suspended because a bank warned of their card, or they are stopped as
-- a reseller for that.
SELECT (EXISTS (SELECT 1 FROM suspensions s JOIN hosting_accounts a ON a.id = s.account_id
        WHERE s.kind = 'fraud' AND a.customer_id = @customer_id::uuid AND a.removed_at IS NULL)
    OR EXISTS (SELECT 1 FROM reseller_stops s WHERE s.kind = 'fraud' AND s.reseller_id = @customer_id::uuid))::boolean;

-- name: SuspendHostingAccount :one
-- One that is suspended already gets another reason.
UPDATE hosting_accounts
SET suspended_at = COALESCE(suspended_at, @now::timestamptz), suspended_by = @by, suspended_for = @reason,
    generation = generation + 1, updated_at = @now
WHERE id = @id
RETURNING *;

-- name: ResumeHostingAccount :one
UPDATE hosting_accounts
SET suspended_at = NULL, suspended_by = NULL, suspended_for = '', ended_with = NULL, generation = generation + 1, updated_at = @now
WHERE id = @id
RETURNING *;

-- name: RemoveHostingAccount :one
-- With kept_until, its backups and rows are kept until then.
UPDATE hosting_accounts
SET removed_at = @now::timestamptz, generation = generation + 1, updated_at = @now, kept_until = sqlc.narg('kept_until'),
    leaving_since = NULL, leaving_by = NULL, removal_problem = '', held = false
WHERE id = @id AND removed_at IS NULL
RETURNING *;

-- name: MarkHostingAccountDeleted :execrows
UPDATE hosting_accounts SET deleted_at = @now::timestamptz
WHERE id = @id AND removed_at IS NOT NULL AND deleted_at IS NULL;

-- name: WebServers :many
-- Servers that can take new accounts, with how many they have and their
-- facts.
SELECT n.id, n.name, n.last_seen_at, n.enrolled_at, n.facts, q.report AS quotas_report, count(a.id)::integer AS accounts
FROM nodes n
LEFT JOIN hosting_accounts a ON a.node_id = n.id AND a.deleted_at IS NULL
LEFT JOIN node_objects q ON q.node_id = n.id AND q.kind = 'quotas' AND q.object_id = n.id
WHERE n.removed_at IS NULL AND 'web' = ANY (n.roles)
GROUP BY n.id, q.report
ORDER BY n.enrolled_at;

-- name: BumpHostingAccount :exec
-- What the account's server must apply changed, such as its SSH keys.
UPDATE hosting_accounts SET generation = generation + 1, updated_at = @now
WHERE id = @id AND removed_at IS NULL;
