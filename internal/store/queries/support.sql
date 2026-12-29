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
-- Those of whoever answers them: the host, or the reseller who sells to them.
SELECT i.id, i.number::text AS number FROM invoices i JOIN sellers f ON f.id = i.seller_id JOIN organizations o ON o.id = i.customer_id
WHERE i.customer_id = @customer_id::uuid AND i.number IS NOT NULL AND f.reseller_id IS NOT DISTINCT FROM o.reseller_id ORDER BY i.issued_on DESC, i.number DESC LIMIT 24;

-- name: CountAsked :one
SELECT count(*) FROM tickets WHERE asked_by = @user_id::uuid AND created_at > @since;

-- name: InsertTicket :one
-- It is for whoever looks after the customer.
INSERT INTO tickets (number, thread, customer_id, asked_by, topic, subject, project_id, domain_id, invoice_id, about, state, since, language, created_at, changed_at, follows, first_answer_at, taken_by, mailbox_id, passed_from, reseller_id)
VALUES (@number, @thread, sqlc.narg('customer_id'), sqlc.narg('asked_by'), @topic, @subject, sqlc.narg('project_id'), sqlc.narg('domain_id'), sqlc.narg('invoice_id'), @about, @state, @now, @language, @now, @now, sqlc.narg('follows'), sqlc.narg('first_answer_at'), sqlc.narg('taken_by'), sqlc.narg('mailbox_id'), sqlc.narg('passed_from'),
    (SELECT o.reseller_id FROM organizations o WHERE o.id = sqlc.narg('customer_id')::uuid))
RETURNING *;

-- name: InsertTicketMessage :one
-- A note is for those who answer the ticket now.
INSERT INTO ticket_messages (ticket_id, kind, user_id, name, body, at, noted_by)
SELECT t.id, @kind::text, sqlc.narg('user_id')::uuid, @name, @body, @now, CASE WHEN @kind = 'note' THEN t.reseller_id END FROM tickets t WHERE t.id = @ticket_id RETURNING id;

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
-- Notes are read where they were written: not by whoever has got the customer since.
SELECT m.* FROM ticket_messages m JOIN tickets t ON t.id = m.ticket_id
WHERE m.ticket_id = @ticket_id AND (m.kind <> 'note' OR t.reseller_id IS NULL OR m.noted_by = t.reseller_id) ORDER BY m.position;

-- name: WholeEmailsOf :many
SELECT message_id::uuid FROM support_email_texts WHERE ticket_id = @ticket_id::uuid AND raw IS NOT NULL;

-- name: LastTicketMessage :one
-- Of those that TicketMessages has.
SELECT m.* FROM ticket_messages m JOIN tickets t ON t.id = m.ticket_id
WHERE m.ticket_id = @ticket_id AND (m.kind <> 'note' OR t.reseller_id IS NULL OR m.noted_by = t.reseller_id) ORDER BY m.position DESC LIMIT 1;

-- name: SetTicketState :exec
-- Since when it waits begins anew only if it waited for somebody else before.
UPDATE tickets SET since = CASE WHEN state = @state THEN since ELSE @now::timestamptz END, state = @state, changed_at = @now::timestamptz WHERE id = @id;

-- name: SetTicketAnswered :exec
UPDATE tickets SET state = @state, since = @now::timestamptz, changed_at = @now::timestamptz, first_answer_at = COALESCE(first_answer_at, @now::timestamptz), taken_by = COALESCE(taken_by, @user_id::uuid)
WHERE id = @id;

-- name: SetTicketChanged :exec
UPDATE tickets SET changed_at = @now::timestamptz WHERE id = @id;

-- name: SetTicketTaken :exec
UPDATE tickets SET taken_by = sqlc.narg('user_id') WHERE id = @id;

-- name: ChangeTicket :exec
UPDATE tickets SET topic = @topic, on_top = @on_top WHERE id = @id;

-- name: RateTicket :exec
UPDATE tickets SET helped = @helped::boolean, helped_why = @why WHERE id = @id;

-- name: DeleteTicket :one
DELETE FROM tickets WHERE id = @id RETURNING *;

