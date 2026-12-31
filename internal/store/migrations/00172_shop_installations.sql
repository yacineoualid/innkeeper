-- SPDX-License-Identifier: AGPL-3.0-only

-- A WordPress that begins as a shop, with WooCommerce in it (ADR-0081).

-- +goose Up

ALTER TABLE app_installations ADD COLUMN shop boolean NOT NULL DEFAULT false;

-- +goose Down

ALTER TABLE app_installations DROP COLUMN shop;
