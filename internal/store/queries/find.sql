-- SPDX-License-Identifier: AGPL-3.0-only
-- What somebody finds by what they type (ADR-0080). Each query is told whose things it may look at, and looks at no
-- others: all of the host's (everywhere), those of a reseller's customers (reseller_id), or some projects. needed are the
-- words that must be somewhere, whole, starts and parts what search_fit wants. A row more than most says that there is more.
-- The name of a project leads to what is in it only with by_project, and that of a customer with by_customer: a guest of a
-- project would find out by it whose the project is.

-- name: SearchPlain :one
-- Words as they are looked for: small letters without accents.
SELECT ARRAY(SELECT search_plain(w) FROM unnest(@words::text[]) WITH ORDINALITY AS x(w, n) ORDER BY n)::text[] AS words;

-- name: FindCustomers :many
WITH hit AS (
    SELECT o.id, o.name, search_fit(search_plain(o.name), @whole::text, @starts::text[], @parts::text[]) AS fit FROM organizations o
    WHERE o.kind = 'customer' AND (@everywhere::boolean OR o.reseller_id = sqlc.narg('reseller_id')::uuid) AND search_plain(o.name) LIKE ALL (@needed::text[])
    ORDER BY fit, lower(o.name), o.id LIMIT @most::integer)
SELECT h.id, h.name, h.fit, (SELECT count(*) FROM sites s JOIN hosting_accounts a ON a.id = s.account_id WHERE a.customer_id = h.id AND a.removed_at IS NULL AND s.removed_at IS NULL)::integer AS sites,
    coalesce((SELECT min(p.name) FROM hosting_accounts a JOIN plans p ON p.id = a.plan_id WHERE a.customer_id = h.id AND a.removed_at IS NULL HAVING count(DISTINCT p.id) = 1), '')::text AS plan
FROM hit h ORDER BY h.fit, lower(h.name), h.id;

-- name: FindPeople :many
-- People of customers, once for each customer that they are with.
SELECT u.id, u.name, u.email, o.id AS customer_id, o.name AS customer, search_fit(search_plain(u.name || ' ' || u.email), @whole::text, @starts::text[], @parts::text[]) AS fit
FROM memberships m JOIN users u ON u.id = m.user_id JOIN organizations o ON o.id = m.organization_id AND o.kind = 'customer'
WHERE NOT u.program AND (@everywhere::boolean OR o.reseller_id = sqlc.narg('reseller_id')::uuid)
    AND (sqlc.narg('customer_id')::uuid IS NULL OR o.id = sqlc.narg('customer_id'))
    AND search_plain(u.name || ' ' || u.email || ' ' || o.name) LIKE ALL (@needed::text[])
ORDER BY fit, lower(u.name), u.id, o.id LIMIT @most::integer;

-- name: FindProjects :many
SELECT p.id, p.name, p.customer_id, coalesce(o.name, '')::text AS customer, (p.suspended_at IS NOT NULL)::boolean AS suspended, coalesce(l.name, '')::text AS plan,
    search_fit(search_plain(p.name), @whole::text, @starts::text[], @parts::text[]) AS fit
FROM hosting_accounts p LEFT JOIN organizations o ON o.id = p.customer_id LEFT JOIN plans l ON l.id = p.plan_id
WHERE p.removed_at IS NULL AND (@everywhere::boolean OR p.id = ANY (@projects::uuid[]) OR o.reseller_id = sqlc.narg('reseller_id')::uuid)
    AND (sqlc.narg('customer_id')::uuid IS NULL OR p.customer_id = sqlc.narg('customer_id'))
    AND search_plain(p.name || ' ' || CASE WHEN @by_customer::boolean THEN coalesce(o.name, '') ELSE '' END) LIKE ALL (@needed::text[])
ORDER BY fit, p.name, p.id LIMIT @most::integer;

