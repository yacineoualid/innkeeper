-- SPDX-License-Identifier: AGPL-3.0-only
-- Mailboxes (ADR-0037).

-- name: ListMailDomains :many
-- A project's, or a single one, with how the server got on with it.
SELECT sqlc.embed(m), COALESCE(o.state, '')::text AS state, COALESCE(o.message, '')::text AS message,
    (o.object_id IS NOT NULL AND o.generation >= m.generation AND o.observed_generation >= o.generation)::boolean AS current, o.report
FROM mail_domains m
JOIN hosting_accounts a ON a.id = m.account_id
LEFT JOIN node_objects o ON o.node_id = a.node_id AND o.kind = 'mail_domain' AND o.object_id = m.id AND NOT o.deleted
WHERE m.removed_at IS NULL AND (m.account_id = @account_id::uuid OR m.id = @id::uuid)
ORDER BY m.name;

-- name: GetMailDomain :one
SELECT * FROM mail_domains WHERE id = @id;

-- name: LockMailDomain :one
SELECT * FROM mail_domains WHERE id = @id FOR UPDATE;

-- name: InsertMailDomain :one
INSERT INTO mail_domains (id, account_id, name, selector, public_key, private_key, created_by, created_at, updated_at)
VALUES (@id, @account_id, @name, @selector, @public_key, @private_key, @created_by, @now, @now)
RETURNING *;

-- name: TouchMailDomain :exec
-- Its mailboxes or addresses changed.
UPDATE mail_domains SET generation = generation + 1, updated_at = @now WHERE id = @id;

-- name: SetMailFakes :exec
UPDATE mail_domains SET refuse_fakes = @refuse, generation = generation + 1, updated_at = @now WHERE id = @id;

-- name: SetMailRest :exec
UPDATE mail_domains SET rest = @rest, generation = generation + 1, updated_at = @now WHERE id = @id;

-- name: RemoveMailDomain :one
UPDATE mail_domains SET removed_at = @now::timestamptz, updated_at = @now, generation = generation + 1
WHERE id = @id AND removed_at IS NULL
RETURNING *;

-- name: RemoveAccountMailDomains :many
UPDATE mail_domains SET removed_at = @now::timestamptz, updated_at = @now, generation = generation + 1
WHERE account_id = @account_id AND removed_at IS NULL
RETURNING id;

-- name: ReviveMailDomains :many
-- What was removed with the project comes back, unless somebody else has the
-- domain by now.
UPDATE mail_domains m SET removed_at = NULL, deleted_at = NULL, generation = m.generation + 1, updated_at = @now
WHERE m.account_id = @account_id AND m.removed_at = @removed_at::timestamptz
    AND NOT EXISTS (SELECT 1 FROM mail_domains o WHERE o.name = m.name AND o.removed_at IS NULL)
RETURNING m.id;

-- name: MailDomainsLeftOut :many
SELECT name FROM mail_domains WHERE account_id = @account_id AND removed_at = @removed_at::timestamptz ORDER BY name;

-- name: MarkMailDomainDeleted :exec
-- The server does not have a removed one any more.
UPDATE mail_domains m SET deleted_at = @now::timestamptz
WHERE m.id = @id AND m.removed_at IS NOT NULL AND m.deleted_at IS NULL
    AND NOT EXISTS (SELECT 1 FROM node_objects o JOIN nodes n ON n.id = o.node_id AND n.removed_at IS NULL
        WHERE o.kind = 'mail_domain' AND o.object_id = m.id);

-- name: MailboxesOfDomains :many
SELECT b.*, m.name AS domain FROM mailboxes b JOIN mail_domains m ON m.id = b.domain_id
WHERE b.domain_id = ANY (@domains::uuid[]) ORDER BY m.name, b.name;

-- name: GetMailbox :one
SELECT * FROM mailboxes WHERE id = @id;

-- name: MailNameTaken :one
-- Whether a domain has a mailbox or an address of this name.
SELECT EXISTS (SELECT 1 FROM mailboxes b WHERE b.domain_id = @domain_id AND b.name = @name) AS mailbox,
    EXISTS (SELECT 1 FROM mail_addresses a WHERE a.domain_id = @domain_id AND a.name = @name) AS address;

-- name: CountMailNames :one
SELECT (SELECT count(*) FROM mailboxes b WHERE b.domain_id = @domain_id) AS mailboxes, (SELECT count(*) FROM mail_addresses a WHERE a.domain_id = @domain_id) AS addresses;

-- name: InsertMailbox :one
INSERT INTO mailboxes (domain_id, name, size_bytes, created_by, created_at) VALUES (@domain_id, @name, @size_bytes, @created_by, @now)
RETURNING *;

