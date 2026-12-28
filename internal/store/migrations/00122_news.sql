-- SPDX-License-Identifier: AGPL-3.0-only
-- News of the host's (ADR-0055, decisions 8 to 10).

-- +goose Up
CREATE TABLE news (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    -- Everybody, whoever is signed in, or those with a project on a server.
    readers text NOT NULL CHECK (readers IN ('everybody', 'customers', 'server')),
    node_id uuid REFERENCES nodes ON DELETE CASCADE,
    -- NULL: a draft.
    shown_from timestamptz,
    -- NULL: it stays.
    shown_until timestamptz,
    -- Whether it goes by email to those customers' owners, and when it did.
    email boolean NOT NULL DEFAULT false,
    emailed_at timestamptz,
    emailed_customers integer NOT NULL DEFAULT 0,
    created_at timestamptz NOT NULL,
    changed_at timestamptz NOT NULL,
    CHECK ((readers = 'server') = (node_id IS NOT NULL)),
    CHECK (NOT email OR readers = 'server'),
    CHECK (shown_until > shown_from)
);
CREATE INDEX news_shown ON news (shown_from DESC) WHERE shown_from IS NOT NULL;

CREATE TABLE news_texts (
    news_id uuid NOT NULL REFERENCES news ON DELETE CASCADE,
    language text NOT NULL CHECK (language IN ('en', 'de')),
    title text NOT NULL,
    body text NOT NULL,
    PRIMARY KEY (news_id, language)
);

-- What somebody has marked as read.
CREATE TABLE news_read (
    news_id uuid NOT NULL REFERENCES news ON DELETE CASCADE,
    user_id uuid NOT NULL REFERENCES users ON DELETE CASCADE,
    PRIMARY KEY (news_id, user_id)
);

-- +goose Down
DROP TABLE news_read;
DROP TABLE news_texts;
DROP TABLE news;
