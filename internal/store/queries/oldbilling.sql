-- SPDX-License-Identifier: AGPL-3.0-only

-- name: GetOldBilling :one
SELECT * FROM old_billings WHERE seller_id = $1;

-- name: LockOldBilling :one
SELECT * FROM old_billings WHERE seller_id = $1 FOR UPDATE;

-- name: BeginOldBilling :exec
INSERT INTO old_billings (seller_id, file_name, file_size, file_beginning, file_at, file_by, used_at)
VALUES (@seller_id, @name, @size, @beginning, @now, @by, @now)
ON CONFLICT (seller_id) DO UPDATE SET file_name = @name, file_size = @size, file_beginning = @beginning, file_at = @now, file_by = @by, reading_since = NULL, used_at = @now;

-- name: BeginToReadOldBilling :execrows
UPDATE old_billings SET reading_since = @now, used_at = @now WHERE seller_id = @seller_id AND file_name <> '' AND reading_since IS NULL;

-- name: SaveOldBook :exec
UPDATE old_billings SET book = @book, read_at = @now, read_by = file_by, sent_at = file_at, problem = '', file_name = '', file_size = 0, file_beginning = '', file_at = NULL, file_by = NULL, reading_since = NULL, used_at = @now
WHERE seller_id = @seller_id;

-- name: SetOldBillingProblem :exec
-- The dump could not be read, or did not come. What was read before stays.
UPDATE old_billings SET problem = @problem, file_name = '', file_size = 0, file_beginning = '', file_at = NULL, file_by = NULL, reading_since = NULL WHERE seller_id = @seller_id;

-- name: SaveOldAnswers :exec
UPDATE old_billings SET answers = @answers, used_at = @now WHERE seller_id = @seller_id;

-- name: DeleteOldBilling :execrows
-- With the old bills of those who did not come.
WITH bills AS (DELETE FROM old_bills b WHERE b.seller_id = $1 AND NOT EXISTS (SELECT 1 FROM old_clients c WHERE c.seller_id = b.seller_id AND c.client = b.client AND c.state = 'here'))
DELETE FROM old_billings o WHERE o.seller_id = $1;

-- name: ForgetOldBills :exec
DELETE FROM old_bills WHERE seller_id = $1;

-- name: SaveOldBills :copyfrom
INSERT INTO old_bills (seller_id, id, client, number, issued_on, due_on, paid_on, status, currency, net, tax, total, credit, lines) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14);

-- name: CountOldBills :one
SELECT count(*) FROM old_bills WHERE seller_id = $1;

-- name: ListOldBills :many
-- The bills that a customer had with another billing program, the newest first.
SELECT b.seller_id, b.id, b.number, b.issued_on, b.due_on, b.paid_on, b.status, b.currency, b.total FROM old_bills b
JOIN old_clients c ON c.seller_id = b.seller_id AND c.client = b.client AND c.state = 'here'
WHERE c.customer_id = @customer_id::uuid ORDER BY b.issued_on DESC, b.id DESC LIMIT @most OFFSET @skip;

-- name: GetOldBill :one
SELECT sqlc.embed(b), s.legal_name AS firm, m.invoice_id FROM old_bills b JOIN sellers s ON s.id = b.seller_id
JOIN old_clients c ON c.seller_id = b.seller_id AND c.client = b.client AND c.state = 'here'
-- What was open of it is a bill here.
LEFT JOIN old_moved m ON m.seller_id = b.seller_id AND m.client = b.client AND m.kind = 'bill' AND m.number = b.id::text
WHERE c.customer_id = @customer_id::uuid AND b.id = @id ORDER BY b.seller_id LIMIT 1;

-- name: ForgetOldBillsOf :exec
-- A customer is gone, and with them what they could read. The papers are where they were written.
DELETE FROM old_bills b USING old_clients c WHERE c.seller_id = b.seller_id AND c.client = b.client AND c.customer_id = @customer_id::uuid;

