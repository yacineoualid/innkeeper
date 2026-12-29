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
JOIN people_of_resellers m ON m.reseller_id = c.reseller_id AND m.user_id = @user_id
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
    coalesce((SELECT m.role FROM people_of_resellers m WHERE m.reseller_id = o.reseller_id AND m.user_id = @user_id), '')::text AS in_reseller
FROM organizations o WHERE o.id = @customer_id AND o.kind = 'customer';

-- name: RoleInReseller :one
SELECT m.role FROM people_of_resellers m JOIN resellers r ON r.organization_id = m.reseller_id
WHERE m.reseller_id = @reseller_id AND m.user_id = @user_id;

-- name: SuspendedByHost :one
-- As before, for the reseller: their own reason does not hold them up.
SELECT EXISTS (SELECT 1 FROM suspensions WHERE account_id = @account_id AND kind IN ('staff', 'fraud'))::boolean;

-- name: ResellerOf :one
-- Who looks after the customer who has a project, or after a customer.
SELECT o.reseller_id FROM organizations o
WHERE o.kind = 'customer' AND (o.id = @customer_id::uuid OR o.id = (SELECT a.customer_id FROM hosting_accounts a WHERE a.id = @project_id::uuid));

-- name: BuysHere :one
-- Whether somebody sells to a customer here, or to the one who has a project: the host to all of its own, and a
-- reseller who does so to theirs. Whoever bought something before still sees it.
SELECT (o.reseller_id IS NOT DISTINCT FROM (SELECT s.reseller_id FROM sellers s WHERE s.id = seller_of_customer(o.id))
    OR EXISTS (SELECT 1 FROM subscriptions s WHERE s.customer_id = o.id) OR EXISTS (SELECT 1 FROM invoices i WHERE i.customer_id = o.id))::boolean AS buys
FROM organizations o
WHERE o.kind = 'customer' AND (o.id = @customer_id::uuid OR o.id = (SELECT a.customer_id FROM hosting_accounts a WHERE a.id = @project_id::uuid));

-- name: ResellerOfHook :one
SELECT reseller_id FROM hooks WHERE id = @id;

-- name: ResellerOfDelivery :one
SELECT k.reseller_id FROM hook_deliveries d JOIN hooks k ON k.id = d.hook_id WHERE d.id = @id;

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

-- name: SellersOf :many
-- The firms to which some things of a kind belong, and whose these are: NULL for the host's (ADR-0069).
SELECT DISTINCT x.seller_id, f.reseller_id FROM (
    SELECT t.id AS seller_id FROM sellers t WHERE @kind::text = 'seller' AND t.id = ANY(@ids::uuid[])
    UNION ALL
    SELECT b.seller_id FROM organizations t JOIN brands b ON b.id = t.brand_id WHERE @kind = 'customer' AND t.kind = 'customer' AND t.id = ANY(@ids)
    UNION ALL
    SELECT b.seller_id FROM hosting_accounts t JOIN organizations o ON o.id = t.customer_id JOIN brands b ON b.id = o.brand_id WHERE @kind = 'project' AND t.id = ANY(@ids)
    UNION ALL
    SELECT t.seller_id FROM products t WHERE @kind = 'product' AND t.id = ANY(@ids)
    UNION ALL
    SELECT p.seller_id FROM product_prices t JOIN products p ON p.id = t.product_id WHERE @kind = 'price' AND t.id = ANY(@ids)
    UNION ALL
    SELECT t.seller_id FROM vouchers t WHERE @kind = 'voucher' AND t.id = ANY(@ids)
    UNION ALL
    SELECT t.seller_id FROM terms t WHERE @kind = 'terms' AND t.id = ANY(@ids)
    UNION ALL
    SELECT t.seller_id FROM tax_rates t WHERE @kind = 'tax_rate' AND t.id = ANY(@ids)
    UNION ALL
    SELECT p.seller_id FROM subscriptions t JOIN products p ON p.id = t.product_id WHERE @kind = 'subscription' AND t.id = ANY(@ids)
    UNION ALL
    SELECT t.seller_id FROM invoices t WHERE @kind = 'invoice' AND t.id = ANY(@ids)
    UNION ALL
    SELECT t.seller_id FROM bank_entries t WHERE @kind = 'bank_entry' AND t.id = ANY(@ids)
    UNION ALL
    SELECT t.seller_id FROM orders t WHERE @kind = 'order' AND t.id = ANY(@ids)
    UNION ALL
    SELECT t.seller_id FROM cancellations t WHERE @kind = 'cancellation' AND t.id = ANY(@ids)
    UNION ALL
    SELECT t.seller_id FROM withdrawals t WHERE @kind = 'withdrawal' AND t.id = ANY(@ids)
    UNION ALL
    SELECT p.seller_id FROM price_changes t JOIN product_prices f ON f.id = t.from_price_id JOIN products p ON p.id = f.product_id WHERE @kind = 'price_change' AND t.id = ANY(@ids)
    UNION ALL
    SELECT t.seller_id FROM unwelcome t WHERE @kind = 'unwelcome' AND t.id = ANY(@ids)
    UNION ALL
    SELECT t.seller_id FROM payment_services t WHERE @kind = 'payment_service' AND t.id = ANY(@ids)
    UNION ALL
    SELECT t.seller_id FROM ledger_movements t WHERE @kind = 'movement' AND t.id = ANY(@ids)
) x JOIN sellers f ON f.id = x.seller_id;