-- name: FindSites :many
-- A site has its own name, and those of its domains.
SELECT s.id, s.name, p.id AS project_id, p.name AS project, p.customer_id, coalesce(o.name, '')::text AS customer, coalesce(d.main, '')::text AS domain,
    (p.suspended_at IS NOT NULL)::boolean AS suspended, (s.lock_sha256 IS NOT NULL)::boolean AS locked,
    -- Only of one that is watched, and was asked.
    (s.watched AND c.site_id IS NOT NULL)::boolean AS asked, coalesce(c.problem, '')::text AS problem,
    search_fit(search_plain(s.name || ' ' || coalesce(d.names, '')), @whole::text, @starts::text[], @parts::text[]) AS fit
FROM sites s JOIN hosting_accounts p ON p.id = s.account_id LEFT JOIN organizations o ON o.id = p.customer_id LEFT JOIN site_checks c ON c.site_id = s.id
CROSS JOIN LATERAL (SELECT string_agg(name, ' ') AS names, min(name) FILTER (WHERE is_primary) AS main FROM site_domains WHERE site_id = s.id) d
WHERE s.removed_at IS NULL AND p.removed_at IS NULL AND (@everywhere::boolean OR p.id = ANY (@projects::uuid[]) OR o.reseller_id = sqlc.narg('reseller_id')::uuid)
    AND (sqlc.narg('customer_id')::uuid IS NULL OR p.customer_id = sqlc.narg('customer_id'))
    AND search_plain(s.name || ' ' || coalesce(d.names, '') || ' ' || CASE WHEN @by_project::boolean THEN p.name ELSE '' END || ' ' || CASE WHEN @by_customer::boolean THEN coalesce(o.name, '') ELSE '' END) LIKE ALL (@needed::text[])
ORDER BY fit, s.name, p.name, s.id LIMIT @most::integer;

-- name: FindDomains :many
-- Domains whose DNS is here, that have mail here, or that are registered here, each once in a project. The contracts of those
-- that are registered are for whoever may see them: everybody's (contracts), or those of some customers (payers).
WITH named AS (
    SELECT z.name, z.account_id AS project_id, NULL::uuid AS buyer, z.id AS zone_id, NULL::uuid AS domain_id, z.leads FROM zones z WHERE z.removed_at IS NULL
    UNION ALL
    SELECT m.name, m.account_id, NULL, NULL, NULL, m.leads FROM mail_domains m WHERE m.removed_at IS NULL
    UNION ALL
    -- Its project, unless somebody else has that by now.
    SELECT d.name, (SELECT a.id FROM hosting_accounts a WHERE a.id = d.project_id AND a.customer_id = d.customer_id), d.customer_id, NULL, d.id, '' FROM domains d WHERE d.state NOT IN ('lost', 'ended') AND (@contracts::boolean OR d.customer_id = ANY (@payers::uuid[]))
), seen AS (
    SELECT n.name, p.id AS project_id, coalesce(p.name, '')::text AS project, o.id AS customer_id, coalesce(o.name, '')::text AS customer, n.zone_id, n.domain_id, n.leads
    FROM named n LEFT JOIN hosting_accounts p ON p.id = n.project_id AND p.removed_at IS NULL LEFT JOIN organizations o ON o.id = coalesce(p.customer_id, n.buyer)
    WHERE (p.id IS NOT NULL OR n.buyer IS NOT NULL)
        AND (@everywhere::boolean OR p.id = ANY (@projects::uuid[]) OR o.reseller_id = sqlc.narg('reseller_id')::uuid OR n.buyer = ANY (@payers::uuid[]))
        AND (sqlc.narg('customer_id')::uuid IS NULL OR o.id = sqlc.narg('customer_id'))
        AND search_plain(n.name || ' ' || CASE WHEN @by_project::boolean THEN coalesce(p.name, '') ELSE '' END || ' ' || CASE WHEN @by_customer::boolean THEN coalesce(o.name, '') ELSE '' END) LIKE ALL (@needed::text[])
)
SELECT name, project_id, project, customer_id, customer, coalesce(min(zone_id::text), '')::text AS zone_id, coalesce(min(domain_id::text), '')::text AS domain_id,
    -- What the DNS says of the zone counts more than what it says of the mail.
    coalesce((array_agg(leads ORDER BY zone_id IS NULL, domain_id IS NOT NULL))[1], '')::text AS leads, search_fit(search_plain(name), @whole::text, @starts::text[], @parts::text[]) AS fit
