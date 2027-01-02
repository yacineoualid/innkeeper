-- SPDX-License-Identifier: AGPL-3.0-only

-- name: GetStatusSettings :one
SELECT * FROM status_settings;

-- name: LockStatusSettings :one
SELECT * FROM status_settings FOR UPDATE;

-- name: SetStatusSettings :exec
UPDATE status_settings SET shown = @shown, by_itself = @by_itself;

-- name: SetStatusLooked :exec
UPDATE status_settings SET looked_at = @now::timestamptz;

-- name: SetStatusName :exec
INSERT INTO status_servers (node_id, name) VALUES (@node_id, @name) ON CONFLICT (node_id) DO UPDATE SET name = excluded.name;

-- name: ListStatusServers :many
-- The servers in the order in which they joined, with what ran on them at last, and how many customers
-- have a project there.
SELECT n.id, n.name AS host_name, n.roles, n.enrolled_at, coalesce(s.name, '')::text AS name, coalesce(l.services, '[]')::jsonb AS services,
    (SELECT count(DISTINCT a.customer_id) FROM hosting_accounts a WHERE a.node_id = n.id AND a.removed_at IS NULL)::int AS customers
FROM nodes n
LEFT JOIN status_servers s ON s.node_id = n.id
LEFT JOIN LATERAL (SELECT x.services FROM server_samples x WHERE x.node_id = n.id ORDER BY x.at DESC LIMIT 1) l ON true
WHERE n.removed_at IS NULL ORDER BY n.enrolled_at, n.id;

-- name: ListStatusEntries :many
-- What goes on, what comes, and what ended since some time, the newest first.
SELECT * FROM status_entries WHERE ends_at IS NULL OR ends_at >= @since::timestamptz ORDER BY began_at DESC, id;

-- name: ListStatusWords :many
SELECT w.* FROM status_words w JOIN status_entries e ON e.id = w.entry_id WHERE e.ends_at IS NULL OR e.ends_at >= @since::timestamptz ORDER BY w.at, w.id;

-- name: LockStatusEntry :one
SELECT * FROM status_entries WHERE id = @id FOR UPDATE;

-- name: AddStatusEntry :one
INSERT INTO status_entries (work, node_id, parts, state, began_at, ends_at, found, alert_id, shown, email, created_at)
VALUES (@work, @node_id, @parts, @state, @began_at, @ends_at, @found, @alert_id, @shown, @email, @now) RETURNING id;

-- name: ChangeStatusEntry :exec
UPDATE status_entries SET node_id = @node_id, parts = @parts, state = @state, began_at = @began_at, ends_at = @ends_at, email = @email WHERE id = @id;

-- name: SendWorkAgain :exec
UPDATE status_entries SET emailed_at = NULL, again = true WHERE id = @id;

-- name: EndStatusEntry :exec
UPDATE status_entries SET ends_at = greatest(@at::timestamptz, began_at) WHERE id = @id;

-- name: JudgeStatusEntry :exec
UPDATE status_entries SET shown = @shown, false_alarm = @false_alarm WHERE id = @id;

-- name: DeleteStatusEntry :exec
DELETE FROM status_entries WHERE id = @id;

-- name: DeleteOldStatusEntries :exec
DELETE FROM status_entries WHERE ends_at < @before::timestamptz;

-- name: AddStatusWords :exec
INSERT INTO status_words (entry_id, at, english, german) VALUES (@entry_id, @at, @english, @german);

-- name: FirstStatusWords :one
SELECT * FROM status_words WHERE entry_id = @entry_id ORDER BY at, id LIMIT 1;

-- name: ChangeStatusWords :exec
UPDATE status_words SET english = @english, german = @german WHERE id = @id;

-- name: AlertsForStatus :many
-- What is wrong with servers and their services, and what was, with the entry that is about it.
SELECT a.id, a.kind, a.subject, a.node_id, a.began_at, a.ended_at, e.id AS entry_id, e.ends_at AS entry_ends_at
FROM alerts a LEFT JOIN status_entries e ON e.alert_id = a.id
WHERE a.kind IN ('server', 'service') AND (a.ended_at IS NULL OR e.id IS NOT NULL AND e.ends_at IS NULL)
ORDER BY a.began_at, a.id;

-- name: NextWorkToTell :one
-- Work whose customers have to get a letter: a week before at the earliest, and not once it is over.
SELECT * FROM status_entries
WHERE work AND email AND emailed_at IS NULL AND began_at <= @until::timestamptz AND ends_at > @now::timestamptz
ORDER BY began_at LIMIT 1 FOR UPDATE SKIP LOCKED;

-- name: SetWorkTold :exec
UPDATE status_entries SET emailed_at = @now::timestamptz, emailed_customers = @customers WHERE id = @id;

-- name: ServersOfPerson :many
-- The servers on which somebody has a project, or works on one.
SELECT DISTINCT a.node_id FROM hosting_accounts a
WHERE a.removed_at IS NULL AND (EXISTS (SELECT 1 FROM memberships m WHERE m.organization_id = a.customer_id AND m.user_id = @user_id)
    OR EXISTS (SELECT 1 FROM project_members p WHERE p.account_id = a.id AND p.user_id = @user_id));

-- name: GetStatusPlace :one
SELECT * FROM status_place;

-- name: PutStatusPlace :exec
-- Connects the bucket, or gives it another key.
INSERT INTO status_place (id, endpoint, region, bucket, access_key_id, secret_sealed, address, connected_at, version, page_at, right_at)
VALUES (@id, @endpoint, @region, @bucket, @access_key_id, @secret_sealed, @address, @now, @version, @now, @now)
ON CONFLICT (only_one) DO UPDATE SET id = excluded.id, region = excluded.region, access_key_id = excluded.access_key_id, secret_sealed = excluded.secret_sealed,
    address = excluded.address, version = excluded.version, page_at = excluded.page_at, right_at = excluded.right_at, problem = '', problem_since = NULL, left_out = false;

-- name: StatusPlaceIsRight :one
-- The page is there as it is to be, or is gone if the version is empty. It returns whether links lead there
-- again. The ID is another one if somebody gave it another key meanwhile.
WITH was AS (SELECT p.id, p.left_out FROM status_place p WHERE p.id = @id FOR UPDATE)
UPDATE status_place SET version = @version, page_at = @page_at, right_at = @now, problem = '', problem_since = NULL, left_out = false
FROM was WHERE status_place.id = was.id RETURNING was.left_out;

-- name: StatusPlaceIsWrong :one
-- Says since when something is wrong there. All of the page is written anew then.
UPDATE status_place SET problem = @problem, problem_since = coalesce(problem_since, @now::timestamptz), version = @version, page_at = 'epoch' WHERE id = @id
RETURNING problem_since, left_out;

-- name: LeaveStatusPlaceOut :exec
UPDATE status_place SET left_out = true WHERE id = @id;

-- name: ForgetStatusPlace :exec
DELETE FROM status_place;

-- name: BucketHasBackups :one
SELECT EXISTS (SELECT 1 FROM backup_places WHERE kind = 's3' AND lower(endpoint) = lower(@endpoint::text) AND bucket = @bucket);

-- name: BucketHasStatusPage :one
SELECT EXISTS (SELECT 1 FROM status_place WHERE lower(endpoint) = lower(@endpoint::text) AND bucket = @bucket);
