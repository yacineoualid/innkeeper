-- SPDX-License-Identifier: AGPL-3.0-only
-- Customers, their people, and guests in one project (ADR-0034).

-- name: ListCustomers :many
-- All of them, or those of a reseller.
SELECT o.id, o.name, o.created_at, o.new_until, o.brand_id, o.reseller_id, (SELECT b.seller_id FROM brands b WHERE b.id = o.brand_id)::uuid AS seller_id,
    EXISTS (SELECT 1 FROM resellers r WHERE r.organization_id = o.id)::boolean AS reseller,
    (SELECT count(*) FROM organizations c WHERE c.reseller_id = o.id)::integer AS customers,
    (SELECT count(*) FROM hosting_accounts a WHERE a.customer_id = o.id AND a.removed_at IS NULL)::integer AS projects,
    (SELECT count(*) FROM memberships m WHERE m.organization_id = o.id)::integer AS people,
    COALESCE((SELECT array_agg(u.name ORDER BY lower(u.name)) FROM memberships m JOIN users u ON u.id = m.user_id
        WHERE m.organization_id = o.id AND m.role = 'owner'), '{}')::text[] AS owners
FROM organizations o
WHERE o.kind = 'customer' AND (sqlc.narg('of_reseller')::uuid IS NULL OR o.reseller_id = sqlc.narg('of_reseller'))
ORDER BY lower(o.name), o.id;

-- name: GetCustomer :one
SELECT * FROM organizations WHERE id = @id AND kind = 'customer';

-- name: LockCustomer :one
SELECT * FROM organizations WHERE id = @id AND kind = 'customer' FOR UPDATE;

-- name: RenameCustomer :execrows
UPDATE organizations SET name = @name WHERE id = @id AND kind = 'customer';

-- name: ProjectsOfCustomer :one
-- How many projects it has that are not removed.
SELECT count(*) FROM hosting_accounts WHERE customer_id = @id AND removed_at IS NULL;

-- name: LetGoOfRemovedProjects :exec
-- A removed project that can still come back does so as the host's own, once
-- its customer is gone.
UPDATE hosting_accounts SET customer_id = NULL WHERE customer_id = @id AND removed_at IS NOT NULL;

-- name: DeleteCustomer :execrows
DELETE FROM organizations WHERE id = @id AND kind = 'customer';

-- name: SetProjectCustomer :exec
UPDATE hosting_accounts SET customer_id = sqlc.narg('customer_id'), updated_at = @now WHERE id = @id;

-- name: CustomersOf :many
-- The customers that a person is in. buys is as in BuysHere, and firm the one as which they sell here themselves,
-- as a reseller, or did so.
SELECT o.id, o.name, m.role, EXISTS (SELECT 1 FROM resellers r WHERE r.organization_id = o.id)::boolean AS reseller,
    (o.reseller_id IS NOT DISTINCT FROM (SELECT s.reseller_id FROM sellers s WHERE s.id = seller_of_customer(o.id))
        OR EXISTS (SELECT 1 FROM subscriptions s WHERE s.customer_id = o.id) OR EXISTS (SELECT 1 FROM invoices i WHERE i.customer_id = o.id))::boolean AS buys,
    coalesce((SELECT s.id FROM sellers s WHERE s.reseller_id = o.id), '00000000-0000-0000-0000-000000000000')::uuid AS firm_id,
    EXISTS (SELECT 1 FROM reseller_stops s WHERE s.reseller_id = o.id)::boolean AS stopped FROM memberships m
JOIN organizations o ON o.id = m.organization_id AND o.kind = 'customer'
WHERE m.user_id = @user_id
ORDER BY lower(o.name);

-- name: IsGuest :one
SELECT EXISTS (SELECT 1 FROM project_members p JOIN hosting_accounts a ON a.id = p.account_id
    WHERE p.user_id = @user_id AND a.removed_at IS NULL);

-- name: MailLeadsHere :one
-- Whether the mail of an address comes to a server of this installation.
SELECT EXISTS (SELECT 1 FROM mail_domains
    WHERE name = lower(split_part(@email, '@', 2)) AND removed_at IS NULL AND leads = 'used');

-- name: ListGuests :many
SELECT u.id, u.email, u.email_confirmed_at, u.name, p.role, p.created_at AS joined_at
FROM project_members p
JOIN users u ON u.id = p.user_id
WHERE p.account_id = @account_id
ORDER BY lower(u.name), u.id;

-- name: ListGuestsOfCustomer :many
-- Those in all of a customer's projects.
SELECT a.id AS account_id, a.name AS account_name, u.id, u.email, u.email_confirmed_at, u.name, p.role, p.created_at AS joined_at
FROM project_members p
JOIN users u ON u.id = p.user_id
JOIN hosting_accounts a ON a.id = p.account_id
WHERE a.customer_id = @customer_id::uuid AND a.removed_at IS NULL
ORDER BY a.name, a.id, lower(u.name), u.id;

-- name: GetGuest :one
SELECT u.id, u.email, u.email_confirmed_at, u.name, p.role, p.created_at AS joined_at
FROM project_members p
JOIN users u ON u.id = p.user_id
WHERE p.account_id = @account_id AND p.user_id = @user_id;

