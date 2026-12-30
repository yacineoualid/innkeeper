-- SPDX-License-Identifier: AGPL-3.0-only
-- When somebody does not pay (ADR-0050).

-- name: SaveLateRules :exec
-- Turning it on again does not begin anew for what counts already.
INSERT INTO billing_settings (seller_id, due_days, footer, late_from, first_letter, suspend_after, end_after, updated_at) VALUES (@seller_id, @due_days, '', sqlc.narg('late_from')::date, @first_letter, @suspend_after, @end_after, @now)
ON CONFLICT (seller_id) DO UPDATE SET first_letter = @first_letter, suspend_after = @suspend_after, end_after = @end_after, updated_at = @now,
    late_from = CASE WHEN sqlc.narg('late_from')::date IS NULL THEN NULL ELSE coalesce(billing_settings.late_from, sqlc.narg('late_from')::date) END;

-- name: ForgetDays :exec
-- The letters said a day on which nothing happens any more.
UPDATE late_bills SET suspend_on = NULL, said_on = NULL WHERE suspended_on IS NULL AND suspend_on IS NOT NULL AND invoice_id IN (SELECT i.id FROM invoices i WHERE i.seller_id = @seller_id);

-- name: LateSums :many
SELECT currency, least FROM late_sums WHERE seller_id = @seller_id ORDER BY currency;

-- name: SaveLateSum :exec
INSERT INTO late_sums (seller_id, currency, least) VALUES (@seller_id, @currency, @least) ON CONFLICT (seller_id, currency) DO UPDATE SET least = @least;

-- name: CurrenciesInUse :many
-- Those in which something was sold, or is on sale.
SELECT c.currency FROM product_prices c JOIN products p ON p.id = c.product_id WHERE p.seller_id = @seller_id
UNION SELECT i.currency FROM invoices i WHERE i.seller_id = @seller_id ORDER BY currency;

-- name: TransfersKnown :exec
-- The books know the transfers until a day. They do not forget them again.
INSERT INTO billing_settings (seller_id, due_days, footer, transfers_to, updated_at) VALUES (@seller_id, @due_days, '', @until::date, @now)
ON CONFLICT (seller_id) DO UPDATE SET transfers_to = greatest(billing_settings.transfers_to, @until::date);

-- name: ToldOldBooks :exec
UPDATE billing_settings SET old_books_told_on = @today::date WHERE seller_id = @seller_id;

-- name: ToldWeek :exec
UPDATE billing_settings SET week_told_on = @today::date WHERE seller_id = @seller_id;

-- name: HoldLetters :exec
-- Whoever sells: nobody is written to about late bills any more, and no project is removed: after a backup,
-- nobody knows which bills were paid since, and which projects have a product again.
UPDATE billing_settings SET late_from = NULL, remove_from = NULL WHERE late_from IS NOT NULL OR remove_from IS NOT NULL;

-- name: LateBills :many
-- Bills of a seller that should have been paid before a day, of all customers or of one. What
-- a bank took back for good counts from the time at which that was known, and is from 1970 if
-- there is no such thing.
SELECT i.id, i.customer_id::uuid AS customer_id, o.name AS customer_name, i.number::text AS number, i.currency, i.due_on::date AS due_on, i.gross, x.owed,
    l.first_on, l.second_on, l.last_on, l.told_on, l.suspend_on, l.said_on, l.suspended_on, l.end_said_on, l.ended_on, l.more_until, coalesce(l.more_why, '')::text AS more_why, l.gave_up_at, coalesce(l.bounced, 0)::integer AS bounced,
    (f.customer_id IS NOT NULL)::boolean AS left_out,
    -- They were a reseller's customer, or are one by now, and nobody writes to them for whoever was before.
    ((SELECT w.reseller_id FROM sellers w WHERE w.id = i.seller_id) IS DISTINCT FROM o.reseller_id)::boolean AS gone,
    EXISTS (SELECT 1 FROM payment_attempts a WHERE a.invoice_id = i.id AND a.state = 'moving' AND a.real)::boolean AS moving,
    EXISTS (SELECT 1 FROM gateway_disputes d JOIN payment_attempts a ON a.id = d.attempt_id
        WHERE a.invoice_id = i.id AND d.taken_id IS NOT NULL AND d.state IN ('asked', 'open', 'waiting'))::boolean AS disputed,
    coalesce((SELECT max(d.closed_at) FROM gateway_disputes d JOIN payment_attempts a ON a.id = d.attempt_id
        WHERE a.invoice_id = i.id AND d.taken_id IS NOT NULL AND d.state = 'lost'), 'epoch')::timestamptz AS lost_at,
    -- A transfer of that sum came, and nobody has said yet whose it is.
    EXISTS (SELECT 1 FROM bank_entries b WHERE b.seller_id = i.seller_id AND b.state = 'open' AND b.currency = i.currency AND b.amount = x.owed AND b.booked_on >= i.issued_on)::boolean AS transfer,
    coalesce(nullif(l.problem, ''), (SELECT e.problem FROM invoice_emails e WHERE e.invoice_id = i.id AND e.letter <> '' ORDER BY e.asked_at DESC, e.sent_at NULLS LAST LIMIT 1), '')::text AS problem
