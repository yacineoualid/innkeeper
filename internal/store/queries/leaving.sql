-- SPDX-License-Identifier: AGPL-3.0-only
-- What is kept about a person, and what goes with their account (ADR-0052, decisions 27 and 28).

-- name: MyData :many
-- All that is kept about a person: what has their number, what has their email address if they have
-- shown that it is theirs, and what the customers have whom they own. Without what lets somebody in,
-- such as the hash of a session's token.
WITH me AS (SELECT id, email, email_confirmed_at IS NOT NULL AS theirs FROM users WHERE users.id = @user_id),
    mine AS (SELECT organization_id AS id FROM memberships WHERE memberships.user_id = @user_id AND role = 'owner' AND EXISTS (SELECT 1 FROM organizations o WHERE o.id = organization_id AND o.kind = 'customer'))
SELECT 'account'::text AS about, jsonb_build_object('email', t.email, 'name', t.name, 'created_at', t.created_at, 'email_confirmed_at', t.email_confirmed_at) AS content FROM users t WHERE t.id = @user_id
UNION ALL (SELECT 'passkeys', jsonb_build_object('name', t.name, 'created_at', t.created_at, 'last_used_at', t.last_used_at) FROM passkeys t WHERE t.user_id = @user_id ORDER BY t.created_at)
UNION ALL (SELECT 'sessions', to_jsonb(t) - 'token_hash' - 'user_id' FROM sessions t WHERE t.user_id = @user_id ORDER BY t.created_at)
UNION ALL (SELECT 'roles', jsonb_build_object('in', o.name, 'role', t.role, 'since', t.created_at) FROM memberships t JOIN organizations o ON o.id = t.organization_id WHERE t.user_id = @user_id ORDER BY t.created_at)
UNION ALL (SELECT 'projects_as_a_guest', jsonb_build_object('project', a.name, 'role', t.role, 'since', t.created_at) FROM project_members t JOIN hosting_accounts a ON a.id = t.account_id WHERE t.user_id = @user_id ORDER BY t.created_at)
UNION ALL (SELECT 'email_choices', jsonb_build_object('in', o.name, 'kind', t.kind, 'wanted', t.wanted) FROM notice_choices t JOIN organizations o ON o.id = t.organization_id WHERE t.user_id = @user_id ORDER BY o.name, t.kind)
UNION ALL (SELECT 'news_you_marked_as_read', jsonb_build_object('title', x.title) FROM news_read t JOIN news_texts x ON x.news_id = t.news_id WHERE t.user_id = @user_id ORDER BY x.title)
UNION ALL (SELECT 'confirmations_of_an_address', jsonb_build_object('email', t.email, 'asked_at', t.created_at, 'used_at', t.used_at) FROM address_requests t WHERE t.user_id = @user_id ORDER BY t.created_at)
UNION ALL (SELECT 'ways_back_in', jsonb_build_object('asked_at', t.created_at) FROM recovery_requests t WHERE t.user_id = @user_id ORDER BY t.created_at)
UNION ALL (SELECT 'invitations', jsonb_build_object('email', t.email, 'role', t.role, 'invited_at', t.created_at, 'accepted_at', t.accepted_at) FROM invitations t, me WHERE t.accepted_by = me.id OR me.theirs AND t.email = me.email ORDER BY t.created_at)
UNION ALL (SELECT 'ssh_keys', jsonb_build_object('name', t.name, 'fingerprint', t.fingerprint, 'added_at', t.created_at) FROM ssh_keys t WHERE t.created_by = @user_id ORDER BY t.created_at)
UNION ALL (SELECT 'programs', jsonb_build_object('name', u.name, 'made_at', t.created_at, 'keys', (SELECT jsonb_agg(jsonb_build_object('ending', k.ending, 'made_at', k.created_at, 'ends_at', k.ends_at, 'ended_at', k.ended_at, 'used_at', k.used_at, 'used_from', k.used_from) ORDER BY k.created_at) FROM program_keys k WHERE k.program_id = t.id))
    FROM programs t JOIN users u ON u.id = t.id WHERE t.made_by = @user_id OR t.customer_id IN (SELECT mine.id FROM mine) ORDER BY t.created_at)