-- name: InsertGuest :exec
INSERT INTO project_members (account_id, user_id, role, created_at) VALUES (@account_id, @user_id, @role, @now);

-- name: UpdateGuestRole :execrows
UPDATE project_members SET role = @role WHERE account_id = @account_id AND user_id = @user_id;

-- name: DeleteGuest :execrows
DELETE FROM project_members WHERE account_id = @account_id AND user_id = @user_id;

-- name: DeleteGuests :execrows
DELETE FROM project_members WHERE account_id = @account_id;

-- name: KeysAddedBy :many
-- The SSH keys that people added to a customer's projects, or to one project.
SELECT k.id, k.name, k.created_by, a.id AS account_id, a.name AS account_name
FROM ssh_keys k
JOIN hosting_accounts a ON a.id = k.account_id
WHERE a.removed_at IS NULL AND k.created_by = ANY(@users::uuid[])
    AND (a.id = sqlc.narg('account_id')::uuid OR a.customer_id = sqlc.narg('customer_id')::uuid)
ORDER BY a.name, k.name, k.id;

-- name: OpenInvitationsOf :many
-- Those to a customer as a whole, or to one project.
SELECT i.id, i.email, i.role, i.created_at, i.expires_at, i.emailed_at, i.email_problem, u.name AS inviter_name
FROM invitations i
LEFT JOIN users u ON u.id = i.invited_by
WHERE i.organization_id = @organization_id AND i.account_id IS NOT DISTINCT FROM sqlc.narg('account_id')::uuid
    AND i.accepted_at IS NULL AND i.revoked_at IS NULL AND i.expires_at > @now
ORDER BY i.created_at DESC, i.id;

-- name: OpenGuestInvitationsOf :many
-- Those to each of a customer's projects.
SELECT a.id AS account_id, a.name AS account_name, i.id, i.email, i.role, i.created_at, i.expires_at, i.emailed_at, i.email_problem, u.name AS inviter_name
FROM invitations i
JOIN hosting_accounts a ON a.id = i.account_id
LEFT JOIN users u ON u.id = i.invited_by
WHERE i.organization_id = @organization_id AND a.customer_id = @organization_id::uuid AND a.removed_at IS NULL
    AND i.accepted_at IS NULL AND i.revoked_at IS NULL AND i.expires_at > @now
ORDER BY a.name, a.id, i.created_at DESC, i.id;

-- name: CountInvitations :one
-- Those that an organisation has open, to it and to its projects, and those
-- that it sent since a time.
SELECT count(*) FILTER (WHERE accepted_at IS NULL AND revoked_at IS NULL AND expires_at > @now) AS open,
    count(*) FILTER (WHERE created_at > @since) AS sent
FROM invitations WHERE organization_id = @organization_id;

-- name: RevokeOpenInvitationsTo :exec
-- The open ones of an address to a customer as a whole, or to one project.
UPDATE invitations SET revoked_at = @now::timestamptz
WHERE organization_id = @organization_id AND account_id IS NOT DISTINCT FROM sqlc.narg('account_id')::uuid AND lower(email) = lower(@email)
    AND accepted_at IS NULL AND revoked_at IS NULL;

-- name: RevokeProjectInvitations :exec
UPDATE invitations SET revoked_at = @now::timestamptz
WHERE account_id = @account_id AND accepted_at IS NULL AND revoked_at IS NULL;

-- name: InsertPersonInvitation :one
INSERT INTO invitations (organization_id, account_id, email, role, token_hash, proves, invited_by, created_at, expires_at)
VALUES (@organization_id, sqlc.narg('account_id'), @email, @role, @token_hash, @proves, @invited_by, @now, @expires_at)
RETURNING *;

-- name: InvitationScope :one
-- What an invitation is to: a customer, or a project of anybody's.
SELECT i.organization_id, i.account_id, o.kind FROM invitations i JOIN organizations o ON o.id = i.organization_id WHERE i.id = @id;

-- name: RevokeInvitationByID :one
UPDATE invitations SET revoked_at = @now::timestamptz
WHERE id = @id AND accepted_at IS NULL AND revoked_at IS NULL AND expires_at > @now
RETURNING *;

-- name: InvitationToEmail :one
-- With the order of which it comes, if nobody invited them: in the shop, people do so themselves.
-- Somebody who was faster, on the page of their order, gets it all the same: the link shows then
-- that the address is theirs.
SELECT i.id, i.email, i.role, i.expires_at, i.account_id, o.name AS organization_name, o.kind, o.brand_id, u.name AS inviter_name, a.name AS account_name,
    coalesce(d.number, '')::text AS order_number, coalesce(d.language, '')::text AS order_language,
    coalesce((SELECT CASE WHEN b.name <> '' THEN b.name ELSE (SELECT coalesce(nullif(s.trade_name, ''), s.legal_name) FROM sellers s WHERE s.id = b.seller_id) END FROM brands b WHERE b.id = o.brand_id), '')::text AS host
