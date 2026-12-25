-- SPDX-License-Identifier: AGPL-3.0-only
-- Sites and path routes that lead to a container app's service (ADR-0026,
-- decision 6), besides those that lead to a web app.

-- +goose Up

-- An app is never deleted from the table, as a process is not. The service
-- refuses to remove one that a site uses, and to take the port away.
ALTER TABLE sites
    ADD COLUMN container_app_id uuid REFERENCES container_apps,
    ADD COLUMN container_service text,
    ADD COLUMN container_port integer CHECK (container_port BETWEEN 1 AND 65535),
    ADD CONSTRAINT sites_container_whole CHECK (num_nonnulls(container_app_id, container_service, container_port) IN (0, 3)),
    DROP CONSTRAINT sites_app_has_process,
    ADD CONSTRAINT sites_app_has_one CHECK (num_nonnulls(app_process_id, container_app_id) = CASE WHEN kind = 'app' THEN 1 ELSE 0 END);
CREATE INDEX sites_container_app ON sites (container_app_id) WHERE container_app_id IS NOT NULL;

ALTER TABLE site_path_routes
    ALTER COLUMN process_id DROP NOT NULL,
    ADD COLUMN container_app_id uuid REFERENCES container_apps,
    ADD COLUMN container_service text,
    ADD COLUMN container_port integer CHECK (container_port BETWEEN 1 AND 65535),
    ADD CONSTRAINT site_path_routes_container_whole CHECK (num_nonnulls(container_app_id, container_service, container_port) IN (0, 3)),
    ADD CONSTRAINT site_path_routes_has_one CHECK (num_nonnulls(process_id, container_app_id) = 1);
CREATE INDEX site_path_routes_container_app ON site_path_routes (container_app_id) WHERE container_app_id IS NOT NULL;

-- +goose Down

DELETE FROM site_path_routes WHERE container_app_id IS NOT NULL;
ALTER TABLE site_path_routes
    DROP COLUMN container_app_id, DROP COLUMN container_service, DROP COLUMN container_port,
    ALTER COLUMN process_id SET NOT NULL;
DELETE FROM site_domains WHERE site_id IN (SELECT id FROM sites WHERE container_app_id IS NOT NULL);
DELETE FROM sites WHERE container_app_id IS NOT NULL;
ALTER TABLE sites
    DROP CONSTRAINT sites_app_has_one,
    DROP COLUMN container_app_id, DROP COLUMN container_service, DROP COLUMN container_port,
    ADD CONSTRAINT sites_app_has_process CHECK ((kind = 'app') = (app_process_id IS NOT NULL));