FROM seen GROUP BY name, project_id, project, customer_id, customer ORDER BY fit, name, project LIMIT @most::integer;

-- name: FindMail :many
-- Mailboxes, and addresses whose mail is sent on.
WITH named AS (
    SELECT b.id, b.name || '@' || m.name AS address, b.size_bytes, m.id AS domain_id, m.account_id FROM mailboxes b JOIN mail_domains m ON m.id = b.domain_id WHERE m.removed_at IS NULL
    UNION ALL
    SELECT a.id, a.name || '@' || m.name, 0, m.id, m.account_id FROM mail_addresses a JOIN mail_domains m ON m.id = a.domain_id WHERE m.removed_at IS NULL
), hit AS (
    SELECT n.*, p.name AS project, p.node_id, p.customer_id, coalesce(o.name, '')::text AS customer, search_fit(search_plain(n.address), @whole::text, @starts::text[], @parts::text[]) AS fit
    FROM named n JOIN hosting_accounts p ON p.id = n.account_id LEFT JOIN organizations o ON o.id = p.customer_id
    WHERE p.removed_at IS NULL AND (@everywhere::boolean OR p.id = ANY (@projects::uuid[]) OR o.reseller_id = sqlc.narg('reseller_id')::uuid)
        AND (sqlc.narg('customer_id')::uuid IS NULL OR p.customer_id = sqlc.narg('customer_id'))
        AND search_plain(n.address || ' ' || CASE WHEN @by_project::boolean THEN p.name ELSE '' END || ' ' || CASE WHEN @by_customer::boolean THEN coalesce(o.name, '') ELSE '' END) LIKE ALL (@needed::text[])
    ORDER BY fit, n.address, n.id LIMIT @most::integer)
SELECT h.id, h.address::text AS address, h.size_bytes::bigint AS size_bytes, h.account_id AS project_id, h.project, h.customer_id, h.customer, h.fit, r.report
FROM hit h LEFT JOIN node_objects r ON r.node_id = h.node_id AND r.kind = 'mail_domain' AND r.object_id = h.domain_id AND NOT r.deleted ORDER BY h.fit, h.address, h.id;

-- name: FindDatabasesAndApps :many
-- Of those that run in a project: what kind each is, and for a database its engine.
WITH named AS (
    SELECT d.id, d.name, d.account_id, 'database' AS kind, d.engine FROM databases d WHERE d.removed_at IS NULL
    UNION ALL
    SELECT r.id, r.name, r.account_id, 'process', '' FROM processes r WHERE r.removed_at IS NULL
    UNION ALL
    SELECT c.id, c.name, c.account_id, 'container', '' FROM container_apps c WHERE c.removed_at IS NULL
)
SELECT n.id, n.name, n.kind::text AS kind, n.engine::text AS engine, p.id AS project_id, p.name AS project, p.customer_id, coalesce(o.name, '')::text AS customer,
    search_fit(search_plain(n.name), @whole::text, @starts::text[], @parts::text[]) AS fit
FROM named n JOIN hosting_accounts p ON p.id = n.account_id LEFT JOIN organizations o ON o.id = p.customer_id
WHERE (n.kind = 'database') = @databases::boolean AND p.removed_at IS NULL AND (@everywhere::boolean OR p.id = ANY (@projects::uuid[]) OR o.reseller_id = sqlc.narg('reseller_id')::uuid)
    AND (sqlc.narg('customer_id')::uuid IS NULL OR p.customer_id = sqlc.narg('customer_id'))
    AND search_plain(n.name || ' ' || n.engine || ' ' || CASE WHEN @by_project::boolean THEN p.name ELSE '' END || ' ' || CASE WHEN @by_customer::boolean THEN coalesce(o.name, '') ELSE '' END) LIKE ALL (@needed::text[])