-- name: SetMailboxSize :exec
UPDATE mailboxes SET size_bytes = @size_bytes WHERE id = @id;

-- name: SetMailboxFilter :exec
UPDATE mailboxes SET spam_level = @spam_level, allow_from = @allow_from, block_from = @block_from WHERE id = @id;

-- name: LooksForSpam :one
-- Whether a server looks for spam in what comes in: it does unless somebody turned
-- that off.
SELECT COALESCE((SELECT m.look_for_spam FROM node_mail m WHERE m.node_id = @node_id), true)::boolean;

-- name: SetLookForSpam :exec
INSERT INTO node_mail (node_id, look_for_spam) VALUES (@node_id, @look_for_spam)
ON CONFLICT (node_id) DO UPDATE SET look_for_spam = excluded.look_for_spam;

-- name: DeleteMailbox :exec
DELETE FROM mailboxes WHERE id = @id;

-- name: MailPasswordsOfDomains :many
SELECT p.* FROM mail_passwords p JOIN mailboxes b ON b.id = p.mailbox_id
WHERE b.domain_id = ANY (@domains::uuid[]) ORDER BY p.created_at, p.id;

-- name: CountMailPasswords :one
SELECT count(*) FROM mail_passwords WHERE mailbox_id = @mailbox_id;

-- name: InsertMailPassword :exec
INSERT INTO mail_passwords (mailbox_id, name, hash, created_by, created_at) VALUES (@mailbox_id, @name, @hash, @created_by, @now);

-- name: DeleteMailPassword :one
DELETE FROM mail_passwords WHERE id = @id AND mailbox_id = @mailbox_id RETURNING name;

-- name: MailAddressesOfDomains :many
SELECT a.*, m.name AS domain FROM mail_addresses a JOIN mail_domains m ON m.id = a.domain_id
WHERE a.domain_id = ANY (@domains::uuid[]) ORDER BY m.name, a.name;

-- name: SaveMailAddress :one
INSERT INTO mail_addresses (domain_id, name, leads_to, created_by, created_at) VALUES (@domain_id, @name, @leads_to, @created_by, @now)
ON CONFLICT (domain_id, name) DO UPDATE SET leads_to = excluded.leads_to
RETURNING *;

-- name: DeleteMailAddress :one
DELETE FROM mail_addresses WHERE id = @id AND domain_id = @domain_id RETURNING name;

-- name: MailLeadsTo :many
-- Where an address leads that is here, if it leads to others.
SELECT a.leads_to FROM mail_addresses a JOIN mail_domains m ON m.id = a.domain_id AND m.removed_at IS NULL
WHERE m.name = @domain AND a.name = @name;

-- name: MailDomainsToLookAt :many
-- Those that nobody asked the DNS about since before, or since soon if they are
-- not used yet.
SELECT id, name, leads FROM mail_domains
WHERE removed_at IS NULL AND (looked_at IS NULL OR looked_at < @before::timestamptz
    OR (leads = 'not_yet' AND created_at > @new_since::timestamptz AND looked_at < @soon::timestamptz))
ORDER BY looked_at NULLS FIRST, id
LIMIT 200;

-- name: MailDomainLookedAt :exec
UPDATE mail_domains SET leads = @leads, found_servers = @found_servers, looked_at = @now::timestamptz,
    generation = generation + (CASE WHEN (leads = 'used') = (@leads::text = 'used') THEN 0 ELSE 1 END)
WHERE id = @id AND removed_at IS NULL;

-- name: MailDomainLookFailed :exec
-- The DNS did not answer: what is known stays.
UPDATE mail_domains SET looked_at = @now::timestamptz WHERE id = @id;

-- name: MailDomainsOnNode :many
-- All mail domains of a server's projects.
SELECT m.id FROM mail_domains m JOIN hosting_accounts a ON a.id = m.account_id
WHERE a.node_id = @node_id AND m.removed_at IS NULL AND a.removed_at IS NULL ORDER BY m.id;

-- name: MailObjectsOnNode :many
SELECT object_id FROM node_objects WHERE node_id = @node_id AND kind = 'mail_domain' ORDER BY object_id;

-- name: NodeOfMailDomain :one
SELECT a.node_id FROM mail_domains m JOIN hosting_accounts a ON a.id = m.account_id WHERE m.id = @id;

-- name: MailProjectsOnNode :many
-- The projects of a server whose programs may send.
SELECT id, name, uid FROM hosting_accounts WHERE node_id = @node_id AND removed_at IS NULL ORDER BY uid;

-- name: GetMailServer :one
SELECT * FROM mail_servers WHERE node_id = @node_id;

