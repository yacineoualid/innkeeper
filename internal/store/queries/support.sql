-- SPDX-License-Identifier: AGPL-3.0-only
-- The support desk (ADR-0054).

-- name: GetSupportSettings :one
SELECT * FROM support_settings;

-- name: SaveSupportSettings :exec
INSERT INTO support_settings (offered, keep_years, updated_at) VALUES (@offered, @keep_years, @now)
ON CONFLICT (only_one) DO UPDATE SET offered = excluded.offered, keep_years = excluded.keep_years, updated_at = excluded.updated_at;

-- name: ProjectsToAskAbout :many
-- Those of the customers that somebody is in, and those of which they are a guest.
SELECT a.id, a.name, a.customer_id, (m.user_id IS NULL)::boolean AS guest
FROM hosting_accounts a LEFT JOIN memberships m ON m.organization_id = a.customer_id AND m.user_id = @user_id
WHERE a.removed_at IS NULL AND (m.user_id IS NOT NULL OR EXISTS (SELECT 1 FROM project_members p WHERE p.account_id = a.id AND p.user_id = @user_id))
ORDER BY a.name;

-- name: DomainsToAskAbout :many
SELECT d.id, d.name FROM domains d WHERE d.customer_id = @customer_id::uuid AND d.state NOT IN ('back', 'lost', 'ended') ORDER BY d.name;

-- name: BillsToAskAbout :many
SELECT i.id, i.number::text AS number FROM invoices i WHERE i.customer_id = @customer_id::uuid AND i.number IS NOT NULL ORDER BY i.issued_on DESC, i.number DESC LIMIT 24;

-- name: CountAsked :one
SELECT count(*) FROM tickets WHERE asked_by = @user_id::uuid AND created_at > @since;

-- name: InsertTicket :one
INSERT INTO tickets (number, thread, customer_id, asked_by, topic, subject, project_id, domain_id, invoice_id, about, state, since, language, created_at, changed_at, follows, first_answer_at, taken_by)
VALUES (@number, @thread, sqlc.narg('customer_id'), sqlc.narg('asked_by'), @topic, @subject, sqlc.narg('project_id'), sqlc.narg('domain_id'), sqlc.narg('invoice_id'), @about, @state, @now, @language, @now, @now, sqlc.narg('follows'), sqlc.narg('first_answer_at'), sqlc.narg('taken_by'))
RETURNING *;

-- name: InsertTicketMessage :one
INSERT INTO ticket_messages (ticket_id, kind, user_id, name, body, at) VALUES (@ticket_id, @kind, sqlc.narg('user_id'), @name, @body, @now) RETURNING id;

-- name: AddTicketPerson :exec
INSERT INTO ticket_people (ticket_id, user_id) VALUES (@ticket_id, @user_id) ON CONFLICT DO NOTHING;

-- name: AddOwnersToTicket :execrows
-- For one that the staff began.
INSERT INTO ticket_people (ticket_id, user_id)
SELECT t.id, m.user_id FROM tickets t JOIN memberships m ON m.organization_id = t.customer_id AND m.role = 'owner' WHERE t.id = @ticket_id
ON CONFLICT DO NOTHING;

-- name: MyTickets :many
-- Those that somebody may read: what waits for them first. A guest does not read whose the project is.
SELECT sqlc.embed(t), COALESCE((SELECT o.name FROM organizations o JOIN memberships m ON m.organization_id = o.id WHERE o.id = t.customer_id AND m.user_id = @user_id), '')::text AS customer_name, COALESCE(u.name, '')::text AS asked_by_name
FROM tickets t LEFT JOIN users u ON u.id = t.asked_by
WHERE EXISTS (SELECT 1 FROM ticket_readers r WHERE r.ticket_id = t.id AND r.user_id = @user_id)
ORDER BY t.state <> 'answered', t.changed_at DESC LIMIT 200;

-- name: MyTicket :one
SELECT sqlc.embed(t), COALESCE((SELECT o.name FROM organizations o JOIN memberships m ON m.organization_id = o.id WHERE o.id = t.customer_id AND m.user_id = @user_id), '')::text AS customer_name, COALESCE(u.name, '')::text AS asked_by_name
FROM tickets t LEFT JOIN users u ON u.id = t.asked_by
WHERE t.id = @id AND EXISTS (SELECT 1 FROM ticket_readers r WHERE r.ticket_id = t.id AND r.user_id = @user_id);

-- name: CountMyTickets :one
SELECT count(*) AS tickets, count(*) FILTER (WHERE t.state = 'answered') AS answered FROM tickets t WHERE EXISTS (SELECT 1 FROM ticket_readers r WHERE r.ticket_id = t.id AND r.user_id = @user_id);

-- name: LockTicket :one
SELECT * FROM tickets WHERE id = @id FOR UPDATE;

-- name: MayReadTicket :one
SELECT EXISTS (SELECT 1 FROM ticket_readers WHERE ticket_id = @ticket_id AND user_id = @user_id)::boolean;

-- name: TicketMessages :many
SELECT * FROM ticket_messages WHERE ticket_id = @ticket_id ORDER BY position;

-- name: LastTicketMessage :one
SELECT * FROM ticket_messages WHERE ticket_id = @ticket_id ORDER BY position DESC LIMIT 1;

