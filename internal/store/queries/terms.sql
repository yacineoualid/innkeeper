-- SPDX-License-Identifier: AGPL-3.0-only
-- The host's own legal texts, and who agreed to which (ADR-0045).

-- name: ListTerms :many
-- All that hold, by name, and then those that are retired.
SELECT * FROM terms WHERE seller_id = @seller_id ORDER BY retired_at IS NOT NULL, lower(name), id;

-- name: LockTerms :one
SELECT * FROM terms WHERE id = @id FOR UPDATE;

-- name: InsertTerms :one
INSERT INTO terms (seller_id, name, role, created_at) VALUES (@seller_id, @name, @role, @now) RETURNING *;

-- name: SetTermsRole :exec
UPDATE terms SET role = @role WHERE id = @id;

-- name: InsertTermWords :exec
INSERT INTO term_words (version_id, language, name, body) VALUES (@version_id, @language, @name, @body);

-- name: ListTermWords :many
SELECT * FROM term_words WHERE version_id = @version_id ORDER BY language;

-- name: RetireTerms :exec
UPDATE terms SET retired_at = @now::timestamptz WHERE id = @id;

-- name: DeleteTerms :exec
DELETE FROM terms WHERE id = @id;

-- name: ListTermVersions :many
-- Of all texts of a seller, without what they say: the newest first. With how many customers that
-- are there agreed to each.
SELECT v.id, v.terms_id, v.number, v.language, v.holds_from, v.asks, v.created_at, coalesce(u.name, '')::text AS created_by_name,
    (SELECT count(*) FROM agreements a WHERE a.version_id = v.id AND a.customer_id IS NOT NULL)::integer AS agreed,
    ((SELECT count(*) FROM agreements a WHERE a.version_id = v.id) + (SELECT count(*) FROM order_texts o WHERE o.version_id = v.id))::integer AS ever,
    ARRAY(SELECT w.language FROM term_words w WHERE w.version_id = v.id ORDER BY w.language)::text[] AS languages
FROM term_versions v JOIN terms t ON t.id = v.terms_id AND t.seller_id = @seller_id LEFT JOIN users u ON u.id = v.created_by
ORDER BY v.terms_id, v.number DESC;

-- name: GetTermVersion :one
SELECT sqlc.embed(v), t.name FROM term_versions v JOIN terms t ON t.id = v.terms_id WHERE v.id = @id;

-- name: InsertTermVersion :one
INSERT INTO term_versions (terms_id, number, body, language, holds_from, asks, created_at, created_by)
VALUES (@terms_id, (SELECT coalesce(max(number), 0) + 1 FROM term_versions WHERE terms_id = @terms_id), @body, @language, @holds_from, @asks, @now, @by)
RETURNING *;

-- name: ListAgreements :many
SELECT a.*, v.terms_id, v.number FROM agreements a JOIN term_versions v ON v.id = a.version_id
WHERE a.customer_id = @customer_id::uuid ORDER BY a.agreed_at DESC;

-- name: InsertAgreement :execrows
INSERT INTO agreements (version_id, customer_id, user_id, customer_name, user_name, user_email, agreed_at, ip)
VALUES (@version_id, @customer_id::uuid, @user_id, @customer_name, @user_name, @user_email, @now, @ip)
ON CONFLICT (version_id, customer_id) DO NOTHING;

-- name: ListCustomerIDs :many
-- Those who buy from a seller.
SELECT o.id FROM organizations o JOIN brands b ON b.id = o.brand_id WHERE b.seller_id = @seller_id AND o.kind = 'customer' ORDER BY o.id;

-- name: CountLivingSubscriptions :one
SELECT count(*) FROM subscriptions WHERE ended_at IS NULL;
