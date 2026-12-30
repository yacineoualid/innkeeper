-- SPDX-License-Identifier: AGPL-3.0-only
-- Accounts with payment services (ADR-0049).

-- name: GetPaymentService :one
-- The one that is connected, with the name of the customer who can try it.
SELECT sqlc.embed(p), coalesce(o.name, '')::text AS trial_customer_name FROM payment_services p
LEFT JOIN organizations o ON o.id = p.trial_customer_id
WHERE p.seller_id = @seller_id AND p.disconnected_at IS NULL;

-- name: ConnectedServices :many
-- One of each seller that has one.
SELECT * FROM payment_services WHERE disconnected_at IS NULL ORDER BY connected_at, id;

-- name: InsertPaymentService :exec
INSERT INTO payment_services (id, seller_id, service, account_id, account_name, country, real, public_key, key_sealed, key_hint, missing, checked_at, connected_at, connected_by, missed_since)
VALUES (@id, @seller_id, @service, @account_id, @account_name, @country, @real, @public_key, @key_sealed, @key_hint, @missing, @now, @now, sqlc.narg('by'),
    -- It may have been connected after the copy from which Innkeeper was put back.
    (SELECT b.copied_at FROM billing_settings b WHERE b.seller_id = @seller_id));

-- name: FormerPaymentService :one
-- The same account, if it was connected before.
SELECT * FROM payment_services WHERE seller_id = @seller_id AND service = @service AND account_id = @account_id AND real = @real AND disconnected_at IS NOT NULL
ORDER BY disconnected_at DESC LIMIT 1;

-- name: AccountOfAnother :one
-- Whether another seller is connected with an account.
SELECT EXISTS (SELECT 1 FROM payment_services WHERE seller_id <> @seller_id AND service = @service AND account_id = @account_id AND disconnected_at IS NULL)::boolean;

-- name: ReplacePaymentServiceKey :exec
-- Another key for an account, also for one that was disconnected.
UPDATE payment_services SET public_key = @public_key, key_sealed = @key_sealed, key_hint = @key_hint, account_name = @account_name, country = @country,
    missing = @missing, checked_at = @now, problem = '', problem_since = NULL, disconnected_at = NULL, announced = '' WHERE id = @id;

-- name: NotePaymentServiceCheck :exec
-- What the last look at the service showed. A problem keeps the time at which it began.
UPDATE payment_services SET account_name = @account_name, country = @country, missing = @missing, checked_at = @now, problem = '', problem_since = NULL
WHERE id = @id AND disconnected_at IS NULL;

-- name: NotePaymentServiceProblem :execrows
UPDATE payment_services SET problem = @problem::text, problem_since = coalesce(problem_since, @now) WHERE id = @id AND disconnected_at IS NULL AND problem <> @problem::text;

-- name: SetAnnounced :exec
UPDATE payment_services SET announced = @host, not_shown = @not_shown::text[] WHERE id = @id;

-- name: SetTrialCustomer :exec
UPDATE payment_services SET trial_customer_id = sqlc.narg('customer_id') WHERE id = @id;

-- name: DisconnectPaymentService :exec
UPDATE payment_services SET key_sealed = NULL, problem = '', problem_since = NULL, disconnected_at = @now::timestamptz WHERE id = @id;

-- name: PaymentServiceOf :one
-- One of a payment, also if it is not connected any more.
SELECT * FROM payment_services WHERE id = @id;

-- name: SetPaymentServiceNews :exec
UPDATE payment_services SET news_after = @news_after, news_at = @now::timestamptz WHERE id = @id;

-- name: InsertPayLink :exec
INSERT INTO pay_links (invoice_id) VALUES (@invoice_id) ON CONFLICT DO NOTHING;

-- name: GetPayLink :one
SELECT token FROM pay_links WHERE invoice_id = @invoice_id;

-- name: InvoiceOfPayLink :one
SELECT i.* FROM pay_links l JOIN invoices i ON i.id = l.invoice_id WHERE l.token = @token;

-- name: InsertAttempt :one
INSERT INTO payment_attempts (service_id, customer_id, invoice_id, currency, amount, real, by_itself, way_id, created_at, looked_at)
VALUES (@service_id, @customer_id::uuid, @invoice_id, @currency, @amount, @real, sqlc.narg('way_id')::uuid IS NOT NULL, sqlc.narg('way_id')::uuid, @now, @now)
RETURNING *;

