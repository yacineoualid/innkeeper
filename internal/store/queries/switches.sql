-- SPDX-License-Identifier: AGPL-3.0-only
-- Accounts of running servers are switched over (ADR-0064).

-- name: WantSwitch :execrows
-- What is wanted for an account. Nothing under way is disturbed, and what waits is replaced.
INSERT INTO switches (move_id, old_server_id, job, wanted_by, wanted_at, not_before, planned_at)
VALUES (@move_id, @old_server_id, @job, @wanted_by, @now, sqlc.narg('not_before'), sqlc.narg('not_before'))
ON CONFLICT (move_id) DO UPDATE SET job = excluded.job, state = 'waiting', problem = '', notes = '{}', wanted_by = excluded.wanted_by, wanted_at = excluded.wanted_at,
    not_before = excluded.not_before, planned_at = excluded.planned_at, cancelled = false, step = '', step_at = NULL, old_server_id = excluded.old_server_id
-- Whoever only wants to read the records does not take a switch at night back.
WHERE switches.state <> 'running' AND (switches.state <> 'waiting' OR switches.job IN ('read', 'ready') OR excluded.job IN ('switch', 'lead', 'back'));

-- name: GetSwitch :one
SELECT * FROM switches WHERE move_id = @move_id;

-- name: LockSwitch :one
SELECT * FROM switches WHERE move_id = @move_id FOR UPDATE;

-- name: ListSwitches :many
-- Without what is large.
SELECT move_id, job, state, step, problem, notes, not_before, here, led, switched_at, paused_at, unpaused_at, back_at, zones_at, ready_at, noticed_at
FROM switches WHERE move_id = ANY (@ids::uuid[]);

-- name: OpenSwitches :many
-- Those under way, and those that wait, in the order of their turns: who wants to go back does
-- not wait for others.
SELECT w.move_id, w.old_server_id, w.job, w.state, w.not_before,
    (o.confirmed_at IS NULL OR o.paused OR COALESCE(o.wait_until > @now::timestamptz, false))::boolean AS server_waits, o.switches_held, o.at_once
FROM switches w JOIN moves m ON m.id = w.move_id JOIN old_servers o ON o.id = w.old_server_id
WHERE w.state IN ('waiting', 'running')
ORDER BY w.state, array_position(ARRAY['back', 'lead', 'read', 'ready', 'switch'], w.job), w.not_before NULLS FIRST, w.wanted_at, m.old_user;

-- name: BeginSwitch :execrows
UPDATE switches SET state = 'running', not_before = NULL, step = @step, step_at = @now, task = gen_random_uuid(), asked_at = NULL,
    known_problems = '{}', renewal = gen_random_uuid(), renewal_asked_at = NULL,
    paused_at = CASE WHEN job = 'switch' THEN NULL ELSE paused_at END, paused_until = CASE WHEN job = 'switch' THEN NULL ELSE paused_until END, unpaused_at = CASE WHEN job = 'switch' THEN NULL ELSE unpaused_at END
WHERE move_id = @move_id AND state = 'waiting';

-- name: SwitchStep :exec
UPDATE switches SET step = @step, step_at = @now, task = gen_random_uuid(), asked_at = NULL, not_before = NULL WHERE move_id = @move_id AND state = 'running';

-- name: AskedSwitchTask :exec
UPDATE switches SET asked_at = @asked_at WHERE move_id = @move_id AND state = 'running';

-- name: SwitchTaskAgain :exec
-- The same once more, a little later.
UPDATE switches SET task = gen_random_uuid(), asked_at = NULL, not_before = @not_before WHERE move_id = @move_id AND state = 'running';

-- name: AskedSwitchRenewal :exec
UPDATE switches SET renewal_asked_at = @asked_at WHERE move_id = @move_id AND state = 'running';

-- name: SwitchPaused :exec
-- The old sites show that they are moving, until then at least.
UPDATE switches SET paused_at = COALESCE(paused_at, @now::timestamptz), paused_until = @until::timestamptz, renewal = gen_random_uuid(), renewal_asked_at = NULL
WHERE move_id = @move_id AND state = 'running';

-- name: SwitchZones :exec
UPDATE switches SET zones = @zones, zones_at = @now WHERE move_id = @move_id AND state = 'running';

-- name: SwitchReady :exec
UPDATE switches SET ready_at = @now::timestamptz, noticed_at = @noticed_at::timestamptz WHERE move_id = @move_id AND state = 'running';

-- name: SwitchChanged :exec
UPDATE switches SET changes = @changes WHERE move_id = @move_id AND state = 'running';

-- name: SwitchKnownProblems :exec
UPDATE switches SET known_problems = @problems::text[] WHERE move_id = @move_id AND state = 'running';

