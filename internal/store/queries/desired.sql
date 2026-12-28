-- SPDX-License-Identifier: AGPL-3.0-only
-- Desired state per node (ADR-0013).

-- name: NextNodeRevision :one
-- Raises the node's revision and locks its row until the transaction ends,
-- so the node's revisions follow commit order. No row if it was removed.
UPDATE nodes SET desired_revision = desired_revision + 1
WHERE id = @id AND removed_at IS NULL
RETURNING desired_revision;

-- name: GetNodeObject :one
SELECT * FROM node_objects
WHERE node_id = @node_id AND kind = @kind AND object_id = @object_id;

-- name: PutNodeObject :exec
INSERT INTO node_objects (node_id, kind, object_id, generation, spec, revision, deleted)
VALUES (@node_id, @kind, @object_id, @generation, @spec, @revision, @deleted)
ON CONFLICT (node_id, kind, object_id) DO UPDATE
SET generation = EXCLUDED.generation, spec = EXCLUDED.spec, revision = EXCLUDED.revision,
    deleted = EXCLUDED.deleted;

-- name: NodeObjectsAfter :many
-- The node's rows changed after a revision, in order. With live_only, the
-- tombstones are left out (for a reset).
SELECT * FROM node_objects
WHERE node_id = @node_id AND revision > @after AND (NOT deleted OR NOT @live_only::boolean)
ORDER BY revision
LIMIT @max_rows;

-- name: GetNodeRevisions :one
SELECT desired_revision, acked_revision, compacted_revision, restored_revision FROM nodes WHERE id = @id;

-- name: AckNodeRevision :execrows
UPDATE nodes SET acked_revision = @revision WHERE id = @id AND removed_at IS NULL;

-- name: SetNodeObjectStatus :one
-- Records what the node reported. No row if the object is not on the node.
UPDATE node_objects
SET observed_generation = @observed_generation, state = @state, reason = @reason, message = @message,
    report = @report, status_at = @now::timestamptz
WHERE node_id = @node_id AND kind = @kind AND object_id = @object_id
RETURNING generation, revision, deleted;

-- name: DeleteNodeObject :exec
DELETE FROM node_objects WHERE node_id = @node_id AND kind = @kind AND object_id = @object_id;

-- name: CompactNode :exec
UPDATE nodes SET compacted_revision = greatest(compacted_revision, @revision::bigint) WHERE id = @id;

-- name: LockNode :one
-- Locks the node's row until the transaction ends. Every change to a node's
-- desired state takes this lock first, so changes to one node never
-- deadlock (ADR-0013).
SELECT removed_at FROM nodes WHERE id = @id FOR UPDATE;

-- name: OpenTombstones :many
-- Tombstones the agent already has but has not confirmed: sent again at
-- each connection, in case a confirmation was lost.
SELECT * FROM node_objects
WHERE node_id = @node_id AND deleted AND revision > @after AND revision <= @upto
ORDER BY revision
LIMIT @max_rows;

-- name: ListLiveNodeObjects :many
-- The objects of a kind on every node, without tombstones.
SELECT * FROM node_objects WHERE kind = @kind AND NOT deleted;

-- name: SkipAccountUIDs :exec
-- The next account's user ID is more than skip after the highest that we know.
-- Asked again, it skips no further: a server cannot use the numbers up.
SELECT setval('hosting_account_uid', LEAST(GREATEST(
    COALESCE(pg_sequence_last_value('hosting_account_uid'::regclass), 100000),
    (SELECT COALESCE(max(uid), 99999) FROM hosting_accounts) + @skip::bigint
), 199998));

-- name: NodesThatLookForViruses :many
-- Where somebody turned ClamAV on, and it has its signatures: those that were heard of last come first.
SELECT o.node_id FROM node_objects o JOIN nodes n ON n.id = o.node_id
WHERE o.kind = 'virus_scanner' AND NOT o.deleted AND o.object_id = o.node_id AND o.state IN ('ready', 'degraded') AND length(o.report) > 0 AND n.removed_at IS NULL
ORDER BY n.last_seen_at DESC NULLS LAST, o.node_id;