ORDER BY fit, n.name, p.name, n.id LIMIT @most::integer;

-- name: FindTickets :many
-- By their number and what they are about, and not by what is written in them. For somebody who is not on the staff those that
-- they may read (reader).
SELECT t.id, t.number, t.subject, t.state, t.since, t.changed_at, t.customer_id, coalesce(o.name, w.email, '')::text AS customer,
    search_fit(search_plain(t.number || ' ' || t.subject), @whole::text, @starts::text[], @parts::text[]) AS fit
FROM tickets t LEFT JOIN organizations o ON o.id = t.customer_id LEFT JOIN users u ON u.id = t.asked_by
LEFT JOIN LATERAL (SELECT email FROM ticket_writers WHERE ticket_id = t.id ORDER BY added_at, email LIMIT 1) w ON t.customer_id IS NULL
WHERE t.joined_into IS NULL AND (@everywhere::boolean OR t.reseller_id = sqlc.narg('reseller_id')::uuid
        OR t.id IN (SELECT r.ticket_id FROM ticket_readers r WHERE r.user_id = sqlc.narg('reader')::uuid))
    AND (sqlc.narg('customer_id')::uuid IS NULL OR t.customer_id = sqlc.narg('customer_id')) AND (NOT @waiting::boolean OR t.state = 'open')
    AND search_plain(t.number || ' ' || t.subject || CASE WHEN @by_customer::boolean THEN ' ' || coalesce(o.name, '') || ' ' || coalesce(u.name, '') || ' ' || coalesce(w.email, '') ELSE '' END) LIKE ALL (@needed::text[])
ORDER BY fit, t.state = 'closed', t.changed_at DESC, t.id LIMIT @most::integer;

-- name: FindBills :many
-- By their number: for the staff those that the host's firms wrote, for a reseller's people those of theirs (sellers), and for all
-- others those of the customers whose bills they may see (payers). Without a digit it can be no number of a bill, and only whose it
-- is leads there: nearly everything that somebody types is a name, and there are more bills than anything else.
WITH hit AS (
    SELECT i.id, i.number::text AS number, i.kind, i.customer_id::uuid AS customer_id, o.name AS customer, i.issued_at, i.due_at, i.gross, i.currency,
        search_fit(search_plain(i.number), @whole::text, @starts::text[], @parts::text[]) AS fit
    FROM invoices i JOIN organizations o ON o.id = i.customer_id
    WHERE i.number IS NOT NULL AND i.kind <> 'opening' AND (i.seller_id = ANY (@sellers::uuid[]) OR i.customer_id = ANY (@payers::uuid[]))
        AND (sqlc.narg('customer_id')::uuid IS NULL OR i.customer_id = sqlc.narg('customer_id'))
        AND (@numbers::boolean OR i.customer_id IN (SELECT c.id FROM organizations c WHERE c.kind = 'customer' AND search_plain(c.name) LIKE ALL (@needed::text[])))
        AND search_plain(i.number || ' ' || CASE WHEN @by_customer::boolean THEN o.name ELSE '' END) LIKE ALL (@needed::text[])
    ORDER BY fit, i.issued_at DESC, i.id LIMIT @most::integer)
SELECT h.*, coalesce((SELECT sum(e.amount) FROM ledger_entries e WHERE e.invoice_id = h.id), 0)::bigint AS owed FROM hit h ORDER BY h.fit, h.issued_at DESC, h.id;

