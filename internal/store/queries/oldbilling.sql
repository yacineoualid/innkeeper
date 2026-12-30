-- SPDX-License-Identifier: AGPL-3.0-only

-- name: GetOldBilling :one
SELECT * FROM old_billings WHERE seller_id = $1;

-- name: LockOldBilling :one
SELECT * FROM old_billings WHERE seller_id = $1 FOR UPDATE;

-- name: BeginOldBilling :exec
INSERT INTO old_billings (seller_id, file_name, file_size, file_beginning, file_at, file_by, used_at)
VALUES (@seller_id, @name, @size, @beginning, @now, @by, @now)
ON CONFLICT (seller_id) DO UPDATE SET file_name = @name, file_size = @size, file_beginning = @beginning, file_at = @now, file_by = @by, reading_since = NULL, used_at = @now;

-- name: BeginToReadOldBilling :execrows
UPDATE old_billings SET reading_since = @now, used_at = @now WHERE seller_id = @seller_id AND file_name <> '' AND reading_since IS NULL;

-- name: SaveOldBook :exec
UPDATE old_billings SET book = @book, read_at = @now, read_by = file_by, problem = '', file_name = '', file_size = 0, file_beginning = '', file_at = NULL, file_by = NULL, reading_since = NULL, used_at = @now
WHERE seller_id = @seller_id;

-- name: SetOldBillingProblem :exec
-- The dump could not be read, or did not come. What was read before stays.
UPDATE old_billings SET problem = @problem, file_name = '', file_size = 0, file_beginning = '', file_at = NULL, file_by = NULL, reading_since = NULL WHERE seller_id = @seller_id;

-- name: SaveOldAnswers :exec
UPDATE old_billings SET answers = @answers, used_at = @now WHERE seller_id = @seller_id;

-- name: DeleteOldBilling :execrows
DELETE FROM old_billings WHERE seller_id = $1;

-- name: OldBillingsToForget :many
-- What nobody has used for so long, and uploads that nobody goes on with.
SELECT seller_id, (file_name <> '' AND used_at >= @unused_since::timestamptz)::boolean AS only_file FROM old_billings
WHERE used_at < @unused_since::timestamptz OR file_name <> '' AND reading_since IS NULL AND file_at < @stopped_since::timestamptz;

-- name: OldBillingsBeingRead :many
SELECT seller_id FROM old_billings WHERE reading_since IS NOT NULL;

-- name: OldBillingCustomers :many
-- The host's customers, with the addresses of their owners, and whether they buy from the firm that is asked for.
SELECT o.id, o.name, (b.seller_id = @seller_id::uuid)::boolean AS theirs, coalesce(w.emails, '{}')::text[] AS emails
FROM organizations o JOIN brands b ON b.id = o.brand_id
LEFT JOIN (SELECT m.organization_id, array_agg(lower(u.email)) AS emails FROM memberships m JOIN users u ON u.id = m.user_id WHERE m.role = 'owner' AND NOT u.program GROUP BY 1) w ON w.organization_id = o.id
WHERE o.kind = 'customer' AND o.reseller_id IS NULL ORDER BY lower(o.name), o.id;

-- name: OldBillingProjects :many
-- The projects of the host and of its customers, with all of their domains, and the name that they had on an old server.
SELECT a.id, a.name, a.customer_id, coalesce(w.domains, '{}')::text[] AS domains, coalesce(k.account_name, '')::text AS account
FROM hosting_accounts a LEFT JOIN organizations o ON o.id = a.customer_id
LEFT JOIN (SELECT s.account_id, array_agg(d.name) AS domains FROM site_domains d JOIN sites s ON s.id = d.site_id GROUP BY 1) w ON w.account_id = a.id
LEFT JOIN (SELECT DISTINCT ON (m.account_id) m.account_id, m.account_name FROM moves m WHERE m.account_id IS NOT NULL ORDER BY m.account_id, m.created_at DESC) k ON k.account_id = a.id
WHERE a.removed_at IS NULL AND o.reseller_id IS NULL ORDER BY a.name;

