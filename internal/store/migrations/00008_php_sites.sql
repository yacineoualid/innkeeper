-- SPDX-License-Identifier: AGPL-3.0-only
-- PHP sites (ADR-0021): a site's kind can be php, with a PHP version and
-- the php.ini settings that the panel offers.

-- +goose Up

ALTER TABLE sites DROP CONSTRAINT sites_kind_check;
ALTER TABLE sites ADD CONSTRAINT sites_kind_check CHECK (kind IN ('static', 'php'));

ALTER TABLE sites
    -- Such as 8.4; empty for a site that never ran PHP. Kept when a site
    -- turns static, for when it turns back.
    ADD COLUMN php_version text NOT NULL DEFAULT '' CHECK (php_version ~ '^([0-9]\.[0-9]+)?$'),
    ADD COLUMN php_memory_limit_mib integer NOT NULL DEFAULT 256 CHECK (php_memory_limit_mib BETWEEN 32 AND 4096),
    ADD COLUMN php_upload_max_mib integer NOT NULL DEFAULT 64 CHECK (php_upload_max_mib BETWEEN 1 AND 2048),
    ADD COLUMN php_max_execution_seconds integer NOT NULL DEFAULT 60 CHECK (php_max_execution_seconds BETWEEN 1 AND 3600),
    ADD COLUMN php_display_errors boolean NOT NULL DEFAULT false;

ALTER TABLE sites ADD CONSTRAINT sites_php_has_version CHECK (kind <> 'php' OR php_version <> '');

-- +goose Down

ALTER TABLE sites DROP CONSTRAINT sites_php_has_version;
ALTER TABLE sites
    DROP COLUMN php_version,
    DROP COLUMN php_memory_limit_mib,
    DROP COLUMN php_upload_max_mib,
    DROP COLUMN php_max_execution_seconds,
    DROP COLUMN php_display_errors;
DELETE FROM sites WHERE kind = 'php';
ALTER TABLE sites DROP CONSTRAINT sites_kind_check;
ALTER TABLE sites ADD CONSTRAINT sites_kind_check CHECK (kind IN ('static'));