-- name: SwitchNotes :exec
UPDATE switches SET notes = notes || @notes::text[] WHERE move_id = @move_id AND state = 'running';

-- name: SwitchHere :exec
-- The project was opened to visitors.
UPDATE switches SET here = true, switched_at = @now, back_at = NULL, domains_at = NULL, letter_at = NULL, letter_again_at = NULL WHERE move_id = @move_id AND state = 'running';

-- name: SwitchLed :exec
UPDATE switches SET led = @led, unpaused_at = COALESCE(unpaused_at, sqlc.narg('unpaused_at')::timestamptz) WHERE move_id = @move_id AND state = 'running';

-- name: SwitchBack :exec
UPDATE switches SET here = false, back_at = @now WHERE move_id = @move_id AND state = 'running';

-- name: SwitchFreed :exec
UPDATE switches SET led = NULL WHERE move_id = @move_id AND state = 'running';

-- name: SwitchRecordsBack :exec
UPDATE switches SET changes = NULL, ready_at = NULL, noticed_at = NULL, zones = NULL, zones_at = NULL WHERE move_id = @move_id AND state = 'running';

-- name: FailSwitch :exec
-- It ends without what was wanted, once the old sites go on.
UPDATE switches SET step = @step, step_at = @now, task = gen_random_uuid(), asked_at = NULL, not_before = NULL, problem = @problem WHERE move_id = @move_id AND state = 'running';

-- name: EndSwitch :exec
UPDATE switches SET state = @state, step = '', step_at = NULL, not_before = NULL, asked_at = NULL, problem = @problem WHERE move_id = @move_id AND state = 'running';

-- name: CancelSwitches :many
-- What waits is taken back. One that is under way is told, and ends by itself.
UPDATE switches SET cancelled = true, state = CASE WHEN state = 'waiting' THEN 'done' ELSE state END, not_before = CASE WHEN state = 'waiting' THEN NULL ELSE not_before END
WHERE move_id = ANY (@ids::uuid[]) AND job IN ('switch', 'ready') AND (state = 'waiting' OR state = 'running' AND NOT here AND NOT cancelled)
RETURNING move_id;

-- name: SwitchOfMoveRuns :one
SELECT EXISTS (SELECT 1 FROM switches WHERE move_id = @move_id AND state = 'running');

-- name: DropWaitingSwitch :exec
UPDATE switches SET state = 'done', cancelled = true, not_before = NULL WHERE move_id = @move_id AND state = 'waiting';

-- name: SwitchesOfServerRun :one
SELECT EXISTS (SELECT 1 FROM switches WHERE old_server_id = @old_server_id AND state = 'running');

-- name: SwitchWorked :exec
UPDATE old_servers SET switches_failed = 0 WHERE id = @id;

-- name: SwitchDidNotWork :one
-- After three in a row, the rest waits for a person.
UPDATE old_servers SET switches_failed = switches_failed + 1, switches_held = switches_held OR switches_failed >= 2 WHERE id = @id RETURNING switches_held;

-- name: GoOnWithSwitches :execrows
UPDATE old_servers SET switches_failed = 0, switches_held = false WHERE id = @id AND switches_held;

-- name: FetchNow :execrows
-- The account is packed at once, whatever else waits in the queue of its server.
UPDATE moves SET state = 'looking', again = true, by_itself = true, attempt = gen_random_uuid(), asked_at = NULL, at = '', bytes_read = 0, bytes = 0, problem = '', turn_at = @now::timestamptz
WHERE id = @id AND (state = 'moved' OR state = 'waiting' AND again);

-- name: MoveSwitched :exec
-- What is needed to fetch its mail once more, or to go back, stays.
UPDATE moves SET state = 'live', live_at = @now, again = false, by_itself = false WHERE id = @id;

-- name: MoveBack :exec
UPDATE moves SET state = 'moved', live_at = NULL, again = false, by_itself = false WHERE id = @id;

-- name: ProjectToCome :one
-- How much of a project its server has not heard of yet, or looked at last while data was
-- still to come ("Restoring", internal/agent/held.go).
SELECT (SELECT count(*) FROM sites s LEFT JOIN node_objects o ON o.node_id = a.node_id AND o.kind = 'site' AND o.object_id = s.id AND NOT o.deleted
        WHERE s.account_id = a.id AND s.removed_at IS NULL AND COALESCE(o.observed_generation < s.generation OR o.reason = 'Restoring' OR o.reason = 'Suspended' AND a.suspended_at IS NULL, true))
    + (SELECT count(*) FROM mail_domains d LEFT JOIN node_objects o ON o.node_id = a.node_id AND o.kind = 'mail_domain' AND o.object_id = d.id AND NOT o.deleted
        WHERE d.account_id = a.id AND d.removed_at IS NULL AND COALESCE(o.observed_generation < d.generation, true))
    + (SELECT count(*) FROM node_objects o WHERE o.node_id = a.node_id AND o.kind = 'account' AND o.object_id = a.id AND NOT o.deleted AND COALESCE(o.observed_generation, 0) < a.generation) AS to_come
