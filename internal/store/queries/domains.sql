-- SPDX-License-Identifier: AGPL-3.0-only
-- Domains that customers ordered (ADR-0053).

-- name: EndingsOnSale :many
-- What somebody can order now, in the order in which they see it. Those of an account for trying
-- out are for the staff.
SELECT sqlc.embed(e), sqlc.embed(p), sqlc.embed(r) FROM domain_endings e JOIN products p ON p.id = e.product_id JOIN registrars r ON r.id = e.registrar_id
WHERE r.seller_id = @seller_id AND p.shelf = 'on_sale' AND e.cannot = '' AND r.disconnected_at IS NULL AND r.problem = '' AND (NOT r.trial OR @staff::boolean)
ORDER BY e.place, e.name;

-- name: InsertOrderDomain :exec
-- If the same order is sent again before it is accepted, what was entered last counts.
INSERT INTO order_domains (order_id, name, price_id, registrar_id, holder, project_id, site_id, name_servers, voucher, back_id, back_late, brought, code_sealed, records)
VALUES (@order_id, @name, @price_id, @registrar_id, @holder, sqlc.narg('project_id'), sqlc.narg('site_id'), @name_servers::text[], @voucher, sqlc.narg('back_id'), @back_late, @brought, sqlc.narg('code_sealed'), sqlc.narg('records'))
ON CONFLICT (order_id) DO UPDATE SET holder = @holder, project_id = sqlc.narg('project_id'), site_id = sqlc.narg('site_id'), name_servers = @name_servers::text[], code_sealed = sqlc.narg('code_sealed'), records = sqlc.narg('records');

-- name: ForgetOrderedCode :exec
-- The domain has it now.
UPDATE order_domains SET code_sealed = NULL WHERE order_id = @order_id;

-- name: GetOrderDomain :one
SELECT * FROM order_domains WHERE order_id = @order_id;

-- name: OrderVoucherForDomain :one
-- Whether the voucher of an order is for the domain, and not for the hosting that goes with it.
SELECT EXISTS (SELECT 1 FROM order_domains WHERE order_id = @order_id AND voucher)::boolean;

-- name: ForgetCodes :exec
-- Of orders that came to nothing.
UPDATE order_domains d SET code_sealed = NULL, records = NULL FROM orders o
WHERE o.id = d.order_id AND d.code_sealed IS NOT NULL AND o.state IN ('lapsed', 'dropped', 'refused');

-- name: InsertDomain :one
-- One that goes to a site which is yet to be made waits for that. If somebody here has the name
-- already, there is no row.
INSERT INTO domains (name, customer_id, subscription_id, order_id, registrar_id, holder, project_id, site_id, name_servers, brought, code_sealed, records, created_at, began_at, next_at)
SELECT o.name, @customer_id, @subscription_id, o.order_id, o.registrar_id, o.holder, o.project_id, o.site_id, o.name_servers, o.brought, o.code_sealed, o.records, @now::timestamptz, @now::timestamptz,
    CASE WHEN o.project_id IS NOT NULL OR o.name_servers <> '{}' THEN @now::timestamptz END
FROM order_domains o WHERE o.order_id = @order_id
ON CONFLICT (name) WHERE state NOT IN ('back', 'lost', 'ended') DO NOTHING RETURNING *;

-- name: InsertDomainBack :one
-- Somebody here was faster, and this one is paid already. Its money goes back at its turn.
INSERT INTO domains (name, customer_id, subscription_id, order_id, registrar_id, holder, project_id, site_id, name_servers, brought, state, created_at, began_at, next_at)
SELECT o.name, @customer_id, @subscription_id, o.order_id, o.registrar_id, o.holder, o.project_id, o.site_id, o.name_servers, o.brought, 'back', @now::timestamptz, @now::timestamptz, @next_at::timestamptz
FROM order_domains o WHERE o.order_id = @order_id RETURNING *;

-- name: PlaceDomain :execrows
-- The site to which it is to lead is there.
UPDATE domains SET project_id = @project_id, site_id = @site_id, began_at = @now::timestamptz, next_at = @now::timestamptz,
    move_at = CASE WHEN @moves::boolean THEN @now::timestamptz END
WHERE order_id = @order_id::uuid AND state = 'ordered' AND project_id IS NULL AND name_servers = '{}';

-- name: DomainWithoutPlace :execrows
-- The site to which it was to lead is not made any more. Its turn comes, and it finds no place.
UPDATE domains SET state = 'back', next_at = @now::timestamptz WHERE order_id = @order_id::uuid AND state = 'ordered' AND project_id IS NULL AND name_servers = '{}';

