-- SPDX-License-Identifier: AGPL-3.0-only
-- What waits for somebody (ADR-0076). reseller_id says whose it is: NULL for the host.

-- name: ListNeedsPutAway :many
SELECT need, urgency, size, until FROM needs_put_away WHERE user_id = @user_id AND until > @now::timestamptz;

-- name: PutNeedAway :exec
INSERT INTO needs_put_away (user_id, need, urgency, size, until) VALUES (@user_id, @need, @urgency, @size, @until)
ON CONFLICT (user_id, need) DO UPDATE SET urgency = EXCLUDED.urgency, size = EXCLUDED.size, until = EXCLUDED.until;

-- name: BringNeedBack :execrows
DELETE FROM needs_put_away WHERE user_id = @user_id AND need = @need;

-- name: ForgetNeedsPutAway :exec
-- Those that are back anyway.
DELETE FROM needs_put_away WHERE user_id = @user_id AND until <= @now::timestamptz;

-- name: AlertsThatNeed :many
-- What is wrong now: for the host about servers and all projects, for a reseller about their customers'
-- projects. customers says that a project is a customer's.
SELECT a.id, a.kind, a.subject, a.grave, a.summary, a.began_at, a.node_id, n.name AS server, a.site_id, p.id AS account_id, COALESCE(p.name, '')::text AS project,
    a.staff, (p.customer_id IS NOT NULL)::boolean AS customers
FROM alerts a
JOIN nodes n ON n.id = a.node_id
LEFT JOIN sites s ON s.id = a.site_id
LEFT JOIN hosting_accounts p ON p.id = COALESCE(a.account_id, s.account_id)
LEFT JOIN organizations c ON c.id = p.customer_id
WHERE a.ended_at IS NULL AND (sqlc.narg('reseller_id')::uuid IS NULL OR c.reseller_id = sqlc.narg('reseller_id') AND a.staff <> 'only')
ORDER BY a.grave DESC, a.began_at, a.id;

-- name: TicketsThatNeed :one
-- How many wait for an answer, and the one that is the first at the desk.
SELECT count(*) OVER () AS open, t.id, t.subject, t.since, COALESCE(o.name, '')::text AS customer_name, COALESCE(u.name, '')::text AS asked_by_name, COALESCE(w.name, w.email, '')::text AS writer
FROM tickets t LEFT JOIN organizations o ON o.id = t.customer_id LEFT JOIN users u ON u.id = t.asked_by
LEFT JOIN LATERAL (SELECT NULLIF(name, '') AS name, email FROM ticket_writers WHERE ticket_id = t.id ORDER BY added_at, email LIMIT 1) w ON true
WHERE t.state = 'open' AND t.reseller_id IS NOT DISTINCT FROM sqlc.narg('reseller_id')::uuid
ORDER BY NOT (t.on_top OR EXISTS (
    SELECT 1 FROM alerts a JOIN sites s ON s.id = a.site_id JOIN hosting_accounts h ON h.id = s.account_id
    WHERE a.kind = 'site' AND a.ended_at IS NULL AND (h.id = t.project_id OR t.project_id IS NULL AND h.customer_id = t.customer_id))), t.since, t.id
LIMIT 1;

-- name: ReportsThatNeed :one
-- How many nobody has decided about, and the gravest.
SELECT count(*) OVER () AS waiting, number, kind, received_at, addresses FROM reports WHERE outcome = ''
ORDER BY CASE kind WHEN 'child_abuse' THEN 0 WHEN 'false_page' THEN 1 WHEN 'harmful_files' THEN 2 ELSE 3 END, received_at LIMIT 1;

-- name: OrdersThatNeed :many
SELECT o.id, o.number, o.gross, o.currency, o.review_since, o.signs, p.name AS product_name, COALESCE(NULLIF(o.buyer ->> 'company', ''), o.buyer ->> 'name', '')::text AS buyer_name
FROM orders o JOIN products p ON p.id = o.product_id JOIN sellers s ON s.id = o.seller_id
WHERE o.state = 'review' AND s.reseller_id IS NOT DISTINCT FROM sqlc.narg('reseller_id')::uuid ORDER BY o.review_since, o.id;

