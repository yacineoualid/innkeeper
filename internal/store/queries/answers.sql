-- SPDX-License-Identifier: AGPL-3.0-only

-- name: ListHelpPages :many
-- Those that somebody may read, each in the language that they want or else in the other one.
SELECT DISTINCT ON (slug) slug, language, subject, title, body, customers_only FROM help_pages
WHERE published_at IS NOT NULL AND (@customer::boolean OR NOT customers_only) AND (brands = '{}' OR @brand_id::uuid = ANY (brands))
ORDER BY slug, language <> @language::text;

-- name: FindHelpPages :many
-- The pages that have some of the words, the best first. The words are looked for as each language writes
-- them.
SELECT p.slug, p.language, p.subject, p.title, p.body, p.customers_only,
    ts_rank(p.words, CASE p.language WHEN 'de' THEN to_tsquery('german', plain_letters(@words::text)) ELSE to_tsquery('english', plain_letters(@words::text)) END)::real AS fits
FROM (SELECT DISTINCT ON (slug) * FROM help_pages h WHERE h.published_at IS NOT NULL AND (@customer::boolean OR NOT h.customers_only) AND (h.brands = '{}' OR @brand_id::uuid = ANY (h.brands))
    ORDER BY h.slug, h.language <> @language::text) p
WHERE p.words @@ CASE p.language WHEN 'de' THEN to_tsquery('german', plain_letters(@words::text)) ELSE to_tsquery('english', plain_letters(@words::text)) END
ORDER BY fits DESC, p.title LIMIT @most::int;

-- name: ReadHelpPage :one
UPDATE help_pages SET read_count = read_count + 1
WHERE id = (SELECT h.id FROM help_pages h WHERE h.slug = @slug AND h.published_at IS NOT NULL AND (@customer::boolean OR NOT h.customers_only) AND (h.brands = '{}' OR @brand_id::uuid = ANY (h.brands)) ORDER BY h.language <> @language::text LIMIT 1)
RETURNING slug, language, subject, title, body, customers_only, changed_at;

-- name: CountHelped :execrows
UPDATE help_pages SET helped = helped + CASE WHEN @it_helped::boolean THEN 1 ELSE 0 END, not_helped = not_helped + CASE WHEN @it_helped::boolean THEN 0 ELSE 1 END
WHERE slug = @slug AND language = @language AND published_at IS NOT NULL AND (@customer::boolean OR NOT customers_only) AND (brands = '{}' OR @brand_id::uuid = ANY (brands));

-- name: ListWrittenPages :many
SELECT id, slug, language, subject, title, body, customers_only, brands, published_at, changed_at, as_brought, read_count, helped, not_helped FROM help_pages ORDER BY subject, slug, language <> 'en', language;

-- name: GetWrittenPage :one
SELECT id, slug, language, subject, title, body, customers_only, brands, published_at, changed_at, as_brought, read_count, helped, not_helped FROM help_pages WHERE id = @id;

-- name: AddHelpPage :one
INSERT INTO help_pages (slug, language, subject, title, body, customers_only, as_brought, changed_at, brands)
VALUES (@slug, @language, @subject, @title, @body, @customers_only, @as_brought, @now, @brands::uuid[]) RETURNING id;

-- name: ChangeHelpPage :one
UPDATE help_pages SET subject = @subject, title = @title, body = @body, customers_only = @customers_only, changed_at = @now,
    as_brought = as_brought AND title = @title AND body = @body
WHERE id = @id RETURNING slug, language, published_at;

-- name: SetBrandsOfPage :exec
-- For whom a page is, in all of its languages.
UPDATE help_pages SET brands = @brands::uuid[] WHERE slug = @slug AND brands <> @brands::uuid[];

-- name: PublishHelpPage :one
UPDATE help_pages SET published_at = sqlc.narg('published_at') WHERE id = @id RETURNING slug, language, title;

-- name: DeleteHelpPage :one
DELETE FROM help_pages WHERE id = @id RETURNING slug, language, title;

-- name: HelpPageThere :one
SELECT EXISTS (SELECT 1 FROM help_pages WHERE slug = @slug)::boolean;

-- name: AddHelpPicture :one
INSERT INTO help_pictures (kind, content, added_at) VALUES (@kind, @content, @now) RETURNING id;

-- name: GetHelpPicture :one
-- One that is on a page that somebody may read. The staff who write the pages see all.
SELECT kind, content FROM help_pictures i
WHERE i.id = @id AND (@writes::boolean OR EXISTS (SELECT 1 FROM help_pages p WHERE p.published_at IS NOT NULL AND (@customer::boolean OR NOT p.customers_only) AND (p.brands = '{}' OR @brand_id::uuid = ANY (p.brands)) AND strpos(p.body, 'picture:' || i.id::text) > 0));

-- name: DeleteUnusedHelpPictures :exec
DELETE FROM help_pictures i WHERE i.added_at < @before AND NOT EXISTS (SELECT 1 FROM help_pages p WHERE strpos(p.body, 'picture:' || i.id::text) > 0);

-- name: AreThereHelpPages :one
-- Whether a stranger finds some.
SELECT EXISTS (SELECT 1 FROM help_pages WHERE published_at IS NOT NULL AND NOT customers_only AND (brands = '{}' OR @brand_id::uuid = ANY (brands)))::boolean;