-- name: OldBillingsToForget :many
-- What nobody has used for so long, and uploads that nobody goes on with.
SELECT seller_id, (file_name <> '' AND used_at >= @unused_since::timestamptz)::boolean AS only_file FROM old_billings
WHERE used_at < @unused_since::timestamptz OR file_name <> '' AND reading_since IS NULL AND file_at < @stopped_since::timestamptz;

-- name: OldBillingsBeingRead :many
SELECT seller_id FROM old_billings WHERE reading_since IS NOT NULL;

-- name: OldBillingCustomers :many
-- The host's customers, and whether they buy from the firm that is asked for. The address of the first owner says who they are, once that
-- person has shown that it is theirs. What others say, and whom somebody has made an owner later, only is a hint.
SELECT o.id, o.name, (b.seller_id = @seller_id::uuid)::boolean AS theirs, coalesce(f.email, '')::text AS email, coalesce(w.said, '{}')::text[] AS said,
    -- In which they pay for what they have, and their billing details for the tax office, if they have any.
    coalesce((SELECT c.currency FROM subscriptions s JOIN product_prices c ON c.id = s.price_id WHERE s.customer_id = o.id AND s.ended_at IS NULL LIMIT 1), '')::text AS currency,
    y.country, y.region, y.postcode, y.firm, y.tax_number, y.number_state, EXISTS (SELECT 1 FROM resellers r WHERE r.organization_id = o.id)::boolean AS resells
FROM organizations o JOIN brands b ON b.id = o.brand_id LEFT JOIN buyers y ON y.customer_id = o.id
LEFT JOIN (SELECT m.organization_id, array_agg(lower(u.email)) AS said FROM memberships m JOIN users u ON u.id = m.user_id WHERE m.role = 'owner' AND NOT u.program GROUP BY 1) w ON w.organization_id = o.id
LEFT JOIN (SELECT DISTINCT ON (m.organization_id) m.organization_id, CASE WHEN u.email_confirmed_at IS NOT NULL THEN lower(u.email) END AS email FROM memberships m JOIN users u ON u.id = m.user_id
    WHERE m.role = 'owner' AND NOT u.program ORDER BY m.organization_id, m.created_at, u.id) f ON f.organization_id = o.id
WHERE o.kind = 'customer' AND o.reseller_id IS NULL ORDER BY lower(o.name), o.id;

-- name: OldBillingProjects :many
-- The projects of the host and of its customers, with all of their domains, and the name that they had on an old server.
SELECT a.id, a.name, a.customer_id, coalesce(w.domains, '{}')::text[] AS domains, coalesce(k.account_name, '')::text AS account, (a.subscription_id IS NOT NULL)::boolean AS sold
FROM hosting_accounts a LEFT JOIN organizations o ON o.id = a.customer_id
LEFT JOIN (SELECT s.account_id, array_agg(d.name) AS domains FROM site_domains d JOIN sites s ON s.id = d.site_id GROUP BY 1) w ON w.account_id = a.id
LEFT JOIN (SELECT DISTINCT ON (m.account_id) m.account_id, m.account_name FROM moves m WHERE m.account_id IS NOT NULL ORDER BY m.account_id, m.created_at DESC) k ON k.account_id = a.id
WHERE a.removed_at IS NULL AND o.reseller_id IS NULL ORDER BY a.name;

-- name: OldBillingClients :many
-- What the programs of the host have made for their clients.
SELECT c.program_id, c.number, c.customer_id FROM elsewhere_clients c JOIN programs p ON p.id = c.program_id WHERE p.customer_id IS NULL;

-- name: OldBillingServices :many
SELECT s.program_id, s.number::text AS number, s.project_id FROM elsewhere_services s JOIN programs p ON p.id = s.program_id JOIN hosting_accounts a ON a.id = s.project_id
WHERE p.customer_id IS NULL AND s.number IS NOT NULL AND a.removed_at IS NULL;

-- name: OldBillingProducts :many
SELECT id, name, kind, plan_id, reseller_plan_id FROM products WHERE seller_id = $1 AND shelf <> 'retired' ORDER BY lower(name);