-- name: LapseDomainOfOrder :one
-- Nobody paid the order, so nobody asked for its domain. Its contract ends with the order.
UPDATE domains SET state = 'lost', ended_at = @now::timestamptz, problem = '', stuck = false, next_at = NULL, code_sealed = NULL, records = NULL, waits = '', needs = '', needs_why = ''
WHERE order_id = @order_id::uuid AND state IN ('ordered', 'back') AND asked_at IS NULL RETURNING subscription_id;

-- name: DomainOfContract :one
SELECT * FROM domains WHERE subscription_id = @subscription_id;

-- name: DomainGoesBack :exec
-- Its contract is over, and it goes back to the registry at a time. One that they brought was theirs
-- before, so it stays registered to its end.
UPDATE domains SET goes_back_at = CASE WHEN brought THEN NULL ELSE @at::timestamptz END, goes_back_why = @why, next_at = @now::timestamptz WHERE subscription_id = @subscription_id AND state IN ('ordered', 'asked', 'active');

-- name: DomainGoesBackLater :exec
-- They wanted to take it along, and do not any more.
UPDATE domains SET goes_back_at = greatest(goes_back_at, @at::timestamptz), next_at = @now::timestamptz WHERE id = @id AND goes_back_at IS NOT NULL;

-- name: DomainWentBack :exec
UPDATE domains SET state = 'ended', ended_why = 'went_back', ended_at = @now::timestamptz, goes_back_at = NULL, problem = '', stuck = false, next_at = NULL, move_at = NULL,
    lead_since = NULL, lead_project_id = NULL, lead_servers = '{}' WHERE id = @id;

-- name: DomainStaysToTheEnd :exec
-- Its registry does not take it back. It is not renewed, and runs out.
UPDATE domains SET goes_back_at = NULL, problem = '', stuck = false, told_at = NULL, next_at = NULL WHERE id = @id;

-- name: GetDomain :one
SELECT * FROM domains WHERE id = @id;

-- name: LockDomain :one
SELECT * FROM domains WHERE id = @id FOR UPDATE;

-- name: DomainOfOrder :one
SELECT * FROM domains WHERE order_id = @order_id::uuid;

-- name: LivingDomain :one
-- Whether somebody has it here.
SELECT * FROM domains WHERE name = @name AND state NOT IN ('back', 'lost', 'ended');

-- name: LastHolder :one
SELECT holder FROM domains WHERE customer_id = $1 ORDER BY created_at DESC LIMIT 1;

-- name: DomainsToTend :many
SELECT id FROM domains WHERE next_at <= @now::timestamptz ORDER BY next_at, id LIMIT 100;

-- name: NextDomain :one
SELECT soon.at::timestamptz FROM (
    SELECT next_at AS at FROM domains WHERE next_at IS NOT NULL
    UNION ALL SELECT move_at FROM domains WHERE move_at IS NOT NULL AND state = 'active' AND ready_at IS NOT NULL
) soon ORDER BY 1 LIMIT 1;

-- name: UnpaidDomains :one
-- How many domains a customer has whose first bill is not paid, and for which no money is on its
-- way.
SELECT count(*) FROM domains d JOIN orders o ON o.id = d.order_id
WHERE d.customer_id = @customer_id AND d.state NOT IN ('back', 'lost', 'ended')
    AND (SELECT coalesce(sum(l.amount), 0) FROM ledger_entries l WHERE l.invoice_id = o.invoice_id AND l.account = 'receivable') > 0
    AND NOT EXISTS (SELECT 1 FROM payment_attempts a WHERE a.invoice_id = o.invoice_id AND a.state IN ('new', 'asked', 'moving'));

-- name: DomainHasZone :exec
UPDATE domains SET zone_id = @zone_id, made_zone = @made, key_state = @key_state WHERE id = @id;

-- name: DomainAsked :exec
UPDATE domains SET state = 'asked', asked_at = coalesce(asked_at, @now::timestamptz), problem = '', stuck = false, next_at = @next_at::timestamptz WHERE id = @id;

-- name: DomainsToMoveTo :many
-- Those to which a new WordPress is to move.
SELECT * FROM domains WHERE move_at <= @now::timestamptz AND state = 'active' AND ready_at IS NOT NULL ORDER BY move_at, id LIMIT 100;

