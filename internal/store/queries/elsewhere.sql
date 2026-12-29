-- SPDX-License-Identifier: AGPL-3.0-only
-- What a program of the host's, or of a reseller's, sells of what runs here (ADR-0065, ADR-0069).

-- name: ElsewhereServices :many
-- The projects that a program looks after and that are there, or one of them: with what they
-- use, and why they are suspended. The address is the one that the program itself told.
SELECT e.number, e.client_number, a.id AS project_id, a.name, a.created_at, a.disk_bytes, a.leaving_since, a.suspended_at, a.customer_id, o.brand_id,
    COALESCE(p.name, '')::text AS plan,
    COALESCE((SELECT d.name FROM site_domains d JOIN sites s ON s.id = d.site_id WHERE s.account_id = a.id AND s.removed_at IS NULL AND d.is_primary ORDER BY s.created_at, s.id LIMIT 1), '')::text AS domain,
    COALESCE((SELECT c.email FROM elsewhere_clients c WHERE c.program_id = e.program_id AND c.number = e.client_number), '')::text AS email,
    COALESCE((SELECT string_agg(s.reason, ' ' ORDER BY s.kind <> 'elsewhere', s.kind COLLATE "C") FROM suspensions s WHERE s.account_id = a.id), '')::text AS suspended_why,
    COALESCE((SELECT m.disk_used FROM project_samples m WHERE m.account_id = a.id AND m.minutes = 1 ORDER BY m.at DESC LIMIT 1), 0)::bigint AS disk_used,
    COALESCE((SELECT sum(m.sent) FROM site_samples m JOIN sites s ON s.id = m.site_id
        WHERE s.account_id = a.id AND m.at >= @since::timestamptz
            AND (m.minutes = 60 AND m.at < @minutes_from::timestamptz OR m.minutes = 1 AND m.at >= @minutes_from)), 0)::bigint AS sent
FROM elsewhere_services e
JOIN hosting_accounts a ON a.id = e.project_id AND a.removed_at IS NULL
LEFT JOIN plans p ON p.id = a.plan_id
LEFT JOIN organizations o ON o.id = a.customer_id
WHERE e.program_id = @program_id AND (sqlc.narg('project_id')::uuid IS NULL OR a.id = sqlc.narg('project_id'))
ORDER BY a.name;

-- name: ElsewhereProject :one
-- The project that a program has under a number, if it is there. The newest, if one before it
-- came back.
SELECT sqlc.embed(a), e.client_number FROM elsewhere_services e JOIN hosting_accounts a ON a.id = e.project_id AND a.removed_at IS NULL
WHERE e.program_id = @program_id AND e.number = @number::text ORDER BY e.created_at DESC, a.id LIMIT 1;

-- name: WasElsewhere :one
-- Whether a program ever had a project under a number.
SELECT EXISTS (SELECT 1 FROM elsewhere_services WHERE program_id = @program_id AND number = @number::text);

-- name: ElsewhereGiven :one
-- A project that was given to a program, and that it has not asked for yet: by its name, or the
-- one that its account had on the old server, and a domain of its own.
SELECT a.id FROM elsewhere_services e JOIN hosting_accounts a ON a.id = e.project_id AND a.removed_at IS NULL
WHERE e.program_id = @program_id AND e.number IS NULL AND (a.name = @name::text OR EXISTS (SELECT 1 FROM moves m WHERE m.account_id = a.id AND m.account_name = @name))
    AND EXISTS (SELECT 1 FROM site_domains d JOIN sites s ON s.id = d.site_id WHERE s.account_id = a.id AND s.removed_at IS NULL AND d.name = @domain::text)
ORDER BY a.name = @name DESC, a.name LIMIT 1;

-- name: NumberElsewhere :execrows
UPDATE elsewhere_services SET number = @number::text WHERE project_id = @project_id AND program_id = @program_id AND number IS NULL;

-- name: ElsewhereClientOf :exec
UPDATE elsewhere_services SET client_number = @client_number WHERE project_id = @project_id AND program_id = @program_id;

-- name: InsertElsewhereService :exec
INSERT INTO elsewhere_services (project_id, program_id, number, client_number, created_at) VALUES (@project_id, @program_id, @number::text, @client_number, @now);

-- name: ElsewhereClient :one
SELECT * FROM elsewhere_clients WHERE program_id = @program_id AND number = @number;

-- name: InsertElsewhereClient :exec
INSERT INTO elsewhere_clients (program_id, number, customer_id, created_at) VALUES (@program_id, @number, @customer_id, @now);

-- name: IsElsewhereClient :one
-- Whether a customer is a client of a program.
SELECT EXISTS (SELECT 1 FROM elsewhere_clients WHERE program_id = @program_id AND customer_id = @customer_id);

