-- SPDX-License-Identifier: AGPL-3.0-only
-- The servers' disk quotas (ADR-0031).

-- name: GetNodeQuotas :one
SELECT * FROM node_quotas WHERE node_id = @node_id;

-- name: SetNodeQuotas :exec
INSERT INTO node_quotas (node_id, wanted, chosen_at) VALUES (@node_id, @wanted, @now)
ON CONFLICT (node_id) DO UPDATE SET wanted = excluded.wanted, chosen_at = excluded.chosen_at;
