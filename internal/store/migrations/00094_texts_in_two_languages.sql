-- SPDX-License-Identifier: AGPL-3.0-only
-- Products and the host's texts in more than one language, and what each text is (ADR-0051).

-- +goose Up
-- The language in which a product is described first: the host's usual one when it was made.
ALTER TABLE products ADD COLUMN language text NOT NULL DEFAULT 'en' CHECK (language ~ '^[a-z]{2}$');
UPDATE products SET language = coalesce((SELECT b.language FROM billing_settings b JOIN sellers s ON s.id = b.seller_id ORDER BY s.created_at, s.id LIMIT 1), 'en');

-- What it is called and says in another one.
CREATE TABLE product_words (
    product_id uuid NOT NULL REFERENCES products ON DELETE CASCADE,
    language text NOT NULL CHECK (language ~ '^[a-z]{2}$'),
    name text NOT NULL,
    description text NOT NULL DEFAULT '',
    PRIMARY KEY (product_id, language)
);

-- What a text is, so that the shop knows where it belongs.
ALTER TABLE terms ADD COLUMN role text NOT NULL DEFAULT 'other'
    CHECK (role IN ('terms', 'privacy', 'withdrawal', 'provider', 'accessibility', 'data', 'other'));
CREATE UNIQUE INDEX terms_role ON terms (role) WHERE retired_at IS NULL AND role <> 'other';

-- The language of a version, and the same in another one. That is published with it, and never
-- changes either.
ALTER TABLE term_versions ADD COLUMN language text NOT NULL DEFAULT 'en' CHECK (language ~ '^[a-z]{2}$');
ALTER TABLE term_versions DISABLE TRIGGER term_versions_no_change;
UPDATE term_versions SET language = coalesce((SELECT b.language FROM billing_settings b JOIN sellers s ON s.id = b.seller_id ORDER BY s.created_at, s.id LIMIT 1), 'en');
ALTER TABLE term_versions ENABLE TRIGGER term_versions_no_change;
CREATE TABLE term_words (
    version_id uuid NOT NULL REFERENCES term_versions ON DELETE CASCADE,
    language text NOT NULL CHECK (language ~ '^[a-z]{2}$'),
    name text NOT NULL,
    body text NOT NULL,
    PRIMARY KEY (version_id, language)
);
-- +goose StatementBegin
CREATE FUNCTION term_words_never_change() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'what somebody agreed to never changes';
END;
$$;
-- +goose StatementEnd
CREATE TRIGGER term_words_no_change BEFORE UPDATE ON term_words
    FOR EACH ROW EXECUTE FUNCTION term_words_never_change();

-- +goose Down
DROP TABLE term_words;
DROP FUNCTION term_words_never_change;
DROP INDEX terms_role;
ALTER TABLE term_versions DROP COLUMN language;
ALTER TABLE terms DROP COLUMN role;
DROP TABLE product_words;
ALTER TABLE products DROP COLUMN language;