-- name: SetElsewherePerson :exec
UPDATE elsewhere_clients SET user_id = sqlc.narg('user_id'), email = @email WHERE program_id = @program_id AND number = @number;

-- name: ReplaceEmail :execrows
-- For somebody who has no passkey: whoever sends them here says how to reach them.
UPDATE users u SET email = @email, email_confirmed_at = NULL WHERE u.id = @id AND NOT EXISTS (SELECT 1 FROM passkeys p WHERE p.user_id = u.id);

-- name: IsMember :one
SELECT EXISTS (SELECT 1 FROM memberships WHERE organization_id = @organization_id AND user_id = @user_id);

-- name: CustomerNameTaken :one
SELECT EXISTS (SELECT 1 FROM organizations WHERE kind = 'customer' AND reseller_id IS NOT DISTINCT FROM sqlc.narg('reseller_id')::uuid AND lower(name) = lower(@name::text));

-- name: OwnerOfCustomer :one
-- The person with an address who is an owner of a customer.
SELECT u.id FROM memberships m JOIN users u ON u.id = m.user_id
WHERE m.organization_id = @customer_id AND m.role = 'owner' AND lower(u.email) = lower(@email) ORDER BY m.created_at, u.id LIMIT 1;

-- name: OnlyElsewhere :one
-- Whether somebody, and the customer for whom they come, have nothing here but what one program
-- looks after: no role on the staff, no project as a guest, and no customer with something that is
-- not the program's.
SELECT (NOT EXISTS (SELECT 1 FROM project_members p WHERE p.user_id = @user_id)
    AND NOT EXISTS (SELECT 1 FROM organizations o WHERE (o.id = @customer_id OR EXISTS (SELECT 1 FROM memberships m WHERE m.organization_id = o.id AND m.user_id = @user_id)) AND NOT (
        o.kind = 'customer'
        AND (EXISTS (SELECT 1 FROM elsewhere_clients c WHERE c.program_id = @program_id AND c.customer_id = o.id)
            OR EXISTS (SELECT 1 FROM hosting_accounts a JOIN elsewhere_services e ON e.project_id = a.id AND e.program_id = @program_id WHERE a.customer_id = o.id))
        AND NOT EXISTS (SELECT 1 FROM hosting_accounts a WHERE a.customer_id = o.id AND a.removed_at IS NULL
            AND NOT EXISTS (SELECT 1 FROM elsewhere_services e WHERE e.project_id = a.id AND e.program_id = @program_id))
        AND NOT EXISTS (SELECT 1 FROM subscriptions s WHERE s.customer_id = o.id AND s.ended_at IS NULL))))::boolean;

-- name: SiteToName :one
-- The first site of a project of which no site has a domain.
SELECT s.id FROM sites s WHERE s.account_id = @account_id AND s.removed_at IS NULL
    AND NOT EXISTS (SELECT 1 FROM site_domains d JOIN sites o ON o.id = d.site_id WHERE o.account_id = @account_id AND o.removed_at IS NULL)
ORDER BY s.created_at, s.id LIMIT 1;

-- name: InsertSignInLink :exec
INSERT INTO sign_in_links (token_hash, user_id, program_id, project_id, created_at, expires_at) VALUES (@token_hash, @user_id, @program_id, @project_id, @now, @expires_at);

-- name: UseSignInLink :one
-- A link works once. Its program and the project have to be there still, and the person in its
-- customer.
UPDATE sign_in_links l SET used_at = @now::timestamptz
FROM users u, programs p, users pu, hosting_accounts a, memberships m
WHERE l.token_hash = @token_hash AND l.used_at IS NULL AND l.expires_at > @now
    AND u.id = l.user_id AND u.disabled_at IS NULL AND p.id = l.program_id AND p.stopped_at IS NULL AND pu.id = p.id AND pu.disabled_at IS NULL
    AND a.id = l.project_id AND a.removed_at IS NULL AND m.organization_id = a.customer_id AND m.user_id = u.id
RETURNING l.user_id, l.program_id, l.project_id, m.organization_id AS customer_id, pu.name AS program_name;

-- name: ListSoldElsewhere :many
-- What a program looks after, for the staff.
SELECT a.id, a.name, e.number, e.client_number, e.given_at, COALESCE(o.name, '')::text AS customer_name
FROM elsewhere_services e JOIN hosting_accounts a ON a.id = e.project_id AND a.removed_at IS NULL
LEFT JOIN organizations o ON o.id = a.customer_id
WHERE e.program_id = @program_id ORDER BY a.name;

