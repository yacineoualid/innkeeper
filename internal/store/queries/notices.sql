-- SPDX-License-Identifier: AGPL-3.0-only
-- Emails to the people who run the installation (ADR-0028, decision 10).

-- name: NoticeRecipients :many
-- Those who run the installation, by address.
SELECT u.id, u.email, u.name
FROM memberships m
JOIN users u ON u.id = m.user_id
JOIN organizations o ON o.id = m.organization_id
WHERE o.kind = 'host' AND m.role = ANY (@roles::text[]) AND u.disabled_at IS NULL
    AND (@id::uuid = '00000000-0000-0000-0000-000000000000' OR u.id = @id)
ORDER BY u.email;

-- name: LockNotice :one
SELECT * FROM notices WHERE topic = @topic FOR UPDATE;

-- name: SetNotice :exec
UPDATE notices SET open = @open, told_at = sqlc.narg('told_at') WHERE topic = @topic;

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
