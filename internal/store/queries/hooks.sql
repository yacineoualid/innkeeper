-- SPDX-License-Identifier: AGPL-3.0-only

-- name: LockHappenings :exec
-- One place at a time gives out the numbers.
SELECT pg_advisory_xact_lock(7307779136271869252);

-- name: NumberHappenings :many
-- Gives those that are new their place in the list.
UPDATE happenings h SET n = new.n FROM (
    SELECT f.seq, (SELECT coalesce(max(n), 0) FROM happenings) + row_number() OVER (ORDER BY f.seq) AS n
    FROM (SELECT seq FROM happenings WHERE n IS NULL ORDER BY seq LIMIT 1000) f
) new WHERE h.seq = new.seq RETURNING h.n;

-- name: DeliverHappenings :execrows
-- Each address that wants to hear of them gets what has these numbers. What resellers sell is not for the host, and
-- a reseller hears of what is theirs.
INSERT INTO hook_deliveries (hook_id, happening_id, created_at, next_at)
SELECT k.id, h.id, @now, @now::timestamptz FROM hooks k JOIN happenings h ON k.kinds = '{}' OR h.kind = ANY (k.kinds)
WHERE k.stopped_at IS NULL AND h.n = ANY (@numbers::bigint[])
    AND CASE WHEN k.reseller_id IS NULL THEN NOT EXISTS (SELECT 1 FROM sellers s WHERE s.id = h.seller_id AND s.reseller_id IS NOT NULL)
        ELSE h.reseller_id = k.reseller_id AND (SELECT s.customers FROM program_settings s) END;

-- name: GetHappening :one
SELECT * FROM happenings WHERE id = @id AND n IS NOT NULL;

-- name: ListHappenings :many
-- Those of the host, or of a reseller.
SELECT * FROM happenings h WHERE h.n > @after::bigint
    AND CASE WHEN sqlc.narg('reseller_id')::uuid IS NULL THEN NOT EXISTS (SELECT 1 FROM sellers s WHERE s.id = h.seller_id AND s.reseller_id IS NOT NULL)
        ELSE h.reseller_id = sqlc.narg('reseller_id') END
ORDER BY h.n LIMIT @most;

-- name: ForgetHappenings :exec
-- What was sent of them goes with them. The last one stays: programs ask for all after it.
DELETE FROM happenings WHERE at < @before::timestamptz AND n < (SELECT max(n) FROM happenings);

-- name: ForgetTrials :exec
DELETE FROM hook_deliveries WHERE happening_id IS NULL AND created_at < @before;

-- name: InsertHook :one
INSERT INTO hooks (id, name, url, kinds, inside, reseller_id, secret, created_by, created_at) VALUES (@id, @name, @url, @kinds, @inside, sqlc.narg('reseller_id'), @secret, @created_by, @now) RETURNING *;

-- name: CountHooks :one
SELECT count(*) FROM hooks WHERE reseller_id IS NOT DISTINCT FROM sqlc.narg('reseller_id')::uuid;

-- name: GetHook :one
SELECT * FROM hooks WHERE id = @id;

-- name: LockHook :one
SELECT * FROM hooks WHERE id = @id FOR UPDATE;

-- name: ListHooks :many
-- Those of the host or of a reseller, or one.
SELECT sqlc.embed(k), coalesce(u.name, '')::text AS maker,
    (SELECT count(*) FROM hook_deliveries d WHERE d.hook_id = k.id AND d.state = 'waits') AS waiting,
    (SELECT count(*) FROM hook_deliveries d WHERE d.hook_id = k.id AND d.state = 'failed' AND d.happening_id IS NOT NULL) AS failed
FROM hooks k LEFT JOIN users u ON u.id = k.created_by
WHERE CASE WHEN sqlc.narg('id')::uuid IS NOT NULL THEN k.id = sqlc.narg('id') ELSE k.reseller_id IS NOT DISTINCT FROM sqlc.narg('reseller_id')::uuid END ORDER BY lower(k.name);

-- name: ChangeHook :exec
-- Another address may well work: it gets its next try at once.
UPDATE hooks SET name = @name, kinds = @kinds, inside = @inside, url = @url,
    failing_since = CASE WHEN url = @url THEN failing_since END, failures = CASE WHEN url = @url THEN failures ELSE 0 END, pause_until = NULL