FROM invitations i
LEFT JOIN orders d ON d.customer_id = i.organization_id AND i.role = 'owner' AND i.invited_by IS NULL
JOIN organizations o ON o.id = i.organization_id
LEFT JOIN users u ON u.id = i.invited_by
LEFT JOIN hosting_accounts a ON a.id = i.account_id
LEFT JOIN users p ON p.id = i.accepted_by
WHERE i.id = @id AND i.revoked_at IS NULL AND i.expires_at > @now
    AND (i.accepted_at IS NULL OR p.email_confirmed_at IS NULL AND lower(p.email) = lower(i.email));

-- name: RenewInvitationToken :exec
UPDATE invitations SET token_hash = @token_hash WHERE id = @id;

-- name: SetInvitationEmailed :exec
UPDATE invitations SET emailed_at = COALESCE(sqlc.narg('emailed_at'), emailed_at), email_problem = @problem WHERE id = @id;

-- name: InsertDatabaseToolSession :exec
INSERT INTO database_tool_sessions (account_id, user_id, session_id, engine, tool_user, ends_at)
VALUES (@account_id, @user_id, @session_id, @engine, @tool_user, @ends_at);

-- name: ListDatabaseToolSessions :many
SELECT t.*, a.name AS account_name, a.node_id FROM database_tool_sessions t JOIN hosting_accounts a ON a.id = t.account_id ORDER BY t.ends_at;

-- name: DeleteDatabaseToolSession :exec
DELETE FROM database_tool_sessions WHERE id = @id;

-- name: BeginLook :one
INSERT INTO customer_looks (customer_id, project_id, user_id, user_name, session_id, reason, began_at, ends_at)
VALUES (@customer_id, sqlc.narg('project_id'), @user_id, @user_name, @session_id, @reason, @now, @ends_at)
RETURNING id;

-- name: EndLook :one
-- Ends a look of somebody's own, if it is not over.
UPDATE customer_looks SET ended_at = @now::timestamptz
WHERE id = @id AND user_id = @user_id AND ended_at IS NULL AND ends_at > @now
RETURNING customer_id;

-- name: ListLooks :many
SELECT id, user_name, reason, began_at, LEAST(ends_at, COALESCE(ended_at, ends_at))::timestamptz AS ends_at
FROM customer_looks WHERE customer_id = @customer_id AND began_at > @since::timestamptz
ORDER BY began_at DESC LIMIT 100;

-- name: DeleteOldLooks :exec
DELETE FROM customer_looks WHERE began_at < @before::timestamptz;

-- name: CountCustomers :one
SELECT count(*) FROM organizations WHERE kind = 'customer';

-- name: SetCustomerNew :exec
-- Until when a customer is new; NULL for one that the host knows.
UPDATE organizations SET new_until = sqlc.narg('until')::timestamptz WHERE id = @id AND kind = 'customer';

-- name: StaysNew :exec
-- The customer of a project with which something was wrong is new for longer, if they still are.
UPDATE organizations o SET new_until = GREATEST(o.new_until, @until::timestamptz)
FROM hosting_accounts a WHERE a.id = @account_id AND o.id = a.customer_id AND o.new_until IS NOT NULL;

-- name: LockGrownUp :many
-- Those who have been here long enough.
SELECT * FROM organizations WHERE new_until <= @now::timestamptz ORDER BY new_until, id LIMIT 100 FOR UPDATE SKIP LOCKED;

-- name: LiveProjectsOfCustomer :many
SELECT id FROM hosting_accounts WHERE customer_id = @customer_id AND removed_at IS NULL ORDER BY id;

-- name: NewUntilOfProjects :many
-- Until when the customers of projects are new, for those who are. As long as a reseller is new, all of
-- their customers are.
SELECT a.id, greatest(o.new_until, r.new_until)::timestamptz AS new_until
FROM hosting_accounts a JOIN organizations o ON o.id = a.customer_id LEFT JOIN organizations r ON r.id = o.reseller_id
WHERE a.id = ANY (@account_ids::uuid[]) AND (o.new_until IS NOT NULL OR r.new_until IS NOT NULL);

-- name: ReadCustomerNote :one
-- That of the staff, or of a reseller's people.
SELECT n.body, n.written_at, coalesce(u.name, '')::text AS writer FROM customer_notes n LEFT JOIN users u ON u.id = n.written_by
WHERE n.customer_id = @customer_id AND n.reseller_id IS NOT DISTINCT FROM sqlc.narg('reseller_id')::uuid;

-- name: SaveCustomerNote :exec
INSERT INTO customer_notes (customer_id, reseller_id, body, written_by, written_at) VALUES (@customer_id, sqlc.narg('reseller_id'), @body, @written_by, @now)
ON CONFLICT (customer_id, reseller_id) DO UPDATE SET body = excluded.body, written_by = excluded.written_by, written_at = excluded.written_at;

-- name: DeleteCustomerNote :execrows
DELETE FROM customer_notes WHERE customer_id = @customer_id AND reseller_id IS NOT DISTINCT FROM sqlc.narg('reseller_id')::uuid;