-- name: ListTickets :many
-- Those that wait for the host: first what somebody has put on top and whose site is down now, then
-- whoever waits longest. All others by their last change.
SELECT sqlc.embed(t), COALESCE(o.name, '')::text AS customer_name, COALESCE(u.name, '')::text AS asked_by_name, COALESCE(k.name, '')::text AS taken_by_name, d.down, COALESCE(w.name, '')::text AS writer_name, COALESCE(w.email, '')::text AS writer, EXISTS (SELECT 1 FROM ticket_messages m WHERE m.ticket_id = t.id AND m.hidden)::boolean AS unsure,
    COALESCE((SELECT m.id FROM ticket_messages m WHERE m.ticket_id = t.id AND (m.kind <> 'note' OR t.reseller_id IS NULL OR m.noted_by = t.reseller_id) ORDER BY m.position DESC LIMIT 1), t.id)::uuid AS last_message,
    COALESCE(ro.name, '')::text AS reseller_name,
    COALESCE(l.line, '')::text AS look_line, COALESCE(l.language, '')::text AS look_language, COALESCE(l.topic, '')::text AS look_topic, COALESCE(l.urgent, '')::text AS look_urgent
FROM tickets t LEFT JOIN organizations o ON o.id = t.customer_id LEFT JOIN users u ON u.id = t.asked_by LEFT JOIN users k ON k.id = t.taken_by LEFT JOIN organizations ro ON ro.id = t.reseller_id LEFT JOIN ai_first_looks l ON l.ticket_id = t.id
CROSS JOIN LATERAL (SELECT (t.state <> 'closed' AND EXISTS (
    SELECT 1 FROM alerts a JOIN sites s ON s.id = a.site_id JOIN hosting_accounts h ON h.id = s.account_id
    WHERE a.kind = 'site' AND a.ended_at IS NULL AND (h.id = t.project_id OR t.project_id IS NULL AND h.customer_id = t.customer_id)))::boolean AS down) d
LEFT JOIN LATERAL (SELECT name, email FROM ticket_writers WHERE ticket_id = t.id ORDER BY added_at, email LIMIT 1) w ON true
WHERE (@state::text = '' OR t.state = @state) AND (@topic::text = '' OR t.topic = @topic)
    AND (sqlc.narg('taken_by')::uuid IS NULL OR t.taken_by = sqlc.narg('taken_by'))
    AND (sqlc.narg('customer_id')::uuid IS NULL OR t.customer_id = sqlc.narg('customer_id'))
    AND (sqlc.narg('id')::uuid IS NULL AND t.joined_into IS NULL OR t.id = sqlc.narg('id'))
    -- With whom: all, the host, all resellers, or one of them.
    AND (@desk::text = '' OR @desk = 'host' AND t.reseller_id IS NULL OR @desk = 'resellers' AND t.reseller_id IS NOT NULL)
    AND (sqlc.narg('reseller_id')::uuid IS NULL OR t.reseller_id = sqlc.narg('reseller_id'))
    AND (@writer::text = '' OR EXISTS (SELECT 1 FROM ticket_writers x WHERE x.ticket_id = t.id AND x.email = @writer))
    AND (@words::text = '' OR t.number = upper(@words) OR strpos(lower(t.subject), lower(@words)) > 0 OR strpos(lower(COALESCE(o.name, '')), lower(@words)) > 0
        OR EXISTS (SELECT 1 FROM ticket_writers x WHERE x.ticket_id = t.id AND x.email = lower(@words))
        OR EXISTS (SELECT 1 FROM ticket_messages m WHERE m.ticket_id = t.id AND (m.kind <> 'note' OR t.reseller_id IS NULL OR m.noted_by = t.reseller_id) AND to_tsvector('simple', m.body) @@ websearch_to_tsquery('simple', @words)))
ORDER BY NOT @newest::boolean AND t.state <> 'open', CASE WHEN t.state = 'open' AND NOT @newest::boolean THEN NOT (t.on_top OR d.down) END, CASE WHEN t.state = 'open' AND NOT @newest::boolean THEN t.since END, t.changed_at DESC, t.id
LIMIT @most::int OFFSET @skip::int;

-- name: CountOpenTickets :one
-- Those that wait for the host, or for a reseller.
SELECT count(*) AS open, count(*) FILTER (WHERE taken_by = @user_id::uuid) AS mine FROM tickets WHERE state = 'open' AND reseller_id IS NOT DISTINCT FROM sqlc.narg('reseller_id')::uuid;

-- name: TicketReseller :one
-- Whose people answer a ticket, or the one that it was joined into; NULL for the host.
SELECT w.reseller_id FROM tickets t JOIN tickets w ON w.id = COALESCE(t.joined_into, t.id) WHERE t.id = @id;

-- name: ResellerOfMessage :one
SELECT t.reseller_id FROM ticket_messages m JOIN tickets t ON t.id = m.ticket_id WHERE m.id = @id;

