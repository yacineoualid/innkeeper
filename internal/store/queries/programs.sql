-- SPDX-License-Identifier: AGPL-3.0-only
-- Programs of others, and their keys (ADR-0057).

-- name: GetProgramByKey :one
-- Who has a key that is good. A project that is somebody else's by now is none of a program's. That of a reseller is
-- good as long as they are one.
SELECT k.id AS key_id, k.used_at, k.used_from, u.id, u.name, p.customer_id, p.project_id, p.of_reseller, p.may, p.only_from,
    coalesce((SELECT s.id FROM sellers s WHERE p.of_reseller AND s.reseller_id = p.customer_id), '00000000-0000-0000-0000-000000000000')::uuid AS firm_id
FROM program_keys k
JOIN programs p ON p.id = k.program_id
JOIN users u ON u.id = p.id
WHERE k.hash = @hash AND k.ended_at IS NULL AND (k.ends_at IS NULL OR k.ends_at > @now::timestamptz)
    AND p.stopped_at IS NULL AND u.disabled_at IS NULL
    AND (p.customer_id IS NULL OR (SELECT s.customers FROM program_settings s))
    AND (NOT p.of_reseller OR EXISTS (SELECT 1 FROM resellers r WHERE r.organization_id = p.customer_id));

-- name: TouchProgramKey :exec
UPDATE program_keys SET used_at = @now::timestamptz, used_from = sqlc.narg('used_from') WHERE id = @id;

-- name: InsertProgramUser :one
INSERT INTO users (id, email, name, webauthn_handle, created_at, program)
VALUES (@id, @email, @name, @webauthn_handle, @now, true) RETURNING id;

-- name: InsertProgram :one
INSERT INTO programs (id, customer_id, project_id, of_reseller, may, only_from, made_by, created_at)
VALUES (@id, sqlc.narg('customer_id'), sqlc.narg('project_id'), @of_reseller, @may, @only_from, @made_by, @now) RETURNING *;

-- name: InsertProgramKey :one
INSERT INTO program_keys (program_id, hash, ending, made_by, created_at, ends_at)
VALUES (@program_id, @hash, @ending, @made_by, @now, sqlc.narg('ends_at')) RETURNING *;

-- name: ListPrograms :many
-- Those of a customer, of a reseller for what they look after, or of the host, or one. Whoever made a key that is good may have kept it: they
-- have left if they are no longer an owner there, or on the staff.
SELECT sqlc.embed(p), u.name, coalesce(m.name, '')::text AS maker,
    coalesce(a.name, '')::text AS project_name,
    (p.project_id IS NOT NULL AND (a.removed_at IS NOT NULL OR a.customer_id IS DISTINCT FROM p.customer_id))::boolean AS project_gone,
    (EXISTS (SELECT 1 FROM program_keys k WHERE k.program_id = p.id AND k.ended_at IS NULL AND (k.ends_at IS NULL OR k.ends_at > @now::timestamptz)
        AND NOT EXISTS (SELECT 1 FROM memberships ms JOIN organizations o ON o.id = ms.organization_id
            WHERE ms.user_id = k.made_by AND (o.kind = 'host' OR o.id = p.customer_id AND ms.role = 'owner'))))::boolean AS maker_left
FROM programs p
JOIN users u ON u.id = p.id AND u.disabled_at IS NULL
LEFT JOIN users m ON m.id = p.made_by
LEFT JOIN hosting_accounts a ON a.id = p.project_id
WHERE CASE WHEN sqlc.narg('id')::uuid IS NOT NULL THEN p.id = sqlc.narg('id') ELSE p.customer_id IS NOT DISTINCT FROM sqlc.narg('customer_id')::uuid AND p.of_reseller = @of_reseller END
ORDER BY lower(u.name), p.id;

-- name: LockProgram :one
SELECT sqlc.embed(p), u.name FROM programs p JOIN users u ON u.id = p.id
WHERE p.id = @id AND u.disabled_at IS NULL FOR UPDATE OF p;

-- name: ProgramScope :one
SELECT p.customer_id, p.of_reseller FROM programs p JOIN users u ON u.id = p.id WHERE p.id = @id AND u.disabled_at IS NULL;