UNION ALL (SELECT 'agreements', to_jsonb(t) - 'user_id' - 'customer_id' FROM agreements t, me WHERE t.user_id = me.id OR me.theirs AND t.user_email = me.email ORDER BY t.agreed_at)
UNION ALL (SELECT 'orders', jsonb_build_object('number', t.number, 'ordered_at', t.created_at, 'state', t.state, 'buyer', t.buyer, 'domain', t.domain, 'currency', t.currency, 'gross', t.gross, 'agreed', t.agreed, 'ip', t.ip,
        'registers', (SELECT jsonb_build_object('name', r.name, 'holder', r.holder) FROM order_domains r WHERE r.order_id = t.id))
    FROM orders t, me WHERE t.by_user = me.id OR t.customer_id IN (SELECT mine.id FROM mine) OR me.theirs AND t.buyer ->> 'email' = me.email ORDER BY t.created_at)
UNION ALL (SELECT 'withdrawals', jsonb_build_object('received_at', t.received_at, 'name', t.name, 'contract', t.contract, 'email', t.email, 'state', t.state) FROM withdrawals t, me WHERE t.by_user = me.id OR t.customer_id IN (SELECT mine.id FROM mine) OR me.theirs AND t.email = me.email ORDER BY t.received_at)
UNION ALL (SELECT 'cancellations', jsonb_build_object('received_at', t.received_at, 'name', t.name, 'identity', t.identity, 'contract', t.contract, 'email', t.email, 'reason', t.reason, 'state', t.state) FROM cancellations t, me WHERE t.customer_id IN (SELECT mine.id FROM mine) OR me.theirs AND t.email = me.email ORDER BY t.received_at)
UNION ALL (SELECT 'reports', jsonb_build_object('number', t.number, 'received_at', t.received_at, 'kind', t.kind, 'addresses', t.addresses, 'why', t.why, 'name', t.name, 'email', t.email, 'postal', t.postal, 'phone', t.phone) FROM reports t, me WHERE me.theirs AND t.email = me.email ORDER BY t.received_at)
UNION ALL (SELECT 'tickets', jsonb_build_object('number', t.number, 'subject', t.subject, 'about', t.about, 'asked_at', t.created_at, 'state', t.state, 'helped', t.helped, 'helped_why', t.helped_why,
        'messages', (SELECT jsonb_agg(jsonb_build_object('at', x.at, 'from', x.name, 'by', x.kind, 'text', x.body, 'files', (SELECT jsonb_agg(f.name ORDER BY f.position) FROM ticket_files f WHERE f.message_id = x.id)) ORDER BY x.position) FROM ticket_messages x WHERE x.ticket_id = t.id AND x.kind <> 'note' AND NOT x.hidden))
    FROM tickets t, me WHERE t.joined_into IS NULL AND (t.asked_by = me.id OR t.customer_id IN (SELECT mine.id FROM mine) OR EXISTS (SELECT 1 FROM ticket_readers r WHERE r.ticket_id = t.id AND r.user_id = me.id)) ORDER BY t.created_at)