-- name: ListFreeProjects :many
-- Projects of the host's customers, or of a reseller's, that no program looks after and nobody pays for here.
SELECT a.id, a.name, COALESCE(o.name, '')::text AS customer_name,
    COALESCE((SELECT d.name FROM site_domains d JOIN sites s ON s.id = d.site_id WHERE s.account_id = a.id AND s.removed_at IS NULL AND d.is_primary ORDER BY s.created_at, s.id LIMIT 1), '')::text AS domain,
    COALESCE((SELECT v.host FROM moves m JOIN old_servers v ON v.id = m.old_server_id WHERE m.account_id = a.id ORDER BY m.created_at DESC LIMIT 1), '')::text AS old_server
FROM hosting_accounts a LEFT JOIN organizations o ON o.id = a.customer_id
WHERE a.removed_at IS NULL AND a.leaving_since IS NULL AND a.subscription_id IS NULL AND o.reseller_id IS NOT DISTINCT FROM sqlc.narg('reseller_id')::uuid
    AND NOT EXISTS (SELECT 1 FROM elsewhere_services e WHERE e.project_id = a.id)
ORDER BY a.name;

-- name: GiveElsewhere :many
-- Those of the projects that can be given to a program are.
INSERT INTO elsewhere_services (project_id, program_id, created_at, given_at, given_by)
SELECT a.id, @program_id, @now::timestamptz, @now, @given_by::uuid FROM hosting_accounts a
WHERE a.id = ANY (@projects::uuid[]) AND a.removed_at IS NULL AND a.leaving_since IS NULL AND a.subscription_id IS NULL
    AND (SELECT o.reseller_id FROM organizations o WHERE o.id = a.customer_id) IS NOT DISTINCT FROM sqlc.narg('reseller_id')::uuid
ON CONFLICT (project_id) DO NOTHING RETURNING project_id;

-- name: TakeElsewhere :execrows
DELETE FROM elsewhere_services WHERE project_id = @project_id AND program_id = @program_id;

-- name: KeepSuspended :exec
-- What a program suspended stays so when it does not look after it any more, for whoever has the program to
-- decide: the staff, or the reseller. A nil project is all of the program's.
WITH gone AS (
    DELETE FROM suspensions s USING elsewhere_services e
    WHERE e.program_id = @program_id AND s.account_id = e.project_id AND s.kind = 'elsewhere' AND (sqlc.narg('project_id')::uuid IS NULL OR e.project_id = sqlc.narg('project_id'))
    RETURNING s.account_id, s.at, s.by, s.reason
)
INSERT INTO suspensions (account_id, kind, at, by, reason)
SELECT account_id, CASE WHEN (SELECT p.of_reseller FROM programs p WHERE p.id = @program_id) THEN 'reseller' ELSE 'staff' END, at, by, reason FROM gone
ON CONFLICT (account_id, kind) DO NOTHING;

-- name: LeavePrograms :exec
-- Projects that go to somebody else, whose programs these are not. What one of them suspended stays so, for whoever
-- looks after it then: staff, or reseller.
WITH gone AS (
    DELETE FROM elsewhere_services e WHERE e.project_id = ANY (@projects::uuid[]) RETURNING e.project_id
), reasons AS (
    DELETE FROM suspensions s USING gone g WHERE s.account_id = g.project_id AND s.kind = 'elsewhere' RETURNING s.account_id, s.at, s.by, s.reason
)
INSERT INTO suspensions (account_id, kind, at, by, reason) SELECT account_id, @becomes::text, at, by, reason FROM reasons
ON CONFLICT (account_id, kind) DO NOTHING;

-- name: ForgetClient :exec
-- A customer who goes to somebody else is no client of these programs any more, and whoever came from there has to
-- sign in again.
WITH links AS (
    DELETE FROM sign_in_links l USING memberships m WHERE m.organization_id = @customer_id::uuid AND m.user_id = l.user_id
), sessions AS (
    UPDATE sessions s SET revoked_at = @now::timestamptz FROM memberships m WHERE m.organization_id = @customer_id AND m.user_id = s.user_id AND s.program_id IS NOT NULL AND s.revoked_at IS NULL
)
DELETE FROM elsewhere_clients c WHERE c.customer_id = @customer_id;

-- name: ForgetElsewhere :exec
DELETE FROM elsewhere_services WHERE program_id = @program_id;

-- name: EndSessionsOfProgram :exec
-- Whoever it let in has to sign in again, and its links are good for nothing.
WITH links AS (DELETE FROM sign_in_links l WHERE l.program_id = @program_id)
UPDATE sessions s SET revoked_at = @now::timestamptz WHERE s.program_id = @program_id AND s.revoked_at IS NULL;

-- name: SoldElsewhereBy :one
-- The program that looks after a project; empty for none.
SELECT COALESCE((SELECT u.name FROM elsewhere_services e JOIN users u ON u.id = e.program_id WHERE e.project_id = @project_id), '')::text;
