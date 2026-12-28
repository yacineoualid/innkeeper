-- SPDX-License-Identifier: AGPL-3.0-only
-- Help pages of the host's (ADR-0055, decisions 1 to 7).

-- +goose Up
-- Letters without their marks: how PostgreSQL finds words in a text depends on the database's locale, and
-- in some it cuts them at each "ä". What somebody looks for is made plain in the same way.
-- +goose StatementBegin
CREATE FUNCTION plain_letters(words text) RETURNS text LANGUAGE sql IMMUTABLE STRICT PARALLEL SAFE AS $$
    SELECT replace(translate(words, 'ÀÁÂÃÄÅÇÈÉÊËÌÍÎÏÑÒÓÔÕÖØÙÚÛÜÝàáâãäåçèéêëìíîïñòóôõöøùúûüýÿ',
        'AAAAAACEEEEIIIINOOOOOOUUUUYaaaaaaceeeeiiiinoooooouuuuyy'), 'ß', 'ss')
$$;
-- +goose StatementEnd

CREATE TABLE help_pages (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    -- Its name in addresses, the same in all languages.
    slug text NOT NULL CHECK (slug ~ '^[a-z0-9]+(-[a-z0-9]+)*$'),
    language text NOT NULL CHECK (language IN ('en', 'de')),
    subject text NOT NULL CHECK (subject IN ('sites', 'email', 'domains', 'data', 'bills', 'account', 'other')),
    title text NOT NULL,
    body text NOT NULL,
    customers_only boolean NOT NULL DEFAULT false,
    -- NULL: a draft.
    published_at timestamptz,
    changed_at timestamptz NOT NULL,
    -- Whether it is as Innkeeper brought it.
    as_brought boolean NOT NULL DEFAULT false,
    read_count bigint NOT NULL DEFAULT 0,
    helped integer NOT NULL DEFAULT 0,
    not_helped integer NOT NULL DEFAULT 0,
    -- What the search looks at.
    words tsvector NOT NULL GENERATED ALWAYS AS (
        CASE language
            WHEN 'de' THEN setweight(to_tsvector('german', plain_letters(title)), 'A') || setweight(to_tsvector('german', plain_letters(body)), 'C')
            ELSE setweight(to_tsvector('english', plain_letters(title)), 'A') || setweight(to_tsvector('english', plain_letters(body)), 'C')
        END) STORED,
    UNIQUE (slug, language)
);
CREATE INDEX help_pages_words ON help_pages USING gin (words);

-- Drawn anew. A page has one by its ID in the text.
CREATE TABLE help_pictures (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    kind text NOT NULL CHECK (kind IN ('image/png', 'image/jpeg')),
    content bytea NOT NULL,
    added_at timestamptz NOT NULL
);

-- +goose Down
DROP TABLE help_pictures;
DROP TABLE help_pages;
DROP FUNCTION plain_letters;