FROM (SELECT e.invoice_id, sum(e.amount)::bigint AS owed FROM ledger_entries e WHERE e.invoice_id IS NOT NULL GROUP BY e.invoice_id HAVING sum(e.amount) > 0) x
JOIN invoices i ON i.id = x.invoice_id AND i.seller_id = @seller_id AND i.kind <> 'credit_note' AND i.due_on < @today::date
JOIN organizations o ON o.id = i.customer_id
LEFT JOIN late_bills l ON l.invoice_id = i.id
LEFT JOIN left_out f ON f.customer_id = i.customer_id
WHERE sqlc.narg('customer_id')::uuid IS NULL OR i.customer_id = sqlc.narg('customer_id')
ORDER BY i.due_on, o.name, i.number;

-- name: ToldAbout :exec
-- A customer is written to about a bill that is not paid.
INSERT INTO late_bills (invoice_id, told_on) VALUES (@invoice_id, @today::date)
ON CONFLICT (invoice_id) DO UPDATE SET told_on = @today::date, problem = '';

-- name: CouldNotTell :exec
-- Nobody can be written to. It is tried again on the next day.
INSERT INTO late_bills (invoice_id, told_on, problem) VALUES (@invoice_id, @today::date, @problem)
ON CONFLICT (invoice_id) DO UPDATE SET told_on = @today::date, problem = @problem;

-- name: NewerLetter :one
-- Whether the same letter was asked for once more since, for the same address.
SELECT EXISTS (SELECT 1 FROM invoice_emails e JOIN invoice_emails o ON o.invoice_id = e.invoice_id AND o.letter = e.letter AND o.address = e.address AND o.asked_at > e.asked_at
    WHERE e.id = @id)::boolean;

-- name: LetterSent :exec
-- A letter went out to one address at least. If it said on which day projects are suspended,
-- that is kept, with the day on which that was said first.
UPDATE late_bills SET
    suspend_on = coalesce(sqlc.narg('says')::date, suspend_on),
    said_on = CASE WHEN sqlc.narg('says')::date IS NULL THEN said_on ELSE coalesce(said_on, @today::date) END,
    first_on = CASE WHEN @letter::text = 'first' THEN coalesce(first_on, @today::date) ELSE first_on END,
    second_on = CASE WHEN @letter::text = 'second' THEN coalesce(second_on, @today::date) ELSE second_on END,
    last_on = CASE WHEN @letter::text = 'last' THEN @today::date ELSE last_on END,
    end_said_on = CASE WHEN @letter::text = 'ends' THEN @today::date ELSE end_said_on END
WHERE invoice_id = @invoice_id;

-- name: GiveMoreTime :exec
-- What was done until now does not count any more.
INSERT INTO late_bills (invoice_id, more_until, more_why, more_by) VALUES (@invoice_id, sqlc.narg('until')::date, @why, @by::uuid)
ON CONFLICT (invoice_id) DO UPDATE SET more_until = sqlc.narg('until')::date, more_why = @why, more_by = @by::uuid,
    first_on = NULL, second_on = NULL, last_on = NULL, gave_up_at = NULL, suspend_on = NULL, said_on = NULL, end_said_on = NULL;

-- name: BeginAnew :exec
-- What was done about a customer's bills does not count any more.
UPDATE late_bills SET first_on = NULL, second_on = NULL, last_on = NULL, gave_up_at = NULL, suspend_on = NULL, said_on = NULL, end_said_on = NULL
WHERE invoice_id IN (SELECT i.id FROM invoices i WHERE i.customer_id = @customer_id::uuid);

