-- SPDX-License-Identifier: AGPL-3.0-only

-- name: GetCertificateAuthority :one
SELECT certificate, sealed_key FROM certificate_authority WHERE id = 1;

-- name: InsertCertificateAuthority :execrows
-- Two control planes starting at once may both make a CA; the first one
-- wins and the other reads it back.
INSERT INTO certificate_authority (certificate, sealed_key, created_at)
VALUES (@certificate, @sealed_key, @now)
ON CONFLICT (id) DO NOTHING;

-- name: InsertJoinToken :one
INSERT INTO join_tokens (token_hash, roles, created_by, created_at, expires_at)
VALUES (@token_hash, @roles, @created_by, @now, @expires_at)
RETURNING id, roles, created_at, expires_at;

-- name: ListOpenJoinTokens :many
SELECT t.id, t.roles, t.created_at, t.expires_at, u.name AS created_by_name
FROM join_tokens t
LEFT JOIN users u ON u.id = t.created_by
WHERE t.used_at IS NULL AND t.cancelled_at IS NULL AND t.expires_at > @now
ORDER BY t.created_at DESC;

-- name: CancelJoinToken :execrows
UPDATE join_tokens SET cancelled_at = @now::timestamptz
WHERE id = @id AND used_at IS NULL AND cancelled_at IS NULL AND expires_at > @now;

-- name: TakeJoinToken :one
-- Uses up an open token. The row lock of the UPDATE makes this safe when
-- two nodes race with the same secret.
UPDATE join_tokens SET used_at = @now::timestamptz
WHERE token_hash = @token_hash AND used_at IS NULL AND cancelled_at IS NULL AND expires_at > @now
RETURNING id, roles, created_by;

-- name: SetJoinTokenNode :exec
UPDATE join_tokens SET node_id = @node_id WHERE id = @id;

-- name: InsertNode :one
INSERT INTO nodes (id, name, roles, enrolled_at, cert_serial, cert_expires_at, agent_version, facts, last_address)
VALUES (@id, @name, @roles, @now, @cert_serial, @cert_expires_at, @agent_version, @facts, @address)
RETURNING *;

-- name: GetNode :one
SELECT * FROM nodes WHERE id = @id;

-- name: ListNodes :many
SELECT * FROM nodes
WHERE removed_at IS NULL OR @include_removed::boolean
ORDER BY enrolled_at DESC;

-- name: RemoveNode :one
UPDATE nodes SET removed_at = @now::timestamptz
WHERE id = @id AND removed_at IS NULL
RETURNING *;

-- name: RenewNodeCertificate :execrows
UPDATE nodes
SET prev_cert_serial = cert_serial, cert_serial = @cert_serial, cert_expires_at = @cert_expires_at
WHERE id = @id AND removed_at IS NULL AND cert_serial = @current_serial;

-- The next three change nothing for a removed node, so a stream that another
-- control plane process serves ends at the node's next message.

-- name: NodeConnected :execrows
UPDATE nodes
SET agent_version = @agent_version, facts = @facts, last_seen_at = @now::timestamptz, last_address = @address
WHERE id = @id AND removed_at IS NULL;

-- name: NodeSeen :execrows
UPDATE nodes SET last_seen_at = @now::timestamptz WHERE id = @id AND removed_at IS NULL;

-- name: SetNodeFacts :execrows
UPDATE nodes SET facts = @facts, last_seen_at = @now::timestamptz WHERE id = @id AND removed_at IS NULL;
