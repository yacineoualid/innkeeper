-- SPDX-License-Identifier: AGPL-3.0-only
-- What is to be read, and to be had, at the address of a brand (ADR-0067, decisions 22 and 23).

-- +goose Up
-- For whom a page or news is: the people of these brands, or all if it is empty. One that was taken
-- away stays in it, so that nobody else reads what was for its people.
ALTER TABLE help_pages ADD COLUMN brands uuid[] NOT NULL DEFAULT '{}';
ALTER TABLE news ADD COLUMN brands uuid[] NOT NULL DEFAULT '{}';
-- Whether the shop is open at a brand's address, too, while it is open. The first one's always is.
ALTER TABLE brands ADD COLUMN shop_open boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE brands DROP COLUMN shop_open;
ALTER TABLE news DROP COLUMN brands;
ALTER TABLE help_pages DROP COLUMN brands;