-- name: ForgetOldLetters :exec
-- Letters from before a day are about another time that the bill was not paid.
UPDATE late_bills SET first_on = NULL, second_on = NULL, last_on = NULL, gave_up_at = NULL, suspend_on = NULL, said_on = NULL, end_said_on = NULL WHERE invoice_id = @invoice_id AND first_on < @before::date;

-- name: GaveUpOn :exec
UPDATE late_bills SET gave_up_at = @now WHERE invoice_id = ANY (@invoice_ids::uuid[]);

-- name: LeaveOut :exec
INSERT INTO left_out (customer_id, why, at, by) VALUES (@customer_id, @why, @now, @by::uuid)
ON CONFLICT (customer_id) DO UPDATE SET why = @why, at = @now, by = @by::uuid;

-- name: TakeIn :execrows
DELETE FROM left_out WHERE customer_id = @customer_id;

-- name: ListLeftOut :many
SELECT f.customer_id, o.name AS customer_name, f.why, f.at FROM left_out f JOIN organizations o ON o.id = f.customer_id
WHERE seller_of_customer(f.customer_id) = @seller_id::uuid AND (sqlc.narg('customer_id')::uuid IS NULL OR f.customer_id = sqlc.narg('customer_id')) ORDER BY o.name, f.customer_id;

-- name: TriesOf :many
-- How often Innkeeper tried to take money for bills with the ways that their customers keep
-- now, and what came of it last. None for a bill that it did not try.
SELECT a.invoice_id, count(*)::integer AS tries, min(a.taken_at)::timestamptz AS first_at, w.kind,
    (array_agg(a.taken_result ORDER BY a.created_at DESC))[1]::text AS result,
    (array_agg(a.refusal_text ORDER BY a.created_at DESC))[1]::text AS refusal
FROM payment_attempts a JOIN ways_to_pay w ON w.id = a.way_id AND w.removed_at IS NULL
WHERE a.invoice_id = ANY (@invoice_ids::uuid[]) AND a.taken_result NOT IN ('', 'cancelled')
GROUP BY a.invoice_id, w.kind;

-- name: ProjectsOfBills :many
-- The projects for which bills are: with a product on it, or with an extra, unless that line was
-- taken back. If the product has become another one since, it is still the same project.
WITH RECURSIVE sold AS (
    SELECT l.invoice_id, l.subscription_id AS id FROM invoice_lines l
    WHERE l.invoice_id = ANY (@invoice_ids::uuid[]) AND l.subscription_id IS NOT NULL
        AND l.net > coalesce((SELECT sum(b.net) FROM invoice_lines b JOIN invoices c ON c.id = b.invoice_id WHERE c.corrects_id = l.invoice_id AND c.number IS NOT NULL AND b.credits_line = l.position), 0)
    UNION
    SELECT o.invoice_id, n.id FROM sold o JOIN subscriptions n ON n.follows_id = o.id
)
SELECT DISTINCT o.invoice_id, a.id AS account_id, a.name, EXISTS (SELECT 1 FROM suspensions u WHERE u.account_id = a.id AND u.kind = 'unpaid')::boolean AS stands FROM sold o
JOIN subscriptions s ON s.id = o.id JOIN invoices i ON i.id = o.invoice_id
JOIN hosting_accounts a ON (a.id = s.account_id OR a.subscription_id = s.id) AND a.removed_at IS NULL AND a.customer_id = i.customer_id
ORDER BY o.invoice_id, a.name;

-- name: SuspendedForBill :exec
UPDATE late_bills SET suspended_on = @today::date WHERE invoice_id = @invoice_id;

-- name: StoppedBefore :exec
-- Its projects are suspended for it already, by another program from which the customer comes.
INSERT INTO late_bills (invoice_id, suspended_on) VALUES (@invoice_id, @today::date)
ON CONFLICT (invoice_id) DO UPDATE SET suspended_on = @today::date, more_until = NULL, more_why = '', more_by = NULL;

-- name: AddLateProject :exec
INSERT INTO late_projects (invoice_id, account_id) VALUES (@invoice_id, @account_id) ON CONFLICT DO NOTHING;