-- name: MoveToDomainAt :exec
-- NULL once there is nothing left to move.
UPDATE domains SET move_at = sqlc.narg('move_at') WHERE id = @id;

-- name: DomainWaits :exec
-- What keeps it, and when to go on.
-- Once one that is there has no problem any more, the staff hear of the next one.
UPDATE domains SET state = @state, problem = @problem::text, stuck = @stuck, next_at = sqlc.narg('next_at'),
    told_at = CASE WHEN ready_at IS NULL OR lead_since IS NOT NULL OR @problem::text <> '' THEN told_at END WHERE id = @id;

-- name: DomainTold :exec
UPDATE domains SET told_at = @now::timestamptz WHERE id = @id;

-- name: DomainRegistered :exec
-- One that moved here can have other name servers yet, so it is to lead where it was ordered to. If its
-- contract is over by now, it stays as it is.
UPDATE domains SET state = 'active', registered_at = @now::timestamptz, problem = '', stuck = false, told_at = NULL, next_at = @now::timestamptz,
    code_sealed = NULL, waits = '', needs = '', needs_why = '',
    lead_since = CASE WHEN @leads::boolean THEN @now::timestamptz END, lead_project_id = CASE WHEN @leads::boolean THEN project_id END, lead_servers = CASE WHEN @leads::boolean THEN name_servers ELSE '{}' END WHERE id = @id;

-- name: DomainNeeds :exec
-- It goes on once whoever ordered it has done something.
UPDATE domains SET state = 'ordered', needs = @needs, needs_why = @why, waits = '', problem = '', stuck = false, told_at = NULL, next_at = @next_at::timestamptz WHERE id = @id;

-- name: DomainWaitsFor :exec
UPDATE domains SET waits = @waits WHERE id = @id AND brought AND state IN ('ordered', 'asked');

-- name: MoveDomainAgain :exec
UPDATE domains SET needs = '', needs_why = '', code_sealed = coalesce(sqlc.narg('code_sealed'), code_sealed), problem = '', stuck = false, told_at = NULL, next_at = @now::timestamptz WHERE id = @id;

-- name: BroughtYear :exec
-- What was left of its year goes on here, and the new year after it. So nothing more is billed before
-- that is over. last is the day before the registrar has to know that it goes on.
UPDATE subscriptions SET billed_to = @last::date, anchor = @anchor::smallint WHERE id = @id AND ended_at IS NULL AND NOT fresh AND billed_to < @last::date;

-- name: DomainLooked :exec
-- What the registrar says of it.
UPDATE domains SET ends_at = sqlc.narg('ends_at'), locked = @locked, lockable = @lockable, proof = @proof, proof_by = sqlc.narg('proof_by'), holder_email = @holder_email, looked_at = @now::timestamptz,
    noticed = @noticed, noticed_told_at = CASE WHEN noticed = @noticed THEN noticed_told_at END WHERE id = @id;

-- name: DomainListed :exec
-- What the registrar's list says of it, which is less.
UPDATE domains SET ends_at = @ends_at::timestamptz, locked = @locked, noticed = @noticed, noticed_told_at = CASE WHEN noticed = @noticed THEN noticed_told_at END WHERE id = @id;

-- name: DomainsAt :many
-- The registered ones that are with an account.
SELECT * FROM domains WHERE registrar_id = @registrar_id AND state = 'active' ORDER BY name;

-- name: LookAtDomain :exec
-- Its turn comes at once.
UPDATE domains SET next_at = @now::timestamptz WHERE id = @id AND state = 'active' AND (next_at IS NULL OR next_at > @now);

-- name: RegistrarListed :exec
UPDATE registrars SET listed_at = @now::timestamptz WHERE id = @id;