-- name: SetTicketState :exec
-- Since when it waits begins anew only if it waited for somebody else before.
UPDATE tickets SET since = CASE WHEN state = @state THEN since ELSE @now::timestamptz END, state = @state, changed_at = @now::timestamptz WHERE id = @id;

-- name: SetTicketAnswered :exec
UPDATE tickets SET state = @state, since = @now::timestamptz, changed_at = @now::timestamptz, first_answer_at = COALESCE(first_answer_at, @now::timestamptz), taken_by = COALESCE(taken_by, @user_id::uuid)
WHERE id = @id;

-- name: SetTicketChanged :exec
UPDATE tickets SET changed_at = @now::timestamptz WHERE id = @id;

-- name: SetTicketTaken :execrows
UPDATE tickets SET taken_by = sqlc.narg('user_id') WHERE id = @id;

-- name: ChangeTicket :execrows
UPDATE tickets SET topic = @topic, on_top = @on_top WHERE id = @id;

-- name: RateTicket :exec
UPDATE tickets SET helped = @helped::boolean, helped_why = @why WHERE id = @id;

-- name: DeleteTicket :one
DELETE FROM tickets WHERE id = @id RETURNING *;

-- name: ListTickets :many
-- Those that wait for the host: first what somebody has put on top and whose site is down now, then
-- whoever waits longest. All others by their last change.
SELECT sqlc.embed(t), COALESCE(o.name, '')::text AS customer_name, COALESCE(u.name, '')::text AS asked_by_name, COALESCE(k.name, '')::text AS taken_by_name, d.down
FROM tickets t LEFT JOIN organizations o ON o.id = t.customer_id LEFT JOIN users u ON u.id = t.asked_by LEFT JOIN users k ON k.id = t.taken_by
CROSS JOIN LATERAL (SELECT (t.state <> 'closed' AND EXISTS (
    SELECT 1 FROM alerts a JOIN sites s ON s.id = a.site_id JOIN hosting_accounts h ON h.id = s.account_id
    WHERE a.kind = 'site' AND a.ended_at IS NULL AND (h.id = t.project_id OR t.project_id IS NULL AND h.customer_id = t.customer_id)))::boolean AS down) d
WHERE (@state::text = '' OR t.state = @state) AND (@topic::text = '' OR t.topic = @topic)
    AND (sqlc.narg('taken_by')::uuid IS NULL OR t.taken_by = sqlc.narg('taken_by'))
    AND (sqlc.narg('customer_id')::uuid IS NULL OR t.customer_id = sqlc.narg('customer_id'))
    AND (sqlc.narg('id')::uuid IS NULL OR t.id = sqlc.narg('id'))
    AND (@words::text = '' OR t.number = upper(@words) OR strpos(lower(t.subject), lower(@words)) > 0 OR strpos(lower(COALESCE(o.name, '')), lower(@words)) > 0
        OR EXISTS (SELECT 1 FROM ticket_messages m WHERE m.ticket_id = t.id AND to_tsvector('simple', m.body) @@ websearch_to_tsquery('simple', @words)))
ORDER BY t.state <> 'open', CASE WHEN t.state = 'open' THEN NOT (t.on_top OR d.down) END, CASE WHEN t.state = 'open' THEN t.since END, t.changed_at DESC, t.id
LIMIT @most::int OFFSET @skip::int;

-- name: CountOpenTickets :one
SELECT count(*) AS open, count(*) FILTER (WHERE taken_by = @user_id::uuid) AS mine FROM tickets WHERE state = 'open';

-- name: TicketPeople :many
-- To whom the answers go, and whether they may read the ticket still.
SELECT u.id, u.name, u.email, (u.email_confirmed_at IS NOT NULL)::boolean AS confirmed, (u.disabled_at IS NULL AND EXISTS (SELECT 1 FROM ticket_readers r WHERE r.ticket_id = p.ticket_id AND r.user_id = u.id))::boolean AS reads
FROM ticket_people p JOIN users u ON u.id = p.user_id WHERE p.ticket_id = @ticket_id ORDER BY u.email;

-- name: TicketsAfter :many
SELECT id, number FROM tickets WHERE follows = @id::uuid ORDER BY created_at;

-- name: SaveTicketDraft :exec
INSERT INTO ticket_drafts (ticket_id, user_id, body, updated_at) VALUES (@ticket_id, @user_id, @body, @now)
ON CONFLICT (ticket_id, user_id) DO UPDATE SET body = excluded.body, updated_at = excluded.updated_at;

-- name: DeleteTicketDraft :exec
DELETE FROM ticket_drafts WHERE ticket_id = @ticket_id AND user_id = @user_id;

-- name: TicketDrafts :many
SELECT d.user_id, u.name, d.body, d.updated_at FROM ticket_drafts d JOIN users u ON u.id = d.user_id WHERE d.ticket_id = @ticket_id ORDER BY d.updated_at DESC;

-- name: GetTicketMessage :one
SELECT sqlc.embed(m), sqlc.embed(t) FROM ticket_messages m JOIN tickets t ON t.id = m.ticket_id WHERE m.id = @id;

-- name: CloseSilentTickets :execrows
UPDATE tickets SET state = 'closed', since = @now::timestamptz WHERE state = 'answered' AND since < @before;

-- name: DeleteOldTickets :execrows
DELETE FROM tickets WHERE state = 'closed' AND since < @before;