-- name: FindServers :many
-- By their names and addresses.
SELECT n.id, n.name, n.last_seen_at, search_fit(search_plain(n.name || ' ' || coalesce(host(n.last_address), '') || ' ' || n.public_ipv4 || ' ' || n.public_ipv6), @whole::text, @starts::text[], @parts::text[]) AS fit
FROM nodes n WHERE n.removed_at IS NULL AND search_plain(n.name || ' ' || coalesce(host(n.last_address), '') || ' ' || n.public_ipv4 || ' ' || n.public_ipv6) LIKE ALL (@needed::text[])
ORDER BY fit, n.name, n.id LIMIT @most::integer;

-- name: FindBan :one
-- Whether Guard keeps an address out now.
SELECT b.id, b.network, b.service, b.failures, b.began_at, coalesce(n.name, '')::text AS server FROM bans b LEFT JOIN nodes n ON n.id = b.node_id
WHERE b.network >>= @address::inet AND b.ends_at > @now::timestamptz AND b.lifted_at IS NULL ORDER BY b.began_at DESC LIMIT 1;

-- name: InsideCustomer :one
-- What a customer has, in numbers. For the money, whose bills count is said as in FindBills.
SELECT (SELECT count(*) FROM sites s JOIN hosting_accounts a ON a.id = s.account_id WHERE a.customer_id = o.id AND a.removed_at IS NULL AND s.removed_at IS NULL)::integer AS sites,
    (SELECT count(*) FROM mailboxes b JOIN mail_domains m ON m.id = b.domain_id JOIN hosting_accounts a ON a.id = m.account_id WHERE a.customer_id = o.id AND a.removed_at IS NULL AND m.removed_at IS NULL)::integer AS mailboxes,
    b.bills, b.unpaid, w.waiting, w.since
FROM organizations o
CROSS JOIN LATERAL (SELECT count(*)::integer AS bills, (count(*) FILTER (WHERE x.kind = 'invoice' AND x.owed > 0))::integer AS unpaid FROM (
    SELECT i.kind, coalesce((SELECT sum(e.amount) FROM ledger_entries e WHERE e.invoice_id = i.id), 0) AS owed FROM invoices i JOIN sellers s ON s.id = i.seller_id
    WHERE i.customer_id = o.id AND i.number IS NOT NULL AND i.kind <> 'opening' AND s.reseller_id IS NOT DISTINCT FROM sqlc.narg('reseller_id')::uuid) x) b
CROSS JOIN LATERAL (SELECT count(*)::integer AS waiting, coalesce(min(t.since), 'epoch')::timestamptz AS since FROM tickets t WHERE t.customer_id = o.id AND t.state = 'open' AND t.joined_into IS NULL
    AND (sqlc.narg('reseller_id')::uuid IS NULL OR t.reseller_id = sqlc.narg('reseller_id'))) w
WHERE o.id = @customer_id::uuid;

-- name: InsideProjects :many
SELECT a.id, a.name, coalesce(p.name, '')::text AS plan FROM hosting_accounts a LEFT JOIN plans p ON p.id = a.plan_id WHERE a.customer_id = @customer_id::uuid AND a.removed_at IS NULL ORDER BY a.name;

-- name: InsideMail :many
-- What the servers say of a customer's mailboxes.
SELECT r.report FROM mail_domains m JOIN hosting_accounts a ON a.id = m.account_id
JOIN node_objects r ON r.node_id = a.node_id AND r.kind = 'mail_domain' AND r.object_id = m.id AND NOT r.deleted
WHERE a.customer_id = @customer_id::uuid AND a.removed_at IS NULL AND m.removed_at IS NULL;

