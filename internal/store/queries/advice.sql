-- SPDX-License-Identifier: AGPL-3.0-only
-- What the advice is worked out from (ADR-0041, decisions 13 to 16).

-- name: ListAdvicePutAway :many
SELECT p.id, p.account_id, p.grade, p.reason, p.at, COALESCE(NULLIF(u.name, ''), u.email, '')::text AS by_name
FROM advice_put_away p
LEFT JOIN users u ON u.id = p.user_id;

-- name: PutAdviceAway :exec
INSERT INTO advice_put_away (id, account_id, grade, reason, user_id, at)
VALUES (@id, sqlc.narg('account_id'), @grade, @reason, @user_id, @at)
ON CONFLICT (id) DO UPDATE SET grade = EXCLUDED.grade, reason = EXCLUDED.reason, user_id = EXCLUDED.user_id, at = EXCLUDED.at;

-- name: TakeAdviceBack :execrows
DELETE FROM advice_put_away WHERE id = @id AND account_id IS NOT DISTINCT FROM sqlc.narg('account_id')::uuid;

-- name: AdviceProjects :many
SELECT a.id, a.name, a.node_id, a.customer_id, a.nightly_backups, o.report
FROM hosting_accounts a
LEFT JOIN node_objects o ON o.node_id = a.node_id AND o.kind = 'account' AND o.object_id = a.id AND NOT o.deleted
WHERE a.removed_at IS NULL AND (sqlc.narg('account_id')::uuid IS NULL OR a.id = sqlc.narg('account_id'))
    AND (sqlc.narg('projects')::uuid[] IS NULL OR a.id = ANY (sqlc.narg('projects')::uuid[]))
ORDER BY a.name;

-- name: AdvicePHPSites :many
SELECT s.id, s.account_id, s.name, s.php_version FROM sites s
JOIN hosting_accounts a ON a.id = s.account_id AND a.removed_at IS NULL
WHERE s.removed_at IS NULL AND s.kind = 'php' AND (sqlc.narg('account_id')::uuid IS NULL OR a.id = sqlc.narg('account_id'))
ORDER BY s.name;

-- name: AdviceMailDomains :many
SELECT m.name, m.account_id FROM mail_domains m
JOIN hosting_accounts a ON a.id = m.account_id AND a.removed_at IS NULL
WHERE m.removed_at IS NULL AND (sqlc.narg('account_id')::uuid IS NULL OR a.id = sqlc.narg('account_id'))
ORDER BY m.name;

-- name: StaffWithOnePasskey :many
SELECT u.id, u.name, u.email FROM users u
JOIN memberships m ON m.user_id = u.id
JOIN organizations o ON o.id = m.organization_id AND o.kind = 'host'
WHERE u.disabled_at IS NULL AND (SELECT count(*) FROM passkeys p WHERE p.user_id = u.id) = 1
ORDER BY u.name, u.email;
