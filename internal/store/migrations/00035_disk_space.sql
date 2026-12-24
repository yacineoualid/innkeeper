-- SPDX-License-Identifier: AGPL-3.0-only
-- Projects' disk space (ADR-0031).

-- +goose Up

-- In bytes; 0 is no limit.
ALTER TABLE hosting_accounts ADD COLUMN disk_bytes bigint NOT NULL DEFAULT 0 CHECK (disk_bytes >= 0);

-- As at the end of the time; null where the server has no disk quotas. The
-- limits are the kernel's, also for a project without one of its own: what it
-- has, and what the disk has left for projects.
ALTER TABLE project_samples
    ADD COLUMN disk_used bigint,
    ADD COLUMN disk_limit bigint,
    ADD COLUMN files bigint,
    ADD COLUMN files_limit bigint;

-- +goose Down

ALTER TABLE project_samples DROP COLUMN disk_used, DROP COLUMN disk_limit, DROP COLUMN files, DROP COLUMN files_limit;
ALTER TABLE hosting_accounts DROP COLUMN disk_bytes;