WHERE id = @id;

-- name: SetHookSecret :exec
UPDATE hooks SET old_secret = secret, old_until = @old_until::timestamptz, secret = @secret WHERE id = @id;

-- name: StopHook :execrows
UPDATE hooks SET stopped_at = @now::timestamptz, stopped_for = @why WHERE id = @id AND stopped_at IS NULL;

-- name: LetHookGoOn :execrows
UPDATE hooks SET stopped_at = NULL, stopped_for = '', failing_since = NULL, failures = 0, pause_until = NULL WHERE id = @id AND stopped_at IS NOT NULL;

-- name: RemoveHook :exec
DELETE FROM hooks WHERE id = @id;

-- name: RemoveHooksOfReseller :exec
DELETE FROM hooks WHERE reseller_id = @reseller_id::uuid;

-- name: HooksWithWork :many
SELECT k.id FROM hooks k WHERE k.stopped_at IS NULL AND (k.pause_until IS NULL OR k.pause_until <= @now::timestamptz)
    AND EXISTS (SELECT 1 FROM hook_deliveries d WHERE d.hook_id = k.id AND d.next_at <= @now::timestamptz) ORDER BY k.id;

-- name: NextDelivery :one
-- What an address gets next, in the order in which it happened.
SELECT sqlc.embed(k), d.id AS delivery_id, d.created_at, d.tries, h.id AS happening_id, h.kind, h.at, h.subject_id, h.customer_id, h.project_id
FROM hook_deliveries d JOIN hooks k ON k.id = d.hook_id LEFT JOIN happenings h ON h.id = d.happening_id
WHERE d.hook_id = @hook_id AND d.next_at <= @now::timestamptz AND k.stopped_at IS NULL AND (k.pause_until IS NULL OR k.pause_until <= @now::timestamptz)
ORDER BY h.n NULLS FIRST, d.created_at LIMIT 1;

-- name: GetDelivery :one
SELECT sqlc.embed(k), d.id AS delivery_id, d.created_at, d.tries, h.id AS happening_id, h.kind, h.at, h.subject_id, h.customer_id, h.project_id
FROM hook_deliveries d JOIN hooks k ON k.id = d.hook_id LEFT JOIN happenings h ON h.id = d.happening_id
WHERE d.id = @id;

-- name: InsertTrial :one
-- Nobody but whoever asked for it sends it.
INSERT INTO hook_deliveries (hook_id, created_at, state, problem) VALUES (@hook_id, @now, 'failed', 'It is on its way.') RETURNING id;

-- name: RecordTry :exec
UPDATE hook_deliveries SET state = @state, next_at = sqlc.narg('next_at'), tries = tries + 1, tried_at = @now::timestamptz, status = sqlc.narg('status'),
    problem = @problem, answer = @answer, took_ms = @took_ms::integer WHERE id = @id;

-- name: HookWorked :exec
UPDATE hooks SET worked_at = @now::timestamptz, failing_since = NULL, failures = 0, pause_until = NULL WHERE id = @id;

-- name: HookFailed :one
UPDATE hooks SET failing_since = coalesce(failing_since, @now::timestamptz), failures = failures + 1, pause_until = @pause_until::timestamptz WHERE id = @id RETURNING *;

-- name: ListDeliveries :many
SELECT d.*, h.kind, h.at, h.subject_id, h.customer_id, h.project_id FROM hook_deliveries d LEFT JOIN happenings h ON h.id = d.happening_id
WHERE d.hook_id = @hook_id AND (NOT @only_failed::boolean OR d.state <> 'done') ORDER BY d.created_at DESC, h.n DESC NULLS FIRST, d.id LIMIT @most OFFSET @skip;

-- name: RecordTryByHand :exec
-- One that failed. What waits goes on waiting for its turn, and what had arrived once is still there.
UPDATE hook_deliveries SET tries = tries + (state <> 'waits')::integer, tried_at = @now::timestamptz, status = sqlc.narg('status'), problem = @problem, answer = @answer, took_ms = @took_ms::integer WHERE id = @id;

-- name: ShowDelivery :one
SELECT d.*, h.kind, h.at, h.subject_id, h.customer_id, h.project_id FROM hook_deliveries d LEFT JOIN happenings h ON h.id = d.happening_id WHERE d.id = @id;