-- name: TicketsGoAlong :many
-- What is not closed goes to whoever looks after the customer now. What somebody had begun there stays behind.
WITH gone AS (
    UPDATE tickets t SET reseller_id = o.reseller_id, taken_by = NULL, on_top = false FROM organizations o
    WHERE o.id = t.customer_id AND t.customer_id = @customer_id::uuid AND (t.state <> 'closed' OR t.id = sqlc.narg('id')::uuid) AND t.reseller_id IS DISTINCT FROM o.reseller_id RETURNING t.id
), begun AS (
    DELETE FROM ticket_drafts d USING gone WHERE d.ticket_id = gone.id
)
SELECT id FROM gone;

-- name: PassedOn :many
-- With which tickets a reseller asked the host about one.
SELECT p.id, p.number, p.state FROM tickets p JOIN tickets t ON t.id = p.passed_from WHERE t.id = @id AND p.customer_id = t.reseller_id ORDER BY p.created_at;

-- name: PassedFrom :one
-- About which one a reseller asks, as long as they answer it.
SELECT t.id, t.number FROM tickets p JOIN tickets t ON t.id = p.passed_from WHERE p.id = @id AND t.reseller_id = p.customer_id;

-- name: TicketPeople :many
-- To whom the answers go, and whether they may read the ticket still.
SELECT u.id, u.name, u.email, (u.email_confirmed_at IS NOT NULL)::boolean AS confirmed, (u.disabled_at IS NULL AND EXISTS (SELECT 1 FROM ticket_readers r WHERE r.ticket_id = p.ticket_id AND r.user_id = u.id))::boolean AS reads
FROM ticket_people p JOIN users u ON u.id = p.user_id WHERE p.ticket_id = @ticket_id ORDER BY u.email;

-- name: TicketsAfter :many
-- Where the same people answer.
SELECT a.id, a.number FROM tickets a JOIN tickets t ON t.id = a.follows WHERE t.id = @id::uuid AND (a.reseller_id IS NOT DISTINCT FROM t.reseller_id OR t.reseller_id IS NULL) ORDER BY a.created_at;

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

-- name: ListSupportMailboxes :many
SELECT * FROM support_mailboxes ORDER BY address;

-- name: GetSupportMailbox :one
SELECT * FROM support_mailboxes WHERE id = @id;

-- name: SupportMailboxAt :one
SELECT * FROM support_mailboxes WHERE address = @address FOR UPDATE;

-- name: AnswersGoTo :one
-- The mailbox by which a ticket came, or else the one for its topic, or else any: of those that
-- the customers of a brand write to, its own before one that is for all.
-- Customers of a reseller who has a brand do not read the host's.
SELECT m.address FROM support_mailboxes m WHERE m.brand_id = @brand_id::uuid OR m.brand_id IS NULL AND NOT EXISTS (SELECT 1 FROM brands b WHERE b.id = @brand_id AND b.reseller_id IS NOT NULL)
ORDER BY m.id IS DISTINCT FROM sqlc.narg('id')::uuid, m.brand_id IS NULL, m.topic <> @topic, m.address LIMIT 1;

-- name: BrandOfTicket :one
-- That of its customer. As long as it has none, that of the mailbox by which it came, or the first.
SELECT coalesce(o.brand_id, m.brand_id, '00000000-0000-4000-8000-000000000001')::uuid FROM tickets t
LEFT JOIN organizations o ON o.id = t.customer_id LEFT JOIN support_mailboxes m ON m.id = t.mailbox_id WHERE t.id = @id;

-- name: AddSupportMailbox :exec
INSERT INTO support_mailboxes (id, address, topic, host, port, username, password_sealed, trial, visited_at, created_at, brand_id)
VALUES (@id, @address, @topic, @host, @port, @username, @password_sealed, '', @now, @now, sqlc.narg('brand_id'));

-- name: ChangeSupportMailbox :exec
UPDATE support_mailboxes SET topic = @topic, brand_id = sqlc.narg('brand_id'), port = @port, password_sealed = @password_sealed, visited_at = @now::timestamptz, problem = '', problem_since = NULL, problem_told = false WHERE id = @id;

-- name: SetMailboxTried :execrows
UPDATE support_mailboxes SET trial = @trial, trial_sent_at = @now::timestamptz, trial_came_at = NULL WHERE id = @id;

-- name: SetMailboxTrialCame :exec
UPDATE support_mailboxes SET trial = '', trial_came_at = @now::timestamptz WHERE id = @id;

-- name: SetMailboxVisited :exec
UPDATE support_mailboxes SET visited_at = @now::timestamptz, problem = '', problem_since = NULL, problem_told = false WHERE id = @id;