-- name: GetAttempt :one
SELECT * FROM payment_attempts WHERE id = @id;

-- name: LockAttempt :one
SELECT * FROM payment_attempts WHERE id = @id FOR UPDATE;

-- name: OpenAttempt :one
-- The one with which a bill can still be paid.
SELECT * FROM payment_attempts WHERE invoice_id = @invoice_id AND state IN ('new', 'open', 'asked', 'moving');

-- name: AttemptOfPayment :one
SELECT * FROM payment_attempts WHERE service_id = @service_id AND payment_id = @payment_id::text;

-- name: NameAttempt :exec
-- The service has made the payment.
UPDATE payment_attempts SET payment_id = @payment_id::text, state = 'open' WHERE id = @id AND state = 'new';

-- name: SetAttempt :exec
UPDATE payment_attempts SET state = @state, moving_since = CASE WHEN @state = 'moving' THEN coalesce(moving_since, @now::timestamptz) END,
    way_kind = @way_kind, way_brand = @way_brand, way_last4 = @way_last4,
    refusal_code = @refusal_code, refusal_text = @refusal_text, refusal_next = @refusal_next,
    refused_at = CASE WHEN @refusal_code = '' THEN NULL WHEN refusal_code = @refusal_code THEN refused_at ELSE @now END,
    movement_id = sqlc.narg('movement_id'), problem = @problem, looked_at = @now, charge_id = coalesce(sqlc.narg('charge_id'), charge_id),
    -- What Innkeeper does by itself is done once there is an answer.
    taken_at = CASE WHEN by_itself AND taken_at IS NULL AND (@state NOT IN ('new', 'open') OR @refusal_code <> '') THEN @now ELSE taken_at END,
    -- A debit that was on its way can still fail.
    taken_result = CASE WHEN by_itself AND (taken_at IS NULL OR taken_result = 'moving') AND (@state NOT IN ('new', 'open') OR @refusal_code <> '') THEN coalesce(nullif(@refusal_next, ''), @state) ELSE taken_result END,
    finished_at = CASE WHEN @state IN ('paid', 'cancelled', 'odd') THEN @now END
WHERE id = @id;

-- name: ListAttempts :many
-- The last one first, and of two at once the one that goes on.
SELECT * FROM payment_attempts WHERE invoice_id = @invoice_id ORDER BY created_at DESC, finished_at IS NOT NULL, id LIMIT 50;

-- name: AttemptsToLookAt :many
-- Those that are not finished and that nobody looked at for a while, and those for bills that
-- were paid in another way since, or of which something else is owed: these are cancelled.
SELECT p.id FROM payment_attempts p
WHERE p.service_id = @service_id AND p.finished_at IS NULL
    AND (p.looked_at < @before::timestamptz
        OR p.state <> 'moving' AND p.amount <> coalesce((SELECT sum(e.amount) FROM ledger_entries e WHERE e.invoice_id = p.invoice_id), 0))
ORDER BY p.looked_at LIMIT 500;

-- name: OddAttempts :many
SELECT sqlc.embed(p), coalesce(o.name, '')::text AS customer_name, i.number::text AS number
FROM payment_attempts p JOIN invoices i ON i.id = p.invoice_id LEFT JOIN organizations o ON o.id = p.customer_id
WHERE i.seller_id = @seller_id AND p.state = 'odd' ORDER BY p.finished_at DESC LIMIT 50;

-- name: AttemptsToEnd :many
-- Those that somebody could still pay, and that are not on their way.
SELECT * FROM payment_attempts WHERE service_id = @service_id AND state IN ('new', 'open', 'asked') ORDER BY created_at;

-- name: KeepWithAttempt :exec
-- Whoever pays wants it kept, and agreed to these words, or does not.
UPDATE payment_attempts SET keep = @keep, agreed_text = @agreed_text, agreed_at = CASE WHEN @keep THEN @now::timestamptz END, agreed_ip = CASE WHEN @keep THEN sqlc.narg('ip')::inet END
WHERE id = @id AND finished_at IS NULL;