-- name: ResellersOfBills :many
-- Who is a reseller by a product that is on a bill, as ProjectsOfBills has it for projects.
WITH RECURSIVE sold AS (
    SELECT l.invoice_id, l.subscription_id AS id FROM invoice_lines l
    WHERE l.invoice_id = ANY (@invoice_ids::uuid[]) AND l.subscription_id IS NOT NULL
        AND l.net > coalesce((SELECT sum(b.net) FROM invoice_lines b JOIN invoices c ON c.id = b.invoice_id WHERE c.corrects_id = l.invoice_id AND c.number IS NOT NULL AND b.credits_line = l.position), 0)
    UNION
    SELECT o.invoice_id, n.id FROM sold o JOIN subscriptions n ON n.follows_id = o.id
)
SELECT DISTINCT o.invoice_id, r.organization_id AS reseller_id, EXISTS (SELECT 1 FROM reseller_stops u WHERE u.reseller_id = r.organization_id AND u.kind = 'unpaid')::boolean AS stands
FROM sold o JOIN invoices i ON i.id = o.invoice_id JOIN resellers r ON r.subscription_id = o.id AND r.organization_id = i.customer_id;

-- name: AddLateReseller :exec
INSERT INTO late_resellers (invoice_id, reseller_id) VALUES (@invoice_id, @reseller_id) ON CONFLICT DO NOTHING;

-- name: PaidResellers :many
-- Resellers who are stopped for a bill, though no bill keeps them so any more.
SELECT s.reseller_id FROM reseller_stops s
WHERE s.kind = 'unpaid' AND NOT EXISTS (SELECT 1 FROM late_resellers p JOIN late_bills l ON l.invoice_id = p.invoice_id WHERE p.reseller_id = s.reseller_id AND l.suspended_on IS NOT NULL)
ORDER BY s.reseller_id;

-- name: ResellerStoppedFor :one
-- Whether a reseller was stopped for a bill, and whether they are stopped now, for whatever reason.
SELECT count(*) > 0 AS was, coalesce(bool_or(EXISTS (SELECT 1 FROM reseller_stops s WHERE s.reseller_id = p.reseller_id)), false)::boolean AS stopped
FROM late_resellers p WHERE p.invoice_id = @invoice_id;

-- name: AnyUnpaid :one
SELECT (EXISTS (SELECT 1 FROM late_bills WHERE suspended_on IS NOT NULL) OR EXISTS (SELECT 1 FROM suspensions WHERE kind = 'unpaid') OR EXISTS (SELECT 1 FROM reseller_stops WHERE kind = 'unpaid'))::boolean;

-- name: PaidBills :many
-- Bills for which projects are suspended and need not be any more: they are paid, the money is
-- on its way, there is more time, or the customer is left out. Those that somebody else looks
-- at now are left to them.
UPDATE late_bills SET suspended_on = NULL, end_said_on = NULL WHERE invoice_id IN (
    SELECT l.invoice_id FROM late_bills l JOIN invoices i ON i.id = l.invoice_id
    WHERE i.seller_id = @seller_id AND l.suspended_on IS NOT NULL AND (
        coalesce((SELECT sum(e.amount) FROM ledger_entries e WHERE e.invoice_id = i.id), 0) <= 0
        OR EXISTS (SELECT 1 FROM payment_attempts a WHERE a.invoice_id = i.id AND a.state = 'moving' AND a.real AND l.bounced < @most_bounced::integer)
        OR l.more_until >= @today::date
        OR i.customer_id IS NULL
        OR EXISTS (SELECT 1 FROM left_out f WHERE f.customer_id = i.customer_id))
    ORDER BY l.invoice_id FOR UPDATE OF l SKIP LOCKED
) RETURNING invoice_id;

-- name: DebitBounced :exec
-- A debit for a bill was on its way, and the bank did not pay it.
INSERT INTO late_bills (invoice_id, bounced) VALUES (@invoice_id, 1)
ON CONFLICT (invoice_id) DO UPDATE SET bounced = late_bills.bounced + 1;

-- name: PaidProjects :many
-- Projects that are suspended for a bill, though no bill keeps them so any more: those of
-- bills, or, with none, of any, such as one that has another customer since.
SELECT a.id, a.name FROM suspensions s JOIN hosting_accounts a ON a.id = s.account_id
WHERE s.kind = 'unpaid' AND NOT EXISTS (
    SELECT 1 FROM late_projects p JOIN late_bills l ON l.invoice_id = p.invoice_id JOIN invoices i ON i.id = p.invoice_id
    WHERE p.account_id = a.id AND l.suspended_on IS NOT NULL AND i.customer_id = a.customer_id)
