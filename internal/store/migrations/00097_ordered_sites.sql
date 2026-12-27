-- SPDX-License-Identifier: AGPL-3.0-only
-- What an order makes (ADR-0051, decisions 9, 18 and 23).

-- +goose Up
ALTER TABLE orders
    -- How the site begins: with WordPress, or empty. '' if there is none to make, as for what is no
    -- hosting.
    ADD COLUMN begins text NOT NULL DEFAULT '' CHECK (begins IN ('', 'wordpress', 'empty')),
    -- The domain that they have, and why the site did not get it.
    ADD COLUMN domain text NOT NULL DEFAULT '',
    ADD COLUMN domain_left_out text NOT NULL DEFAULT '',
    -- It led here already, so the site is at it from the start.
    ADD COLUMN at_domain boolean NOT NULL DEFAULT false,
    ADD COLUMN site_id uuid REFERENCES sites ON DELETE SET NULL,
    -- When it was paid, from which time on they wait.
    ADD COLUMN paid_at timestamptz,
    -- When the site answered visitors for the first time, or nobody waits for it any more.
    ADD COLUMN site_ready_at timestamptz,
    -- What keeps it from going on, for the staff, and when they were told.
    ADD COLUMN site_problem text NOT NULL DEFAULT '',
    ADD COLUMN site_told_at timestamptz,
    -- When Innkeeper looks again.
    ADD COLUMN site_next_at timestamptz;
CREATE INDEX orders_sites ON orders (site_next_at) WHERE state = 'accepted' AND begins <> '' AND site_ready_at IS NULL;

-- +goose Down
DROP INDEX orders_sites;
ALTER TABLE orders DROP COLUMN begins, DROP COLUMN domain, DROP COLUMN domain_left_out, DROP COLUMN at_domain, DROP COLUMN site_id, DROP COLUMN paid_at,
    DROP COLUMN site_ready_at, DROP COLUMN site_problem, DROP COLUMN site_told_at, DROP COLUMN site_next_at;
