-- SPDX-License-Identifier: AGPL-3.0-only
-- What a site's first page says of how it can be shown small (ADR-0079), as its
-- server read it last.

-- +goose Up

CREATE TABLE site_faces (
    site_id uuid PRIMARY KEY REFERENCES sites ON DELETE CASCADE,
    looked_at timestamptz NOT NULL,
    -- Where the page is; empty if there is none that people can see.
    page text NOT NULL,
    -- A page of another site may show it in a frame, and it says something without scripts.
    framed boolean NOT NULL,
    -- On the site's own domains; empty if it names none.
    image text NOT NULL,
    icon text NOT NULL,
    color text NOT NULL CHECK (color = '' OR color ~ '^#[0-9a-f]{6}$'),
    -- WordPress is in the site's folder.
    wordpress boolean NOT NULL
);

-- +goose Down

DROP TABLE site_faces;
