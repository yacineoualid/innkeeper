-- SPDX-License-Identifier: AGPL-3.0-only
-- What each WordPress is made of, and the known holes in it (ADR-0089). It is what somebody saw, and comes again by itself.

-- +goose Up

CREATE TABLE wordpress_sites (
    site_id uuid PRIMARY KEY REFERENCES sites (id) ON DELETE CASCADE,
    -- When its parts were read: at night with the files, or when somebody looked at it.
    read_at timestamptz NOT NULL,
    -- When the list of holes was made with which they were compared; null for never.
    compared_with timestamptz
);

CREATE TABLE wordpress_parts (
    site_id uuid NOT NULL REFERENCES wordpress_sites (site_id) ON DELETE CASCADE,
    kind text NOT NULL CHECK (kind IN ('core', 'plugin', 'theme')),
    -- Its folder; empty for WordPress itself.
    folder text NOT NULL CHECK (octet_length(folder) <= 200),
    title text NOT NULL,
    version text NOT NULL,
    -- A newer version that there is; empty for none that anybody knows of.
    newest text NOT NULL DEFAULT '',
    -- WordPress.org does not have it, or took it away.
    unlisted boolean NOT NULL DEFAULT false,
    gone boolean NOT NULL DEFAULT false,
    -- Whether it is turned on; null if nobody knows.
    active boolean,
    -- How urgent its worst hole is: 0 for none, 1 for better, 2 for soon, 3 for now.
    grade smallint NOT NULL DEFAULT 0 CHECK (grade BETWEEN 0 AND 3),
    -- Its holes, the worst first, and whether the newer version closes them all.
    holes jsonb NOT NULL DEFAULT '[]',
    update_closes boolean NOT NULL DEFAULT false,
    -- Since when it has one.
    open_since timestamptz,
    -- The numbers of those that an email told of, and when one last did.
    told text[] NOT NULL DEFAULT '{}',
    told_at timestamptz,
    PRIMARY KEY (site_id, kind, folder)
);
CREATE INDEX wordpress_parts_holes ON wordpress_parts (grade, site_id) WHERE grade > 0;
CREATE INDEX wordpress_parts_folder ON wordpress_parts (kind, folder);

-- +goose Down

DROP TABLE wordpress_parts;
DROP TABLE wordpress_sites;