-- name: GetPayer :one
SELECT payer_id FROM payers WHERE service_id = @service_id AND customer_id = @customer_id::uuid;

-- name: PayersToForget :many
SELECT payer_id FROM payers WHERE service_id = @service_id AND customer_id IS NULL LIMIT 100;

-- name: DeletePayer :exec
DELETE FROM payers WHERE service_id = @service_id AND payer_id = @payer_id;

-- name: InsertPayer :exec
INSERT INTO payers (service_id, customer_id, payer_id) VALUES (@service_id, @customer_id::uuid, @payer_id) ON CONFLICT DO NOTHING;

-- name: GetWay :one
-- The one that a customer keeps, at the service that is connected.
SELECT * FROM ways_to_pay WHERE customer_id = @customer_id::uuid AND service_id = @service_id AND removed_at IS NULL;

-- name: WayByID :one
SELECT * FROM ways_to_pay WHERE id = @id;

-- name: WayOfService :one
-- One by the service's name for it, if it is kept.
SELECT * FROM ways_to_pay WHERE service_id = @service_id AND way_id = @way_id AND removed_at IS NULL;

-- name: InsertWay :one
INSERT INTO ways_to_pay (service_id, customer_id, way_id, kind, brand, last4, ends_month, ends_year, agreed_text, agreed_at, agreed_on, agreed_ip)
VALUES (@service_id, @customer_id::uuid, @way_id, @kind, @brand, @last4, @ends_month, @ends_year, @agreed_text, @agreed_at, @agreed_on::date, @agreed_ip)
RETURNING id;

-- name: SetWay :exec
UPDATE ways_to_pay SET kind = @kind, brand = @brand, last4 = @last4, ends_month = @ends_month, ends_year = @ends_year WHERE id = @id;

-- name: RemoveWays :many
-- All that a customer has, which is one at most.
UPDATE ways_to_pay SET removed_at = @now::timestamptz WHERE customer_id = @customer_id::uuid AND removed_at IS NULL RETURNING *;

-- name: WaysToForget :many
-- Those that the service still has, though they were removed, or the customer was.
SELECT * FROM ways_to_pay WHERE service_id = @service_id AND forgotten_at IS NULL AND (removed_at IS NOT NULL OR customer_id IS NULL) ORDER BY agreed_at LIMIT 100;

-- name: ForgotWay :exec
UPDATE ways_to_pay SET removed_at = coalesce(removed_at, @now::timestamptz), forgotten_at = @now::timestamptz WHERE id = @id;

-- name: DropOldWays :execrows
-- The proof that somebody agreed is kept until no bank can ask for it any more.
DELETE FROM ways_to_pay w WHERE w.forgotten_at < @before::timestamptz AND NOT EXISTS (SELECT 1 FROM payment_attempts a WHERE a.way_id = w.id);

-- name: InsertKeepLink :one
INSERT INTO keep_links (service_id, customer_id, created_at, expires_at, created_by) VALUES (@service_id, @customer_id, @now, @expires_at, sqlc.narg('by')) RETURNING token;

-- name: GetKeepLink :one
SELECT * FROM keep_links WHERE token = @token;

-- name: LockKeepLink :one
SELECT * FROM keep_links WHERE token = @token FOR UPDATE;

-- name: BeginKeepLink :exec
UPDATE keep_links SET setup_id = @setup_id::text, agreed_text = @agreed_text, agreed_at = @now::timestamptz, agreed_ip = sqlc.narg('ip')::inet, late_bills = @late_bills::uuid[] WHERE token = @token AND done_at IS NULL;

-- name: FinishKeepLink :exec
UPDATE keep_links SET done_at = @now::timestamptz WHERE token = @token;

-- name: KeepLinksToLookAt :many
-- Those that somebody began and whose browser never came back.
SELECT * FROM keep_links WHERE service_id = @service_id AND setup_id IS NOT NULL AND done_at IS NULL AND expires_at > @now::timestamptz AND agreed_at < @before::timestamptz ORDER BY created_at LIMIT 100;

-- name: DropOldKeepLinks :execrows
DELETE FROM keep_links WHERE expires_at < @before::timestamptz;

