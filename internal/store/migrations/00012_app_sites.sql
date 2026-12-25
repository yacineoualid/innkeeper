-- SPDX-License-Identifier: AGPL-3.0-only
-- App sites and path routes (ADR-0025, decision 4): a site can send its
-- requests, or path prefixes of them, to its project's web apps.

-- +goose Up

ALTER TABLE sites DROP CONSTRAINT sites_kind_check;
ALTER TABLE sites ADD CONSTRAINT sites_kind_check CHECK (kind IN ('static', 'php', 'app'));

-- An App site's web app. A process is never deleted from the table (it is
-- marked removed), and the service refuses to remove one a site uses.
ALTER TABLE sites ADD COLUMN app_process_id uuid REFERENCES processes;
ALTER TABLE sites ADD CONSTRAINT sites_app_has_process CHECK ((kind = 'app') = (app_process_id IS NOT NULL));
CREATE INDEX sites_app_process ON sites (app_process_id) WHERE app_process_id IS NOT NULL;

-- Path prefixes of a site that go to its project's web apps.
CREATE TABLE site_path_routes (
    site_id uuid NOT NULL REFERENCES sites ON DELETE CASCADE,
    -- Such as /api: the service checks the full rule (site.CheckPathPrefix).
    prefix text NOT NULL CHECK (prefix ~ '^/[^/]' AND length(prefix) <= 256),
    process_id uuid NOT NULL REFERENCES processes,
    created_at timestamptz NOT NULL,
    PRIMARY KEY (site_id, prefix)
);

CREATE INDEX site_path_routes_process ON site_path_routes (process_id);

-- +goose Down

DROP TABLE site_path_routes;
DELETE FROM site_domains WHERE site_id IN (SELECT id FROM sites WHERE kind = 'app');
DELETE FROM sites WHERE kind = 'app';
ALTER TABLE sites DROP CONSTRAINT sites_app_has_process;
ALTER TABLE sites DROP COLUMN app_process_id;
ALTER TABLE sites DROP CONSTRAINT sites_kind_check;
ALTER TABLE sites ADD CONSTRAINT sites_kind_check CHECK (kind IN ('static', 'php'));