UNION ALL (SELECT 'what_you_wrote_in_tickets', jsonb_build_object('at', t.at, 'text', t.body) FROM ticket_messages t WHERE t.user_id = @user_id ORDER BY t.position)
UNION ALL (SELECT 'questions_to_an_ai', CASE WHEN t.ticket_id IS NULL THEN to_jsonb(t) - 'user_id' ELSE to_jsonb(t) - 'user_id' - 'about' - 'exchange' END FROM ai_questions t WHERE t.user_id = @user_id ORDER BY t.at)
UNION ALL (SELECT 'looks_at_customers', jsonb_build_object('customer', o.name, 'reason', t.reason, 'began_at', t.began_at, 'ended_at', t.ended_at) FROM customer_looks t JOIN organizations o ON o.id = t.customer_id WHERE t.user_id = @user_id ORDER BY t.began_at)
UNION ALL (SELECT 'customers', jsonb_build_object('name', t.name, 'since', t.created_at) FROM organizations t WHERE t.id IN (SELECT mine.id FROM mine) ORDER BY t.created_at)
UNION ALL (SELECT 'resellers', jsonb_build_object('customer', o.name, 'since', t.since) FROM resellers t JOIN organizations o ON o.id = t.organization_id WHERE t.organization_id IN (SELECT mine.id FROM mine) ORDER BY t.since)
UNION ALL (SELECT 'firms', to_jsonb(t) - 'id' - 'reseller_id' FROM sellers t WHERE t.reseller_id IN (SELECT mine.id FROM mine) ORDER BY t.created_at)
UNION ALL (SELECT 'customers_of_yours', jsonb_build_object('name', t.name, 'since', t.created_at) FROM organizations t WHERE t.reseller_id IN (SELECT mine.id FROM mine) ORDER BY t.created_at)
UNION ALL (SELECT 'billing_addresses', to_jsonb(t) - 'customer_id' - 'accepted_by' FROM buyers t WHERE t.customer_id IN (SELECT mine.id FROM mine))
UNION ALL (SELECT 'products', jsonb_build_object('product', coalesce(nullif(t.called, ''), p.name), 'from', t.started_at, 'until', t.ended_at, 'amount', t.agreed_amount, 'why_it_ends', nullif(t.ending_why, '')) FROM subscriptions t JOIN products p ON p.id = t.product_id WHERE t.customer_id IN (SELECT mine.id FROM mine) ORDER BY t.started_at)
UNION ALL (SELECT 'bills', jsonb_build_object('number', t.number, 'kind', t.kind, 'date', t.issued_on, 'currency', t.currency, 'gross', t.gross, 'parties', t.parties) FROM invoices t WHERE t.customer_id IN (SELECT mine.id FROM mine) AND t.number IS NOT NULL ORDER BY t.issued_on)
UNION ALL (SELECT 'bills_from_before', jsonb_build_object('your_number_there', t.client, 'number', t.number, 'date', t.issued_on, 'due', t.due_on, 'paid', t.paid_on, 'state', t.status, 'currency', t.currency, 'total', t.total / 10000.0, 'lines', t.lines) FROM old_bills t JOIN old_clients c ON c.seller_id = t.seller_id AND c.client = t.client AND c.state = 'here' WHERE c.customer_id IN (SELECT mine.id FROM mine) ORDER BY t.issued_on)
UNION ALL (SELECT 'ways_to_pay', jsonb_build_object('kind', t.kind, 'brand', t.brand, 'last4', t.last4, 'agreed_text', t.agreed_text, 'agreed_at', t.agreed_at, 'agreed_ip', t.agreed_ip, 'removed_at', t.removed_at) FROM ways_to_pay t WHERE t.customer_id IN (SELECT mine.id FROM mine) ORDER BY t.agreed_at)
UNION ALL (SELECT 'payments', jsonb_build_object('at', t.created_at, 'currency', t.currency, 'amount', t.amount, 'state', t.state, 'kind', t.way_kind, 'last4', t.way_last4) FROM payment_attempts t WHERE t.customer_id IN (SELECT mine.id FROM mine) ORDER BY t.created_at)
UNION ALL (SELECT 'domains', jsonb_build_object('name', t.name, 'state', t.state, 'holder', t.holder, 'name_servers', t.name_servers, 'ordered_at', t.created_at, 'registered_at', t.registered_at, 'ends_at', t.ends_at, 'ended_at', t.ended_at) FROM domains t, me WHERE t.customer_id IN (SELECT mine.id FROM mine) OR me.theirs AND lower(t.holder ->> 'email') = lower(me.email) ORDER BY t.name, t.created_at)
UNION ALL (SELECT 'domains_that_were_shown', jsonb_build_object('name', t.name, 'state', t.state, 'entered_at', t.entered_at, 'proven_at', t.proven_at) FROM domain_claims t WHERE t.customer_id IN (SELECT mine.id FROM mine) ORDER BY t.name)
UNION ALL (SELECT 'programs_in_which_you_ordered', jsonb_build_object('program', p.name, 'your_number_there', t.number, 'email', t.email, 'since', t.created_at) FROM elsewhere_clients t JOIN users p ON p.id = t.program_id WHERE t.user_id = @user_id OR t.customer_id IN (SELECT mine.id FROM mine) ORDER BY t.created_at)
UNION ALL (SELECT 'what_you_did', jsonb_build_object('at', t.occurred_at, 'ip', t.actor_ip, 'action', t.action) FROM (SELECT * FROM audit_events e WHERE e.actor_user_id = @user_id::uuid ORDER BY e.id DESC LIMIT 10000) t ORDER BY t.id);