-- name: SetMailboxProblem :one
-- It answers whether the staff are to be told now: once, when it has lasted for a while.
UPDATE support_mailboxes m SET problem = @problem, problem_since = COALESCE(m.problem_since, @now::timestamptz), problem_told = m.problem_told OR COALESCE(m.problem_since, @now::timestamptz) < @before::timestamptz
FROM (SELECT b.id, b.problem_told FROM support_mailboxes b WHERE b.id = @id FOR UPDATE) old WHERE m.id = old.id
RETURNING (m.problem_told AND NOT old.problem_told)::boolean AS tell;

-- name: DeleteSupportMailbox :one
DELETE FROM support_mailboxes WHERE id = @id RETURNING address;

-- name: LockSupportEmails :exec
-- One email at a time, so that one that came to two mailboxes is taken in once.
SELECT pg_advisory_xact_lock(7307779136271869251);

-- name: SupportEmailsOf :many
SELECT uid, outcome, came_at FROM support_emails WHERE mailbox_id = @mailbox_id;

-- name: AddSupportEmailsBefore :exec
INSERT INTO support_emails (mailbox_id, uid, outcome, came_at) SELECT @mailbox_id, u, 'before', @now::timestamptz FROM unnest(@uids::text[]) u ON CONFLICT DO NOTHING;

-- name: AddSupportEmail :one
INSERT INTO support_emails (mailbox_id, uid, outcome, digest, came_at) VALUES (@mailbox_id, @uid, 'taken', sqlc.narg('digest'), @now) ON CONFLICT DO NOTHING RETURNING id;

-- name: SetSupportEmailOutcome :exec
UPDATE support_emails SET outcome = @outcome WHERE id = @id;

-- name: SupportEmailCameTwice :one
SELECT EXISTS (SELECT 1 FROM support_emails WHERE digest = @digest AND id <> @id AND came_at > @since)::boolean;

-- name: ForgetSupportEmails :exec
-- Those that are not in the mailbox any more.
DELETE FROM support_emails WHERE mailbox_id = @mailbox_id AND came_at < @before AND NOT (uid = ANY (@there::text[]));

-- name: ForgetSupportEmailTexts :exec
DELETE FROM support_email_texts WHERE came_at < @before;

-- name: AddSupportEmailText :exec
INSERT INTO support_email_texts (email_id, ticket_id, message_id, sender, name, subject, begins, sure, size, raw, confirmed, came_at)
VALUES (@email_id, sqlc.narg('ticket_id'), sqlc.narg('message_id'), @sender, @name, @subject, @begins, @sure, @size, sqlc.narg('raw'), @confirmed, @now);

-- name: SetSupportEmailTicket :exec
UPDATE support_email_texts SET ticket_id = @ticket_id::uuid, message_id = @message_id::uuid, confirmed = @confirmed WHERE email_id = @email_id;

-- name: SupportEmailRoom :one
-- How many bytes of emails are here.
SELECT COALESCE(sum(octet_length(raw)), 0)::bigint FROM support_email_texts;

-- name: CountEmailsFrom :one
SELECT count(*) FROM support_email_texts WHERE sender = @sender AND came_at > @since;

-- name: CountEmailsOfStrangers :one
SELECT count(*) FROM support_email_texts t JOIN support_emails e ON e.id = t.email_id WHERE NOT t.sure AND t.came_at > @since AND e.outcome = 'taken';

-- name: GotTheirNumber :one
SELECT EXISTS (SELECT 1 FROM support_email_texts WHERE sender = @sender AND confirmed AND came_at > @since)::boolean;

-- name: ListSetAside :many
SELECT e.id, e.outcome, t.sender, t.name, t.subject, t.begins, t.sure, t.came_at, (t.raw IS NOT NULL)::boolean AS here
FROM support_email_texts t JOIN support_emails e ON e.id = t.email_id WHERE t.ticket_id IS NULL ORDER BY t.came_at DESC, e.id LIMIT @most::int OFFSET @skip::int;

-- name: CountSetAside :one
SELECT count(*) FROM support_email_texts WHERE ticket_id IS NULL;

-- name: GetSetAside :one
SELECT sqlc.embed(e), sqlc.embed(t) FROM support_email_texts t JOIN support_emails e ON e.id = t.email_id WHERE e.id = @id AND t.ticket_id IS NULL FOR UPDATE;

-- name: WholeEmail :one
SELECT raw FROM support_email_texts WHERE raw IS NOT NULL AND (email_id = sqlc.narg('email_id')::uuid AND ticket_id IS NULL OR message_id = sqlc.narg('message_id')::uuid);

-- name: DropSetAsideOf :exec
-- What stands aside from a sender, or from a domain and those below it.
WITH theirs AS (DELETE FROM support_email_texts t WHERE t.ticket_id IS NULL AND (t.sender = @sender::text OR right(t.sender, length(@sender::text) + 1) IN ('@' || @sender::text, '.' || @sender::text)) RETURNING t.email_id)
UPDATE support_emails SET outcome = 'refused' WHERE id IN (SELECT email_id FROM theirs);