-- name: BillsToTake :many
-- Bills that are due, of customers who keep a way to pay that was there when they were not due
-- yet. A bill for which something went wrong comes again if that can help: whether it is time
-- for it, the caller says.
SELECT i.id, w.customer_id::uuid AS customer_id, t.tries, t.first_at FROM invoices i JOIN ways_to_pay w ON w.customer_id = i.customer_id AND w.service_id = @service_id AND w.removed_at IS NULL
CROSS JOIN LATERAL (
    SELECT count(*)::integer AS tries, coalesce(min(a.taken_at), 'epoch')::timestamptz AS first_at, coalesce((array_agg(a.taken_result ORDER BY a.created_at DESC))[1], '')::text AS result
    FROM payment_attempts a WHERE a.invoice_id = i.id AND a.way_id = w.id AND a.taken_result NOT IN ('', 'cancelled')) t
WHERE i.seller_id = (SELECT s.seller_id FROM payment_services s WHERE s.id = @service_id) AND i.kind <> 'credit_note' AND i.number IS NOT NULL AND i.due_on BETWEEN w.agreed_on AND @today::date
    AND coalesce((SELECT sum(e.amount) FROM ledger_entries e WHERE e.invoice_id = i.id), 0) > 0
    AND NOT EXISTS (SELECT 1 FROM payment_attempts a WHERE a.invoice_id = i.id AND a.state = 'moving')
    -- Direct debits are not sent in again: the terms of the service do not allow it.
    AND (t.tries = 0 OR t.result = 'again' AND w.kind IN ('card', 'link'))
    -- Whoever took the money for it back through their bank is not charged for it by itself.
    AND NOT EXISTS (SELECT 1 FROM gateway_disputes d JOIN payment_attempts a ON a.id = d.attempt_id WHERE a.invoice_id = i.id)
ORDER BY i.due_on, i.issued_at, i.id LIMIT 1000;

-- name: AttemptsToTake :many
SELECT * FROM payment_attempts WHERE service_id = @service_id AND by_itself AND taken_at IS NULL AND finished_at IS NULL ORDER BY created_at LIMIT 1000;

-- name: AttemptOfCharge :one
SELECT * FROM payment_attempts WHERE service_id = @service_id AND charge_id = @charge_id::text ORDER BY created_at DESC LIMIT 1;

-- name: PaymentsToGiveBack :many
-- What a customer paid through a service that is connected, with what is left of it, the last
-- first.
SELECT * FROM (
    SELECT p.id, p.currency, p.amount, p.way_kind, p.way_brand, p.way_last4, p.finished_at::timestamptz AS paid_at, i.number::text AS number,
        (p.amount - coalesce((SELECT sum(r.amount) FROM gateway_refunds r WHERE r.attempt_id = p.id AND r.state <> 'failed'), 0)
            - coalesce((SELECT sum(d.amount) FROM gateway_disputes d WHERE d.attempt_id = p.id AND d.taken_id IS NOT NULL AND d.returned_id IS NULL), 0))::bigint AS left_of_it
    FROM payment_attempts p JOIN payment_services s ON s.id = p.service_id AND s.seller_id = @seller_id AND s.disconnected_at IS NULL JOIN invoices i ON i.id = p.invoice_id
    WHERE p.customer_id = @customer_id::uuid AND p.state = 'paid' AND p.real) x
WHERE x.left_of_it > 0 ORDER BY x.paid_at DESC LIMIT 100;

-- name: InsertRefund :one
INSERT INTO gateway_refunds (id, service_id, attempt_id, currency, amount, refund_id, state, movement_id, created_at, created_by)
VALUES (@id, @service_id, @attempt_id, @currency, @amount, sqlc.narg('refund_id'), @state, @movement_id, @now, sqlc.narg('by')) RETURNING *;

-- name: LockRefund :one
SELECT * FROM gateway_refunds WHERE id = @id FOR UPDATE;

-- name: GetRefund :one
SELECT * FROM gateway_refunds WHERE id = @id;

-- name: RefundOfService :one
SELECT * FROM gateway_refunds WHERE service_id = @service_id AND refund_id = @refund_id::text;

-- name: SetRefund :exec
UPDATE gateway_refunds SET refund_id = coalesce(sqlc.narg('refund_id'), refund_id), state = @state, problem = @problem WHERE id = @id;