-- name: OldBillingPlans :many
SELECT id, name FROM plans WHERE reseller_id IS NULL ORDER BY lower(name);

-- name: OldBillingResellerPlans :many
SELECT id, name FROM reseller_plans ORDER BY lower(name);

-- name: OldBillingPackages :many
SELECT DISTINCT ON (lower(name)) lower(name)::text AS name, plan_id FROM old_server_packages WHERE plan_id IS NOT NULL ORDER BY lower(name), plan_id;

-- name: OldBillingDomains :many
-- Domains that customers have here.
SELECT name, customer_id FROM domains WHERE state NOT IN ('lost', 'ended');

-- name: OldBillingUnsold :many
-- Domains in an account at a registrar that nobody has here.
SELECT u.name, u.ends_at FROM unsold_domains u JOIN registrars r ON r.id = u.registrar_id WHERE r.seller_id = $1 AND r.disconnected_at IS NULL AND NOT u.own;

-- name: OldBillingEndings :many
SELECT e.name, e.product_id FROM domain_endings e JOIN products p ON p.id = e.product_id WHERE p.seller_id = $1 AND p.shelf <> 'retired';

-- name: BeginToAskOldBilling :exec
-- Everybody is asked for again.
INSERT INTO old_words (seller_id, url, inside, key_sealed, asked_by, asking_since) VALUES (@seller_id, @url, @inside, @key_sealed, @asked_by, @now)
ON CONFLICT (seller_id) DO UPDATE SET url = @url, inside = @inside, key_sealed = @key_sealed, asked_by = @asked_by, asking_since = @now, asked_at = NULL, problem = '';

-- name: ForgetOldSaid :exec
DELETE FROM old_said WHERE seller_id = $1;

-- name: ForgetOldWords :exec
-- With a newer database, what was said of the last one is about another day.
DELETE FROM old_words WHERE seller_id = $1;

-- name: GetOldWords :one
SELECT * FROM old_words WHERE seller_id = $1;

-- name: LockOldWords :one
SELECT * FROM old_words WHERE seller_id = $1 FOR UPDATE;

-- name: OldBillingsToAsk :many
SELECT seller_id FROM old_words WHERE asking_since IS NOT NULL ORDER BY asking_since;

-- name: AddOldSaid :exec
INSERT INTO old_said (seller_id, client, owed, credit, whole, gone)
SELECT @seller_id, unnest(@clients::bigint[]), unnest(@owed::bigint[]), unnest(@credit::bigint[]), unnest(@whole::boolean[]), unnest(@gone::boolean[])
ON CONFLICT (seller_id, client) DO NOTHING;

-- name: ListOldSaid :many
SELECT client, owed, credit, whole, gone FROM old_said WHERE seller_id = $1;

-- name: EndOldAsking :exec
-- It is done, or stopped for a reason. The key goes either way.
UPDATE old_words SET asking_since = NULL, key_sealed = NULL, asked_at = @now, problem = @problem WHERE seller_id = @seller_id;

-- name: UseOldBilling :exec
UPDATE old_billings SET used_at = @now WHERE seller_id = @seller_id;

-- name: GetOldMove :one
SELECT sqlc.embed(m), coalesce(u.name, '')::text AS stopped_by_name FROM old_moves m LEFT JOIN users u ON u.id = m.stopped_by WHERE m.seller_id = $1;

-- name: LockOldMove :one
INSERT INTO old_moves (seller_id) VALUES ($1) ON CONFLICT (seller_id) DO UPDATE SET program = old_moves.program RETURNING *;

-- name: SetOldStopped :exec
UPDATE old_moves SET stopped_at = sqlc.narg('now')::timestamptz, stopped_by = sqlc.narg('by')::uuid WHERE seller_id = @seller_id;

-- name: CountOldClients :many
SELECT state, count(*)::integer AS clients FROM old_clients WHERE seller_id = $1 GROUP BY state;