-- name: ProjectsOfPerson :many
-- Those that somebody sees, with their roles there: also what is suspended. Or those that a member of the staff looks at as a
-- customer.
SELECT a.id, a.customer_id FROM hosting_accounts a
WHERE a.removed_at IS NULL AND CASE
    WHEN sqlc.narg('project_id')::uuid IS NOT NULL THEN a.id = sqlc.narg('project_id')
    WHEN sqlc.narg('customer_id')::uuid IS NOT NULL THEN a.customer_id = sqlc.narg('customer_id')
    ELSE EXISTS (SELECT 1 FROM memberships m WHERE m.organization_id = a.customer_id AND m.user_id = @person::uuid) OR EXISTS (SELECT 1 FROM project_members p WHERE p.account_id = a.id AND p.user_id = @person) END;

-- name: GlanceAtCustomers :many
-- What each customer has, and whether something is wrong there, for all of the host's (everywhere) or those of a reseller. A
-- ticket waits for the host if no reseller answers it, and for the reseller if they do. Since 1970 is never.
WITH mine AS (
    SELECT o.id FROM organizations o WHERE o.kind = 'customer' AND (@everywhere::boolean OR o.reseller_id = sqlc.narg('reseller_id')::uuid)
), projects AS (
    SELECT a.customer_id AS id, count(*) AS n, count(a.suspended_at) AS suspended, min(a.suspended_at) AS since, array_agg(DISTINCT p.name ORDER BY p.name) FILTER (WHERE p.name IS NOT NULL) AS plans
    FROM hosting_accounts a LEFT JOIN plans p ON p.id = a.plan_id WHERE a.customer_id IS NOT NULL AND a.removed_at IS NULL GROUP BY 1
), places AS (
    SELECT a.customer_id AS id, count(*) AS n, count(d.began_at) AS down, min(d.began_at) AS since
    FROM sites s JOIN hosting_accounts a ON a.id = s.account_id LEFT JOIN LATERAL (SELECT min(l.began_at) AS began_at FROM alerts l WHERE l.site_id = s.id AND l.kind = 'site' AND l.ended_at IS NULL) d ON true
    WHERE a.customer_id IS NOT NULL AND a.removed_at IS NULL AND s.removed_at IS NULL GROUP BY 1
), asked AS (
    SELECT t.customer_id AS id, count(*) AS n, min(t.since) AS since FROM tickets t
    WHERE t.state = 'open' AND t.joined_into IS NULL AND t.customer_id IS NOT NULL AND t.reseller_id IS NOT DISTINCT FROM sqlc.narg('reseller_id')::uuid GROUP BY 1
), named AS (
    SELECT d.customer_id AS id, count(*) AS n FROM domains d WHERE d.state NOT IN ('lost', 'ended') GROUP BY 1
)
SELECT m.id, coalesce(p.plans, '{}')::text[] AS plans, coalesce(p.n, 0)::integer AS projects, coalesce(p.suspended, 0)::integer AS suspended, coalesce(p.since, 'epoch')::timestamptz AS suspended_since,
    coalesce(s.n, 0)::integer AS sites, coalesce(s.down, 0)::integer AS down, coalesce(s.since, 'epoch')::timestamptz AS down_since, coalesce(t.n, 0)::integer AS waiting, coalesce(t.since, 'epoch')::timestamptz AS waiting_since, coalesce(d.n, 0)::integer AS domains
FROM mine m LEFT JOIN projects p ON p.id = m.id LEFT JOIN places s ON s.id = m.id LEFT JOIN asked t ON t.id = m.id LEFT JOIN named d ON d.id = m.id;

-- name: GlanceAtDebts :many
-- What each customer still owes to some firms, and since when the oldest bill of it was due.
SELECT i.customer_id::uuid AS customer_id, i.currency, sum(x.owed)::bigint AS owed, min(i.due_on)::date AS due_on
FROM invoices i CROSS JOIN LATERAL (SELECT sum(l.amount)::bigint AS owed FROM ledger_entries l WHERE l.invoice_id = i.id AND l.account = 'receivable') x
WHERE i.seller_id = ANY (@sellers::uuid[]) AND i.customer_id IS NOT NULL AND i.kind <> 'credit_note' AND i.number IS NOT NULL AND x.owed > 0 GROUP BY 1, 2;
