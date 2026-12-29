-- SPDX-License-Identifier: AGPL-3.0-only
-- Reports of what is wrong with something that is hosted here (ADR-0052, decisions 21 to 25).

-- name: InsertReport :one
INSERT INTO reports (number, received_at, kind, addresses, not_here, why, name, email, language, work, postal, phone, signature, brand_id)
VALUES (@number, @now, @kind, @addresses, @not_here, @why, @name, @email, @language, @work, @postal, @phone, @signature, @brand_id)
RETURNING id;

-- name: AddReportedProject :exec
INSERT INTO reported_projects (report_id, account_id) VALUES (@report_id, @account_id) ON CONFLICT DO NOTHING;

-- name: GetReport :one
SELECT * FROM reports WHERE id = @id;

-- name: LockReport :one
SELECT * FROM reports WHERE id = @id FOR UPDATE;

-- name: CountReportsOf :one
SELECT count(*) FROM reports WHERE email = @email AND received_at > @since;

-- name: WaitingReports :many
-- What can cost somebody their childhood or their savings comes first.
SELECT * FROM reports WHERE outcome = ''
ORDER BY CASE kind WHEN 'child_abuse' THEN 0 WHEN 'false_page' THEN 1 WHEN 'harmful_files' THEN 2 ELSE 3 END, received_at LIMIT 200;

-- name: CountWaitingReports :one
SELECT count(*) FROM reports WHERE outcome = '';

-- name: DecidedReports :many
SELECT sqlc.embed(r), COALESCE(u.name, '')::text AS by_name FROM reports r LEFT JOIN users u ON u.id = r.decided_by
WHERE r.decided_at > @since::timestamptz ORDER BY r.decided_at DESC LIMIT 200;

-- name: ReportedProjects :many
-- The projects of some reports, with what else was reported about them.
SELECT p.report_id, a.id, a.name, (a.suspended_at IS NOT NULL)::boolean AS suspended, (a.removed_at IS NOT NULL)::boolean AS removed, a.customer_id, COALESCE(o.name, '')::text AS customer_name, o.new_until,
    (SELECT count(*) FROM reported_projects x WHERE x.account_id = a.id AND x.report_id <> p.report_id) AS others,
    (SELECT count(*) FROM reported_projects x JOIN reports r ON r.id = x.report_id WHERE x.account_id = a.id AND x.report_id <> p.report_id AND r.outcome = 'suspended') AS led,
    (SELECT count(*) FROM reported_projects x JOIN reports r ON r.id = x.report_id WHERE x.account_id = a.id AND x.report_id <> p.report_id AND r.outcome = '') AS waiting
FROM reported_projects p JOIN hosting_accounts a ON a.id = p.account_id LEFT JOIN organizations o ON o.id = a.customer_id
WHERE p.report_id = ANY (@report_ids::uuid[]) ORDER BY a.name;

-- name: OtherReportsAbout :many
-- The other reports that wait and are about nothing but some projects.
SELECT r.id FROM reports r WHERE r.outcome = '' AND r.id <> @id
    AND EXISTS (SELECT 1 FROM reported_projects p WHERE p.report_id = r.id)
    AND NOT EXISTS (SELECT 1 FROM reported_projects p WHERE p.report_id = r.id AND NOT p.account_id = ANY (@account_ids::uuid[]))
ORDER BY r.id FOR UPDATE;

-- name: DecideReport :exec
UPDATE reports SET outcome = @outcome, note = @note, decided_at = @now::timestamptz, decided_by = sqlc.narg('by'), told_at = COALESCE(told_at, @now::timestamptz) WHERE id = @id;

-- name: UntoldReports :many
SELECT * FROM reports WHERE told_at IS NULL ORDER BY received_at LIMIT 100 FOR UPDATE SKIP LOCKED;

-- name: SetReportsTold :exec
UPDATE reports SET told_at = @now::timestamptz WHERE id = ANY (@ids::uuid[]);

-- name: ForgetReporters :exec
-- Who sent a report matters for as long as somebody can go to court about it.
UPDATE reports SET name = '', email = '', postal = '', phone = '', signature = '' WHERE decided_at < @before::timestamptz AND name || email || postal || phone || signature <> '';

-- name: DeleteOldReports :exec
DELETE FROM reports WHERE decided_at < @before::timestamptz;

-- name: ProjectsAtHosts :many
-- Whose some names are: of sites, with those below a name with a star, of mail, and of zones.
-- How says which it is, the closest first: whoever has the zone of a name does not have the site
-- that somebody else has below it.
WITH asked AS (SELECT DISTINCT unnest(@hosts::text[]) AS host)
SELECT h.host::text AS host, s.account_id, 'site'::text AS how FROM asked h JOIN site_domains d ON d.name = h.host JOIN sites s ON s.id = d.site_id
UNION
SELECT h.host, s.account_id, 'site' FROM asked h JOIN sites s ON s.removed_at IS NULL AND s.preview = h.host AND s.preview <> ''
UNION
SELECT h.host, s.account_id, 'site' FROM asked h JOIN sites s ON s.removed_at IS NULL JOIN hosting_accounts a ON a.id = s.account_id
    WHERE @previews::text <> '' AND h.host = s.name || '-' || a.name || @previews::text
UNION
SELECT h.host, s.account_id, 'star' FROM asked h JOIN site_domains d ON d.name LIKE '*.%' AND right(h.host, length(d.name) - 1) = substr(d.name, 2) JOIN sites s ON s.id = d.site_id
UNION
SELECT h.host, m.account_id, 'mail' FROM asked h JOIN mail_domains m ON m.removed_at IS NULL AND m.name = h.host
UNION
SELECT h.host, z.account_id, 'zone' FROM asked h JOIN zones z ON z.removed_at IS NULL AND (z.name = h.host OR right(h.host, length(z.name) + 1) = '.' || z.name);

-- name: GetReportContacts :one
SELECT * FROM report_contacts;

-- name: SaveReportContacts :exec
INSERT INTO report_contacts (authorities_email, authorities_languages, customers_email, agent_name, agent_address, agent_phone, agent_email, updated_at)
VALUES (@authorities_email, @authorities_languages, @customers_email, @agent_name, @agent_address, @agent_phone, @agent_email, @now)
ON CONFLICT (only_one) DO UPDATE SET authorities_email = @authorities_email, authorities_languages = @authorities_languages, customers_email = @customers_email,
    agent_name = @agent_name, agent_address = @agent_address, agent_phone = @agent_phone, agent_email = @agent_email, updated_at = @now;