-- name: BillingProblemsThatNeed :many
SELECT b.customer_id, o.name AS customer_name, b.problem, b.since FROM billing_problems b
JOIN organizations o ON o.id = b.customer_id JOIN sellers s ON s.id = b.seller_id
WHERE s.reseller_id IS NOT DISTINCT FROM sqlc.narg('reseller_id')::uuid ORDER BY b.since, o.name;

-- name: WarningsThatNeed :many
-- What a bank says of a card, and nobody has decided about, by customer.
SELECT p.customer_id, COALESCE(o.name, '')::text AS customer_name, count(*) AS warnings, min(w.heard_at)::timestamptz AS since
FROM fraud_warnings w JOIN payment_attempts p ON p.id = w.attempt_id JOIN invoices i ON i.id = p.invoice_id JOIN sellers s ON s.id = i.seller_id
LEFT JOIN organizations o ON o.id = p.customer_id
WHERE w.state = 'open' AND s.reseller_id IS NOT DISTINCT FROM sqlc.narg('reseller_id')::uuid GROUP BY p.customer_id, o.name ORDER BY 4, 2;

-- name: DisputesThatNeed :many
-- Those that somebody can still answer.
SELECT d.dispute_id, d.amount, d.currency, d.answer_by, d.opened_at, COALESCE(o.name, '')::text AS customer_name
FROM gateway_disputes d JOIN payment_attempts p ON p.id = d.attempt_id JOIN invoices i ON i.id = p.invoice_id JOIN sellers s ON s.id = i.seller_id
LEFT JOIN organizations o ON o.id = p.customer_id
WHERE d.state IN ('asked', 'open') AND d.answer_by > @now::timestamptz AND s.reseller_id IS NOT DISTINCT FROM sqlc.narg('reseller_id')::uuid ORDER BY d.answer_by, d.dispute_id;

-- name: PaymentServicesThatNeed :many
-- Those that do not take their key any more, or do not let people pay.
SELECT v.id, v.service, v.problem, v.problem_since FROM payment_services v JOIN sellers s ON s.id = v.seller_id
WHERE v.disconnected_at IS NULL AND v.problem <> '' AND s.reseller_id IS NOT DISTINCT FROM sqlc.narg('reseller_id')::uuid ORDER BY v.problem_since, v.id;

-- name: CancellationsThatNeed :one
-- Those that nobody has entered, or whose confirmation could not be sent.
SELECT count(*) AS waiting, COALESCE(min(c.received_at), 'epoch')::timestamptz AS since FROM cancellations c JOIN sellers s ON s.id = c.seller_id
WHERE (c.state IN ('open', 'new') OR c.state = 'entered' AND c.problem <> '') AND s.reseller_id IS NOT DISTINCT FROM sqlc.narg('reseller_id')::uuid;

-- name: WithdrawalsThatNeed :one
SELECT count(*) AS waiting, COALESCE(min(w.received_at), 'epoch')::timestamptz AS since FROM withdrawals w JOIN sellers s ON s.id = w.seller_id
WHERE (w.state IN ('new', 'open', 'refused') OR w.to_send OR w.problem <> '' AND w.state <> 'closed') AND s.reseller_id IS NOT DISTINCT FROM sqlc.narg('reseller_id')::uuid;

-- name: DomainsThatNeed :many
-- Domains on their way that do not go on without somebody of the staff.
SELECT d.id, d.name, d.problem, d.told_at, d.created_at, o.name AS customer_name FROM domains d JOIN organizations o ON o.id = d.customer_id
WHERE d.stuck AND d.state NOT IN ('lost', 'ended') ORDER BY d.name, d.id;

