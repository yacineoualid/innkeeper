-- SPDX-License-Identifier: AGPL-3.0-only
-- The bucket at another provider in which the status page is, too (ADR-0055, decisions 16 to 20).

-- +goose Up
CREATE TABLE status_place (
    only_one boolean PRIMARY KEY DEFAULT true CHECK (only_one),
    id uuid NOT NULL UNIQUE,
    endpoint text NOT NULL,
    -- Empty: the storage names it.
    region text NOT NULL,
    bucket text NOT NULL,
    access_key_id text NOT NULL,
    -- The secret access key, sealed with the key-encryption key.
    secret_sealed bytea NOT NULL,
    -- Where visitors find what is in it, with a slash at its end.
    address text NOT NULL,
    connected_at timestamptz NOT NULL,
    -- What the page is called that is there, and since when. Empty: none is.
    version text NOT NULL,
    page_at timestamptz NOT NULL,
    -- When a stranger last read there that all is up to date.
    right_at timestamptz NOT NULL,
    -- What is wrong, and since when.
    problem text NOT NULL DEFAULT '',
    problem_since timestamptz,
    -- It has been wrong for so long that the staff heard of it, and that links lead to the page on the
    -- server.
    left_out boolean NOT NULL DEFAULT false,
    CHECK ((problem = '') = (problem_since IS NULL)),
    CHECK (NOT left_out OR problem <> '')
);

-- +goose Down
DROP TABLE status_place;
