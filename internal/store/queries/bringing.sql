-- SPDX-License-Identifier: AGPL-3.0-only

-- name: BringSettings :one
SELECT * FROM bring_settings;

-- name: SaveBringSettings :exec
INSERT INTO bring_settings (let_in, updated_by, updated_at) VALUES (@let_in, @updated_by, @now)
ON CONFLICT (only_one) DO UPDATE SET let_in = @let_in, updated_by = @updated_by, updated_at = @now;

-- name: BroughtOf :one
-- The archive that is there for a project, or on its way.
SELECT * FROM brought_archives WHERE account_id = @account_id AND gone_at IS NULL;

-- name: InsertBrought :one
INSERT INTO brought_archives (account_id, customer_id, node_id, name, size_bytes, beginning, created_by, created_at, delete_on)
VALUES (@account_id, @customer_id, @node_id, @name, @size_bytes, @beginning, @created_by, @now::timestamptz, @delete_on)
RETURNING *;

-- name: CountBrought :one
-- How many a customer has begun since, and how many are open; for the host's own projects,
-- those of all of them.
SELECT count(*) FILTER (WHERE created_at > @since::timestamptz)::integer AS begun, count(*) FILTER (WHERE gone_at IS NULL)::integer AS open
FROM brought_archives WHERE customer_id IS NOT DISTINCT FROM sqlc.narg('customer_id');

-- name: SetBroughtCame :exec
UPDATE brought_archives SET came_bytes = @came_bytes, delete_on = @delete_on WHERE id = @id AND gone_at IS NULL;

-- name: KeepBrought :exec
UPDATE brought_archives SET delete_on = sqlc.narg('delete_on') WHERE id = @id AND gone_at IS NULL;

-- name: BroughtToDelete :many
-- Those whose time has come, and those of projects that are gone.
SELECT b.* FROM brought_archives b JOIN hosting_accounts a ON a.id = b.account_id
WHERE b.gone_at IS NULL AND (b.delete_on <= @now::timestamptz OR a.removed_at IS NOT NULL)
ORDER BY b.created_at LIMIT 20;

-- name: BroughtGone :exec
UPDATE brought_archives SET gone_at = @now::timestamptz WHERE id = @id AND gone_at IS NULL;

-- name: ForgetBrought :exec
-- What nobody needs any more. A move that began stays, for people to read.
DELETE FROM brought_archives b WHERE b.gone_at < @before::timestamptz AND NOT EXISTS (SELECT FROM moves m WHERE m.brought_id = b.id);

-- name: InsertBroughtMove :one
-- The archive is whole: its server looks into it.
INSERT INTO moves (node_id, arrival, state, brought_id, into_id, created_by, created_at)
VALUES (@node_id, @arrival, 'looking', @brought_id, @into_id, @created_by, @now)
RETURNING *;

-- name: BroughtMove :one
-- The move of a project's archive, or the last one that went well.
SELECT * FROM moves WHERE into_id = @into_id AND state <> 'given_up' ORDER BY created_at DESC LIMIT 1;

-- name: DropBroughtLook :execrows
DELETE FROM moves WHERE brought_id = @brought_id AND state IN ('looking', 'looked', 'unusable');

-- name: BeginGivingUp :exec
UPDATE moves SET state = 'moving', giving_up = true, problem = '', attempt = gen_random_uuid(), asked_at = NULL, at = '', bytes_read = 0, bytes = 0,
    order_sealed = @order_sealed, sites = '{}', jobs = '{}', ended_at = NULL
WHERE id = @id;

-- name: SetHadDomain :exec
UPDATE moves SET had_domain = sqlc.narg('had_domain') WHERE id = @id;

-- name: BroughtGoing :one
-- What a server is at for the moves from archives: those of the staff, and those that customers
-- brought.
SELECT count(*) FILTER (WHERE brought_id IS NULL AND state = 'moving')::integer AS staff,
    count(*) FILTER (WHERE brought_id IS NOT NULL AND state = 'moving' AND asked_at IS NOT NULL)::integer AS brought,
    count(*) FILTER (WHERE brought_id IS NOT NULL AND state = 'looking' AND asked_at IS NOT NULL)::integer AS looks
FROM moves WHERE node_id = @node_id AND old_user = '';

-- name: WhatProjectHas :one
-- What stands in the way of an account that is to fill a project.
SELECT
    (SELECT count(*) FROM sites s WHERE s.account_id = @account_id AND s.removed_at IS NULL)::integer AS sites,
    (SELECT count(*) FROM app_installations i WHERE i.account_id = @account_id AND i.removed_at IS NULL)::integer AS installations,
    (SELECT count(*) FROM databases d WHERE d.account_id = @account_id AND d.removed_at IS NULL)::integer AS databases,
    (SELECT count(*) FROM database_users u WHERE u.account_id = @account_id AND u.removed_at IS NULL)::integer AS database_users,
    (SELECT count(*) FROM processes p WHERE p.account_id = @account_id AND p.removed_at IS NULL)::integer AS processes,
    (SELECT count(*) FROM container_apps c WHERE c.account_id = @account_id AND c.removed_at IS NULL)::integer AS container_apps,
    (SELECT count(*) FROM mail_domains m WHERE m.account_id = @account_id AND m.removed_at IS NULL)::integer AS mail_domains,
    (SELECT count(*) FROM ftp_accounts f WHERE f.account_id = @account_id)::integer AS ftp_accounts;

-- name: FirstSiteOf :one
-- Whether a project has a site, and the main domain of the only one; empty if that has none.
SELECT EXISTS (SELECT 1 FROM sites s WHERE s.account_id = @account_id AND s.removed_at IS NULL) AS there, COALESCE((SELECT d.name FROM site_domains d JOIN sites s ON s.id = d.site_id WHERE s.account_id = @account_id AND s.removed_at IS NULL AND d.redirect_to IS NULL
    ORDER BY d.is_primary DESC, d.name LIMIT 1), '')::text AS domain;

-- name: DeleteFtpAccountsOf :exec
DELETE FROM ftp_accounts WHERE account_id = @account_id;

-- name: DeleteKeysSince :exec
DELETE FROM ssh_keys WHERE account_id = @account_id AND created_at >= @since;

-- name: RemoveZonesSince :many
UPDATE zones SET removed_at = @now::timestamptz, updated_at = @now, generation = generation + 1
WHERE account_id = @account_id AND removed_at IS NULL AND created_at >= @since
RETURNING id;

-- name: ServerIsBehind :one
-- Whether a server has still to hear of a project as it is now.
SELECT EXISTS (SELECT 1 FROM node_objects o JOIN nodes n ON n.id = o.node_id
    WHERE o.node_id = @node_id AND o.kind = 'account' AND o.object_id = @account_id AND o.revision > n.acked_revision);

-- name: LeavesProject :one
-- How much of what somebody removed from a project its server has still to remove. Until then,
-- the names are taken.
SELECT (SELECT count(*) FROM databases d WHERE d.account_id = @account_id AND d.removed_at IS NOT NULL AND d.deleted_at IS NULL)
    + (SELECT count(*) FROM database_users u WHERE u.account_id = @account_id AND u.removed_at IS NOT NULL AND u.deleted_at IS NULL)
    + (SELECT count(*) FROM processes p WHERE p.account_id = @account_id AND p.removed_at IS NOT NULL AND p.deleted_at IS NULL)::bigint AS leaves;