-- name: RegistrarsThatNeed :many
SELECT id, kind, problem, problem_since FROM registrars WHERE disconnected_at IS NULL AND problem <> '' ORDER BY kind;

-- name: OldServersThatNeed :many
-- Those from which nothing comes any more until somebody has looked.
SELECT id, host, problem FROM old_servers WHERE confirmed_at IS NOT NULL AND paused AND problem <> '' ORDER BY lower(host), id;

-- name: MovesThatNeed :many
-- By old server, or without one: those that are here and not live yet, that broke off, or that wait for an
-- answer first; with one of them.
SELECT k.old_server_id, k.host::text AS host, k.what::text AS what, count(*) AS moves, min(k.at)::timestamptz AS since,
    (array_agg(k.id ORDER BY k.at, k.id))[1]::uuid AS first_id, (array_agg(k.name ORDER BY k.at, k.id))[1]::text AS first_name
FROM (
    SELECT m.id, m.old_server_id, COALESCE(o.host, '') AS host, COALESCE(NULLIF(m.domain, ''), m.account_name) AS name, COALESCE(m.ended_at, m.created_at) AS at, CASE
        WHEN m.state = 'failed' OR w.state = 'failed' THEN 'failed'
        WHEN m.state = 'looked' AND NOT m.by_itself AND m.problem <> '' THEN 'asks'
        WHEN m.state = 'moved' AND (w.move_id IS NULL OR w.state = 'done' AND w.job IN ('read', 'ready')) THEN 'here' ELSE '' END AS what
    FROM moves m LEFT JOIN old_servers o ON o.id = m.old_server_id LEFT JOIN switches w ON w.move_id = m.id
    -- What a customer brought, that customer sees to.
    WHERE m.brought_id IS NULL
) k
WHERE k.what <> ''
GROUP BY k.old_server_id, k.host, k.what ORDER BY 2, 3;

-- name: CardsThatNeed :many
-- Cards that customers keep, and that run out before the next bill of the coming weeks: before one that is
-- open is due, or before what they have comes again. A card is good until the last day of its month.
SELECT c.id, c.customer_id::uuid AS customer_id, c.customer_name, c.brand, c.last4, c.next_on::date AS next_on FROM (
    SELECT w.id, w.customer_id, o.name AS customer_name, w.brand, w.last4, w.ends_year, w.ends_month, least(
        (SELECT min(i.due_on) FROM invoices i WHERE i.customer_id = w.customer_id AND i.seller_id = v.seller_id AND i.kind <> 'credit_note' AND i.number IS NOT NULL AND i.due_on >= @today::date
            AND COALESCE((SELECT sum(e.amount) FROM ledger_entries e WHERE e.invoice_id = i.id), 0) > 0),
        (SELECT min(b.billed_to) FROM subscriptions b JOIN products p ON p.id = b.product_id AND p.seller_id = v.seller_id
            WHERE b.customer_id = w.customer_id AND b.ended_at IS NULL AND b.billed_to >= @today AND (b.ends_on IS NULL OR b.ends_on > b.billed_to))) AS next_on
    FROM ways_to_pay w JOIN payment_services v ON v.id = w.service_id AND v.disconnected_at IS NULL JOIN sellers s ON s.id = v.seller_id JOIN organizations o ON o.id = w.customer_id
    WHERE w.removed_at IS NULL AND w.ends_year > 0 AND w.ends_month > 0
        AND CASE WHEN sqlc.narg('customer_id')::uuid IS NULL THEN s.reseller_id IS NOT DISTINCT FROM sqlc.narg('reseller_id')::uuid ELSE w.customer_id = sqlc.narg('customer_id') END
) c
WHERE c.next_on - @today::date <= 35 AND c.next_on >= (make_date(c.ends_year, c.ends_month, 1) + interval '1 month')::date
ORDER BY c.next_on, c.customer_name, c.id;