-- name: OwnedAlone :many
-- The customers of whom a person is the last owner, with how many others are in each.
SELECT o.id, o.name, (SELECT count(*) FROM memberships x WHERE x.organization_id = o.id AND x.user_id <> m.user_id) AS others
FROM memberships m JOIN organizations o ON o.id = m.organization_id AND o.kind = 'customer'
WHERE m.user_id = @user_id AND m.role = 'owner'
    AND NOT EXISTS (SELECT 1 FROM memberships x WHERE x.organization_id = o.id AND x.role = 'owner' AND x.user_id <> m.user_id)
ORDER BY o.id;

-- name: HostRoleOf :one
-- A person's role on the host's staff, and whether they are its last owner.
SELECT m.role, (m.role = 'owner' AND NOT EXISTS (SELECT 1 FROM memberships x WHERE x.organization_id = o.id AND x.role = 'owner' AND x.user_id <> m.user_id))::boolean AS last_owner
FROM memberships m JOIN organizations o ON o.id = m.organization_id AND o.kind <> 'customer' WHERE m.user_id = @user_id;

-- name: LeftOfCustomer :many
-- What stands in the way of closing a customer: projects, products and orders, by name.
SELECT 'project'::text AS kind, a.name FROM hosting_accounts a WHERE a.customer_id = @customer_id::uuid AND a.removed_at IS NULL
UNION ALL SELECT 'product', p.name FROM subscriptions s JOIN products p ON p.id = s.product_id WHERE s.customer_id = @customer_id::uuid AND s.ended_at IS NULL
UNION ALL SELECT 'order', o.number FROM orders o WHERE o.customer_id = @customer_id::uuid AND o.state IN ('open', 'moving', 'review', 'waiting') AND EXISTS (SELECT 1 FROM organizations c WHERE c.id = o.customer_id)
ORDER BY 1, 2;

-- name: ForgetWhoOrdered :exec
UPDATE orders SET ip = NULL WHERE customer_id = @customer_id::uuid;

-- name: ForgetQuestions :exec
DELETE FROM ai_questions WHERE user_id = @user_id::uuid;

-- name: AddressOnlyTheirs :one
-- Somebody's email address, if they have shown that it is theirs and have no account with another brand
-- (ADR-0067); empty otherwise. What is known only by the address goes with an account if there is one.
SELECT CASE WHEN u.email_confirmed_at IS NOT NULL
    AND NOT EXISTS (SELECT 1 FROM users o WHERE o.id <> u.id AND lower(o.email) = lower(u.email) AND o.email_confirmed_at IS NOT NULL) THEN u.email ELSE '' END::text
FROM users u WHERE u.id = @user_id;

-- name: ForgetNamesInTickets :exec
-- What they wrote stays with the customer, or with the host.
UPDATE ticket_messages SET name = '', sender = '' WHERE user_id = @user_id::uuid OR @email::text <> '' AND sender = lower(@email::text);

-- name: ForgetElsewhereOf :exec
-- What a program said of them (ADR-0065).
UPDATE elsewhere_clients SET email = '' WHERE user_id = @user_id::uuid;

-- name: ForgetUnsentFiles :exec
DELETE FROM ticket_files WHERE user_id = @user_id::uuid AND message_id IS NULL;

-- name: ForgetEmailsToSupport :exec
DELETE FROM support_email_texts WHERE @email::text <> '' AND sender = lower(@email::text);

-- name: ForgetWriter :exec
DELETE FROM ticket_writers WHERE @email::text <> '' AND email = lower(@email::text);

-- name: ForgetTicketsOf :exec
-- Those that nobody else reads: a guest asked about a project of the host's own.
DELETE FROM tickets WHERE asked_by = @user_id::uuid AND customer_id IS NULL;

-- name: ForgetInvitationsOf :exec
DELETE FROM invitations WHERE accepted_by = @user_id::uuid OR @email::text <> '' AND email = @email::text;

-- name: DeleteUser :execrows
DELETE FROM users WHERE id = @id;

-- name: AllKeysAddedBy :many
-- The SSH keys that somebody added to projects that are not removed.
SELECT k.id, k.name, a.name AS project FROM ssh_keys k JOIN hosting_accounts a ON a.id = k.account_id AND a.removed_at IS NULL WHERE k.created_by = @user_id::uuid ORDER BY a.name, k.name;