-- name: ContractsOfDomains :many
-- How it is with the contracts of domains that are registered: of all of them, or of some. A domain is
-- paid if that is for two months at least after the day by which its registrar has to know. The two
-- are some days apart, and never so many.
SELECT d.id, d.name, d.state, d.customer_id, d.registrar_id, d.ends_at::timestamptz AS ends_at, o.name AS customer_name, d.next_at, d.renew_anyway, d.warned_of, d.said_month_of, d.said_week_of,
    s.ended_at AS contract_ended_at, s.ends_on AS contract_ends_on,
    (s.ended_at IS NULL AND (s.ends_on IS NULL OR s.ends_on > (d.ends_at AT TIME ZONE 'UTC')::date + 60))::boolean AS goes_on,
    coalesce(coalesce(u.period_from - 1, s.billed_to) > (d.ends_at AT TIME ZONE 'UTC')::date + 60, false)::boolean AS paid,
    -- The first bill for it that is not paid.
    coalesce(u.id, '00000000-0000-0000-0000-000000000000')::uuid AS bill_id, coalesce(u.number, '')::text AS bill_number, u.due_on,
    -- The customer owes something else than the next year of this domain, and its time is over.
    EXISTS (SELECT 1 FROM invoices i WHERE i.customer_id = d.customer_id AND i.kind <> 'credit_note' AND i.number IS NOT NULL AND i.due_on < @today::date
        AND (SELECT coalesce(sum(l.amount), 0) FROM ledger_entries l WHERE l.invoice_id = i.id AND l.account = 'receivable') > 0
        AND NOT EXISTS (SELECT 1 FROM invoice_lines l WHERE l.invoice_id = i.id AND l.subscription_id = s.id AND l.period_from > (d.ends_at AT TIME ZONE 'UTC')::date - 60))::boolean AS owes,
    -- What a year costs at the registrar.
    e.cost_currency, e.cost_renew
FROM domains d JOIN subscriptions s ON s.id = d.subscription_id JOIN organizations o ON o.id = d.customer_id
LEFT JOIN domain_endings e ON e.name = substr(d.name, strpos(d.name, '.') + 1) AND e.registrar_id = d.registrar_id
LEFT JOIN LATERAL (
    SELECT i.id, i.number, i.due_on, min(l.period_from) AS period_from FROM invoice_lines l JOIN invoices i ON i.id = l.invoice_id
    WHERE l.subscription_id = s.id AND l.period_from IS NOT NULL AND i.kind <> 'credit_note' AND i.number IS NOT NULL
        AND (SELECT coalesce(sum(r.amount), 0) FROM ledger_entries r WHERE r.invoice_id = i.id AND r.account = 'receivable') > 0
    GROUP BY i.id ORDER BY min(l.period_from) LIMIT 1
) u ON true
WHERE d.state IN ('active', 'out') AND d.ends_at IS NOT NULL AND (sqlc.narg('ids')::uuid[] IS NULL OR d.id = ANY (sqlc.narg('ids')::uuid[]))
ORDER BY d.ends_at, d.name;

-- name: AskedToRenew :exec
-- NULL if nothing came of it for certain.
UPDATE domains SET renew_from = sqlc.narg('renew_from'), renew_asked_at = @now::timestamptz WHERE id = @id;

-- name: DomainRenewed :exec
UPDATE domains SET renewed_from = @renewed_from::timestamptz, renew_anyway = NULL WHERE id = @id;

-- name: RenewDomainAnyway :execrows
UPDATE domains SET renew_anyway = ends_at, next_at = @now::timestamptz, problem = '', stuck = false, told_at = NULL WHERE id = @id AND state IN ('active', 'out') AND ends_at IS NOT NULL;

-- name: SaidEnd :exec
-- Its owners know that it ends: a month before, or a week.
UPDATE domains SET said_month_of = ends_at, said_week_of = CASE WHEN @week::boolean THEN ends_at ELSE said_week_of END WHERE id = @id;

-- name: DomainRanOut :exec
-- Whatever was to change about it does not any more.
-- trusted says that it was to be renewed although nobody has paid it. It is had back for that.
UPDATE domains SET state = 'out', ran_out_at = @ran_out_at::timestamptz, renew_anyway = CASE WHEN @trusted::boolean THEN ends_at ELSE renew_anyway END, back_late = false, back_early = @back_early, back_early_until = sqlc.narg('back_early_until'), back_until = sqlc.narg('back_until'),
    key_state = '', lead_since = NULL, lead_project_id = NULL, lead_servers = '{}', move_at = NULL, noticed = '', problem = '', stuck = false, told_at = NULL, next_at = @now::timestamptz WHERE id = @id;

-- name: DomainWantedBack :exec
-- Somebody ordered it back, with another contract.
UPDATE domains SET subscription_id = @subscription_id, order_id = @order_id, back_late = @back_late, renew_from = NULL, renewed_from = NULL, renew_anyway = NULL, problem = '', stuck = false, told_at = NULL, next_at = @now::timestamptz WHERE id = @id;

-- name: DomainStaysOut :exec
UPDATE domains SET back_early = @back_early, back_early_until = sqlc.narg('back_early_until'), back_until = sqlc.narg('back_until'), looked_at = @now::timestamptz WHERE id = @id;