-- name: ListRefusedSenders :many
SELECT * FROM support_refused ORDER BY sender;

-- name: RefuseSender :execrows
INSERT INTO support_refused (sender, refused_at) VALUES (@sender, @now) ON CONFLICT DO NOTHING;

-- name: AcceptSender :execrows
DELETE FROM support_refused WHERE sender = @sender;

-- name: IsRefused :one
SELECT EXISTS (SELECT 1 FROM support_refused WHERE sender = ANY (@senders::text[]))::boolean;

-- name: TicketByThread :one
SELECT * FROM tickets WHERE thread = ANY (@threads::text[]) ORDER BY changed_at DESC LIMIT 1 FOR UPDATE;

-- name: TicketByNumber :one
SELECT * FROM tickets WHERE number = @number FOR UPDATE;

-- name: TakesPartInTicket :one
-- Whether answers go to an address: of somebody who may read the ticket still, or of a writer.
SELECT (EXISTS (SELECT 1 FROM ticket_people p JOIN users u ON u.id = p.user_id JOIN ticket_readers r ON r.ticket_id = p.ticket_id AND r.user_id = p.user_id WHERE p.ticket_id = @ticket_id AND lower(u.email) = @email AND u.email_confirmed_at IS NOT NULL AND u.disabled_at IS NULL)
    OR EXISTS (SELECT 1 FROM ticket_writers w WHERE w.ticket_id = @ticket_id AND w.email = @email))::boolean;

-- name: PeopleAt :many
-- Whose confirmed address it is, one for each brand, and whether they may read a ticket.
SELECT u.id, u.name, EXISTS (SELECT 1 FROM ticket_readers r WHERE r.ticket_id = sqlc.narg('ticket_id')::uuid AND r.user_id = u.id) AS reads
FROM users u WHERE lower(u.email) = @email AND u.email_confirmed_at IS NOT NULL AND u.disabled_at IS NULL ORDER BY u.created_at, u.id;

-- name: InsertTicketEmail :one
INSERT INTO ticket_messages (ticket_id, kind, user_id, name, body, at, sender, sure, hidden, quoted, too_large)
VALUES (@ticket_id, 'customer', sqlc.narg('user_id'), @name, @body, @now, @sender, @sure::boolean, @hidden, @quoted, @too_large) RETURNING id;

-- name: InsertTicketRemark :exec
-- Something that Innkeeper has to say to the staff.
INSERT INTO ticket_messages (ticket_id, kind, name, body, at, noted_by) SELECT t.id, 'note', 'Innkeeper', @body, @now, t.reseller_id FROM tickets t WHERE t.id = @ticket_id;

-- name: AddTicketWriter :exec
INSERT INTO ticket_writers (ticket_id, email, name, added_at) VALUES (@ticket_id, @email, @name, @now) ON CONFLICT DO NOTHING;

-- name: TicketWriters :many
SELECT * FROM ticket_writers WHERE ticket_id = @ticket_id ORDER BY added_at, email;

-- name: RemoveTicketWriter :exec
DELETE FROM ticket_writers WHERE ticket_id = @ticket_id AND email = @email;

-- name: ShowMessagesOf :exec
-- The staff say that somebody belongs here: the customer reads what they have written.
UPDATE ticket_messages SET hidden = false WHERE ticket_id = @ticket_id AND sender = @sender;

-- name: SetTicketOwner :exec
UPDATE tickets SET customer_id = @customer_id::uuid, language = @language WHERE id = @id;

-- name: FirstTicketMessage :one
SELECT * FROM ticket_messages WHERE ticket_id = @ticket_id AND kind <> 'note' ORDER BY position LIMIT 1;

-- name: WritersToPeople :many
-- Writers who are with the customer now read the ticket in their panel.
WITH theirs AS (
    SELECT w.ticket_id, w.email, u.id AS user_id, u.name FROM ticket_writers w JOIN tickets t ON t.id = w.ticket_id JOIN users u ON lower(u.email) = w.email AND u.email_confirmed_at IS NOT NULL AND u.disabled_at IS NULL
    JOIN memberships m ON m.user_id = u.id AND m.organization_id = t.customer_id WHERE w.ticket_id = @ticket_id
), added AS (
    INSERT INTO ticket_people (ticket_id, user_id) SELECT ticket_id, user_id FROM theirs ON CONFLICT DO NOTHING
), gone AS (
    DELETE FROM ticket_writers w USING theirs h WHERE w.ticket_id = h.ticket_id AND w.email = h.email
), wrote AS (
    UPDATE ticket_messages m SET user_id = h.user_id, name = h.name FROM theirs h WHERE m.ticket_id = h.ticket_id AND m.sender = h.email
)
SELECT user_id, email FROM theirs;

