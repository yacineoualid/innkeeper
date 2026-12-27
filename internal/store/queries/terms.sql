-- SPDX-License-Identifier: AGPL-3.0-only
-- The host's own legal texts, and who agreed to which (ADR-0045).

-- name: ListTerms :many
-- All that hold, by name, and then those that are retired.
SELECT * FROM terms ORDER BY retired_at IS NOT NULL, lower(name), id;

-- name: LockTerms :one
SELECT * FROM terms WHERE id = @id FOR UPDATE;

-- name: InsertTerms :one
INSERT INTO terms (name, created_at) VALUES (@name, @now) RETURNING *;

-- name: RetireTerms :exec
UPDATE terms SET retired_at = @now::timestamptz WHERE id = @id;

-- name: DeleteTerms :exec
DELETE FROM terms WHERE id = @id;

-- name: ListTermVersions :many
-- Of all texts, without what they say: the newest first. With how many customers that
-- are there agreed to each.
SELECT v.id, v.terms_id, v.number, v.holds_from, v.asks, v.created_at, coalesce(u.name, '')::text AS created_by_name,
    (SELECT count(*) FROM agreements a WHERE a.version_id = v.id AND a.customer_id IS NOT NULL)::integer AS agreed,
    (SELECT count(*) FROM agreements a WHERE a.version_id = v.id)::integer AS ever
FROM term_versions v LEFT JOIN users u ON u.id = v.created_by
ORDER BY v.terms_id, v.number DESC;

-- name: GetTermVersion :one
SELECT sqlc.embed(v), t.name FROM term_versions v JOIN terms t ON t.id = v.terms_id WHERE v.id = @id;

-- name: InsertTermVersion :one
INSERT INTO term_versions (terms_id, number, body, holds_from, asks, created_at, created_by)
VALUES (@terms_id, (SELECT coalesce(max(number), 0) + 1 FROM term_versions WHERE terms_id = @terms_id), @body, @holds_from, @asks, @now, @by)
RETURNING *;

-- name: ListAgreements :many
SELECT a.*, v.terms_id, v.number FROM agreements a JOIN term_versions v ON v.id = a.version_id
WHERE a.customer_id = @customer_id::uuid ORDER BY a.agreed_at DESC;

-- name: InsertAgreement :execrows
INSERT INTO agreements (version_id, customer_id, user_id, customer_name, user_name, user_email, agreed_at, ip)
VALUES (@version_id, @customer_id::uuid, @user_id, @customer_name, @user_name, @user_email, @now, @ip)
ON CONFLICT (version_id, customer_id) DO NOTHING;

-- name: ListCustomerIDs :many
SELECT id FROM organizations WHERE kind = 'customer' ORDER BY id;

-- name: CountLivingSubscriptions :one
SELECT count(*) FROM subscriptions WHERE ended_at IS NULL;
