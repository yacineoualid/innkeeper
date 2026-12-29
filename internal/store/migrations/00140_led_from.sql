-- SPDX-License-Identifier: AGPL-3.0-only
-- An old server leads the visitors and the mail of an account on to its project here (ADR-0064).

-- +goose Up
-- The addresses that the old server has: visitors and mail come from there. Empty if nobody
-- leads them.
ALTER TABLE hosting_accounts ADD COLUMN led_from inet[] NOT NULL DEFAULT '{}';
-- When the last visitor came that way.
ALTER TABLE sites ADD COLUMN led_at timestamptz;

-- +goose Down
ALTER TABLE sites DROP COLUMN led_at;
ALTER TABLE hosting_accounts DROP COLUMN led_from;
