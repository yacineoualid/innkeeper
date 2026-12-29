-- SPDX-License-Identifier: AGPL-3.0-only

-- name: ListNews :many
-- What is shown now to somebody, in the language that they want or else in the other one. Nobody is a
-- customer without an account. The staff read all of it, and have none that is new.
SELECT n.id, n.readers, n.shown_from::timestamptz AS shown_from, n.changed_at, t.language, t.title, t.body,
    (NOT @staff::boolean AND coalesce(n.shown_from >= u.created_at, false) AND NOT EXISTS (SELECT 1 FROM news_read r WHERE r.news_id = n.id AND r.user_id = u.id))::boolean AS unread
FROM news n
JOIN LATERAL (SELECT x.language, x.title, x.body FROM news_texts x WHERE x.news_id = n.id ORDER BY x.language <> @language::text LIMIT 1) t ON true
LEFT JOIN users u ON u.id = @user_id::uuid
WHERE n.shown_from <= @now::timestamptz AND (n.shown_until IS NULL OR n.shown_until > @now::timestamptz)
    AND (@staff::boolean OR (n.brands = '{}' OR @brand_id::uuid = ANY (n.brands)))
    AND (n.readers = 'everybody' OR @staff::boolean OR n.readers = 'customers' AND u.id IS NOT NULL
        OR n.readers = 'server' AND EXISTS (SELECT 1 FROM hosting_accounts a WHERE a.node_id = n.node_id AND a.removed_at IS NULL
            AND (EXISTS (SELECT 1 FROM memberships m WHERE m.organization_id = a.customer_id AND m.user_id = u.id)
                OR EXISTS (SELECT 1 FROM project_members p WHERE p.account_id = a.id AND p.user_id = u.id))))
ORDER BY n.shown_from DESC, n.id LIMIT @most::int;

-- name: IsThereNews :one
-- Whether a stranger finds some.
SELECT EXISTS (SELECT 1 FROM news WHERE readers = 'everybody' AND shown_from <= @now::timestamptz AND (shown_until IS NULL OR shown_until > @now::timestamptz) AND (brands = '{}' OR @brand_id::uuid = ANY (brands)))::boolean;

-- name: MarkNewsRead :exec
INSERT INTO news_read (news_id, user_id) SELECT n.id, @user_id::uuid FROM news n WHERE n.id = @id ON CONFLICT DO NOTHING;

-- name: ListWrittenNews :many
SELECT * FROM news ORDER BY shown_from DESC NULLS FIRST, created_at DESC;

-- name: ListNewsTexts :many
SELECT * FROM news_texts ORDER BY news_id, language <> 'en', language;

-- name: ListNewsServers :many
-- The servers, with how many customers have a project there.
SELECT n.id, n.name, (SELECT count(DISTINCT a.customer_id) FROM hosting_accounts a WHERE a.node_id = n.id AND a.removed_at IS NULL)::int AS customers
FROM nodes n WHERE n.removed_at IS NULL ORDER BY n.name;

-- name: TextsOfNews :many
SELECT * FROM news_texts WHERE news_id = @news_id ORDER BY language <> 'en', language;

-- name: TitleOfNews :one
SELECT title FROM news_texts WHERE news_id = @news_id ORDER BY language <> 'en', language LIMIT 1;

-- name: LockNews :one
SELECT * FROM news WHERE id = @id FOR UPDATE;

-- name: AddNews :one
INSERT INTO news (readers, node_id, shown_from, shown_until, email, created_at, changed_at, brands)
VALUES (@readers, @node_id, @shown_from, @shown_until, @email, @now::timestamptz, @now::timestamptz, @brands::uuid[]) RETURNING id;

-- name: ChangeNews :exec
UPDATE news SET readers = @readers, node_id = @node_id, shown_from = @shown_from, shown_until = @shown_until, email = @email, changed_at = @now, brands = @brands::uuid[]
WHERE id = @id;

-- name: SetNewsText :exec
INSERT INTO news_texts (news_id, language, title, body) VALUES (@news_id, @language, @title, @body)
ON CONFLICT (news_id, language) DO UPDATE SET title = excluded.title, body = excluded.body;

-- name: DeleteOtherNewsTexts :exec
DELETE FROM news_texts WHERE news_id = @news_id AND language <> ALL (@languages::text[]);

-- name: DeleteNews :exec
DELETE FROM news WHERE id = @id;

-- name: NextNewsToEmail :one
-- News that is shown and has to go out by email. If nobody could send it for a day, it is not news.
SELECT n.id, n.node_id::uuid AS node_id, n.brands FROM news n
WHERE n.email AND n.emailed_at IS NULL AND n.shown_from <= @now::timestamptz AND n.shown_from > @not_before::timestamptz AND (n.shown_until IS NULL OR n.shown_until > @now::timestamptz)
ORDER BY n.shown_from LIMIT 1 FOR UPDATE SKIP LOCKED;

-- name: SetNewsEmailed :exec
UPDATE news SET emailed_at = @now::timestamptz, emailed_customers = @customers WHERE id = @id;

-- name: CustomersOnServers :many
-- Those who have a project on one of some servers, and belong to one of some brands, or to any if there
-- are none.
SELECT DISTINCT a.customer_id::uuid AS id FROM hosting_accounts a JOIN organizations o ON o.id = a.customer_id
WHERE a.node_id = ANY (@node_ids::uuid[]) AND a.removed_at IS NULL AND (@brand_ids::uuid[] = '{}' OR o.brand_id = ANY (@brand_ids::uuid[])) ORDER BY 1;
