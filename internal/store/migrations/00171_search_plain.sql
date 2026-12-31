-- SPDX-License-Identifier: AGPL-3.0-only
-- What people type, and what they look for, made alike (ADR-0080): small letters without accents.

-- +goose Up

-- length counts letters, and octet_length bytes: whatever has only plain letters is done at once, and that is nearly
-- everything here.
CREATE FUNCTION search_plain(t text) RETURNS text LANGUAGE sql IMMUTABLE PARALLEL SAFE AS $$
    SELECT CASE WHEN octet_length(t) = length(t) THEN lower(t)
        ELSE lower(regexp_replace(normalize(replace(replace(replace(replace(replace(translate(t, 'øØłŁđĐıİ', 'oOlLdDiI'), 'ß', 'ss'), 'æ', 'ae'), 'Æ', 'Ae'), 'œ', 'oe'), 'Œ', 'Oe'), NFD), '[\u0300-\u036f]', '', 'g')) END
$$;

-- How well what is looked for fits a name: 0 if it is the name, or whole words of it, 1 if its words begin so, 2 if it is
-- somewhere in it, and 3 if something else led there, such as whose it is.
CREATE FUNCTION search_fit(name text, whole text, starts text[], parts text[]) RETURNS integer LANGUAGE sql IMMUTABLE PARALLEL SAFE AS $$
    SELECT CASE WHEN whole = '' THEN 3 WHEN ' ' || name || ' ' LIKE whole THEN 0 WHEN name ~ ALL (starts) THEN 1 WHEN name LIKE ALL (parts) THEN 2 ELSE 3 END
$$;

-- +goose Down

DROP FUNCTION search_fit(text, text, text[], text[]);
DROP FUNCTION search_plain(text);