-- name: OldClientProblems :many
-- Why clients did not come, without who they are.
SELECT problem FROM old_clients WHERE seller_id = $1 AND problem <> '';

-- name: OldClientsOnTheWay :many
SELECT client FROM old_clients WHERE seller_id = $1 AND state = 'waiting';

-- name: OldClientsHere :many
-- Clients who are here, and who they are.
SELECT client, customer_id, came_at::timestamptz AS came_at FROM old_clients WHERE seller_id = $1 AND state = 'here';

-- name: ListOldMovers :many
-- Those who were asked to come, by what became of it.
SELECT sqlc.embed(c), coalesce(o.name, '')::text AS customer_name,
    -- Whether somebody can get in who is an owner: they have made a passkey.
    EXISTS (SELECT 1 FROM memberships m JOIN passkeys p ON p.user_id = m.user_id WHERE m.organization_id = c.customer_id AND m.role = 'owner')::boolean AS gets_in
FROM old_clients c LEFT JOIN organizations o ON o.id = c.customer_id
WHERE c.seller_id = @seller_id AND (@state::text = '' OR c.state = @state) AND c.client > @after ORDER BY c.client LIMIT @most;

-- name: AskOldClient :execrows
-- One who is here already, or waits, is not asked again. Those of whom a domain ends soon come first.
INSERT INTO old_clients (seller_id, client, state, asked_at, asked_by, brand_id, soon) VALUES (@seller_id, @client, 'waiting', @now, @by, @brand_id, sqlc.narg('soon')::date)
ON CONFLICT (seller_id, client) DO UPDATE SET state = 'waiting', problem = '', asked_at = @now, asked_by = @by, brand_id = @brand_id, soon = sqlc.narg('soon')::date, came_at = NULL, customer_id = NULL, made_customer = false, made_buyer = false, card = '', way_id = NULL, letter = '', letter_at = NULL, letter_to = '{}', letter_problem = ''
WHERE old_clients.state IN ('not', 'back');

-- name: StopOldClients :execrows
-- Those who wait do not come.
DELETE FROM old_clients WHERE seller_id = $1 AND state = 'waiting';

-- name: NextOldClient :one
SELECT seller_id, client FROM old_clients WHERE state = 'waiting' ORDER BY asked_at, soon, client LIMIT 1;

-- name: GetOldClient :one
SELECT * FROM old_clients WHERE seller_id = @seller_id AND client = @client;

-- name: LockOldClient :one
SELECT * FROM old_clients WHERE seller_id = @seller_id AND client = @client FOR UPDATE;

-- name: OldClientCame :exec
UPDATE old_clients SET state = 'here', problem = '', customer_id = @customer_id::uuid, came_at = @now::timestamptz, made_customer = @made_customer, made_buyer = @made_buyer WHERE seller_id = @seller_id AND client = @client;

-- name: OldClientStays :exec
-- It did not work, and nothing was changed.
UPDATE old_clients SET state = 'not', problem = @problem WHERE seller_id = @seller_id AND client = @client AND state = 'waiting';

-- name: OldClientWentBack :exec
UPDATE old_clients SET state = 'back', customer_id = NULL, came_at = NULL, card = '', way_id = NULL, letter = '', letter_at = NULL, letter_to = '{}', letter_problem = '' WHERE seller_id = @seller_id AND client = @client;

-- name: InsertOldMoved :exec
INSERT INTO old_moved (seller_id, client, kind, number, subscription_id, invoice_id, was, name, waits, tried_at) VALUES (@seller_id, @client, @kind, @number, sqlc.narg('subscription_id'), sqlc.narg('invoice_id'), sqlc.narg('was'), @name, @waits, sqlc.narg('tried_at'));

