-- SPDX-License-Identifier: AGPL-3.0-only
-- Resellers: customers who have customers (ADR-0068).

-- name: GetReseller :one
SELECT r.organization_id, r.since, o.name, o.brand_id FROM resellers r JOIN organizations o ON o.id = r.organization_id WHERE r.organization_id = @id;

-- name: LockReseller :one
-- One that stays a reseller until the end of the transaction. Locks no more than that: many can get
-- customers at the same time.
SELECT r.organization_id, r.since, o.name, o.brand_id FROM resellers r JOIN organizations o ON o.id = r.organization_id WHERE r.organization_id = @id FOR SHARE OF r;

-- name: LockResellerToEnd :one
SELECT r.organization_id, r.since, o.name FROM resellers r JOIN organizations o ON o.id = r.organization_id WHERE r.organization_id = @id FOR UPDATE OF r;

-- name: CustomerSoldElsewhere :one
-- A project of a customer's that a program of the host's sells, such as WHMCS; empty if there is none.
SELECT coalesce((SELECT a.name FROM elsewhere_services e JOIN hosting_accounts a ON a.id = e.project_id WHERE a.customer_id = @customer_id::uuid ORDER BY a.name LIMIT 1), '')::text;

-- name: ListResellers :many
SELECT r.organization_id AS id, r.since, o.name,
    (SELECT count(*) FROM organizations c WHERE c.reseller_id = o.id)::integer AS customers,
    (SELECT count(*) FROM hosting_accounts a JOIN organizations c ON c.id = a.customer_id WHERE c.reseller_id = o.id AND a.removed_at IS NULL)::integer AS projects
FROM resellers r JOIN organizations o ON o.id = r.organization_id
ORDER BY lower(o.name), o.id;

-- name: InsertReseller :exec
INSERT INTO resellers (organization_id, since) VALUES (@id, @now);

-- name: DeleteReseller :execrows
DELETE FROM resellers WHERE organization_id = @id;

-- name: CustomersOfReseller :one
SELECT count(*) FROM organizations WHERE reseller_id = @id::uuid;

-- name: LockCustomersOf :many
-- Those of a reseller, locked in the order of their names.
SELECT * FROM organizations WHERE reseller_id = @reseller_id::uuid ORDER BY lower(name), id FOR UPDATE;

-- name: SetResellerOfCustomer :exec
UPDATE organizations SET reseller_id = sqlc.narg('reseller_id') WHERE id = @id;