-- name: DomainIsBack :exec
-- Its name servers are not its own any more, so it is to lead where it led. If its project is gone, it
-- leads nowhere until somebody says where to.
UPDATE domains SET state = 'active', ran_out_at = NULL, back_late = false, back_early = false, back_early_until = NULL, back_until = NULL, renew_anyway = NULL, ends_at = @ends_at::timestamptz, key_state = '',
    lead_since = CASE WHEN @nowhere::boolean THEN NULL ELSE @now::timestamptz END, lead_project_id = CASE WHEN @nowhere::boolean THEN NULL ELSE project_id END, lead_servers = name_servers,
    problem = '', stuck = false, told_at = NULL, next_at = @now::timestamptz WHERE id = @id;

-- name: ItsProjectIsGone :one
SELECT EXISTS (SELECT 1 FROM domains d JOIN hosting_accounts a ON a.id = d.project_id WHERE d.id = @id AND a.removed_at IS NOT NULL)::boolean;

-- name: DomainGone :exec
-- Nobody can have it back any more.
UPDATE domains SET state = 'ended', ended_why = 'ran_out', ended_at = @now::timestamptz, problem = '', stuck = false, next_at = NULL WHERE id = @id;

-- name: EndingOfDomain :one
-- For how long a domain can be had back, as its registrar says of the ending.
SELECT e.early_days, e.restore_days FROM domain_endings e WHERE e.name = @name AND e.registrar_id = @registrar_id;

-- name: EndingToHaveBack :one
-- An ending of which somebody has a domain already, whether it is on sale or not.
SELECT sqlc.embed(e), sqlc.embed(p) FROM domain_endings e JOIN products p ON p.id = e.product_id WHERE e.name = @name;

-- name: WarnedOfDomains :exec
-- The staff know that these are not renewed.
UPDATE domains SET warned_of = ends_at WHERE id = ANY (@ids::uuid[]);

-- name: DomainsNoticed :many
-- What the staff were not told yet.
SELECT d.name, d.noticed, d.ends_at, r.kind, o.name AS customer_name FROM domains d JOIN registrars r ON r.id = d.registrar_id JOIN organizations o ON o.id = d.customer_id
WHERE d.noticed <> '' AND d.noticed_told_at IS NULL AND d.state = 'active' ORDER BY d.name;

-- name: ToldOfNoticed :exec
UPDATE domains SET noticed_told_at = @now::timestamptz WHERE noticed <> '' AND noticed_told_at IS NULL;

-- name: SeenDomain :execrows
UPDATE domains SET noticed = '', noticed_told_at = NULL WHERE id = @id AND noticed <> '';

-- name: RenewUnpaidDomains :one
-- Whether domains are renewed that nobody paid.
SELECT coalesce((SELECT unpaid FROM domain_renewal_rules WHERE seller_id = @seller_id), true)::boolean;

-- name: SaveRenewUnpaidDomains :exec
INSERT INTO domain_renewal_rules (seller_id, unpaid) VALUES (@seller_id, @unpaid) ON CONFLICT (seller_id) DO UPDATE SET unpaid = excluded.unpaid;

-- name: ToldOfLowBalance :exec
-- NULL once there is enough.
UPDATE registrars SET low_told_at = sqlc.narg('told_at') WHERE id = @id;

-- name: DomainReady :exec
UPDATE domains SET ready_at = @now::timestamptz, left_out = @left_out, records = NULL WHERE id = @id;

-- name: SetDomainKey :exec
UPDATE domains SET key_state = @key_state WHERE id = @id;

-- name: DomainOver :exec
-- It was not to be had, or its contract ended before.
UPDATE domains SET state = @state, ended_at = @now::timestamptz, problem = '', stuck = false, next_at = NULL, code_sealed = NULL, records = NULL, waits = '', needs = '', needs_why = '' WHERE id = @id;

-- name: RetryDomain :execrows
UPDATE domains SET problem = '', stuck = false, told_at = NULL, next_at = @now::timestamptz WHERE id = @id AND state NOT IN ('lost', 'ended') AND next_at IS NOT NULL;