-- name: RefundsToMake :many
SELECT * FROM gateway_refunds WHERE service_id = @service_id AND state = 'new' ORDER BY created_at LIMIT 100;

-- name: GetDispute :one
SELECT * FROM gateway_disputes WHERE service_id = @service_id AND dispute_id = @dispute_id;

-- name: SaveDispute :exec
INSERT INTO gateway_disputes (service_id, dispute_id, attempt_id, currency, amount, reason, state, answer_by, taken_id, returned_id, opened_at, updated_at, closed_at)
VALUES (@service_id, @dispute_id, @attempt_id, @currency, @amount, @reason, @state, sqlc.narg('answer_by'), sqlc.narg('taken_id'), sqlc.narg('returned_id'), @opened_at, @now,
    CASE WHEN @state IN ('won', 'lost') THEN @now::timestamptz END)
ON CONFLICT (service_id, dispute_id) DO UPDATE SET amount = @amount, reason = @reason, state = @state, answer_by = sqlc.narg('answer_by'), taken_id = sqlc.narg('taken_id'),
    returned_id = sqlc.narg('returned_id'), updated_at = @now, closed_at = CASE WHEN @state IN ('won', 'lost') THEN coalesce(gateway_disputes.closed_at, @now::timestamptz) END;

-- name: ListDisputes :many
-- Those that go on first, by the day until which one can answer, and then the last ones.
SELECT sqlc.embed(d), p.payment_id::text AS payment_id, p.customer_id, coalesce(o.name, '')::text AS customer_name, p.invoice_id, i.number::text AS number
FROM gateway_disputes d JOIN payment_attempts p ON p.id = d.attempt_id JOIN invoices i ON i.id = p.invoice_id LEFT JOIN organizations o ON o.id = p.customer_id
WHERE i.seller_id = @seller_id
ORDER BY d.state IN ('won', 'lost'), d.answer_by, d.opened_at DESC LIMIT 50;

-- name: InsertGatewayEntry :execrows
INSERT INTO gateway_entries (service_id, entry_id, kind, currency, amount, fee, source, happened_at)
VALUES (@service_id, @entry_id, @kind, @currency, @amount, @fee, @source, @happened_at) ON CONFLICT DO NOTHING;

-- name: WaitingEntries :many
SELECT * FROM gateway_entries WHERE service_id = @service_id AND booked_at IS NULL ORDER BY happened_at, entry_id LIMIT 5000;

-- name: LockGatewayEntry :one
SELECT * FROM gateway_entries WHERE service_id = @service_id AND entry_id = @entry_id FOR UPDATE;

-- name: BookedGatewayEntry :exec
UPDATE gateway_entries SET booked_at = @now::timestamptz, movement_id = sqlc.narg('movement_id'), elsewhere = @elsewhere WHERE service_id = @service_id AND entry_id = @entry_id;

-- name: SetStatement :exec
UPDATE payment_services SET statement_after = @statement_after, statement_begun = true WHERE id = @id;

-- name: SetGatewayBalance :exec
UPDATE payment_services SET balance = @balance, balance_at = @now::timestamptz WHERE id = @id;

-- name: GatewayInBooks :many
-- What the books say that the service has, by currency.
SELECT e.currency, sum(e.amount)::bigint AS amount FROM ledger_entries e JOIN ledger_movements m ON m.id = e.movement_id
WHERE m.seller_id = @seller_id AND e.account = 'gateway' GROUP BY e.currency ORDER BY e.currency;

-- name: CountWaitingEntries :one
SELECT count(*) FROM gateway_entries WHERE service_id = @service_id AND booked_at IS NULL;

-- name: InsertPayout :exec
INSERT INTO gateway_payouts (service_id, payout_id, currency, amount, arrives_on, failed, created_at) VALUES (@service_id, @payout_id, @currency, @amount, @arrives_on::date, @failed, @now)
ON CONFLICT (service_id, payout_id) DO UPDATE SET arrives_on = @arrives_on::date, failed = @failed;

-- name: PayoutsToRead :many
-- Those of which nobody knows yet what they are made of. After some weeks, nobody will.
SELECT * FROM gateway_payouts WHERE service_id = @service_id AND NOT parts_read AND NOT failed AND created_at > @since::timestamptz ORDER BY created_at LIMIT 100;

