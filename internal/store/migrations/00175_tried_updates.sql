-- SPDX-License-Identifier: AGPL-3.0-only

-- Updates of WordPress that are tried on a copy first (ADR-0088).

-- +goose Up

ALTER TABLE sites
    -- A copy that was made to try updates in. It goes by itself, and counts neither as a site nor as a database of the plan.
    ADD COLUMN for_trying boolean NOT NULL DEFAULT false,
    -- Updates are tried at night, and made if nothing is worse.
    ADD COLUMN updates_at_night boolean NOT NULL DEFAULT false,
    -- When somebody last looked at night whether there are any.
    ADD COLUMN night_looked_at timestamptz,
    -- Pages that somebody has named, to be looked at besides those that WordPress names.
    ADD COLUMN pages_to_look_at text[] NOT NULL DEFAULT '{}',
    ADD CONSTRAINT sites_for_trying_is_a_copy CHECK (NOT for_trying OR copy_of IS NOT NULL);

CREATE TABLE wordpress_tries (
    id uuid PRIMARY KEY,
    site_id uuid NOT NULL REFERENCES sites ON DELETE CASCADE,
    -- NULL once it is gone.
    copy_id uuid REFERENCES sites ON DELETE SET NULL,
    -- Who wanted it; NULL if it came by itself at night, or they are gone.
    asked_by uuid REFERENCES users ON DELETE SET NULL,
    at_night boolean NOT NULL,
    -- What was wanted, as the agent's WordPressUpdate in JSON.
    wanted jsonb NOT NULL,
    state text NOT NULL DEFAULT 'copying' CHECK (state IN ('copying', 'trying', 'updating', 'ended')),
    -- What came of it once it has ended: what was good is on the live site, nothing was good, the live site went back, it could not be tried,
    -- or somebody stopped it.
    outcome text NOT NULL DEFAULT '' CHECK (outcome IN ('', 'updated', 'held', 'put back', 'failed', 'stopped')),
    -- What its server does now, or why it failed.
    message text NOT NULL DEFAULT '',
    -- What the agent said of the updates and the pages (WordPressTried in JSON).
    tried jsonb,
    started_at timestamptz NOT NULL,
    -- When the state last changed.
    since timestamptz NOT NULL,
    ended_at timestamptz,
    -- When it was in an email to those who look after the site.
    told_at timestamptz,
    -- What stayed out of the live site waits for nobody any more, such as when somebody has made that update without trying.
    settled boolean NOT NULL DEFAULT false,
    CHECK ((ended_at IS NULL) = (state <> 'ended')),
    CHECK ((ended_at IS NULL) = (outcome = ''))
);
CREATE UNIQUE INDEX wordpress_tries_one_at_a_time ON wordpress_tries (site_id) WHERE ended_at IS NULL;
CREATE INDEX wordpress_tries_last ON wordpress_tries (site_id, started_at DESC);

-- +goose Down

DROP TABLE wordpress_tries;
ALTER TABLE sites DROP COLUMN pages_to_look_at, DROP COLUMN night_looked_at, DROP COLUMN updates_at_night, DROP COLUMN for_trying;