-- name: OldDomainsWaiting :many
-- Domains of clients who are here, and that did not come with them. A nil seller is all.
SELECT m.seller_id, m.client, m.number, m.name, m.waits, o.id AS customer_id, o.name AS customer_name FROM old_moved m
JOIN old_clients c ON c.seller_id = m.seller_id AND c.client = m.client JOIN organizations o ON o.id = c.customer_id
WHERE m.kind = 'domain' AND m.waits <> '' AND c.state = 'here' AND (sqlc.narg('seller_id')::uuid IS NULL OR m.seller_id = sqlc.narg('seller_id')) AND m.tried_at <= @before::timestamptz
ORDER BY m.tried_at, m.name LIMIT @most;

-- name: OldDomainStays :exec
UPDATE old_moved SET waits = @waits, tried_at = @now::timestamptz WHERE seller_id = @seller_id AND kind = 'domain' AND number = @number AND waits <> '';

-- name: OldDomainCame :execrows
UPDATE old_moved SET waits = '', subscription_id = @subscription_id::uuid WHERE seller_id = @seller_id AND kind = 'domain' AND number = @number AND waits <> '';

-- name: ContractOfDomain :one
SELECT subscription_id FROM domains WHERE name = @name AND customer_id = @customer_id AND state NOT IN ('back', 'lost', 'ended');

-- name: ListOldMoved :many
SELECT * FROM old_moved WHERE seller_id = @seller_id AND client = @client ORDER BY kind, number;

-- name: ForgetOldMoved :exec
DELETE FROM old_moved WHERE seller_id = @seller_id AND client = @client;

-- name: ListOldProducts :many
SELECT p.key, p.product_id FROM old_products p WHERE p.seller_id = $1;

-- name: FormerProduct :one
-- What a product of the firm that sells at a brand's address became, if anybody can order it.
SELECT p.id FROM old_products o JOIN products p ON p.id = o.product_id JOIN brands b ON b.seller_id = o.seller_id
WHERE b.id = @brand_id AND o.key = @key AND p.shelf = 'on_sale';

-- name: SetOldProduct :exec
INSERT INTO old_products (seller_id, key, product_id) VALUES (@seller_id, @key, @product_id) ON CONFLICT (seller_id, key) DO UPDATE SET product_id = @product_id;

-- name: ProductNameTaken :one
SELECT EXISTS (SELECT 1 FROM products WHERE seller_id = @seller_id AND lower(name) = lower(@name::text));

-- name: ElsewhereOfProject :one
-- The program that looks after a project, and since when the project is suspended for it.
SELECT sqlc.embed(e), s.at AS stopped_at, coalesce(s.reason, '')::text AS stopped_for
FROM elsewhere_services e LEFT JOIN suspensions s ON s.account_id = e.project_id AND s.kind = 'elsewhere' WHERE e.project_id = $1;

-- name: GiveBackElsewhere :execrows
-- None if the program is gone.
INSERT INTO elsewhere_services (project_id, program_id, number, client_number, created_at, given_at, given_by)
SELECT @project_id, p.id, sqlc.narg('number'), @client_number, @created_at, sqlc.narg('given_at'), u.id FROM programs p LEFT JOIN users u ON u.id = sqlc.narg('given_by')::uuid WHERE p.id = @program_id
ON CONFLICT (project_id) DO NOTHING;

-- name: HappenedSinceCame :one
-- What has happened with a customer since they came, so that they cannot go back.
SELECT
    EXISTS (SELECT 1 FROM invoices i WHERE i.customer_id = @customer_id::uuid AND i.kind <> 'opening' AND i.created_at >= @since::timestamptz)::boolean AS billed,
    EXISTS (SELECT 1 FROM tickets t WHERE t.customer_id = @customer_id::uuid AND t.created_at >= @since)::boolean AS wrote,
    EXISTS (SELECT 1 FROM memberships m WHERE m.organization_id = @customer_id::uuid AND m.created_at >= @since)::boolean AS came_in,
    EXISTS (SELECT 1 FROM subscriptions s WHERE s.customer_id = @customer_id::uuid AND (s.ended_at >= @since OR s.follows_id = ANY (@brought::uuid[])
        OR s.started_at >= @since AND NOT s.id = ANY (@brought::uuid[])))::boolean AS changed,
    EXISTS (SELECT 1 FROM payment_attempts a JOIN invoices i ON i.id = a.invoice_id WHERE i.customer_id = @customer_id::uuid AND a.created_at >= @since AND a.state IN ('open', 'moving'))::boolean AS paying,
    EXISTS (SELECT 1 FROM organizations o WHERE o.reseller_id = @customer_id::uuid)::boolean AS has_customers,
    EXISTS (SELECT 1 FROM domains d WHERE d.subscription_id = ANY (@brought::uuid[]) AND (d.state <> 'active' OR d.renewed_from IS NOT NULL OR d.renew_asked_at IS NOT NULL))::boolean AS renewed;

