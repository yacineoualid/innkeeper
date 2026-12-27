-- SPDX-License-Identifier: AGPL-3.0-only
-- When somebody does not pay (ADR-0050).

-- name: SaveLateRules :exec
-- Turning it on again does not begin anew for what counts already.
INSERT INTO billing_settings (seller_id, due_days, footer, late_from, first_letter, updated_at) VALUES (@seller_id, @due_days, '', sqlc.narg('late_from')::date, @first_letter, @now)
ON CONFLICT (seller_id) DO UPDATE SET first_letter = @first_letter, updated_at = @now,
    late_from = CASE WHEN sqlc.narg('late_from')::date IS NULL THEN NULL ELSE coalesce(billing_settings.late_from, sqlc.narg('late_from')::date) END;

-- name: HoldLetters :exec
-- Nobody is written to about late bills any more: after a backup, nobody knows which of them
-- were paid since.
UPDATE billing_settings SET late_from = NULL WHERE late_from IS NOT NULL;

-- name: LateBills :many
-- Bills that should have been paid before a day, of all customers, of one, or one of them. What
-- a bank took back for good counts from the time at which that was known, and is from 1970 if
-- there is no such thing.
SELECT i.id, i.customer_id::uuid AS customer_id, o.name AS customer_name, i.number::text AS number, i.currency, i.due_on::date AS due_on, x.owed,
    l.first_on, l.second_on, l.last_on, l.told_on, l.more_until, coalesce(l.more_why, '')::text AS more_why, l.gave_up_at,
    (f.customer_id IS NOT NULL)::boolean AS left_out,
    EXISTS (SELECT 1 FROM payment_attempts a WHERE a.invoice_id = i.id AND a.state = 'moving' AND a.real)::boolean AS moving,
    EXISTS (SELECT 1 FROM gateway_disputes d JOIN payment_attempts a ON a.id = d.attempt_id
        WHERE a.invoice_id = i.id AND d.taken_id IS NOT NULL AND d.state IN ('asked', 'open', 'waiting'))::boolean AS disputed,
    coalesce((SELECT max(d.closed_at) FROM gateway_disputes d JOIN payment_attempts a ON a.id = d.attempt_id
        WHERE a.invoice_id = i.id AND d.taken_id IS NOT NULL AND d.state = 'lost'), 'epoch')::timestamptz AS lost_at,
    coalesce(nullif(l.problem, ''), (SELECT e.problem FROM invoice_emails e WHERE e.invoice_id = i.id AND e.letter <> '' ORDER BY e.asked_at DESC, e.sent_at NULLS LAST LIMIT 1), '')::text AS problem
FROM (SELECT e.invoice_id, sum(e.amount)::bigint AS owed FROM ledger_entries e WHERE e.invoice_id IS NOT NULL GROUP BY e.invoice_id HAVING sum(e.amount) > 0) x
JOIN invoices i ON i.id = x.invoice_id AND i.kind = 'invoice' AND i.due_on < @today::date
JOIN organizations o ON o.id = i.customer_id
LEFT JOIN late_bills l ON l.invoice_id = i.id
LEFT JOIN left_out f ON f.customer_id = i.customer_id
WHERE (sqlc.narg('customer_id')::uuid IS NULL OR i.customer_id = sqlc.narg('customer_id')) AND (sqlc.narg('invoice_id')::uuid IS NULL OR i.id = sqlc.narg('invoice_id'))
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
-- A letter went out to one address at least.
UPDATE late_bills SET
    first_on = CASE WHEN @letter::text = 'first' THEN coalesce(first_on, @today::date) ELSE first_on END,
    second_on = CASE WHEN @letter::text = 'second' THEN coalesce(second_on, @today::date) ELSE second_on END,
    last_on = CASE WHEN @letter::text = 'last' THEN coalesce(last_on, @today::date) ELSE last_on END
WHERE invoice_id = @invoice_id;

-- name: GiveMoreTime :exec
-- What was done until now does not count any more.
INSERT INTO late_bills (invoice_id, more_until, more_why, more_by) VALUES (@invoice_id, sqlc.narg('until')::date, @why, @by::uuid)
ON CONFLICT (invoice_id) DO UPDATE SET more_until = sqlc.narg('until')::date, more_why = @why, more_by = @by::uuid,
    first_on = NULL, second_on = NULL, last_on = NULL, gave_up_at = NULL;

-- name: ForgetOldLetters :exec
-- Letters from before a day are about another time that the bill was not paid.
UPDATE late_bills SET first_on = NULL, second_on = NULL, last_on = NULL, gave_up_at = NULL WHERE invoice_id = @invoice_id AND first_on < @before::date;

-- name: GaveUpOn :exec
UPDATE late_bills SET gave_up_at = @now WHERE invoice_id = ANY (@invoice_ids::uuid[]);

-- name: LeaveOut :exec
INSERT INTO left_out (customer_id, why, at, by) VALUES (@customer_id, @why, @now, @by::uuid)
ON CONFLICT (customer_id) DO UPDATE SET why = @why, at = @now, by = @by::uuid;

-- name: TakeIn :execrows
DELETE FROM left_out WHERE customer_id = @customer_id;

-- name: ListLeftOut :many
SELECT f.customer_id, o.name AS customer_name, f.why, f.at FROM left_out f JOIN organizations o ON o.id = f.customer_id
WHERE sqlc.narg('customer_id')::uuid IS NULL OR f.customer_id = sqlc.narg('customer_id') ORDER BY o.name, f.customer_id;

-- name: TriesOf :many
-- How often Innkeeper tried to take money for bills with the ways that their customers keep
-- now, and what came of it last. None for a bill that it did not try.
SELECT a.invoice_id, count(*)::integer AS tries, min(a.taken_at)::timestamptz AS first_at, w.kind,
    (array_agg(a.taken_result ORDER BY a.created_at DESC))[1]::text AS result,
    (array_agg(a.refusal_text ORDER BY a.created_at DESC))[1]::text AS refusal
FROM payment_attempts a JOIN ways_to_pay w ON w.id = a.way_id AND w.removed_at IS NULL
WHERE a.invoice_id = ANY (@invoice_ids::uuid[]) AND a.taken_result NOT IN ('', 'cancelled')
GROUP BY a.invoice_id, w.kind;