-- name: OldBillingClients :many
-- What the programs of the host have made for their clients.
SELECT c.program_id, c.number, c.customer_id FROM elsewhere_clients c JOIN programs p ON p.id = c.program_id WHERE p.customer_id IS NULL;

-- name: OldBillingServices :many
SELECT s.program_id, s.number::text AS number, s.project_id FROM elsewhere_services s JOIN programs p ON p.id = s.program_id JOIN hosting_accounts a ON a.id = s.project_id
WHERE p.customer_id IS NULL AND s.number IS NOT NULL AND a.removed_at IS NULL;

-- name: OldBillingProducts :many
SELECT id, name, kind FROM products WHERE seller_id = $1 AND shelf <> 'retired' ORDER BY lower(name);

-- name: OldBillingPlans :many
SELECT id, name FROM plans WHERE reseller_id IS NULL ORDER BY lower(name);

-- name: OldBillingResellerPlans :many
SELECT id, name FROM reseller_plans ORDER BY lower(name);

-- name: OldBillingPackages :many
SELECT DISTINCT ON (lower(name)) lower(name)::text AS name, plan_id FROM old_server_packages WHERE plan_id IS NOT NULL ORDER BY lower(name), plan_id;

-- name: OldBillingDomains :many
-- Domains that customers have here.
SELECT name, customer_id FROM domains WHERE state NOT IN ('lost', 'ended');

-- name: OldBillingUnsold :many
-- Domains in an account at a registrar that nobody has here.
SELECT u.name, u.ends_at FROM unsold_domains u JOIN registrars r ON r.id = u.registrar_id WHERE r.seller_id = $1 AND r.disconnected_at IS NULL AND NOT u.own;

-- name: OldBillingEndings :many
SELECT e.name FROM domain_endings e JOIN products p ON p.id = e.product_id WHERE p.seller_id = $1 AND p.shelf <> 'retired';

-- name: BeginToAskOldBilling :exec
-- Everybody is asked for again.
INSERT INTO old_words (seller_id, url, inside, key_sealed, asked_by, asking_since) VALUES (@seller_id, @url, @inside, @key_sealed, @asked_by, @now)
ON CONFLICT (seller_id) DO UPDATE SET url = @url, inside = @inside, key_sealed = @key_sealed, asked_by = @asked_by, asking_since = @now, asked_at = NULL, problem = '';

-- name: ForgetOldSaid :exec
DELETE FROM old_said WHERE seller_id = $1;

-- name: ForgetOldWords :exec
-- With a newer database, what was said of the last one is about another day.
DELETE FROM old_words WHERE seller_id = $1;

-- name: GetOldWords :one
SELECT * FROM old_words WHERE seller_id = $1;

-- name: LockOldWords :one
SELECT * FROM old_words WHERE seller_id = $1 FOR UPDATE;

-- name: OldBillingsToAsk :many
SELECT seller_id FROM old_words WHERE asking_since IS NOT NULL ORDER BY asking_since;

-- name: AddOldSaid :exec
INSERT INTO old_said (seller_id, client, owed, credit, whole, gone)
SELECT @seller_id, unnest(@clients::bigint[]), unnest(@owed::bigint[]), unnest(@credit::bigint[]), unnest(@whole::boolean[]), unnest(@gone::boolean[])
ON CONFLICT (seller_id, client) DO NOTHING;

-- name: ListOldSaid :many
SELECT client, owed, credit, whole, gone FROM old_said WHERE seller_id = $1;

-- name: EndOldAsking :exec
-- It is done, or stopped for a reason. The key goes either way.
UPDATE old_words SET asking_since = NULL, key_sealed = NULL, asked_at = @now, problem = @problem WHERE seller_id = @seller_id;

-- name: UseOldBilling :exec
UPDATE old_billings SET used_at = @now WHERE seller_id = @seller_id;