-- name: ReadPayoutParts :exec
UPDATE gateway_payouts SET parts_read = true, fits = @fits WHERE service_id = @service_id AND payout_id = @payout_id;

-- name: SetEntriesPayout :exec
UPDATE gateway_entries SET payout_id = @payout_id::text WHERE service_id = @service_id AND entry_id = ANY (@entry_ids::text[]);

-- name: ListPayouts :many
SELECT sqlc.embed(p), EXISTS (SELECT 1 FROM bank_entries b WHERE b.payout_service = p.service_id AND b.payout_id = p.payout_id)::boolean AS in_bank,
    coalesce(sum(e.amount) FILTER (WHERE e.kind IN ('payment', 'payment_failed') AND NOT e.elsewhere), 0)::bigint AS payments,
    coalesce(sum(e.amount) FILTER (WHERE e.kind IN ('refund', 'refund_failed') AND NOT e.elsewhere), 0)::bigint AS refunds,
    coalesce(sum(e.amount) FILTER (WHERE e.kind IN ('dispute', 'dispute_won') AND NOT e.elsewhere), 0)::bigint AS disputes,
    coalesce(sum(CASE WHEN e.kind = 'fee' THEN e.amount ELSE -e.fee END), 0)::bigint AS fees,
    coalesce(sum(e.amount) FILTER (WHERE e.elsewhere AND e.kind <> 'fee'), 0)::bigint AS elsewhere
FROM gateway_payouts p LEFT JOIN gateway_entries e ON e.service_id = p.service_id AND e.payout_id = p.payout_id
WHERE p.service_id IN (SELECT s.id FROM payment_services s WHERE s.seller_id = @seller_id)
GROUP BY p.service_id, p.payout_id ORDER BY p.arrives_on DESC, p.payout_id LIMIT 50;

-- name: PayoutsForBank :many
-- Those that no bank's entry is said to be yet, and that arrived or should have by a day.
SELECT * FROM gateway_payouts p WHERE p.service_id IN (SELECT s.id FROM payment_services s WHERE s.seller_id = @seller_id) AND NOT p.failed AND p.amount > 0 AND p.arrives_on > @since::date
    AND NOT EXISTS (SELECT 1 FROM bank_entries b WHERE b.payout_service = p.service_id AND b.payout_id = p.payout_id)
ORDER BY p.arrives_on;

-- name: BankEntryIsPayout :execrows
-- Who sent it is forgotten, as with all that is no customer's.
UPDATE bank_entries SET state = 'other', payer = '', payer_account = '', reference = '', text = '', payout_service = @service_id::uuid, payout_id = @payout_id::text WHERE id = @id AND state = 'open';

-- name: UsTaxService :one
-- Who says the taxes for buyers in the USA.
SELECT id, real, trial_customer_id FROM payment_services WHERE seller_id = @seller_id AND disconnected_at IS NULL AND says_us_taxes;

-- name: SetUsTaxes :exec
UPDATE payment_services SET says_us_taxes = @says, us_states = @states::text[] WHERE id = @id;

-- name: ReportTax :exec
INSERT INTO us_tax_reports (invoice_id, service_id, calculation_id, created_at) VALUES (@invoice_id, @service_id, @calculation_id::text, @now);

-- name: ReportTaxBack :exec
-- Of a credit note, if the service hears of its bill.
INSERT INTO us_tax_reports (invoice_id, service_id, created_at)
SELECT @invoice_id::uuid, r.service_id, @now::timestamptz FROM us_tax_reports r WHERE r.invoice_id = @corrects_id::uuid;

-- name: OpenTaxReports :many
SELECT sqlc.embed(r), i.number::text AS number, i.issued_at::timestamptz AS issued_at, i.currency, i.corrects_id FROM us_tax_reports r JOIN invoices i ON i.id = r.invoice_id
WHERE r.service_id = @service_id AND r.told_at IS NULL AND r.problem = '' ORDER BY r.created_at, i.number LIMIT 200;

-- name: GetTaxReport :one
SELECT * FROM us_tax_reports WHERE invoice_id = @invoice_id;

-- name: TaxReported :exec
UPDATE us_tax_reports SET transaction_id = @transaction_id::text, lines = @lines, told_at = @now::timestamptz WHERE invoice_id = @invoice_id;