-- name: ProgramKeys :many
-- The keys of programs that are good.
SELECT * FROM program_keys WHERE program_id = ANY (@programs::uuid[]) AND ended_at IS NULL AND (ends_at IS NULL OR ends_at > @now::timestamptz)
ORDER BY created_at, id;

-- name: CountPrograms :one
SELECT count(*) FROM programs p JOIN users u ON u.id = p.id WHERE p.customer_id IS NOT DISTINCT FROM sqlc.narg('customer_id')::uuid AND p.of_reseller = @of_reseller AND u.disabled_at IS NULL;

-- name: ProgramNameTaken :one
SELECT EXISTS (SELECT 1 FROM programs p JOIN users u ON u.id = p.id
    WHERE p.customer_id IS NOT DISTINCT FROM sqlc.narg('customer_id')::uuid AND lower(u.name) = lower(@name) AND u.disabled_at IS NULL AND p.id <> @but);

-- name: ChangeProgram :exec
WITH named AS (UPDATE users SET name = @name WHERE users.id = @id)
UPDATE programs SET may = @may, only_from = @only_from WHERE programs.id = @id;

-- name: EndProgramKey :execrows
UPDATE program_keys SET ended_at = @now::timestamptz WHERE id = @id AND program_id = @program_id AND ended_at IS NULL;

-- name: EndProgramKeys :exec
UPDATE program_keys SET ended_at = @now::timestamptz WHERE program_id = @program_id AND ended_at IS NULL;

-- name: SetProgramStopped :exec
UPDATE programs SET stopped_at = sqlc.narg('stopped_at'), stopped_by_host = @by_host, stopped_by_reseller = @by_reseller WHERE id = @id;

-- name: RemoveProgram :exec
UPDATE users SET disabled_at = @now::timestamptz WHERE id = @id AND program;

-- name: ProgramsOfReseller :many
-- Those that are for what a reseller looks after.
SELECT p.id, u.name FROM programs p JOIN users u ON u.id = p.id WHERE p.customer_id = @reseller_id::uuid AND p.of_reseller AND u.disabled_at IS NULL ORDER BY u.name;

-- name: CustomersHavePrograms :one
SELECT customers FROM program_settings;

-- name: SetCustomersPrograms :exec
UPDATE program_settings SET customers = @customers;

-- name: ProjectsForPrograms :many
-- The projects that a program of a customer's, or of the host's, can be for.
SELECT id, name FROM hosting_accounts WHERE customer_id IS NOT DISTINCT FROM sqlc.narg('customer_id')::uuid AND removed_at IS NULL ORDER BY name;

-- name: KeysThatEnd :many
-- Keys that end soon, of which nobody was told for so few days yet.
SELECT sqlc.embed(k), p.customer_id, p.of_reseller, u.name FROM program_keys k
JOIN programs p ON p.id = k.program_id JOIN users u ON u.id = p.id
WHERE k.ended_at IS NULL AND k.ends_at > @now::timestamptz AND k.ends_at <= @before::timestamptz AND u.disabled_at IS NULL
    AND (k.told_days IS NULL OR k.told_days > @days::integer)
ORDER BY k.ends_at, k.id FOR UPDATE OF k SKIP LOCKED LIMIT 100;

-- name: SetKeyTold :exec
UPDATE program_keys SET told_days = @days::integer WHERE id = @id;

-- name: BeginProgramAnswer :execrows
-- One that is older than a day makes room.
INSERT INTO program_answers (program_id, key, request, at) VALUES (@program_id, @key, @request, @now)
ON CONFLICT (program_id, key) DO UPDATE SET request = excluded.request, at = excluded.at, status = NULL, answer = NULL
WHERE program_answers.at <= @too_old;

-- name: GetProgramAnswer :one
SELECT * FROM program_answers WHERE program_id = @program_id AND key = @key;

-- name: EndProgramAnswer :exec
UPDATE program_answers SET status = @status::integer, answer = @answer WHERE program_id = @program_id AND key = @key AND status IS NULL;

-- name: ForgetProgramAnswer :exec
DELETE FROM program_answers WHERE program_id = @program_id AND key = @key AND status IS NULL;

-- name: ForgetOldProgramAnswers :exec
DELETE FROM program_answers WHERE at <= @too_old;