FROM hosting_accounts a WHERE a.id = @id;

-- name: LedSites :many
SELECT id, name, led_at FROM sites WHERE account_id = @account_id AND removed_at IS NULL ORDER BY name;

-- name: LedProjects :many
-- The projects to which an old server leads on.
SELECT a.id FROM hosting_accounts a JOIN moves m ON m.account_id = a.id WHERE m.old_server_id = @old_server_id AND a.led_from <> '{}' ORDER BY a.id;

-- name: MailDomainsLed :many
-- A project's domains with mail, and where their MX records led when somebody looked last.
SELECT name, found_servers, led FROM mail_domains WHERE account_id = @account_id AND removed_at IS NULL ORDER BY name;

-- name: MailDomainKeys :many
SELECT name, selector, public_key FROM mail_domains WHERE account_id = @account_id AND removed_at IS NULL ORDER BY name;

-- name: SwitchesToLookAt :many
-- Accounts whose domains are to be looked at: those whose records were read since, and those that
-- were switched over, often at first and later twice a day.
SELECT w.move_id FROM switches w JOIN moves m ON m.id = w.move_id
WHERE m.account_id IS NOT NULL AND w.zones_at IS NOT NULL AND (w.domains_at IS NULL OR w.domains_at < w.zones_at
    OR w.here AND w.domains_at < (CASE WHEN w.switched_at > @lately::timestamptz THEN @often::timestamptz ELSE @seldom::timestamptz END))
ORDER BY w.domains_at NULLS FIRST, w.move_id LIMIT @most;

-- name: SwitchDomains :exec
UPDATE switches SET domains = @domains, domains_at = @now::timestamptz, letter_for = @letter_for WHERE move_id = @move_id;

-- name: LookAgainAtDomains :many
UPDATE switches SET domains_at = NULL WHERE move_id = ANY (@ids::uuid[]) AND zones_at IS NOT NULL RETURNING move_id;

-- name: ZonesHere :many
-- Those of these domains whose zone is here, in the project.
SELECT name FROM zones WHERE account_id = @account_id AND name = ANY (@names::text[]) AND removed_at IS NULL;

-- name: SwitchLetterSent :exec
UPDATE switches SET letter_at = @now::timestamptz WHERE move_id = @move_id;

-- name: SecondSwitchLetterSent :exec
UPDATE switches SET letter_again_at = @now::timestamptz WHERE move_id = @move_id;

-- name: SecondSwitchLetters :many
-- Accounts whose customers got a letter some time ago, and that were looked at since.
SELECT move_id FROM switches WHERE here AND letter_at < @before::timestamptz AND letter_again_at IS NULL AND domains_at > letter_at ORDER BY letter_at LIMIT 20;

-- name: BatchOfSwitch :many
-- All that somebody wanted at once, for the time that they chose.
SELECT w.move_id, w.state, w.problem, w.cancelled, w.job, w.here, m.account_name FROM switches w JOIN moves m ON m.id = w.move_id
WHERE w.wanted_by = @wanted_by AND w.wanted_at = @wanted_at AND w.planned_at IS NOT NULL AND w.job = 'switch' ORDER BY m.account_name;

-- name: WhoNeedsOldServer :one
-- Who still needs an old server: accounts that are not live here, and projects that it leads
-- visitors to.
SELECT count(*) FILTER (WHERE m.state <> 'live') AS not_live, count(*) FILTER (WHERE a.led_from <> '{}') AS led
FROM moves m LEFT JOIN hosting_accounts a ON a.id = m.account_id AND a.removed_at IS NULL
WHERE m.old_server_id = @old_server_id AND m.state <> 'given_up';

-- name: LastLedVisitor :one
-- When the last visitor came by way of an old server.
SELECT s.led_at FROM sites s JOIN moves m ON m.account_id = s.account_id
WHERE m.old_server_id = @old_server_id AND m.state <> 'given_up' AND s.removed_at IS NULL AND s.led_at IS NOT NULL ORDER BY s.led_at DESC LIMIT 1;

-- name: DomainsOfOldServer :many
SELECT w.move_id, w.domains, w.letter_for, w.letter_at FROM switches w WHERE w.old_server_id = @old_server_id AND w.here AND w.domains IS NOT NULL;

-- name: OrganizationName :one
SELECT name FROM organizations WHERE id = @id;