ORDER BY a.id;

-- name: ProjectsSuspendedFor :many
SELECT a.id, a.name, (a.suspended_at IS NOT NULL)::boolean AS suspended FROM late_projects p JOIN hosting_accounts a ON a.id = p.account_id WHERE p.invoice_id = @invoice_id AND a.removed_at IS NULL ORDER BY a.name;

-- name: ProductsOfBill :many
-- What a customer has of what is on a bill, or what came in its place.
WITH RECURSIVE sold AS (
    SELECT l.subscription_id AS id FROM invoice_lines l WHERE l.invoice_id = @invoice_id AND l.subscription_id IS NOT NULL
    UNION
    SELECT n.id FROM sold o JOIN subscriptions n ON n.follows_id = o.id
)
SELECT s.id FROM sold o JOIN subscriptions s ON s.id = o.id WHERE s.ended_at IS NULL;

-- name: EndedForBill :exec
-- Nothing is suspended for it any more: what it was for has ended.
UPDATE late_bills SET ended_on = @today::date, suspended_on = NULL WHERE invoice_id = @invoice_id;

-- name: EndedProjects :many
-- Projects whose product of a seller has ended, those that ended first first. One without a customer is
-- the host's.
SELECT a.id, a.name, a.customer_id, coalesce(o.name, '')::text AS customer_name, s.at AS ended_at, e.keep_until, e.said_on, e.asked_on, a.removal_problem,
    EXISTS (SELECT 1 FROM suspensions f WHERE f.account_id = a.id AND f.kind IN ('staff', 'fraud'))::boolean AS by_staff,
    EXISTS (SELECT 1 FROM memberships m WHERE m.organization_id = a.customer_id AND m.role = 'owner')::boolean AS has_owner
FROM suspensions s JOIN hosting_accounts a ON a.id = s.account_id
LEFT JOIN organizations o ON o.id = a.customer_id LEFT JOIN ended_projects e ON e.account_id = a.id
WHERE coalesce(seller_of_customer(a.customer_id), (SELECT b.seller_id FROM brands b WHERE b.host IS NULL)) = @seller_id::uuid AND s.kind = 'ended' AND a.removed_at IS NULL AND a.leaving_since IS NULL
ORDER BY s.at, a.name, a.id;

-- name: SaveRemoval :exec
-- Turning it on again does not begin anew for what counts already.
INSERT INTO billing_settings (seller_id, due_days, footer, remove_from, remove_after, updated_at) VALUES (@seller_id, @due_days, '', sqlc.narg('remove_from')::date, @remove_after, @now)
ON CONFLICT (seller_id) DO UPDATE SET remove_after = @remove_after, updated_at = @now,
    remove_from = CASE WHEN sqlc.narg('remove_from')::date IS NULL THEN NULL ELSE coalesce(billing_settings.remove_from, sqlc.narg('remove_from')::date) END;

-- name: SaidRemoval :exec
INSERT INTO ended_projects (account_id, said_on) VALUES (@account_id, @today::date) ON CONFLICT (account_id) DO UPDATE SET said_on = @today::date;

-- name: AskedRemoval :exec
INSERT INTO ended_projects (account_id, asked_on) VALUES (@account_id, sqlc.narg('today')::date) ON CONFLICT (account_id) DO UPDATE SET asked_on = sqlc.narg('today')::date;

-- name: KeepEnded :exec
-- Its owners hear of the new day a week before it.
INSERT INTO ended_projects (account_id, keep_until, keep_by) VALUES (@account_id, sqlc.narg('until')::date, @by::uuid)
ON CONFLICT (account_id) DO UPDATE SET keep_until = sqlc.narg('until')::date, keep_by = @by::uuid, said_on = NULL;

-- name: EndedAnew :exec
-- A project comes back that was removed after its product had ended: the days until it is removed
-- begin again, and its owners hear of it again.
WITH gone AS (DELETE FROM ended_projects e WHERE e.account_id = @account_id)
UPDATE suspensions s SET at = @now WHERE s.account_id = @account_id AND s.kind = 'ended';