-- name: DeleteSubscription :execrows
-- One that was brought along, and goes back. What it has here is gone with it.
DELETE FROM subscriptions WHERE id = @id AND ended_at IS NULL;

-- name: DeleteBuyer :exec
-- Billing details that were brought along, unless somebody has changed them since.
DELETE FROM buyers WHERE customer_id = @customer_id AND updated_at <= @since::timestamptz;

-- name: NotStoppedAnyMore :exec
-- Nothing is suspended any more for what a customer has brought along, as they go back. Nobody is written to.
WITH gone AS (DELETE FROM late_projects p USING invoices i WHERE i.id = p.invoice_id AND i.kind = 'opening' AND i.customer_id = @customer_id::uuid)
DELETE FROM late_bills l USING invoices i WHERE i.id = l.invoice_id AND i.kind = 'opening' AND i.customer_id = @customer_id::uuid;

-- name: BrandOfSeller :many
-- The brands at which a firm sells, the host's first one first.
SELECT id, name, coalesce(host, '')::text AS host FROM brands WHERE seller_id = $1 AND removed_at IS NULL ORDER BY host IS NOT NULL, lower(name), id;

-- name: BeginToAskOldCards :exec
-- Those for whom nothing came of it are asked for again.
WITH again AS (UPDATE old_clients c SET card = '' WHERE c.seller_id = @seller_id AND c.card NOT IN ('', 'kept', 'there'))
INSERT INTO old_cards (seller_id, url, inside, key_sealed, asked_by, asking_since) VALUES (@seller_id, @url, @inside, @key_sealed, @asked_by, @now)
ON CONFLICT (seller_id) DO UPDATE SET url = @url, inside = @inside, key_sealed = @key_sealed, asked_by = @asked_by, asking_since = @now, asked_at = NULL, problem = '';

-- name: GetOldCards :one
SELECT * FROM old_cards WHERE seller_id = $1;

-- name: LockOldCards :one
SELECT * FROM old_cards WHERE seller_id = $1 FOR UPDATE;

-- name: OldCardsToAsk :many
SELECT seller_id FROM old_cards WHERE asking_since IS NOT NULL ORDER BY asking_since;

-- name: EndOldCards :exec
-- It is done, or stopped for a reason. The key goes either way.
UPDATE old_cards SET asking_since = NULL, key_sealed = NULL, asked_at = @now, problem = @problem WHERE seller_id = @seller_id;

-- name: OldClientsWithoutCard :many
-- Clients who are here, and for whose card nobody has asked yet.
SELECT client, customer_id::uuid AS customer_id FROM old_clients WHERE seller_id = $1 AND state = 'here' AND customer_id IS NOT NULL AND card = '' ORDER BY client;

-- name: SetOldCard :exec
UPDATE old_clients SET card = @card, way_id = sqlc.narg('way_id') WHERE seller_id = @seller_id AND client = @client AND state = 'here' AND customer_id = @customer_id::uuid;

-- name: CountOldCards :many
SELECT card, count(*)::integer AS clients FROM old_clients WHERE seller_id = $1 AND state = 'here' AND customer_id IS NOT NULL GROUP BY card;

-- name: SetOldLetterNote :exec
UPDATE old_moves SET letter_note = @note WHERE seller_id = @seller_id;