-- name: ListDomains :many
SELECT sqlc.embed(d), o.name AS customer_name, coalesce(a.name, '')::text AS project_name, r.kind AS registrar_kind, r.trial
FROM domains d JOIN organizations o ON o.id = d.customer_id JOIN registrars r ON r.id = d.registrar_id LEFT JOIN hosting_accounts a ON a.id = d.project_id
WHERE r.seller_id = @seller_id AND (d.state NOT IN ('lost', 'ended') OR d.ended_at > @since::timestamptz)
ORDER BY NOT d.stuck, d.state NOT IN ('ordered', 'asked', 'back'), d.state IN ('lost', 'ended'), d.name, d.created_at LIMIT 1000;

-- name: DomainsOfCustomer :many
-- Those that a customer has or has ordered, and those that left a short while ago. nowhere is for one
-- that leads to a project here which has no DNS for it.
SELECT sqlc.embed(d), coalesce(a.name, '')::text AS project_name, coalesce(l.name, '')::text AS lead_project_name,
    (d.project_id IS NOT NULL AND (a.removed_at IS NOT NULL OR z.id IS NULL OR z.removed_at IS NOT NULL))::boolean AS nowhere, z.signers_seen_at, r.kind AS registrar_kind, e.asks
FROM domains d JOIN registrars r ON r.id = d.registrar_id LEFT JOIN hosting_accounts a ON a.id = d.project_id LEFT JOIN hosting_accounts l ON l.id = d.lead_project_id
LEFT JOIN zones z ON z.id = d.zone_id LEFT JOIN domain_endings e ON e.name = substr(d.name, strpos(d.name, '.') + 1)
WHERE d.customer_id = @customer_id AND (sqlc.narg('id')::uuid IS NULL OR d.id = sqlc.narg('id'))
    AND (d.state IN ('ordered', 'asked', 'active', 'out') OR d.ended_why <> '' AND d.ended_at > @since::timestamptz)
ORDER BY d.name, d.created_at;

-- name: LeadDomain :exec
-- Where it is to lead soon. Its turn comes at once.
UPDATE domains SET lead_since = @now::timestamptz, lead_project_id = sqlc.narg('project_id'), lead_servers = @servers::text[], next_at = @now::timestamptz, told_at = NULL, problem = '', stuck = false WHERE id = @id;

-- name: DomainLeads :exec
-- It leads there now, or stays where it is.
UPDATE domains SET project_id = sqlc.narg('project_id'), site_id = CASE WHEN project_id = sqlc.narg('project_id') THEN site_id END, name_servers = @servers::text[],
    zone_id = CASE WHEN sqlc.narg('project_id')::uuid IS NOT NULL THEN zone_id END, key_state = CASE WHEN sqlc.narg('project_id')::uuid IS NOT NULL THEN key_state ELSE '' END,
    lead_since = NULL, lead_project_id = NULL, lead_servers = '{}', next_at = @now::timestamptz WHERE id = @id;

-- name: SetDomainHolder :exec
UPDATE domains SET holder = @holder, agreed_text = @agreed, agreed_at = @now::timestamptz WHERE id = @id;

-- name: DomainGoesOn :exec
-- Something that kept it was changed.
UPDATE domains SET next_at = @now::timestamptz, problem = '', stuck = false WHERE id = @id;

-- name: SetDomainLock :exec
-- unlocked_at is what its owners want. With a lock, a code that somebody has is of no use.
UPDATE domains SET unlocked_at = sqlc.narg('unlocked_at'), code_read_at = CASE WHEN sqlc.narg('unlocked_at')::timestamptz IS NULL THEN NULL ELSE code_read_at END WHERE id = @id;

-- name: DomainCodeRead :exec
UPDATE domains SET code_read_at = @now::timestamptz, unlocked_at = coalesce(unlocked_at, @now), next_at = least(next_at, @next_at::timestamptz) WHERE id = @id;

-- name: DomainLeft :exec
UPDATE domains SET state = 'ended', ended_why = 'left', ended_at = @now::timestamptz, problem = '', stuck = false, next_at = NULL, move_at = NULL,
    lead_since = NULL, lead_project_id = NULL, lead_servers = '{}' WHERE id = @id;

-- name: DomainsWithOtherKeys :many
-- Those whose DNS was signed, or is not to be any more, or is gone, without their registry knowing.
SELECT d.id FROM domains d LEFT JOIN zones z ON z.id = d.zone_id
WHERE d.state = 'active' AND d.next_at IS NULL AND d.lead_since IS NULL
    AND (d.key_state = 'there' AND (z.id IS NULL OR z.removed_at IS NOT NULL OR z.signing <> 'on')
        OR d.key_state = '' AND d.project_id IS NOT NULL AND z.removed_at IS NULL AND z.signing = 'on');