-- name: SetTicketAskedBy :exec
UPDATE tickets SET asked_by = @user_id::uuid WHERE id = @id AND asked_by IS NULL;

-- name: OwnersAt :many
-- With which customers the person with an address is, for a guess.
SELECT u.name AS person, o.id, o.name FROM users u JOIN memberships m ON m.user_id = u.id JOIN organizations o ON o.id = m.organization_id AND o.kind = 'customer'
WHERE lower(u.email) = @email AND u.email_confirmed_at IS NOT NULL AND u.disabled_at IS NULL ORDER BY o.name;

-- name: AddTicketFile :one
INSERT INTO ticket_files (user_id, name, size, state, content, created_at) VALUES (@user_id::uuid, @name, @size, 'coming', @content, @now) RETURNING id;

-- name: AddToTicketFile :one
UPDATE ticket_files SET content = content || @part::bytea WHERE id = @id AND user_id = @user_id::uuid AND message_id IS NULL AND state = 'coming' AND octet_length(content) + octet_length(@part::bytea) <= size
RETURNING name, size, octet_length(content)::bigint AS came;

-- name: ContentOfTicketFile :one
SELECT content FROM ticket_files WHERE id = @id;

-- name: SetTicketFileCame :exec
UPDATE ticket_files SET state = @state, picture = sqlc.narg('picture'), picture_type = @picture_type WHERE id = @id;

-- name: UnsentTicketFiles :many
-- What somebody has added and not sent, the newest first.
SELECT id, size FROM ticket_files WHERE user_id = @user_id::uuid AND message_id IS NULL ORDER BY position DESC;

-- name: DeleteUnsentTicketFile :execrows
DELETE FROM ticket_files WHERE id = @id AND user_id = @user_id::uuid AND message_id IS NULL;

-- name: DeleteUnsentTicketFiles :exec
DELETE FROM ticket_files WHERE message_id IS NULL AND created_at < @before;

-- name: SendTicketFiles :many
UPDATE ticket_files SET message_id = @message_id::uuid WHERE id = ANY (@ids::uuid[]) AND user_id = @user_id::uuid AND message_id IS NULL AND state <> 'coming' RETURNING id, size;

-- name: AddEmailFile :exec
INSERT INTO ticket_files (message_id, name, size, state, content, created_at) VALUES (@message_id::uuid, @name, octet_length(@content::bytea), 'coming', @content::bytea, @now);

-- name: NextEmailFile :one
-- One that came with an email, and nobody has looked at.
SELECT id, message_id::uuid AS message_id, name, content FROM ticket_files WHERE state = 'coming' AND message_id IS NOT NULL ORDER BY position LIMIT 1;

-- name: DeleteTicketFile :exec
DELETE FROM ticket_files WHERE id = @id;

-- name: LeaveOutOfMessage :exec
UPDATE ticket_messages SET left_out = left_out || @note::text WHERE id = @id;

-- name: FilesOfTicket :many
SELECT f.id, f.message_id::uuid AS message_id, f.name, f.size, f.state, f.virus, (f.picture IS NOT NULL)::boolean AS has_picture
FROM ticket_files f JOIN ticket_messages m ON m.id = f.message_id WHERE m.ticket_id = @ticket_id ORDER BY f.position;

-- name: FilesOfMessage :many
SELECT name, size, state, content FROM ticket_files WHERE message_id = @message_id::uuid ORDER BY position;

-- name: ReadTicketFile :one
-- One's own that is not sent yet, or one in a message that one may read. The staff read all that was sent.
SELECT f.state, f.content, f.picture, f.picture_type FROM ticket_files f LEFT JOIN ticket_messages m ON m.id = f.message_id
WHERE f.id = @id AND (f.message_id IS NULL AND f.user_id = @user_id::uuid OR m.id IS NOT NULL AND (@staff::boolean
    OR EXISTS (SELECT 1 FROM tickets t JOIN memberships b ON b.organization_id = t.reseller_id WHERE t.id = m.ticket_id AND b.user_id = @user_id::uuid)
    OR m.kind <> 'note' AND NOT m.hidden AND EXISTS (SELECT 1 FROM ticket_readers r WHERE r.ticket_id = m.ticket_id AND r.user_id = @user_id::uuid)));

-- name: WaitingTicketFiles :many
SELECT id, size FROM ticket_files WHERE state = 'waits' ORDER BY position LIMIT 100;