-- name: InsertMailServer :exec
INSERT INTO mail_servers (node_id, seal, created_at) VALUES (@node_id, @seal, @now) ON CONFLICT DO NOTHING;

-- name: MailInZone :many
-- The domains with mail whose records belong in a zone, by the same rule as those
-- of sites: SitesInZone.
SELECT d.name, d.selector, d.public_key, d.refuse_fakes, da.node_id
FROM zones z
JOIN hosting_accounts za ON za.id = z.account_id
JOIN mail_domains d ON (d.name = z.name OR right(d.name, length(z.name) + 1) = '.' || z.name) AND d.removed_at IS NULL
JOIN hosting_accounts da ON da.id = d.account_id AND da.removed_at IS NULL
WHERE z.id = @zone_id AND z.removed_at IS NULL AND (za.customer_id IS NULL OR za.customer_id IS NOT DISTINCT FROM da.customer_id)
    AND NOT EXISTS (SELECT 1 FROM zones o WHERE o.removed_at IS NULL AND length(o.name) > length(z.name)
        AND (d.name = o.name OR right(d.name, length(o.name) + 1) = '.' || o.name))
ORDER BY d.name;

-- name: ZoneMail :many
SELECT name, type, data FROM zone_mail WHERE zone_id = @zone_id ORDER BY name, type, data;

-- name: DeleteZoneMail :exec
DELETE FROM zone_mail WHERE zone_id = @zone_id;

-- name: InsertZoneMail :exec
INSERT INTO zone_mail (zone_id, name, type, data) VALUES (@zone_id, @name, @type, @data);

-- name: ZonesAt :many
-- The zones that a name is in, one of the same name among them.
SELECT id FROM zones WHERE removed_at IS NULL AND (name = @name::text OR right(@name, length(name) + 1) = '.' || name) ORDER BY id;

-- name: ZonesWithMail :many
SELECT DISTINCT z.id FROM zones z JOIN mail_domains d ON d.name = z.name OR right(d.name, length(z.name) + 1) = '.' || z.name
WHERE z.removed_at IS NULL AND d.removed_at IS NULL ORDER BY z.id;

-- name: ZoneOfMail :one
-- The nearest zone that has a domain's records.
SELECT sqlc.embed(z) FROM mail_domains d
JOIN hosting_accounts da ON da.id = d.account_id
JOIN zones z ON z.removed_at IS NULL AND (d.name = z.name OR right(d.name, length(z.name) + 1) = '.' || z.name)
JOIN hosting_accounts za ON za.id = z.account_id
WHERE d.id = @id AND (za.customer_id IS NULL OR za.customer_id IS NOT DISTINCT FROM da.customer_id)
ORDER BY length(z.name) DESC LIMIT 1;

-- name: ProjectMailboxes :many
SELECT b.id, (b.name || '@' || m.name)::text AS address FROM mailboxes b JOIN mail_domains m ON m.id = b.domain_id
WHERE m.account_id = @account_id AND m.removed_at IS NULL ORDER BY m.name, b.name;

-- name: MailLetGoOnNode :many
-- The stops of a server's senders that somebody ended lately. By then, the server
-- knows of the older ones.
SELECT stop_id, sender, send_held, by_staff, at FROM mail_let_go WHERE node_id = @node_id AND at >= @since ORDER BY at, stop_id;

-- name: LetMailGo :execrows
INSERT INTO mail_let_go (stop_id, node_id, account_id, sender, send_held, by_staff, let_go_by, at)
VALUES (@stop_id, @node_id, @account_id, @sender, @send_held, @by_staff, @let_go_by, @now) ON CONFLICT DO NOTHING;

-- name: LetGoByCustomerSince :one
-- Whether somebody who is not on the staff let a sender go since some time.
SELECT EXISTS (SELECT 1 FROM mail_let_go WHERE account_id = @account_id AND sender = @sender AND NOT by_staff AND at >= @since);

-- name: OldMailPasswords :one
-- How many of a mailbox's passwords are from before some time.
SELECT count(*) FROM mail_passwords WHERE mailbox_id = @mailbox_id AND created_at < @before;

-- name: InsertMailboxOpening :exec
INSERT INTO mailbox_openings (account_id, user_id, session_id, opening, ends_at)
VALUES (@account_id, @user_id, @session_id, @opening, @ends_at);

-- name: ListMailboxOpenings :many
SELECT o.*, a.name AS account_name, a.node_id FROM mailbox_openings o JOIN hosting_accounts a ON a.id = o.account_id ORDER BY o.ends_at;

-- name: DeleteMailboxOpening :exec
DELETE FROM mailbox_openings WHERE id = @id;
