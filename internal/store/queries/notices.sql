-- SPDX-License-Identifier: AGPL-3.0-only
-- Emails to the people who run the installation (ADR-0028, decision 10), and to
-- customers (ADR-0034, decision 20).

-- name: NoticePeople :many
-- The staff in some roles, or with customer_id a customer's people, by address,
-- with what they chose.
SELECT u.id, u.email, m.role, o.id AS organization_id, o.name AS organization_name, EXISTS (SELECT 1 FROM resellers r WHERE r.organization_id = o.id)::boolean AS reseller,
    EXISTS (SELECT 1 FROM sellers s WHERE s.reseller_id = o.id)::boolean AS sells,
    COALESCE(array_agg(c.kind) FILTER (WHERE c.wanted), '{}')::text[] AS wanted,
    COALESCE(array_agg(c.kind) FILTER (WHERE NOT c.wanted), '{}')::text[] AS unwanted
FROM memberships m
JOIN users u ON u.id = m.user_id AND u.disabled_at IS NULL
JOIN organizations o ON o.id = m.organization_id
LEFT JOIN notice_choices c ON c.user_id = m.user_id AND c.organization_id = m.organization_id
WHERE CASE WHEN sqlc.narg('customer_id')::uuid IS NULL THEN o.kind = 'host' AND m.role = ANY (@staff_roles::text[])
        ELSE o.kind = 'customer' AND o.id = sqlc.narg('customer_id') END
    AND (@user_id::uuid = '00000000-0000-0000-0000-000000000000' OR u.id = @user_id)
GROUP BY u.id, m.role, o.id
ORDER BY u.email;

-- name: SetNoticeChoice :exec
INSERT INTO notice_choices (user_id, organization_id, kind, wanted) VALUES (@user_id, @organization_id, @kind, @wanted)
ON CONFLICT (user_id, organization_id, kind) DO UPDATE SET wanted = EXCLUDED.wanted;

-- name: AddNotice :exec
-- The row that LockNotice locks, for a customer that was told nothing yet.
INSERT INTO notices (topic, customer_id) VALUES (@topic, sqlc.narg('customer_id')) ON CONFLICT DO NOTHING;

-- name: LockNotice :one
SELECT * FROM notices WHERE topic = @topic AND customer_id IS NOT DISTINCT FROM sqlc.narg('customer_id')::uuid FOR UPDATE;

-- name: SetNotice :exec
UPDATE notices SET open = @open, told_at = sqlc.narg('told_at')
WHERE topic = @topic AND customer_id IS NOT DISTINCT FROM sqlc.narg('customer_id')::uuid;

-- name: CustomersToldOf :many
-- The customers that are to be told once all is well again.
SELECT customer_id::uuid AS customer_id FROM notices WHERE topic = @topic AND open AND customer_id IS NOT NULL;

-- name: GetEmailStatus :one
-- A problem with one address counts as long as somebody has it.
SELECT s.sent_at, s.failed_at,
    (CASE WHEN s.refused_address = '' OR EXISTS (
        SELECT 1 FROM users u JOIN memberships m ON m.user_id = u.id
        WHERE lower(u.email) = lower(s.refused_address) AND u.disabled_at IS NULL
    ) THEN s.problem ELSE '' END)::text AS problem
FROM email_status s;

-- name: SetEmailSent :exec
-- Another address that works does not make a refused one work.
UPDATE email_status
SET sent_at = @now::timestamptz,
    problem = CASE WHEN refused_address IN ('', @address::text) THEN '' ELSE problem END,
    refused_address = CASE WHEN refused_address = @address::text THEN '' ELSE refused_address END;

-- name: SetEmailFailed :exec
UPDATE email_status SET failed_at = @now::timestamptz, problem = @problem, refused_address = @refused_address;

-- name: ForgetEmailProblem :exec
-- The relay is another one, or has another password. If the last email could not
-- be sent, what people were told may not have reached them: they are told again.
WITH had AS (
    SELECT problem <> '' AS problem FROM email_status
), forgotten AS (
    UPDATE email_status SET problem = '', refused_address = ''
), again AS (
    UPDATE alerts SET told_at = NULL WHERE ended_at IS NULL AND (SELECT problem FROM had)
)
UPDATE notices SET told_at = NULL WHERE (SELECT problem FROM had);