-- name: SetTicketFileLooked :exec
-- Of a harmful one, nothing stays.
UPDATE ticket_files SET state = CASE WHEN @virus::text = '' THEN 'clean' ELSE 'harmful' END, virus = @virus::text, content = CASE WHEN @virus::text = '' THEN content ELSE ''::bytea END, picture = CASE WHEN @virus::text = '' THEN picture END WHERE id = @id AND state = 'waits';

-- name: GiveUpWaitingFiles :execrows
UPDATE ticket_files SET state = 'unseen' WHERE state = 'waits' AND created_at < @before;

-- name: ClearTicketFiles :execrows
-- Of tickets that were closed long ago.
UPDATE ticket_files f SET state = 'gone', content = ''::bytea, picture = NULL FROM ticket_messages m JOIN tickets t ON t.id = m.ticket_id
WHERE m.id = f.message_id AND t.state = 'closed' AND t.since < @before AND f.state NOT IN ('gone', 'harmful');

-- name: SupportBytes :one
-- How much files and whole emails take.
SELECT (COALESCE((SELECT sum(octet_length(content) + COALESCE(octet_length(picture), 0)) FROM ticket_files), 0) + COALESCE((SELECT sum(octet_length(raw)) FROM support_email_texts), 0))::bigint;

-- name: SetTicketSecret :exec
UPDATE ticket_messages SET secret_sealed = @sealed, had_secret = true WHERE id = @id;

-- name: TicketSecret :one
SELECT m.secret_sealed, t.id AS ticket_id, t.number, t.reseller_id FROM ticket_messages m JOIN tickets t ON t.id = m.ticket_id WHERE m.id = @id AND m.secret_sealed IS NOT NULL;

-- name: BesideProjects :many
-- A customer's projects, or the one alone that a ticket is about. That one comes first.
SELECT a.id, a.name, a.node_id, COALESCE(p.name, '')::text AS plan, (s.at IS NOT NULL)::boolean AS suspended, COALESCE(s.at, 'epoch')::timestamptz AS suspended_at, COALESCE(s.reason, '')::text AS suspended_for, count(*) OVER () AS total
FROM hosting_accounts a LEFT JOIN plans p ON p.id = a.plan_id
LEFT JOIN LATERAL (SELECT u.at, u.reason FROM suspensions u WHERE u.account_id = a.id ORDER BY u.at LIMIT 1) s ON true
WHERE a.removed_at IS NULL AND (a.customer_id = sqlc.narg('customer_id')::uuid OR a.id = sqlc.narg('project_id')::uuid)
ORDER BY a.id IS DISTINCT FROM sqlc.narg('project_id')::uuid, lower(a.name), a.id LIMIT @most::int;

-- name: BesideTroubles :many
-- What is wrong with projects now, and what was in the last day. If it is their whole server, project_id
-- is zero.
WITH theirs AS (SELECT a.id, a.name, a.node_id FROM hosting_accounts a WHERE a.removed_at IS NULL AND (a.customer_id = sqlc.narg('customer_id')::uuid OR a.id = sqlc.narg('project_id')::uuid))
SELECT x.project_id::uuid AS project_id, x.project::text AS project, x.kind::text AS kind, x.words::text AS words, x.began_at::timestamptz AS began_at, x.ended_at FROM (
    SELECT p.id AS project_id, p.name AS project, 'alert' AS kind, l.summary AS words, l.began_at, l.ended_at
    FROM alerts l LEFT JOIN sites s ON s.id = l.site_id JOIN theirs p ON p.id = COALESCE(l.account_id, s.account_id) WHERE l.ended_at IS NULL OR l.ended_at > @since::timestamptz
    UNION ALL
    SELECT '00000000-0000-0000-0000-000000000000', '', 'alert', l.summary, l.began_at, l.ended_at
    FROM alerts l WHERE l.kind IN ('server', 'service') AND l.node_id IN (SELECT p.node_id FROM theirs p) AND (l.ended_at IS NULL OR l.ended_at > @since::timestamptz)
    UNION ALL
    SELECT p.id, p.name, 'backup', b.state, b.created_at, b.ended_at FROM backups b JOIN theirs p ON p.id = b.account_id WHERE b.state IN ('failed', 'incomplete') AND b.ended_at > @since::timestamptz
) x ORDER BY x.ended_at IS NOT NULL, x.began_at DESC LIMIT 50;

-- name: BesideDomains :many
SELECT id, name, ends_at, count(*) OVER () AS total FROM domains WHERE customer_id = @customer_id::uuid AND state NOT IN ('back', 'lost', 'ended') ORDER BY name LIMIT @most::int;

