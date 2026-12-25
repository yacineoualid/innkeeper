-- SPDX-License-Identifier: AGPL-3.0-only
-- Mail straight to other servers is closed for projects with a plan, unless the
-- plan says otherwise (ADR-0035, decision 14).

-- +goose Up
INSERT INTO plan_limits (plan_id, kind, most) SELECT id, 'direct_mail', 0 FROM plans;

-- +goose Down
DELETE FROM plan_limits WHERE kind IN ('disk_speed', 'disk_operations', 'network_speed', 'php_requests', 'direct_mail', 'database_connections');
DELETE FROM project_limits WHERE kind IN ('disk_speed', 'disk_operations', 'network_speed', 'php_requests', 'direct_mail', 'database_connections');