-- name: AskOldLetters :execrows
-- Some of those who are here are written to; or with no numbers, all who got nothing yet, or, with silent_since, all who got it before that,
-- and of whom nobody has come in.
UPDATE old_clients c SET letter = 'waiting', letter_asked_at = @now::timestamptz, letter_asked_by = @by::uuid, letter_problem = ''
WHERE c.seller_id = @seller_id AND c.state = 'here' AND c.customer_id IS NOT NULL AND c.letter <> 'waiting' AND (
    c.client = ANY (@clients::bigint[])
    OR cardinality(@clients::bigint[]) = 0 AND sqlc.narg('silent_since')::timestamptz IS NULL AND c.letter IN ('', 'failed')
    OR cardinality(@clients::bigint[]) = 0 AND c.letter = 'sent' AND c.letter_at <= sqlc.narg('silent_since')::timestamptz
        AND NOT EXISTS (SELECT 1 FROM memberships m JOIN passkeys p ON p.user_id = m.user_id WHERE m.organization_id = c.customer_id AND m.role = 'owner'));

-- name: StopOldLetters :execrows
UPDATE old_clients SET letter = CASE WHEN letter_at IS NULL THEN '' ELSE 'sent' END WHERE seller_id = $1 AND letter = 'waiting';

-- name: NextOldLetter :one
SELECT * FROM old_clients WHERE letter = 'waiting' AND state = 'here' ORDER BY letter_asked_at, client LIMIT 1;

-- name: OldLetterSent :exec
UPDATE old_clients SET letter = 'sent', letter_at = @now::timestamptz, letter_to = @addresses::text[], letter_problem = '' WHERE seller_id = @seller_id AND client = @client AND letter = 'waiting';

-- name: OldLetterFailed :exec
UPDATE old_clients SET letter = 'failed', letter_problem = @problem WHERE seller_id = @seller_id AND client = @client AND letter = 'waiting';

-- name: CountOldLetters :one
SELECT count(*) FILTER (WHERE letter = '')::integer AS unwritten, count(*) FILTER (WHERE letter = 'waiting')::integer AS waiting, count(*) FILTER (WHERE letter = 'sent')::integer AS sent, count(*) FILTER (WHERE letter = 'failed')::integer AS failed,
    count(*) FILTER (WHERE letter = 'sent' AND NOT EXISTS (SELECT 1 FROM memberships m JOIN passkeys p ON p.user_id = m.user_id WHERE m.organization_id = c.customer_id AND m.role = 'owner'))::integer AS silent
FROM old_clients c WHERE c.seller_id = $1 AND c.state = 'here' AND c.customer_id IS NOT NULL;

-- name: OwnersOf :many
-- The owners of a customer, whose account is open: with whether they have a passkey, so that they get in by themselves.
SELECT u.email, EXISTS (SELECT 1 FROM passkeys p WHERE p.user_id = u.id)::boolean AS gets_in FROM memberships m JOIN users u ON u.id = m.user_id
WHERE m.organization_id = @customer_id AND m.role = 'owner' AND NOT u.program AND u.disabled_at IS NULL ORDER BY m.created_at, u.id;

-- name: DropMadeOwners :execrows
-- People whom a program has made for its client, who never made a passkey, and who have nothing else here: an invitation takes their place.
DELETE FROM users u USING memberships m WHERE m.user_id = u.id AND m.organization_id = @customer_id::uuid AND NOT u.program AND u.email_confirmed_at IS NULL
    AND NOT EXISTS (SELECT 1 FROM passkeys p WHERE p.user_id = u.id) AND EXISTS (SELECT 1 FROM elsewhere_clients e WHERE e.user_id = u.id)
    AND NOT EXISTS (SELECT 1 FROM memberships o WHERE o.user_id = u.id AND o.organization_id <> @customer_id::uuid)
    AND NOT EXISTS (SELECT 1 FROM project_members g WHERE g.user_id = u.id);