-- name: ListSavedAnswers :many
SELECT * FROM saved_answers WHERE reseller_id IS NOT DISTINCT FROM sqlc.narg('reseller_id')::uuid ORDER BY language <> @language::text, lower(name), language;

-- name: AddSavedAnswer :one
INSERT INTO saved_answers (name, language, body, updated_at, reseller_id) VALUES (@name, @language, @body, @now, sqlc.narg('reseller_id')) RETURNING id;

-- name: ChangeSavedAnswer :execrows
UPDATE saved_answers SET name = @name, language = @language, body = @body, updated_at = @now WHERE id = @id AND reseller_id IS NOT DISTINCT FROM sqlc.narg('reseller_id')::uuid;

-- name: DeleteSavedAnswer :execrows
DELETE FROM saved_answers WHERE id = @id AND reseller_id IS NOT DISTINCT FROM sqlc.narg('reseller_id')::uuid;

-- name: GetTicket :one
-- Of one that was joined into another one, that one.
SELECT * FROM tickets WHERE id = (SELECT COALESCE(t.joined_into, t.id) FROM tickets t WHERE t.id = @id);

-- name: WhereTicketIs :one
-- Of a ticket that was joined into another one, that one.
SELECT COALESCE(joined_into, id)::uuid FROM tickets WHERE id = @id;

-- name: GuestAsked :one
-- Whether somebody asked in one of these tickets who only works in a project of the customer's.
SELECT EXISTS (SELECT 1 FROM tickets t JOIN project_members p ON p.account_id = t.project_id AND p.user_id = t.asked_by
    WHERE t.id = ANY (@ids::uuid[]) AND NOT EXISTS (SELECT 1 FROM memberships m WHERE m.organization_id = t.customer_id AND m.user_id = t.asked_by))::boolean;

-- name: MoveTicketMessages :exec
UPDATE ticket_messages SET ticket_id = @into_id::uuid WHERE ticket_id = @from_id::uuid;

-- name: MoveTicketEmails :exec
UPDATE support_email_texts SET ticket_id = @into_id::uuid WHERE ticket_id = @from_id::uuid;

-- name: MoveTicketPeople :exec
WITH gone AS (DELETE FROM ticket_people WHERE ticket_id = @from_id::uuid RETURNING user_id)
INSERT INTO ticket_people (ticket_id, user_id) SELECT @into_id::uuid, user_id FROM gone ON CONFLICT DO NOTHING;

-- name: MoveTicketWriters :exec
WITH gone AS (DELETE FROM ticket_writers WHERE ticket_id = @from_id::uuid RETURNING email, name, added_at)
INSERT INTO ticket_writers (ticket_id, email, name, added_at) SELECT @into_id::uuid, email, name, added_at FROM gone ON CONFLICT DO NOTHING;

-- name: DeleteTicketDrafts :exec
DELETE FROM ticket_drafts WHERE ticket_id = @ticket_id;

-- name: LeadTicketsTo :exec
-- What led to a ticket, or goes on from it, leads to the other one.
UPDATE tickets SET joined_into = CASE WHEN joined_into = @from_id::uuid THEN @into_id::uuid ELSE joined_into END,
    follows = CASE WHEN follows = @from_id::uuid AND id <> @into_id::uuid THEN @into_id::uuid WHEN follows = @from_id::uuid THEN NULL ELSE follows END
WHERE joined_into = @from_id::uuid OR follows = @from_id::uuid;

-- name: CloseJoinedTicket :exec
UPDATE tickets SET state = 'closed', since = @now::timestamptz, changed_at = @now::timestamptz, joined_into = @into_id::uuid, taken_by = NULL, on_top = false WHERE id = @id;

-- name: SetJoinedTicket :exec
UPDATE tickets SET state = @state, since = @since, changed_at = @now, taken_by = COALESCE(taken_by, sqlc.narg('taken_by')), on_top = on_top OR @on_top, first_answer_at = LEAST(first_answer_at, sqlc.narg('first_answer_at')) WHERE id = @id;

-- name: BesideJobs :many
-- Scheduled jobs of a customer's projects, or of the one that a ticket is about. That one's come first.
SELECT p.name, p.created_at, a.id AS project_id, a.name AS project, a.node_id
FROM processes p JOIN hosting_accounts a ON a.id = p.account_id
WHERE p.kind = 'scheduled' AND p.removed_at IS NULL AND a.removed_at IS NULL AND (a.customer_id = sqlc.narg('customer_id')::uuid OR a.id = sqlc.narg('project_id')::uuid)
ORDER BY a.id IS DISTINCT FROM sqlc.narg('project_id')::uuid, a.name, p.name LIMIT @most::int;
