-- SPDX-License-Identifier: AGPL-3.0-only
-- Laravel from the catalogue (ADR-0027, decision 9): the processes to make
-- once it is there. What WordPress is asked, its title, language and
-- administrator, is empty for it.

-- +goose Up

ALTER TABLE app_installations
    ADD COLUMN queue_worker boolean NOT NULL DEFAULT false,
    ADD COLUMN scheduler boolean NOT NULL DEFAULT false;

-- +goose Down

ALTER TABLE app_installations DROP COLUMN queue_worker, DROP COLUMN scheduler;