-- name: TaxNotReported :exec
UPDATE us_tax_reports SET problem = @problem WHERE invoice_id = @invoice_id;

-- name: ListTaxReportProblems :many
SELECT r.invoice_id, r.problem, i.number::text AS number, i.customer_id FROM us_tax_reports r JOIN invoices i ON i.id = r.invoice_id WHERE i.seller_id = @seller_id AND r.problem <> '' ORDER BY r.created_at DESC LIMIT 50;

-- name: AdoptAttempt :execrows
-- A payment for a bill that is here, which this database never heard of.
INSERT INTO payment_attempts (id, service_id, customer_id, invoice_id, currency, amount, real, payment_id, state, created_at, looked_at)
VALUES (@id, @service_id, @customer_id::uuid, @invoice_id, @currency, @amount, @real, @payment_id::text, 'open', @created_at, @now) ON CONFLICT DO NOTHING;

-- name: CaughtUp :exec
UPDATE payment_services SET missed_since = NULL WHERE id = @id;

-- name: InsertLostPayment :execrows
INSERT INTO lost_payments (service_id, payment_id, charge_id, currency, amount, number, customer_id, paid_at, found_at)
VALUES (@service_id, @payment_id, @charge_id, @currency, @amount, @number, (SELECT o.id FROM organizations o WHERE o.id = @customer_id::uuid), @paid_at, @now) ON CONFLICT DO NOTHING;

-- name: ListLostPayments :many
SELECT sqlc.embed(l), coalesce(o.name, '')::text AS customer_name FROM lost_payments l JOIN payment_services s ON s.id = l.service_id AND s.seller_id = @seller_id LEFT JOIN organizations o ON o.id = l.customer_id WHERE l.done_at IS NULL ORDER BY l.paid_at LIMIT 200;

-- name: LockLostPayment :one
SELECT * FROM lost_payments WHERE service_id = @service_id AND payment_id = @payment_id FOR UPDATE;

-- name: LostPaymentOfCharge :one
SELECT * FROM lost_payments WHERE service_id = @service_id AND charge_id = @charge_id;

-- name: DoneLostPayment :exec
UPDATE lost_payments SET done_at = @now::timestamptz, movement_id = sqlc.narg('movement_id') WHERE service_id = @service_id AND payment_id = @payment_id;

-- name: EntryOfCharge :one
SELECT * FROM gateway_entries WHERE service_id = @service_id AND source = @charge_id AND kind = 'payment';

-- name: EntryIsOurs :exec
UPDATE gateway_entries SET elsewhere = false WHERE service_id = @service_id AND entry_id = @entry_id;

-- name: KeepsWay :one
-- Whether a customer keeps a way to pay, at whichever service.
SELECT EXISTS (SELECT 1 FROM ways_to_pay WHERE customer_id = @customer_id::uuid AND removed_at IS NULL)::boolean;

-- name: LeavePayer :exec
-- The name that a customer had from us, before TakePayer gives them another one: the service forgets it, as nothing is kept for it. It stays
-- if the other one is somebody else's here.
UPDATE payers p SET customer_id = NULL WHERE p.service_id = @service_id AND p.customer_id = @customer_id::uuid AND p.payer_id <> @payer_id
    AND NOT EXISTS (SELECT 1 FROM payers o WHERE o.service_id = @service_id AND o.payer_id = @payer_id AND o.customer_id <> @customer_id::uuid);

-- name: TakePayer :execrows
-- A customer is one whom the service has already, by the name that another program has made there. None if it is somebody else's here.
INSERT INTO payers (service_id, customer_id, payer_id) VALUES (@service_id, @customer_id::uuid, @payer_id)
ON CONFLICT (service_id, payer_id) DO UPDATE SET customer_id = @customer_id::uuid WHERE payers.customer_id IS NULL OR payers.customer_id = @customer_id::uuid;

-- name: LeaveWay :exec
-- The service hears nothing of it.
WITH gone AS (DELETE FROM ways_to_pay w WHERE w.id = @id AND w.customer_id = @customer_id::uuid RETURNING w.service_id)
DELETE FROM payers p USING gone WHERE p.service_id = gone.service_id AND p.customer_id = @customer_id::uuid;
