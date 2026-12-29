-- SPDX-License-Identifier: AGPL-3.0-only
-- Whose project is whose (ADR-0034).

-- name: ProjectOf :one
-- The project that has a thing of the given kind.
SELECT a.id FROM hosting_accounts a WHERE @kind::text = 'project' AND a.id = @id::uuid
UNION ALL
SELECT t.account_id FROM sites t WHERE @kind = 'site' AND t.id = @id
UNION ALL
SELECT t.account_id FROM processes t WHERE @kind = 'process' AND t.id = @id
UNION ALL
SELECT t.account_id FROM container_apps t WHERE @kind = 'container_app' AND t.id = @id
UNION ALL
SELECT t.account_id FROM databases t WHERE @kind = 'database' AND t.id = @id
UNION ALL
SELECT t.account_id FROM database_users t WHERE @kind = 'database_user' AND t.id = @id
UNION ALL
SELECT t.account_id FROM ssh_keys t WHERE @kind = 'ssh_key' AND t.id = @id
UNION ALL
SELECT t.account_id FROM ftp_accounts t WHERE @kind = 'ftp_account' AND t.id = @id
UNION ALL
SELECT t.account_id FROM backups t WHERE @kind = 'backup' AND t.id = @id AND t.account_id IS NOT NULL
UNION ALL
SELECT t.account_id FROM zones t WHERE @kind = 'zone' AND t.id = @id
UNION ALL
SELECT t.account_id FROM mail_domains t WHERE @kind = 'mail_domain' AND t.id = @id
UNION ALL
SELECT d.account_id FROM mailboxes t JOIN mail_domains d ON d.id = t.domain_id WHERE @kind = 'mailbox' AND t.id = @id;

-- name: RolesInProject :many
-- What lets a person into a project: a role in the customer that has it, one in
-- the project itself, and one in the reseller who looks after that customer.
SELECT m.role, 'customer'::text AS in_what, (a.suspended_at IS NOT NULL)::boolean AS suspended,
    EXISTS (SELECT 1 FROM suspensions s WHERE s.account_id = a.id AND s.kind IN ('staff', 'fraud', 'reseller'))::boolean AS by_staff FROM hosting_accounts a
JOIN memberships m ON m.organization_id = a.customer_id AND m.user_id = @user_id
WHERE a.id = @account_id
UNION ALL
SELECT p.role, 'project' AS in_what, (a.suspended_at IS NOT NULL)::boolean AS suspended,
    EXISTS (SELECT 1 FROM suspensions s WHERE s.account_id = a.id AND s.kind IN ('staff', 'fraud', 'reseller'))::boolean AS by_staff FROM project_members p
JOIN hosting_accounts a ON a.id = p.account_id
WHERE p.account_id = @account_id AND p.user_id = @user_id
UNION ALL
-- What the reseller suspended themselves does not hold them up.
SELECT m.role, 'reseller' AS in_what, EXISTS (SELECT 1 FROM suspensions s WHERE s.account_id = a.id AND s.kind <> 'reseller')::boolean AS suspended,
    EXISTS (SELECT 1 FROM suspensions s WHERE s.account_id = a.id AND s.kind IN ('staff', 'fraud'))::boolean AS by_staff FROM hosting_accounts a
JOIN organizations c ON c.id = a.customer_id
JOIN memberships m ON m.organization_id = c.reseller_id AND m.user_id = @user_id
WHERE a.id = @account_id;

-- name: ResellerIsStopped :one
SELECT EXISTS (SELECT 1 FROM reseller_stops WHERE reseller_id = @reseller_id)::boolean;

-- name: SuspendedByStaff :one
-- Whether the staff, or the reseller who looks after its customer, have a reason of their own to keep
-- a project suspended, or a bank warned them of its customer.
SELECT EXISTS (SELECT 1 FROM suspensions WHERE account_id = @account_id AND kind IN ('staff', 'fraud', 'reseller'))::boolean;

-- name: RolesInCustomer :one
-- What somebody is in a customer, and in the reseller who looks after it; empty for nothing.
SELECT coalesce((SELECT m.role FROM memberships m WHERE m.organization_id = o.id AND m.user_id = @user_id), '')::text AS in_customer,
    coalesce((SELECT m.role FROM memberships m WHERE m.organization_id = o.reseller_id AND m.user_id = @user_id), '')::text AS in_reseller
FROM organizations o WHERE o.id = @customer_id AND o.kind = 'customer';

-- name: RoleInReseller :one
SELECT m.role FROM memberships m JOIN resellers r ON r.organization_id = m.organization_id
WHERE m.organization_id = @reseller_id AND m.user_id = @user_id;

-- name: SuspendedByHost :one
-- As before, for the reseller: their own reason does not hold them up.
SELECT EXISTS (SELECT 1 FROM suspensions WHERE account_id = @account_id AND kind IN ('staff', 'fraud'))::boolean;

-- name: ResellerOf :one
-- Who looks after the customer who has a project, or after a customer.
SELECT o.reseller_id FROM organizations o
WHERE o.kind = 'customer' AND (o.id = @customer_id::uuid OR o.id = (SELECT a.customer_id FROM hosting_accounts a WHERE a.id = @project_id::uuid));

-- name: BuysFromHost :one
-- Whether a customer, or the one who has a project, has to do with what the host sells: all of the host's
-- own, and those of a reseller who bought something before.
SELECT (o.reseller_id IS NULL OR EXISTS (SELECT 1 FROM subscriptions s WHERE s.customer_id = o.id) OR EXISTS (SELECT 1 FROM invoices i WHERE i.customer_id = o.id))::boolean AS buys
FROM organizations o
WHERE o.kind = 'customer' AND (o.id = @customer_id::uuid OR o.id = (SELECT a.customer_id FROM hosting_accounts a WHERE a.id = @project_id::uuid));

-- name: ResellerOfPlan :one
SELECT reseller_id FROM plans WHERE id = @id;

-- name: GetSessionNow :one
-- As GetActiveSession, for a session that somebody has something open in.
SELECT s.id, s.user_id, u.email, u.name, s.verified_at,
    COALESCE((
        SELECT m.role FROM memberships m
        JOIN organizations o ON o.id = m.organization_id AND o.kind = 'host'
        WHERE m.user_id = u.id
    ), '')::text AS host_role
FROM sessions s
JOIN users u ON u.id = s.user_id
WHERE s.id = @id AND s.revoked_at IS NULL AND s.expires_at > @now AND u.disabled_at IS NULL;

-- name: GetLook :one
-- A look at a customer's panel that is not over, from the browser that began it.
SELECT l.id, l.customer_id, l.project_id, l.ends_at, o.name AS customer_name
FROM customer_looks l JOIN organizations o ON o.id = l.customer_id
WHERE l.id = @id AND l.user_id = @user_id AND l.session_id = @session_id AND l.ended_at IS NULL AND l.ends_at > @now::timestamptz;
