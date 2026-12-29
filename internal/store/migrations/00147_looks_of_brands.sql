-- SPDX-License-Identifier: AGPL-3.0-only
-- How a brand looks (ADR-0067, decisions 13 to 17).

-- +goose Up
ALTER TABLE brands
    -- The colour from which all others are made, such as #1A5FB4. Empty for our own.
    ADD COLUMN color text NOT NULL DEFAULT '' CHECK (color = '' OR color ~ '^#[0-9A-F]{6}$'),
    -- Whether a line at the foot of its pages says what runs them.
    ADD COLUMN says_innkeeper boolean NOT NULL DEFAULT true;

-- Whoever gave a colour in the wizard sees it now.
UPDATE brands SET color = upper(i.answers -> 'business' ->> 'brandColor') FROM installation i
WHERE brands.host IS NULL AND upper(i.answers -> 'business' ->> 'brandColor') ~ '^#[0-9A-F]{6}$';

-- Pictures as Innkeeper has written them anew, in PNG. A new one has another ID, which is in its
-- address: browsers keep it for as long as they like.
CREATE TABLE brand_pictures (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    brand_id uuid NOT NULL REFERENCES brands ON DELETE CASCADE,
    kind text NOT NULL CHECK (kind IN ('logo', 'logo_dark', 'icon')),
    content bytea NOT NULL,
    width integer NOT NULL,
    height integer NOT NULL,
    created_at timestamptz NOT NULL,
    UNIQUE (brand_id, kind)
);

-- +goose Down
DROP TABLE brand_pictures;
ALTER TABLE brands DROP COLUMN says_innkeeper, DROP COLUMN color;
