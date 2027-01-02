-- SPDX-License-Identifier: AGPL-3.0-only
-- The list of known holes in WordPress (ADR-0089).

-- name: GetKnownHoles :one
-- All but the list itself, which is large.
SELECT asked_at, looked_at, problem, etag, made_at, closes_everywhere FROM known_holes;

-- name: SetClosingHoles :execrows
UPDATE known_holes SET closes_everywhere = @closes_everywhere WHERE closes_everywhere <> @closes_everywhere;

-- name: GetKnownHolesList :one
SELECT made_at, list FROM known_holes;

-- name: SetKnownHolesLooked :exec
-- It has not changed.
UPDATE known_holes SET asked_at = @now::timestamptz, looked_at = @now::timestamptz, problem = '';

-- name: SetKnownHolesFailed :exec
-- No answer that can be used. The list that is there stays.
UPDATE known_holes SET asked_at = @now::timestamptz, problem = @problem;

-- name: SetKnownHoles :execrows
-- A newer list. An older one changes nothing: somebody may bring back one that lacks a hole.
UPDATE known_holes SET asked_at = @now::timestamptz, looked_at = @now::timestamptz, problem = '', etag = @etag, made_at = @made_at::timestamptz, list = @list::bytea
WHERE made_at IS NULL OR made_at <= @made_at::timestamptz;
