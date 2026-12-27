-- SPDX-License-Identifier: AGPL-3.0-only
-- The servers' firewalls (ADR-0029).

-- name: GetFirewall :one
SELECT * FROM firewalls WHERE node_id = @node_id;

-- name: AddFirewall :exec
-- A new server's.
INSERT INTO firewalls (node_id, settings, cautious, chosen_at) VALUES (@node_id, @settings, true, @now)
ON CONFLICT DO NOTHING;

-- name: SetFirewallTrial :exec
UPDATE firewalls SET trial = sqlc.narg('trial')::jsonb, trial_at = sqlc.narg('trial_at')::timestamptz WHERE node_id = @node_id;

-- name: SetFirewallSettings :exec
UPDATE firewalls SET settings = @settings, cautious = false, trial = NULL, trial_at = NULL, chosen_at = @now WHERE node_id = @node_id;

-- name: CountServersToJoin :one
-- Servers besides one, and tokens with which more can join.
SELECT (SELECT count(*) FROM nodes n WHERE n.removed_at IS NULL AND n.id <> @node_id)
    + (SELECT count(*) FROM join_tokens WHERE used_at IS NULL AND cancelled_at IS NULL AND expires_at > @now)::bigint AS servers;

-- name: SetInside :exec
UPDATE firewalls SET inside = @inside WHERE node_id = @node_id;

-- name: HasCustomers :one
SELECT EXISTS (SELECT 1 FROM organizations WHERE kind = 'customer')::boolean;
